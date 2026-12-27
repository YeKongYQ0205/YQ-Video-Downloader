package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type exportCover struct {
	path, demux, ext, mime string
	temporary              bool
}

var errExportCover = errors.New("封面不完整或无法转换，请检查封面后重试。")
var errExportCoverLimit = errors.New("封面过大，无法内嵌。请使用独立保存。")

// 封面原图只做流式结构检查。内嵌超过 16 MiB 的图片时，限制转换输入、
// 首帧像素、耗时和最终附件大小，避免整份读入内存或将动画原样封装。
const coverConvertLimit = 64 << 20

func inspectExportCover(ctx context.Context, path string, limit int64) (string, int64, error) {
	if !exportInputFile(path) {
		return "", 0, errExportCover
	}
	f, err := os.Open(path)
	if err != nil {
		return "", 0, errExportCover
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, errExportCover
	}
	size := info.Size()
	if size > limit {
		return "", 0, errExportCoverLimit
	}
	ext := dyPictureFormat(bufio.NewReaderSize(io.NewSectionReader(f, 0, size), 128<<10))
	if !dyPictureComplete(ctx, f, ext, size) {
		return "", 0, errExportCover
	}
	if ext == "jpg" || ext == "png" {
		cfg, _, err := image.DecodeConfig(io.NewSectionReader(f, 0, size))
		if err != nil || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > (64<<20)/cfg.Height {
			return "", 0, errExportCover
		}
	}
	return ext, size, nil
}

// MKV 附件和 MP4 的封面流统一使用 JPEG 或 PNG。其他格式只转换首帧，外挂原图保留。
func prepareExportCover(ctx context.Context, p locations, path, dir string) (exportCover, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ext, size, err := inspectExportCover(ctx, path, coverConvertLimit)
	if err != nil {
		return exportCover{}, err
	}
	demux := map[string]string{"jpg": "jpeg_pipe", "png": "png_pipe", "webp": "webp_pipe", "gif": "gif", "avif": "mov"}[ext]
	if demux == "" {
		return exportCover{}, errExportCover
	}
	if size <= attachmentImageLimit && (ext == "jpg" || ext == "png") {
		mime := "image/png"
		if ext == "jpg" {
			mime = "image/jpeg"
		}
		return exportCover{path, demux, ext, mime, false}, nil
	}
	f, err := os.CreateTemp(dir, ".yq-cover-*.jpg")
	if err != nil {
		return exportCover{}, errExportCover
	}
	cmd := dyTool(ctx, p, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file", "-f", demux, "-max_pixels", "67108864", "-threads", "2", "-i", path,
		"-map", "0:v:0", "-frames:v", "1", "-map_metadata", "-1", "-c:v", "mjpeg", "-q:v", "2", "-f", "image2pipe", "pipe:1")
	cmd.Stdout = f
	err = cmd.Run()
	closeErr := f.Close()
	kind, _, checkErr := inspectExportCover(ctx, f.Name(), attachmentImageLimit)
	if closeErr != nil || err != nil || checkErr != nil || kind != "jpg" {
		os.Remove(f.Name())
		if ctx.Err() != nil {
			return exportCover{}, ctx.Err()
		}
		if checkErr == errExportCoverLimit {
			return exportCover{}, checkErr
		}
		return exportCover{}, errExportCover
	}
	return exportCover{f.Name(), "jpeg_pipe", "jpg", "image/jpeg", true}, nil
}

type exportReport struct {
	Streams []struct {
		Type   string `json:"codec_type"`
		Codec  string `json:"codec_name"`
		Frames string `json:"nb_frames"`
		Tags   struct {
			Title, Language, Duration string
			Handler                   string `json:"handler_name"`
		}
	}
	Chapters []struct {
		Start string `json:"start_time"`
		End   string `json:"end_time"`
		Tags  struct{ Title string }
	}
}

func readExportReport(ctx context.Context, p locations, path string) (exportReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := dyTool(ctx, p, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-f", mediaDemuxer(path), "-show_entries",
		"stream=codec_type,codec_name,nb_frames:stream_tags=language,title,handler_name,duration:chapter=start_time,end_time:chapter_tags=title", "-of", "json", path)
	var out probeReport
	cmd.Stdout = &out
	var report exportReport
	if cmd.Run() != nil || json.Unmarshal(out, &report) != nil {
		return report, errMediaInvalid
	}
	return report, nil
}

func (r exportReport) matches(spec exportSpec) bool {
	mp4 := spec.Format == "mp4"
	n := 0
	for _, st := range r.Streams {
		if st.Type != "subtitle" {
			continue
		}
		if n >= len(spec.Tracks) {
			return false
		}
		tr := spec.Tracks[n]
		if mp4 {
			frames, _ := strconv.Atoi(st.Frames)
			if st.Codec != "mov_text" || frames < 1 || tr.Title != "" && st.Tags.Handler != tr.Title {
				return false
			}
		} else {
			codec := "subrip"
			if strings.HasSuffix(strings.ToLower(tr.Path), ".ass") {
				codec = "ass"
			}
			if st.Codec != codec || st.Tags.Title != tr.Title || st.Tags.Duration == "" || st.Tags.Duration == "00:00:00.000000000" {
				return false
			}
		}
		if lang := exportLanguage(tr.Language); lang != "und" && st.Tags.Language != lang {
			return false
		}
		n++
	}
	if n != len(spec.Tracks) || len(r.Chapters) != len(spec.Chapters) {
		return false
	}
	for i, ch := range r.Chapters {
		want := spec.Chapters[i]
		start, end := exportMS(ch.Start), exportMS(ch.End)
		if ch.Tags.Title != want.Title || end <= start || start < want.StartMS-2 || start > want.StartMS+2 {
			return false
		}
		// MP4 使用相邻起点划分导航区间，MKV 还能存放不连续的区间。
		if !mp4 && (end < want.EndMS-2 || end > want.EndMS+2) {
			return false
		}
	}
	return true
}

func verifyExportVideo(ctx context.Context, p locations, path string, spec exportSpec, input mediaSample, duration int64) error {
	out := sampleMedia(ctx, p, path, mediaDemuxer(path))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if out.probeErr != nil {
		return out.probeErr
	}
	var video, audio sampledTrack
	for _, st := range input.Streams {
		if st.Type == "video" && st.Disposition.Picture == 0 && video.Codec == "" {
			video = st
		}
		if st.Type == "audio" && audio.Codec == "" {
			audio = st
		}
	}
	if !out.matchesPlayback(duration, audio.Codec != "") {
		return errMediaInvalid
	}
	mainCount, audioCount, pictures := 0, 0, 0
	for _, st := range out.Streams {
		switch {
		case st.Type == "video" && st.Disposition.Picture != 0:
			frames, _ := strconv.Atoi(st.Frames)
			if frames < 1 || st.Width <= 0 || st.Height <= 0 || st.Codec != "mjpeg" && st.Codec != "png" {
				return errExportCover
			}
			pictures++
		case st.Type == "video":
			if !st.decoded() || st.Codec != video.Codec || st.Width != video.Width || st.Height != video.Height {
				return errMediaInvalid
			}
			mainCount++
		case st.Type == "audio":
			if !st.decoded() || st.Codec != audio.Codec || st.Channels != audio.Channels {
				return errMediaInvalid
			}
			audioCount++
		}
	}
	if mainCount != 1 || audioCount > 1 || (audioCount == 1) != (audio.Codec != "") {
		return errMediaInvalid
	}
	if pictures > 1 || (pictures == 1) != (spec.Cover != "") {
		return errExportCover
	}
	if len(spec.Tracks)+len(spec.Chapters) > 0 {
		r, err := readExportReport(ctx, p, path)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !r.matches(spec) {
			return errors.New("字幕轨或章节与所选内容不一致，请重新封装。")
		}
	}
	return nil
}
