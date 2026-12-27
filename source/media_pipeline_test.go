package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportPipelineModes(t *testing.T) {
	for _, mode := range []string{"embed", "both", "separate"} {
		t.Run(mode, func(t *testing.T) {
			p, b, f := newAttachmentFixture(t, false)
			b.OutputVersion, b.VideoFormat, b.SaveMode = 1, "mkv", mode
			b.Subtitles = append(b.Subtitles, "ja")
			b.Chapters = true
			ev := runBatchTest(t, p, b, attempt)
			if !ev.ok || ev.state.Completed != 1 {
				t.Fatal("未完成", ev.end.failure(0), ev.state.Message)
			}
			media := p.verifiedMedia(b, 0)
			if len(media) != 1 || media[0].Staged || !media[0].Processed || filepath.Ext(media[0].Name) != ".mkv" {
				t.Fatal("主文件", media)
			}
			files, err := p.readSidecars(0)
			if err != nil || !files["ja"].Unavailable || !files["chapters"].Unavailable || files["cover"].Staged != (mode == "embed") || f.video.Load() != 1 || f.sub.Load() != 1 {
				t.Fatal("附件", err, files)
			}
			out, err := os.ReadDir(p.out(b))
			expected := 3
			if mode == "embed" {
				expected = 1
			}
			if err != nil || len(out) != expected {
				t.Fatal("保存目录", err, out)
			}
			r, err := readExportReport(t.Context(), p, filepath.Join(p.out(b), media[0].Name))
			subs := 0
			for _, s := range r.Streams {
				if s.Type == "subtitle" {
					subs++
				}
			}
			if err != nil || (mode != "separate" && subs != 1) || (mode == "separate" && subs != 0) {
				t.Fatal("字幕轨", err, r.Streams)
			}
			h := p.history()
			e, ok := h.capture(b, 0)
			if !ok || h.validate([]historyEntry{e}) != nil || len(e.Extras) != expected-1 || e.Chapters || !e.Cover {
				t.Fatal("历史", ok, e)
			}
			b.Chapters, b.Subtitles = false, []string{"zh-Hans"}
			if !e.compatibleOutput(b, 0) {
				t.Fatal("本次产物不能用于相同的格式")
			}
			b.VideoFormat = "mp4"
			if e.compatibleOutput(b, 0) {
				t.Fatal("错误跳过不同容器")
			}
		})
	}
}

func TestExportPipelineResume(t *testing.T) {
	p, b, f := newAttachmentFixture(t, false)
	b.OutputVersion, b.VideoFormat, b.SaveMode = 1, "mkv", "embed"
	f.broken.Store(true)
	ev := runBatchTest(t, p, b, attempt)
	if ev.ok || !strings.Contains(ev.end.failure(0), "部分完成") || p.completeCount(b, 0) != 0 {
		t.Fatal("未标记部分完成", ev.state.Message, ev.end.failure(0))
	}
	files := p.verifiedMedia(b, 0)
	if len(files) != 1 || files[0].Staged || files[0].Processed {
		t.Fatal("可播放文件丢失", files)
	}
	original := filepath.Join(p.out(b), files[0].Name)
	saved, err := p.load()
	if err != nil || saved.SaveMode != "embed" || saved.VideoFormat != "mkv" || saved.OutputVersion != 1 {
		t.Fatal("未恢复输出偏好", err)
	}
	f.broken.Store(false)
	saved.resumeOnly(0)
	ev = runBatchTest(t, p, saved, attempt)
	if !ev.ok || p.completeCount(b, 0) != 1 || f.video.Load() != 1 || f.cover.Load() != 1 || f.sub.Load() != 2 {
		t.Fatal("重试", ev.state.Message, f.video.Load(), f.cover.Load(), f.sub.Load())
	}
	if got, err := os.ReadFile(original); err != nil || !bytes.Equal(got, f.media) {
		t.Fatal("重试改写原视频", err)
	}
	if media := p.verifiedMedia(b, 0); len(media) != 1 || filepath.Ext(media[0].Name) != ".mkv" {
		t.Fatal("重试未封装", media)
	}
}

func TestExportPipelineAudio(t *testing.T) {
	for _, format := range []string{"m4a", "mp3", "flac", "wav", "original"} {
		t.Run(format, func(t *testing.T) {
			p, b, f := newAttachmentFixture(t, false)
			b.OutputVersion, b.Mode, b.AudioFormat, b.Cover, b.Subtitles = 1, "audio", format, false, nil
			ev := runBatchTest(t, p, b, attempt)
			out := p.verifiedMedia(b, 0)
			ext := format
			if format == "original" {
				ext = "m4a"
			}
			if !ev.ok || len(out) != 1 || filepath.Ext(out[0].Name) != "."+ext || f.video.Load() != 1 {
				t.Fatal("导出失败", ev.state.Message, ev.end.failure(0), out, f.video.Load())
			}
			if !sampleMedia(t.Context(), p, filepath.Join(p.out(b), out[0].Name), mediaDemuxer(out[0].Name)).audioOnly(2000) {
				t.Fatal("音频时长或轨道异常")
			}
			e, ok := p.history().capture(b, 0)
			if !ok || !e.compatibleOutput(b, 0) || e.compatibleOutput(task{Mode: "audio", MediaOptions: MediaOptions{AudioFormat: "m4a"}}, 0) != (format == "m4a") {
				t.Fatal("音频重复判断")
			}
		})
	}
}
