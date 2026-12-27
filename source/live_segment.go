package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

const liveTailFailure = "录制片尾可能不完整，已保留原始 .mkv.part 文件，未计入已保存段数。"

// A truncated MKV can retain the original duration and its first keyframe.
// Seek to the last GOP and decode to EOF. FFprobe can report a premature EOF
// on stderr even when it exits successfully and all video frames survived.
func liveTailDuration(parent context.Context, p locations, src, duration string) time.Duration {
	seconds, err := strconv.ParseFloat(duration, 64)
	if err != nil || !(seconds > 0 && seconds <= 86400) {
		return 0
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-protocol_whitelist", "file", "-f", "matroska", "-threads", "2", "-select_streams", "v:0"}
	if seconds > 4 {
		args = append(args, "-read_intervals", fmt.Sprintf("%.6f%%", seconds-2))
	}
	args = append(args, "-show_entries", "frame=best_effort_timestamp_time,duration_time", "-of", "json", src)
	// A successful seek can silently return zero or too few frames.
	// Re-read independently within the original deadline, without combining
	// partial results or relaxing the duration check.
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return 0
			case <-time.After(150 * time.Millisecond):
			}
			if stateFile(src) != nil {
				return 0
			}
		}
		var out, diagnostic probeReport
		cmd := dyTool(ctx, p, "ffprobe", args...)
		cmd.Stdout, cmd.Stderr = &out, &diagnostic
		err := cmd.Run()
		if ctx.Err() != nil {
			return 0
		}
		if err != nil {
			// A sharing violation can produce an empty JSON object. Retry
			// an empty failure once, never a failed decode with frame data.
			var empty map[string]json.RawMessage
			if attempt != 0 || len(out) != 0 && (json.Unmarshal(out, &empty) != nil || empty == nil || len(empty) != 0) {
				return 0
			}
		} else if len(diagnostic) != 0 {
			// A premature EOF can have a zero exit code. Do not retry it.
			return 0
		} else if liveTailMatches(out, duration) {
			return time.Duration(seconds * float64(time.Second))
		}
	}
	return 0
}

func liveTailMatches(out probeReport, duration string) bool {
	var tail struct {
		Frames []struct {
			Time     string `json:"best_effort_timestamp_time"`
			Duration string `json:"duration_time"`
		}
	}
	if json.Unmarshal(out, &tail) != nil || len(tail.Frames) == 0 {
		return false
	}
	last := tail.Frames[len(tail.Frames)-1]
	at, err := strconv.ParseFloat(last.Time, 64)
	length, _ := strconv.ParseFloat(last.Duration, 64)
	// FLV remuxes can report a one-millisecond frame even at 1 fps.
	// Allow one observed frame interval, never an arbitrary timestamp gap.
	if n := len(tail.Frames); n >= 2 {
		if prev, e := strconv.ParseFloat(tail.Frames[n-2].Time, 64); e == nil && at-prev <= 1 {
			length = max(length, at-prev)
		}
	}
	end := at + length
	return err == nil && end > 0 && end <= 86400 && matchesDuration(duration, max(1, int64(end*1000)))
}

// The muxer has already written a seekable file. Verify decoded frames
// before publishing it under its final name or registering a receipt.
func (s *liveCapture) seal(parent context.Context, src string) string {
	dir := s.state.Folder
	if !s.verifyLiveDestination() || storagePath(dir) != nil || stateFile(src) != nil {
		return liveWriteFailure
	}
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	meta := sampleMedia(ctx, s.paths, src, "matroska")
	var edge int
	var audio, codec string
	for _, stream := range meta.Streams {
		if !stream.decoded() {
			continue
		}
		if stream.Type == "video" && stream.Width > 0 && stream.Height > 0 && max(stream.Width, stream.Height) <= 16384 && slices.Contains([]string{"vp8", "vp9", "av1", "h264", "hevc"}, stream.Codec) {
			edge = min(stream.Width, stream.Height)
			s.state.Format = fmt.Sprintf("%d × %d", stream.Width, stream.Height)
			codec = codecLabel(stream.Codec)
		}
		if stream.Type == "audio" {
			audio = audioLabel(stream.Codec)
		}
	}
	if edge == 0 {
		return liveCheckFailure
	}
	duration := liveTailDuration(ctx, s.paths, src, meta.Format.Duration)
	if duration == 0 {
		return liveTailFailure
	}
	name := fmt.Sprintf("%s直播 %s - %04d.mkv", s.room.platform, s.room.id, s.parts)
	if !s.verifyLiveDestination() || storagePath(dir) != nil || dyPublish(ctx, src, filepath.Join(dir, name)) != nil {
		return liveWriteFailure
	}
	info, err := outputInfo(dir, name)
	if err != nil {
		return liveCheckFailure
	}
	s.state.Completed++
	s.saved += duration
	info.Height, info.Codec, info.Audio = edge, codec, audio
	if audio == "" {
		s.warning = " 有分段未检测到音轨。"
	}
	info.Hash, _ = mediaDigest(ctx, dir, info)
	receipt := sha256.Sum256([]byte(s.job.ID + "/" + name))
	e := historyEntry{ID: s.job.ID, Root: s.job.Root, Key: s.job.historyKey(0), Mode: "live", File: info,
		CompletedAt: time.Now().UnixMilli(), Receipt: fmt.Sprintf("%x", receipt),
		Details: mediaDetails{Page: s.job.URLs[0], Platform: s.room.platform, Title: fmt.Sprintf("%s · 第 %d 段", s.state.Title, s.parts), Author: s.state.Author, Audio: audio}}
	e.Details = e.Details.forHistory(e.Details.Page)
	e.Volume, _ = diskNumber(dir)
	if info.Hash == "" {
		s.warning = " 分段已保存，但未能完成文件摘要校验。"
	}
	// A live recording can be the first action on a fresh profile, before
	// a regular batch or folder preference has created the state directory.
	if s.paths.checkStateRoot() != nil || os.MkdirAll(s.paths.stateRoot(), 0700) != nil || s.paths.history().add([]historyEntry{e}) != nil {
		s.warning = " 文件已保存，但未能写入全部历史记录。"
	}
	return ""
}
