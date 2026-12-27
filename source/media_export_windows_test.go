package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func exportFixture(t *testing.T) (locations, string, string) {
	t.Helper()
	p := locations{bin: os.Getenv("VB_BIN")}
	if p.bin == "" {
		t.Skip("VB_BIN is required for local media exports")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "样片 (课程).mp4")
	if err := os.WriteFile(src, fastStartFixture(t, "320x180"), 0600); err != nil {
		t.Fatal(err)
	}
	return p, src, dir
}

func exportAudioDigest(t *testing.T, p locations, src string) []byte {
	t.Helper()
	return exportFixtureCommand(t, p, "-i", src, "-map", "0:a:0", "-c:a", "copy", "-f", "streamhash", "-hash", "sha256", "pipe:1")
}

func exportFixtureCommand(t *testing.T, p locations, args ...string) []byte {
	t.Helper()
	cmd := dyTool(t.Context(), p, "ffmpeg", append([]string{"-nostdin", "-n", "-v", "error"}, args...)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture media command: %v: %s", err, output)
	}
	return output
}

func TestMediaExportAudio(t *testing.T) {
	p, src, dir := exportFixture(t)
	ctx := t.Context()
	part := filepath.Join(dir, "音频.part")
	if err := os.Rename(src, part); err != nil {
		t.Fatal(err)
	}
	if ext, err := originalAudioExt(ctx, p, part); err != nil || ext != ".m4a" {
		t.Fatalf("original AAC: %q %v", ext, err)
	}
	for _, tc := range []struct{ format, ext, codec string }{
		{"original", ".m4a", "aac"}, {"m4a", ".m4a", "aac"}, {"mp3", ".mp3", "mp3"}, {"flac", ".flac", "flac"}, {"wav", ".wav", "pcm_s24le"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			path := filepath.Join(dir, tc.format+tc.ext)
			if err := exportLocalMedia(ctx, p, part, path, exportSpec{Format: tc.format}); err != nil {
				t.Fatal(err)
			}
			sample := sampleMedia(ctx, p, path, mediaDemuxer(path))
			if !sample.audioOnly(2000) || len(sample.Streams) != 1 || sample.Streams[0].Codec != tc.codec {
				t.Fatalf("incorrect audio export: %+v", sample)
			}
			if tc.format == "original" {
				if !bytes.Equal(exportAudioDigest(t, p, part), exportAudioDigest(t, p, path)) {
					t.Fatal("original AAC packets changed")
				}
			}
		})
	}
	opus := filepath.Join(dir, "source.webm")
	exportFixtureCommand(t, p, "-f", "mov", "-i", part, "-map", "0:a:0", "-c:a", "libopus", opus)
	if ext, err := originalAudioExt(ctx, p, opus); err != nil || ext != ".opus" {
		t.Fatalf("original Opus: %q %v", ext, err)
	}
	if err := exportLocalMedia(ctx, p, opus, filepath.Join(dir, "output.opus"), exportSpec{Format: "original"}); err != nil {
		t.Fatal(err)
	}
}

// B 站无损音轨仍用 M4A 容器传输。验证经站点选择、本机传输到最终发布的包数据。
func TestMediaExportBiliFLAC(t *testing.T) {
	p, src, dir := exportFixture(t)
	t.Setenv("NO_PROXY", "*")
	audio := filepath.Join(dir, "dash.m4a")
	exportFixtureCommand(t, p, "-i", src, "-map", "0:a:0", "-c:a", "flac", "-f", "mp4", audio)
	digest := exportAudioDigest(t, p, audio)
	data, err := os.ReadFile(audio)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lossless.m4s" {
			t.Error("unexpected video request")
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "lossless.m4s", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	const origin = "https://fixture.bilivideo.com"
	info := biliInfo{Duration: 2000, Quality: 80}
	info.Dash.Video = []biliTrack{{ID: 80, Codecid: 7, Codecs: "avc1", Width: 320, Height: 180, URL: origin + "/video.m4s"}}
	info.Dash.Flac.Audio = &biliTrack{ID: 30251, Codecs: "fLaC", Size: int64(len(data)), URL: origin + "/lossless.m4s"}
	for _, format := range []string{"original", "flac"} {
		t.Run(format, func(t *testing.T) {
			q, _ := parallelFixture(t)
			q.bin = p.bin
			b := newTask([]string{ep34489})
			b.Expanded, b.Mode, b.Selection, b.Concurrency = true, "audio", []int{0}, 1
			b.AudioFormat = format
			ev := runBatchTest(t, q, b, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
				ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult {
					return biliResult{Access: "login", Title: "原音轨", Info: info}
				})
				cmds, msg := biliDownloads(ctx, p, b, i)
				if msg != "" || len(cmds) != 1 {
					t.Error("audio selector", msg)
					return context.Canceled
				}
				cmd := cmds[0]
				cmd.payload = bytes.ReplaceAll(cmd.payload, []byte(origin), []byte(server.URL))
				return runDownloadCommand(ctx, p, b, i, v, report, cmd)
			})
			if !ev.ok {
				t.Fatalf("FLAC transfer: %s", ev.state.Message)
			}
			dst := filepath.Join(q.out(b), "原音轨.flac")
			if !bytes.Equal(exportAudioDigest(t, p, dst), digest) {
				t.Error("original FLAC packets changed")
			}
		})
	}
}

func TestMediaExportVideo(t *testing.T) {
	p, src, dir := exportFixture(t)
	ctx := t.Context()
	makeFile := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cover := filepath.Join(dir, "彩色封面.png")
	exportFixtureCommand(t, p, "-i", src, "-frames:v", "1", cover)
	chapters := []mediaChapter{
		{StartMS: 0, EndMS: 950, Title: "第一节 #1;a=b\\c"},
		{StartMS: 950, EndMS: 2000, Title: "第二节 · 总结"},
	}
	var tracks, combined []exportTrack
	danmaku := renderDanmakuASS([]danmakuLine{{TimeMS: 100, Size: 25, Mode: 1, Color: 0xffffff, Text: "移动弹幕"}}, 2000)
	for i, lang := range []string{"zh-Hans", "zh-Hant", "en", "ja", "ko"} {
		caption := "1\n00:00:00,200 --> 00:00:01,700\n" + lang + "\n\n"
		combo, err := combineDanmakuASS(danmaku, []byte(caption), 2000)
		if err != nil {
			t.Fatal(err)
		}
		srt := makeFile(lang+".srt", caption)
		ass := makeFile(lang+".ass", string(combo))
		title := fmt.Sprintf("语言 %d", i+1)
		tracks = append(tracks, exportTrack{srt, lang, title})
		combined = append(combined, exportTrack{ass, lang, title + "＋弹幕"})
	}
	tracks = append(tracks, exportTrack{makeFile("弹幕.ass", string(danmaku)), "und", "弹幕"})
	tracks = append(tracks, combined...)
	mkv := filepath.Join(dir, "五语＋弹幕.mkv")
	spec := exportSpec{Format: "mkv", Tracks: tracks, Cover: cover, Chapters: chapters}
	if err := exportLocalMedia(ctx, p, src, mkv, spec); err != nil {
		report, _ := readExportReport(ctx, p, mkv)
		t.Fatalf("MKV: %v\n%+v", err, report)
	}
	r, err := readExportReport(ctx, p, mkv)
	if err != nil || !r.matches(spec) || len(r.Streams) != 14 {
		t.Fatalf("missing 11 tracks, audio, video or cover: %+v, %v", r, err)
	}
	for idx, tr := range tracks {
		payload := exportFixtureCommand(t, p, "-i", mkv, "-map", fmt.Sprintf("0:s:%d", idx), "-c:s", "copy", "-f", "data", "pipe:1")
		if idx != 5 && !bytes.Contains(payload, []byte(tr.Language)) ||
			bytes.Contains(payload, []byte("移动弹幕")) != (idx >= 5) ||
			bytes.Contains(payload, []byte("\\move(")) != (idx >= 5) ||
			bytes.Contains(payload, []byte("Caption")) != (idx > 5) {
			t.Fatalf("wrong subtitle payload at %d: %s", idx, payload)
		}
	}
	if frame := exportFixtureCommand(t, p, "-ss", r.Chapters[1].Start, "-i", mkv, "-map", "0:V:0", "-frames:v", "1", "-f", "rawvideo", "pipe:1"); len(frame) == 0 {
		t.Fatal("no playable video at chapter 2")
	}
	// Re-export a previously embedded file. Neither its picture nor its 11 old tracks should leak through.
	mp4 := filepath.Join(dir, "补齐.mp4")
	spec = exportSpec{Format: "mp4", Tracks: tracks[:2], Cover: cover, Chapters: chapters}
	if err := exportLocalMedia(ctx, p, mkv, mp4, spec); err != nil {
		report, _ := readExportReport(ctx, p, mp4)
		t.Fatalf("MP4: %v\n%+v", err, report)
	}
	if alt, e := readExportReport(ctx, p, mp4); e != nil || !alt.matches(spec) {
		t.Fatalf("MP4 tracks: %+v, %v", alt, e)
	}
	recovered := filepath.Join(dir, "恢复.mkv")
	if err := exportLocalMedia(ctx, p, mp4, recovered, exportSpec{Format: "mkv"}); err != nil {
		t.Fatal(err)
	}
	if alt, e := readExportReport(ctx, p, recovered); e != nil || len(alt.Streams) != 2 || len(alt.Chapters) != 0 {
		t.Fatalf("unexpected extras: %+v", alt)
	}
}

func TestMediaExportCoverAndOffset(t *testing.T) {
	p, src, dir := exportFixture(t)
	for _, art := range []string{"jpg", "gif", "webp", "avif"} {
		t.Run(art, func(t *testing.T) {
			image := filepath.Join(dir, "cover."+art)
			args := []string{"-i", src, "-frames:v", "1"}
			if art == "avif" {
				args = append(args, "-c:v", "libaom-av1", "-threads", "2", "-cpu-used", "8")
			}
			exportFixtureCommand(t, p, append(args, image)...)
			spec := exportSpec{Format: "mp4", Cover: image, Chapters: []mediaChapter{{StartMS: 500, EndMS: 2000, Title: "开场"}}}
			dst := filepath.Join(dir, art+".mp4")
			if err := exportLocalMedia(t.Context(), p, src, dst, spec); err != nil {
				t.Fatal(err)
			}
			r, err := readExportReport(t.Context(), p, dst)
			if err != nil || len(r.Chapters) != 2 || exportMS(r.Chapters[1].Start) != 500 || r.Chapters[1].Tags.Title != "开场" {
				t.Fatalf("offset mismatch %+v", r)
			}
		})
	}
}

func TestMediaExportProtection(t *testing.T) {
	p, src, dir := exportFixture(t)
	ctx := t.Context()
	dst := filepath.Join(dir, "unchanged.mp4")
	if err := os.WriteFile(dst, []byte("user video"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := exportLocalMedia(ctx, p, src, dst, exportSpec{Format: "mp4"}); !errors.Is(err, errOutputConflict) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dst); string(data) != "user video" {
		t.Fatal("user video overwritten")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if !errors.Is(exportLocalMedia(canceled, p, src, dst, exportSpec{Format: "mp4"}), context.Canceled) {
		t.Error("cancellation ignored")
	}
	if _, err := exportChapterText([]mediaChapter{{StartMS: 0, EndMS: 1, Title: "hidden\n[CHAPTER]"}}, 2000); err == nil {
		t.Error("chapter injection accepted")
	}
	for i, bad := range []exportSpec{
		{Format: "mp4", Tracks: []exportTrack{{Path: "https://example.invalid/sub.srt"}}},
		{Format: "mp4", Cover: src},
		{Format: "m4a", Cover: src},
		{Format: "mp4", Chapters: []mediaChapter{{StartMS: 200, EndMS: 100, Title: "逆序"}}},
		{Format: "mp4", Tracks: []exportTrack{{Path: src, Title: strings.Repeat("a", 600)}}},
	} {
		name := filepath.Join(dir, fmt.Sprintf("bad%d.%s", i, bad.Format))
		if err := exportLocalMedia(ctx, p, src, name, bad); err == nil {
			t.Errorf("invalid request %d accepted", i)
		}
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("invalid request %d created output", i)
		}
	}
}
