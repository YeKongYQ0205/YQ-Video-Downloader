package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 离线模拟真实页面，使用正式的检索、传输、字幕转换、队列调度与恢复记录。
type attachmentFixture struct {
	video, cover, sub atomic.Int32
	broken, interrupt atomic.Bool
	media, poster     []byte
}

func newAttachmentFixture(t *testing.T, extras bool) (locations, task, *attachmentFixture) {
	t.Helper()
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Skip("set VB_BIN for local attachment recovery")
	}
	t.Setenv("NO_PROXY", "*")
	f := &attachmentFixture{poster: attachmentPNG(t)}
	if !extras {
		video := filepath.Join(t.TempDir(), "movie.mp4")
		cmd := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x96:rate=8:duration=2", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:v", "mpeg4", "-c:a", "aac", "-threads", "2", "-shortest", video)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("test media: %v %s", err, output)
		}
		data, err := os.ReadFile(video)
		if err != nil || len(data) < 100 {
			t.Fatal("missing test movie", err)
		}
		f.media = data
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/watch":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><head><title>episode</title></head><body><video controls poster='/poster.png'><source src='/movie.mp4' type='video/mp4'><track kind='subtitles' src='/text.vtt' srclang='zh-CN' label='中文'></video></body></html>")
		case "/movie.mp4":
			f.video.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "movie.mp4", time.Time{}, bytes.NewReader(f.media))
		case "/poster.png":
			f.cover.Add(1)
			w.Header().Set("Content-Type", "image/png")
			w.Write(f.poster)
		case "/text.vtt":
			f.sub.Add(1)
			if f.interrupt.Swap(false) {
				w.Header().Set("Content-Length", "200")
				fmt.Fprint(w, "WEBVTT")
				return
			}
			if f.broken.Load() {
				http.Error(w, "temporary", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00:00.000 --> 00:00:01.800\n测试字幕\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	b := newTask([]string{server.URL + "/watch"})
	b.Expanded, b.Selection, b.Concurrency = true, []int{0}, 1
	b.Cover, b.Subtitles = true, []string{"zh-Hans"}
	if extras {
		b.Mode, b.Naming, b.Names = "extras", "{标题}", []nameFields{{Episode: "07", Title: "中文样例 07"}}
	}
	return p, b, f
}

func TestAttachmentRetrySavedMediaAndCover(t *testing.T) {
	p, b, f := newAttachmentFixture(t, false)
	f.broken.Store(true)
	ev := runBatchTest(t, p, b, attempt)
	if ev.ok || ev.end.Finished[0] || ev.state.Completed != 0 || !strings.Contains(ev.end.failure(0), "视频已保存") || !strings.Contains(ev.end.failure(0), "字幕") {
		t.Fatal("partial output was not marked as retryable", ev.state.Message)
	}
	main, err := p.readOutputs(b, 0)
	if err != nil || len(main) != 1 || p.verifiedCount(b, 0) != 1 || p.completeCount(b, 0) != 0 {
		t.Fatal("missing primary receipt", err)
	}
	files, err := p.readSidecars(0)
	if err != nil || len(files) != 1 || files["cover"].Size == 0 {
		t.Fatal("missing cover receipt", err)
	}
	if f.video.Load() != 1 || f.cover.Load() != 1 || f.sub.Load() != 1 {
		t.Fatal("wrong initial requests", f.video.Load(), f.cover.Load(), f.sub.Load())
	}
	restored, err := p.load()
	if err != nil || restored.failure(0) == "" {
		t.Fatal("checkpoint did not retain error", err)
	}
	f.broken.Store(false)
	restored.resumeOnly(0)
	ev = runBatchTest(t, p, restored, attempt)
	if !ev.ok || !ev.end.Finished[0] || ev.state.Completed != 1 || ev.end.failure(0) != "" || p.completeCount(b, 0) != 1 {
		t.Fatal("retry failed", ev.state.Message)
	}
	after, err := p.readSidecars(0)
	if err != nil || len(after) != 2 || after["cover"] != files["cover"] {
		t.Fatal("cover changed", err)
	}
	if current, err := p.readOutputs(b, 0); err != nil || len(current) != 1 || current[0] != main[0] {
		t.Fatal("movie receipt changed", err)
	}
	if f.video.Load() != 1 || f.cover.Load() != 1 || f.sub.Load() != 2 {
		t.Fatal("retried previously successful asset", f.video.Load(), f.cover.Load(), f.sub.Load())
	}
	for name, expected := range map[string][]byte{main[0].Name: f.media, after["cover"].Name: f.poster} {
		got, err := os.ReadFile(filepath.Join(p.out(b), name))
		if err != nil || !bytes.Equal(got, expected) {
			t.Fatal("output changed", name, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(p.out(b), after["zh-Hans"].Name)); err != nil || !bytes.Contains(data, []byte("测试字幕")) {
		t.Fatal("missing repaired subtitle", err)
	}
}

func TestAttachmentExtrasOnlyRecovery(t *testing.T) {
	p, b, f := newAttachmentFixture(t, true)
	ev := runBatchTest(t, p, b, attempt)
	if !ev.ok || ev.state.Completed != 1 || p.completeCount(b, 0) != 1 || p.verifiedCount(b, 0) != 0 || f.video.Load() != 0 {
		t.Fatal("wrong extras-only result", ev.state.Message, f.video.Load())
	}
	files, err := p.readSidecars(0)
	if err != nil || len(files) != 2 {
		t.Fatal("incomplete attachment receipts", err)
	}
	dir := p.out(b)
	sub := filepath.Join(dir, files["zh-Hans"].Name)
	// 将测试字幕移出其原位置，模拟用户删除或移动了附件。
	if err := os.Rename(sub, sub+".kept"); err != nil {
		t.Fatal(err)
	}
	if p.completeCount(b, 0) != 0 {
		t.Fatal("missing subtitle counted as complete")
	}
	saved, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	ev = runBatchTest(t, p, saved, attempt)
	if !ev.ok || f.sub.Load() != 2 || f.cover.Load() != 1 || f.video.Load() != 0 || p.completeCount(b, 0) != 1 {
		t.Fatal("missing attachment was not selectively repaired", ev.state.Message, f.video.Load(), f.cover.Load(), f.sub.Load())
	}
	cover := filepath.Join(dir, files["cover"].Name)
	if err := os.WriteFile(cover, []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	ev = runBatchTest(t, p, *ev.end, attempt)
	if ev.ok || ev.end.Finished[0] || !strings.Contains(ev.end.failure(0), "已修改") || f.sub.Load() != 2 || f.cover.Load() != 1 || f.video.Load() != 0 {
		t.Fatal("changed attachment accepted or fetched again", ev.state.Message)
	}
	if got, err := os.ReadFile(cover); err != nil || string(got) != "external edit" {
		t.Fatal("changed attachment overwritten", err)
	}
}
