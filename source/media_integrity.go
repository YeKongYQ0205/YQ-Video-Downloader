package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

var errMediaInvalid = errors.New("文件不完整或未检测到有效的媒体轨道，未保存为成品。请重试或更换画质。")
var errMediaProbe = errors.New("媒体检查工具无法启动，请检查安装目录中的 FFprobe 后重试。")
var errMediaRead = errors.New("暂时无法读取或核对媒体，请检查文件权限和磁盘后重试。")
var errMediaTimeout = errors.New("媒体检查超时，已保留原文件，请重试。")

func mediaProbeError(err error) bool {
	return errors.Is(err, errMediaProbe) || errors.Is(err, errMediaRead) || errors.Is(err, errMediaTimeout)
}

type sampledTrack struct {
	Index                   int
	Type                    string `json:"codec_type"`
	Codec                   string `json:"codec_name"`
	Rate                    string `json:"bit_rate"`
	Tags                    struct{ Language string }
	Frames                  string `json:"nb_read_frames"`
	Width, Height, Channels int
	Duration                string
	Start                   string `json:"start_time"`
	Disposition             struct {
		Picture int `json:"attached_pic"`
	}
}

type mediaSample struct {
	Streams  []sampledTrack
	Format   struct{ Duration string }
	probeErr error
}

// Even a short packet sample can include large stream tags. Bound the
// reports from both probes while the process is running. A writer error
// makes Run fail, so a complete-looking prefix cannot pass validation.
type probeReport []byte

func (out *probeReport) Write(p []byte) (int, error) {
	const maxReport = 4 << 20
	if len(p) > maxReport-len(*out) {
		return 0, errMediaInvalid
	}
	*out = append(*out, p...)
	return len(p), nil
}

func readMediaSample(cmd *exec.Cmd) mediaSample {
	var out probeReport
	cmd.Stdout = &out
	var result mediaSample
	if err := cmd.Run(); err != nil {
		if cmd.Process == nil {
			return mediaSample{probeErr: errMediaProbe}
		}
		// FFprobe 的 -show_error 明确报告 AVERROR_INVALIDDATA 时才判为坏文件。
		// 进程异常退出、读盘失败和报告超过上限都不能证明媒体损坏。
		const invalidData = -1094995529
		var failure struct{ Error struct{ Code int } }
		if json.Unmarshal(out, &failure) == nil && failure.Error.Code == invalidData {
			return mediaSample{probeErr: errMediaInvalid}
		}
		return mediaSample{probeErr: errMediaRead}
	}
	if json.Unmarshal(out, &result) != nil {
		return mediaSample{probeErr: errMediaRead}
	}
	return result
}

// Probe a bounded sample with an explicit local demuxer. A successful
// metadata lookup alone does not prove that any packet can be decoded.
func sampleMedia(ctx context.Context, p locations, path, demuxer string) mediaSample {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if demuxer == "" {
		return mediaSample{probeErr: errMediaRead}
	}
	if demuxer == "mov" {
		if err := checkMovie(ctx, path); err != nil {
			return mediaSample{probeErr: err}
		}
	}
	read := func(index int) mediaSample {
		args := []string{"-v", "error", "-protocol_whitelist", "file", "-f", demuxer, "-threads", "2"}
		if index >= 0 {
			args = append(args, "-select_streams", strconv.Itoa(index))
		}
		args = append(args, "-read_intervals", "%+#96", "-count_frames", "-show_error", "-show_entries",
			"stream=index,codec_type,codec_name,width,height,channels,duration,start_time,nb_read_frames,bit_rate:stream_tags=language:stream_disposition=attached_pic:format=duration",
			"-of", "json", path)
		result := readMediaSample(dyTool(ctx, p, "ffprobe", args...))
		if err := ctx.Err(); err != nil {
			if err == context.DeadlineExceeded {
				err = errMediaTimeout
			}
			return mediaSample{probeErr: err}
		}
		return result
	}
	sample := read(-1)
	// A long audio lead-in or delayed soundtrack can fill the initial
	// sample. Retry just the missing track, at most once per media type.
	for _, kind := range []string{"video", "audio"} {
		missing := -1
		for i, s := range sample.Streams {
			if s.Type != kind || s.Disposition.Picture != 0 {
				continue
			}
			if s.decoded() {
				missing = -1
				break
			}
			if missing < 0 {
				missing = i
			}
		}
		if missing >= 0 {
			target := &sample.Streams[missing]
			extra := read(target.Index)
			if extra.probeErr != nil {
				return extra
			}
			if len(extra.Streams) == 1 && extra.Streams[0].Index == target.Index && extra.Streams[0].Type == kind {
				*target = extra.Streams[0]
			}
		}
	}
	return sample
}

func (s sampledTrack) decoded() bool {
	n, _ := strconv.Atoi(s.Frames)
	if n < 1 || s.Codec == "" || s.Codec == "unknown" {
		return false
	}
	switch s.Type {
	case "video":
		return s.Disposition.Picture == 0 && s.Width > 0 && s.Height > 0 && max(s.Width, s.Height) < 100000
	case "audio":
		return s.Channels > 0
	}
	return false
}

func matchesDuration(raw string, expectedMillis int64) bool {
	sec, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(sec > 0) || math.IsInf(sec, 0) {
		return false
	}
	return durationClose(sec, expectedMillis)
}

func durationClose(sec float64, expectedMillis int64) bool {
	expected := float64(expectedMillis) / 1000
	return expected == 0 || math.Abs(sec-expected) <= max(0.5, min(2, expected*0.015))
}

// 延后开始的音轨按实际结束位置核对原片，导出时仍按音轨自身时长核对。
func (s sampledTrack) matchesTimeline(expectedMillis int64) bool {
	if s.Duration == "" || s.Duration == "N/A" || matchesDuration(s.Duration, expectedMillis) {
		return true
	}
	start, duration := exportMS(s.Start), exportMS(s.Duration)
	return s.Type == "audio" && start > 0 && duration > 0 && durationClose(float64(start+duration)/1000, expectedMillis)
}

// The container may report the longer of two merged tracks. Check each
// requested track when its duration is known, ignoring embedded cover art.
func (sample mediaSample) matchesPlayback(expectedMillis int64, wantAudio bool) bool {
	if !matchesDuration(sample.Format.Duration, expectedMillis) {
		return false
	}
	for _, track := range sample.Streams {
		if track.Disposition.Picture != 0 || track.Type != "video" && !(wantAudio && track.Type == "audio") {
			continue
		}
		if !track.matchesTimeline(expectedMillis) {
			return false
		}
	}
	return true
}

// A front-loaded moov can describe a whole movie even when the mdat at the
// end of a transfer is truncated. Check top-level boundaries without reading
// the payload. Fragmented MP4 can contain many moof/mdat pairs.
func completeMovie(ctx context.Context, path string) bool {
	return checkMovie(ctx, path) == nil
}

func checkMovie(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return errMediaRead
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errMediaRead
	}
	return checkMediaBoxes(ctx, f, info.Size(), false)
}

// MP4 and AVIF share top-level box sizes. Only a still AVIF may use a
// nonempty meta box instead of moov. Pictures already have a byte limit.
func completeMediaBoxes(ctx context.Context, f *os.File, end int64, avif bool) bool {
	return checkMediaBoxes(ctx, f, end, avif) == nil
}

func checkMediaBoxes(ctx context.Context, f *os.File, end int64, avif bool) error {
	var header [16]byte
	var metadata, media bool
	for pos, boxes := int64(0), 0; pos < end; boxes++ {
		if ctx.Err() != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return errMediaTimeout
			}
			return ctx.Err()
		}
		if !avif && boxes >= 1_000_000 {
			return errMediaRead
		}
		if end-pos < 8 {
			return errMediaInvalid
		}
		if _, err := f.ReadAt(header[:8], pos); err != nil {
			return errMediaRead
		}
		left := uint64(end - pos)
		size, minimum := uint64(binary.BigEndian.Uint32(header[:4])), uint64(8)
		switch size {
		case 0: // Final box extending to EOF.
			size = left
		case 1:
			if end-pos < 16 {
				return errMediaInvalid
			}
			if _, err := f.ReadAt(header[8:], pos+8); err != nil {
				return errMediaRead
			}
			size, minimum = binary.BigEndian.Uint64(header[8:]), 16
		}
		if size < minimum || size > left {
			return errMediaInvalid
		}
		switch string(header[4:8]) {
		case "meta":
			metadata = metadata || avif && size > minimum+4
		case "moov":
			metadata = metadata || size > minimum
		case "mdat":
			media = media || size > minimum
		}
		pos += int64(size)
	}
	if !metadata || !media {
		return errMediaInvalid
	}
	return nil
}

// Only quarantine this task's failed staging file. Leaving it at its
// original name makes --no-overwrites silently reuse it on every retry.
func isolateInvalidMedia(ctx context.Context, path string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if storagePath(filepath.Dir(path)) != nil || checkTransferFile(path) != nil {
		return errOutputConflict
	}
	dst := filepath.Join(filepath.Dir(path), fmt.Sprintf(".yq-invalid-%d", time.Now().UnixNano()))
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return errOutputConflict
	}
	return os.Rename(path, dst)
}
