package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 输入均为本次任务已取得的本地文件。字幕轨按列表顺序写入，封面单独处理。
type exportTrack struct {
	Path, Language, Title string
}

type exportSpec struct {
	Format   string
	Tracks   []exportTrack
	Cover    string
	Chapters []mediaChapter
	// 仅内部导出可写入本次独占创建、保持打开的临时文件。
	product *os.File
}

var (
	errExportAudio = errors.New("无法保存所选音轨，请改选音频格式或音轨。")
	errExportMux   = errors.New("无法封装所选媒体，请检查磁盘空间、输出格式和附件后重试。")
)

// 仅决定合适的容器，绝不为满足文件扩展名而重新编码。
func originalAudioContainer(codec string) string {
	switch codec {
	case "aac", "alac":
		return ".m4a"
	case "mp3", "flac", "opus":
		return "." + codec
	case "vorbis":
		return ".ogg"
	case "ac3", "eac3", "dts", "truehd", "mp2", "mp1":
		return ".mka"
	}
	if strings.HasPrefix(codec, "pcm_") {
		return ".wav"
	}
	return ""
}

func exportInputFile(path string) bool {
	if !singleFileName(filepath.Base(path)) || filepath.Clean(path) != path || storagePath(filepath.Dir(path)) != nil {
		return false
	}
	_, err := regularFileInfo(filepath.Dir(path), filepath.Base(path))
	return err == nil
}

func exportDemuxer(src string) string {
	// 抖音续传片段不使用最终扩展名，内容为已确定的 MOV/MP4。
	if strings.EqualFold(filepath.Ext(src), ".part") {
		return "mov"
	}
	return mediaDemuxer(src)
}

func originalAudioExt(ctx context.Context, p locations, src string) (string, error) {
	if !exportInputFile(src) {
		return "", errOutputConflict
	}
	sample := sampleMedia(ctx, p, src, exportDemuxer(src))
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, st := range sample.Streams {
		if st.Type == "audio" {
			if ext := originalAudioContainer(st.Codec); st.decoded() && ext != "" {
				return ext, nil
			}
			break
		}
	}
	return "", errExportAudio
}

type audioOutput struct {
	ext, muxer, codec string
	args              []string
}

func exportedAudio(format, input string) (audioOutput, error) {
	if input == "" {
		return audioOutput{}, errExportAudio
	}
	if format == "original" {
		ext := originalAudioContainer(input)
		mux := map[string]string{".m4a": "ipod", ".opus": "opus", ".ogg": "ogg", ".mka": "matroska", ".mp3": "mp3", ".wav": "wav", ".flac": "flac"}[ext]
		if mux == "" {
			return audioOutput{}, errExportAudio
		}
		return audioOutput{ext, mux, input, []string{"-c:a", "copy"}}, nil
	}
	switch format {
	case "m4a":
		if input == "aac" || input == "alac" {
			return exportedAudio("original", input)
		}
		return audioOutput{".m4a", "ipod", "aac", []string{"-c:a", "aac", "-b:a", "192k"}}, nil
	case "mp3":
		if input == "mp3" {
			return exportedAudio("original", input)
		}
		return audioOutput{".mp3", "mp3", "mp3", []string{"-c:a", "libmp3lame", "-b:a", "192k"}}, nil
	case "flac":
		if input == "flac" {
			return exportedAudio("original", input)
		}
		return audioOutput{".flac", "flac", "flac", []string{"-c:a", "flac"}}, nil
	case "wav":
		return audioOutput{".wav", "wav", "pcm_s24le", []string{"-c:a", "pcm_s24le", "-rf64", "auto"}}, nil
	}
	return audioOutput{}, errExportAudio
}

func (spec exportSpec) mediaArgs(src string) []string {
	mode := "-n"
	if spec.product != nil {
		mode = "-y"
	}
	return []string{"-nostdin", mode, "-v", "error", "-xerror", "-protocol_whitelist", "file", "-f", exportDemuxer(src), "-i", src}
}

func exportMS(raw string) int64 {
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(n > 0 && n < 1e12) {
		return 0
	}
	return int64(n*1000 + .5)
}

func exportAudio(ctx context.Context, p locations, src, dst string, spec exportSpec, input sampledTrack, duration int64) (mediaSample, error) {
	out, err := exportedAudio(spec.Format, input.Codec)
	if err != nil || !input.decoded() || !strings.EqualFold(filepath.Ext(dst), out.ext) || spec.Cover != "" || len(spec.Tracks)+len(spec.Chapters) > 0 {
		return mediaSample{}, errExportAudio
	}
	args := append(spec.mediaArgs(src), "-map", "0:a:0", "-map_metadata", "-1", "-map_chapters", "-1")
	if lang := input.Tags.Language; lang != "" && lang != "und" {
		args = append(args, "-metadata:s:a:0", "language="+exportLanguage(lang))
	}
	args = append(args, out.args...)
	args = append(args, "-f", out.muxer, dst)
	if dyTool(ctx, p, "ffmpeg", args...).Run() != nil {
		if ctx.Err() != nil {
			return mediaSample{}, ctx.Err()
		}
		return mediaSample{}, errExportAudio
	}
	if n := exportMS(input.Duration); n > 0 {
		duration = n
	}
	sample := sampleMedia(ctx, p, dst, mediaDemuxer(dst))
	if ctx.Err() != nil {
		return mediaSample{}, ctx.Err()
	}
	if sample.probeErr != nil {
		return mediaSample{}, sample.probeErr
	}
	if !sample.audioOnly(duration) || len(sample.Streams) != 1 || sample.Streams[0].Codec != out.codec {
		return mediaSample{}, errMediaInvalid
	}
	return sample, nil
}

func exportLanguage(raw string) string {
	switch strings.ToLower(raw) {
	case "zh", "zh-hans", "zh-hant", "zh-cn", "zh-tw", "chi":
		return "zho"
	case "en":
		return "eng"
	case "ja":
		return "jpn"
	case "ko":
		return "kor"
	}
	raw = strings.ToLower(raw)
	if len(raw) == 3 && strings.Trim(raw, "abcdefghijklmnopqrstuvwxyz") == "" {
		return raw
	}
	return "und"
}

func exportChapterText(chapters []mediaChapter, duration int64) (string, error) {
	if len(chapters) > 4096 {
		return "", errExportMux
	}
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	esc := strings.NewReplacer("\\", "\\\\", ";", "\\;", "#", "\\#", "=", "\\=")
	last := int64(-1)
	for _, c := range chapters {
		if c.StartMS <= last || c.EndMS <= c.StartMS || c.EndMS > duration+500 || len(c.Title) > 512 || strings.ContainsAny(c.Title, "\x00\r\n") {
			return "", errExportMux
		}
		fmt.Fprintf(&b, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n", c.StartMS, c.EndMS, esc.Replace(c.Title))
		last = c.StartMS
	}
	return b.String(), nil
}

func exportVideo(ctx context.Context, p locations, src, dst string, spec exportSpec, sample mediaSample, duration int64) error {
	if len(spec.Tracks) > 11 || !strings.EqualFold(filepath.Ext(dst), "."+spec.Format) {
		return errExportMux
	}
	height, _, _ := sample.tracks()
	if height == 0 {
		return errMediaInvalid
	}
	mp4 := spec.Format == "mp4"
	// QuickTime 章节轨从零起算，保留非零首章节的实际跳转点。
	if mp4 && len(spec.Chapters) > 0 && spec.Chapters[0].StartMS > 0 {
		spec.Chapters = append([]mediaChapter{{StartMS: 0, EndMS: spec.Chapters[0].StartMS, Title: "片头"}}, spec.Chapters...)
	}
	metadata, err := exportChapterText(spec.Chapters, duration)
	if err != nil {
		return err
	}
	args := spec.mediaArgs(src)
	// V 排除已有封面，按顺序重新映射本次选择的字幕，避免补下后出现重复轨。
	out := []string{"-map", "0:V:0", "-map", "0:a:0?", "-c", "copy"}
	for _, st := range sample.Streams {
		if st.Type == "audio" {
			if lang := exportLanguage(st.Tags.Language); lang != "und" {
				out = append(out, "-metadata:s:a:0", "language="+lang)
			}
			break
		}
	}
	for i, tr := range spec.Tracks {
		kind := strings.ToLower(filepath.Ext(tr.Path))
		if !exportInputFile(tr.Path) || (kind != ".srt" && kind != ".ass") || (mp4 && kind == ".ass") || len(tr.Title) > 512 || strings.ContainsAny(tr.Title, "\x00\r\n") {
			return errExportMux
		}
		args = append(args, "-protocol_whitelist", "file", "-f", kind[1:], "-i", tr.Path)
		tag := "-metadata:s:s:" + strconv.Itoa(i)
		out = append(out, "-map", strconv.Itoa(i+1)+":s:0", tag, "language="+exportLanguage(tr.Language), tag, "title="+tr.Title)
		if mp4 {
			out = append(out, tag, "handler_name="+tr.Title)
		}
	}
	if mp4 && len(spec.Tracks) > 0 {
		out = append(out, "-c:s", "mov_text")
	}
	if spec.Cover != "" {
		cover, err := prepareExportCover(ctx, p, spec.Cover, filepath.Dir(dst))
		if err != nil {
			return err
		}
		if cover.temporary {
			defer os.Remove(cover.path)
		}
		if mp4 {
			args = append(args, "-protocol_whitelist", "file", "-f", cover.demux, "-i", cover.path)
			out = append(out, "-map", strconv.Itoa(1+len(spec.Tracks))+":v:0", "-disposition:v:1", "attached_pic")
		} else {
			out = append(out, "-attach", cover.path, "-metadata:s:t:0", "filename=cover."+cover.ext, "-metadata:s:t:0", "mimetype="+cover.mime)
		}
	}
	chapterInput := 1 + len(spec.Tracks)
	if mp4 && spec.Cover != "" {
		chapterInput++
	}
	id := strconv.Itoa(chapterInput)
	// 只使用生成的元数据。直接 -map_metadata -1 会同时清空章节标题。
	args = append(args, "-protocol_whitelist", "pipe", "-f", "ffmetadata", "-i", "pipe:0")
	args = append(args, out...)
	args = append(args, "-map_metadata", id, "-map_chapters", id, "-map_metadata:s", "-1")
	muxer := "matroska"
	if mp4 {
		muxer = "mp4"
	}
	args = append(args, "-f", muxer, dst)
	cmd := dyTool(ctx, p, "ffmpeg", args...)
	cmd.Stdin = strings.NewReader(metadata)
	if cmd.Run() != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errExportMux
	}
	return verifyExportVideo(ctx, p, dst, spec, sample, duration)
}

// dst 是调用方分配的全新暂存文件。只有完整校验成功后调用方才可发布。
func exportLocalMedia(ctx context.Context, p locations, src, dst string, spec exportSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !exportInputFile(src) || !singleFileName(filepath.Base(dst)) || storagePath(filepath.Dir(dst)) != nil || filepath.Clean(dst) != dst {
		return errOutputConflict
	}
	if spec.product != nil {
		if dst != spec.product.Name() || !privateTransferHandle(spec.product) {
			return errOutputConflict
		}
	} else if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return errOutputConflict
	}
	sample := sampleMedia(ctx, p, src, exportDemuxer(src))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if sample.probeErr != nil {
		return sample.probeErr
	}
	duration := exportMS(sample.Format.Duration)
	if duration == 0 {
		return errMediaInvalid
	}
	switch spec.Format {
	case "mp4", "mkv":
		return exportVideo(ctx, p, src, dst, spec, sample, duration)
	case "mp3", "wav", "flac", "m4a", "original":
		for _, track := range sample.Streams {
			if track.Type == "audio" {
				_, err := exportAudio(ctx, p, src, dst, spec, track, duration)
				return err
			}
		}
		return errExportAudio
	}
	return errExportMux
}
