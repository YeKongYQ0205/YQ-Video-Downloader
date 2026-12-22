package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func (p locations) recordOutput(t task, i int, path string) error {
	return p.recordMedia(t, i, path, 0, "", "")
}

func TestMediaFileKinds(t *testing.T) {
	for _, group := range []struct {
		extensions, demuxer string
		video, direct       bool
	}{
		{"mp4 m4v mov 3gp", "mov", true, true},
		{"mkv webm", "matroska", true, true},
		{"mpg mpeg", "mpeg", true, true},
		{"flv", "flv", true, true}, {"avi", "avi", true, true},
		{"wmv", "asf", true, true}, {"ogv", "ogg", true, true},
		{"ts", "mpegts", false, true}, {"mp3", "mp3", false, true}, {"m4a", "mov", false, true},
		{"m3u8 mpd", "", false, true}, {"url html txt srt jpg exe", "", false, false},
	} {
		for _, ext := range strings.Fields(group.extensions) {
			name := "clip." + strings.ToUpper(ext)
			if videoFile("."+ext) != group.video || validOutputName(name) != (group.demuxer != "") ||
				mediaDemuxer(name) != group.demuxer || mediaLink(webURL("https://example.org/"+name)) != group.direct {
				t.Errorf("wrong media classification for %s", name)
			}
		}
	}
}

// 传输与重试都使用真实调度器，等到最后一帧再检查磁盘和任务。
func runBatchTest(t *testing.T, p locations, b task, fetch downloadAttempt) event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	events := make(chan event, 16)
	go runDownloads(ctx, p, b, events, fetch)
	for {
		select {
		case ev := <-events:
			if ev.end != nil {
				return ev
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for batch")
		}
	}
}

// 仅当目标盘已经写入了部分数据才取消，避免使用依赖磁盘速度的定时器。
type interruptCopy struct {
	context.Context
	dir    string
	cancel context.CancelFunc
}

func (c interruptCopy) Err() error {
	files, _ := filepath.Glob(filepath.Join(c.dir, ".yq-*.tmp"))
	for _, file := range files {
		if info, err := os.Stat(file); err == nil && info.Size() > 0 {
			c.cancel()
		}
	}
	return c.Context.Err()
}

func TestCrossVolumeOutputs(t *testing.T) {
	target := os.Getenv("VB_TEST_VOLUME")
	if target == "" {
		t.Skip("set VB_TEST_VOLUME to a temporary directory on another drive")
	}
	base, sample := parallelFixture(t)
	t.Setenv("TMP", target)
	t.Run("download-and-retry", func(t *testing.T) {
		base.root = t.TempDir()
		checkRepairOnlyMissingOutput(t, base)
	})
	t.Run("cancel-during-copy", func(t *testing.T) {
		base.root = t.TempDir()
		base.bin = os.Getenv("VB_BIN")
		if strings.EqualFold(filepath.VolumeName(base.root), filepath.VolumeName(base.work)) {
			t.Fatal("VB_TEST_VOLUME must be on another drive")
		}
		b := newTask(sample.URLs[:2])
		b.Selection, b.Concurrency, b.Expanded = []int{0, 0}, 2, true
		p, err := base.createBatch(b)
		if err != nil || p.prepareParts() != nil {
			t.Fatal("setup", err)
		}
		data := fastStartFixture(t, "1920x1080")
		if len(data) < 2<<20 {
			t.Fatal("fixture too small to interrupt a multi-buffer copy")
		}
		for i, name := range []string{"01 - saved.mp4", "02 - cancelled.mp4"} {
			dir := p.readyDir(b, i)
			path := filepath.Join(dir, name)
			if os.MkdirAll(dir, 0700) != nil || os.WriteFile(path, data, 0600) != nil {
				t.Fatal("could not stage", name)
			}
			if i == 0 {
				if err := p.finishNamed(t.Context(), b, i, path, false, 0); err != nil || p.verifiedCount(b, i) != 1 {
					t.Fatal("cross-volume publish failed", err)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("extra working copy retained", err)
				}
				continue
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err = p.finishNamed(interruptCopy{ctx, p.out(b), cancel}, b, i, path, false, 0)
			if err != context.Canceled || ctx.Err() == nil {
				t.Fatal("copy did not stop after the first write", err)
			}
		}
		if err := p.finishBatch(b, true); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p.work); !os.IsNotExist(err) {
			t.Fatal("cancelled working directory survived", err)
		}
		entries, err := os.ReadDir(p.out(b))
		if err != nil || len(entries) != 1 || entries[0].Name() != "01 - saved.mp4" {
			t.Fatal("partial or staged file left behind", entries, err)
		}
		if got, err := os.ReadFile(filepath.Join(p.out(b), entries[0].Name())); err != nil || !bytes.Equal(got, data) {
			t.Fatal("published bytes changed", err)
		}
	})
}

// 缺文件的 .ids 不能锁死任务，无关非空文件不能替补缺失的成品。
func TestArchiveAloneCannotFinish(t *testing.T) {
	p, _ := parallelFixture(t)
	b := newTask([]string{"https://example.test/clip.mp4"})
	b.Concurrency, b.Expanded, b.Selection = 1, true, []int{0}
	calls := 0
	noFile := func(_ context.Context, p locations, b task, i int, v *view, report func(view)) error {
		calls++
		return os.WriteFile(p.archive(i), []byte("generic clip\n"), 0600)
	}
	first := runBatchTest(t, p, b, noFile)
	if first.ok || first.state.Completed != 0 || first.end.Finished[0] {
		t.Error("an unverified file was marked finished")
	}
	saved, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.out(saved), "other.mp4"), []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	calls = 0
	next := runBatchTest(t, p, saved, noFile)
	if next.ok || calls == 0 || next.state.Completed != 0 || next.end.Finished[0] {
		t.Error("unrelated file satisfied the missing output or retry skipped")
	}
}

// 直接音频链接在检索阶段已经允许，完整落盘后也要正确结算。
func TestDirectAudioOutput(t *testing.T) {
	for _, format := range []struct{ ext, mime, codec string }{
		{"m4a", "audio/mp4", "aac"},
		{"mp3", "audio/mpeg", "libmp3lame"},
	} {
		t.Run(format.ext, func(t *testing.T) { checkDirectAudio(t, format.ext, format.mime, format.codec) })
	}
}

func checkDirectAudio(t *testing.T, ext, mime, codec string) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for local audio transfer")
	}
	t.Setenv("NO_PROXY", "*")
	dir := t.TempDir()
	name := "clip." + ext
	input := filepath.Join(dir, name)
	cmd := exec.CommandContext(t.Context(), filepath.Join(bin, "ffmpeg.exe"), "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", codec, input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("audio fixture: %s %v", out, err)
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", mime)
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	p, _ := parallelFixture(t)
	p.bin = bin
	list := inspect(t.Context(), p, videoTarget{url: s.URL + "/" + name}, true, "best")
	c := videoCatalog{id: "audio", groups: []inspection{list}}
	c.combine()
	detail := inspect(t.Context(), p, videoTarget{url: s.URL + "/" + name}, false, "best")
	if len(detail.rows) != 1 || detail.rows[0].item.Size != int64(len(data)) || detail.rows[0].item.Status != "resolved" {
		t.Fatal("audio size not resolved")
	}
	c.rows = detail.rows
	b, ok := c.selection(request{ID: "audio", Selected: []int{1}})
	if !ok || b.Estimates[0].Merge || b.Estimates[0].Bytes != int64(len(data)) {
		t.Fatal("wrong audio plan")
	}
	b.Concurrency = 1
	e := runBatchTest(t, p, b, attempt)
	files, _ := filepath.Glob(filepath.Join(p.out(b), "*."+ext))
	if len(files) != 1 {
		t.Fatal("missing audio output")
	}
	got, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal("incomplete audio transfer", err)
	}
	if !e.ok || e.state.Completed != 1 || !e.end.Finished[0] {
		t.Fatal("false failure for complete audio", e.state.Message)
	}
}

// 两个已完成项目中只移走一个，重连后只允许补回缺少的那一项。
func TestRepairOnlyMissingOutput(t *testing.T) {
	p, _ := parallelFixture(t)
	checkRepairOnlyMissingOutput(t, p)
}

func checkRepairOnlyMissingOutput(t *testing.T, p locations) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for local output recovery")
	}
	t.Setenv("NO_PROXY", "*")
	var first, second atomic.Int32
	clipA := fastStartFixture(t, "160x90")
	clipB := fastStartFixture(t, "320x180")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := clipA
		if r.URL.Path == "/two.mp4" {
			second.Add(1)
			content = clipB
		} else {
			first.Add(1)
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(content))
	}))
	defer s.Close()
	p.bin = bin
	b := newTask([]string{s.URL + "/one.mp4", s.URL + "/two.mp4"})
	b.Concurrency, b.Expanded, b.Selection = 2, true, []int{0, 0}
	ev := runBatchTest(t, p, b, attempt)
	if !ev.ok {
		t.Fatal("initial batch", ev.state.Message)
	}
	saved, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(p.out(b), "02*.mp4"))
	if len(files) != 1 {
		t.Fatal("missing second file")
	}
	if err := os.Rename(files[0], filepath.Join(p.out(b), "unrelated.mp4")); err != nil {
		t.Fatal(err)
	}
	first.Store(0)
	second.Store(0)
	ev = runBatchTest(t, p, saved, attempt)
	if !ev.ok || first.Load() != 0 || second.Load() == 0 || ev.state.Completed != 2 {
		t.Fatal("wrong file retried", first.Load(), second.Load(), ev.state.Message)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(data, clipB) {
		t.Fatal("missing file was not repaired", err)
	}
	untouched, err := os.ReadFile(filepath.Join(p.out(b), "unrelated.mp4"))
	if err != nil || !bytes.Equal(data, untouched) {
		t.Fatal("unrelated file changed")
	}
}

// 重试时同名文件变空或被替换，程序必须停下并提示，不能覆盖或仅按名称采信。
func TestChangedOutputProtected(t *testing.T) {
	for _, data := range []string{"", "replacement"} {
		p, _ := parallelFixture(t)
		b := newTask([]string{"https://example.test/one.mp4"})
		b.Expanded, b.Selection = true, []int{0}
		n := 0
		fetch := func(_ context.Context, p locations, b task, i int, _ *view, _ func(view)) error {
			n++
			return fakeSave(p, b, i)
		}
		ev := runBatchTest(t, p, b, fetch)
		if !ev.ok {
			t.Fatal("setup failed")
		}
		file := filepath.Join(p.out(b), "01 - sample.mp4")
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		ev = runBatchTest(t, p, *ev.end, fetch)
		after, err := os.ReadFile(file)
		if err != nil || string(after) != data || n != 1 || ev.ok || ev.state.Completed != 0 || ev.end.Finished[0] || ev.end.failure(0) != outputConflict {
			t.Fatal("changed file not protected", err, ev.state.Message, n)
		}
	}
}

// 已收到最终路径的单项在移动后崩溃，归档或完成标志可能还没有写入。
// 人工恢复时应直接核验该成品，避免再次请求或覆盖文件。
func TestRecoverAfterOutputMove(t *testing.T) {
	for _, hasArchive := range []bool{false, true} {
		p, _ := parallelFixture(t)
		b := newTask([]string{"https://example.test/one.mp4"})
		b.Expanded, b.Selection = true, []int{0}
		if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil {
			t.Fatal("setup")
		}
		path := filepath.Join(p.out(b), "音频 [01] & 片段.mp3")
		if os.WriteFile(path, []byte("sound"), 0600) != nil || p.recordOutput(b, 0, path) != nil {
			t.Fatal("record")
		}
		if hasArchive && os.WriteFile(p.archive(0), []byte("generic one\n"), 0600) != nil {
			t.Fatal("archive")
		}
		attempts := 0
		ev := runBatchTest(t, p, b, func(_ context.Context, p locations, b task, i int, v *view, _ func(view)) error {
			attempts++
			v.Message = "重复请求"
			return os.ErrInvalid
		})
		if !ev.ok || ev.state.Completed != 1 || attempts != 0 {
			t.Errorf("archive=%v, attempted=%d, %s", hasArchive, attempts, ev.state.Message)
		}
	}
}

// 旧版本只有归档，没有成品清单。如果重试时下载器仅跳过同名文件，不能把它认作新下载。
func TestLegacyUnknownOutput(t *testing.T) {
	p, _ := parallelFixture(t)
	b := newTask([]string{"https://example.test/one.mp4"})
	b.Expanded, b.Selection, b.Finished[0] = true, []int{0}, true
	if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil {
		t.Fatal("setup")
	}
	path := filepath.Join(p.out(b), "one.mp4")
	if os.WriteFile(path, []byte("personal file"), 0600) != nil || os.WriteFile(p.archive(0), []byte("generic one\n"), 0600) != nil {
		t.Fatal("old output")
	}
	ev := runBatchTest(t, p, b, func(_ context.Context, p locations, b task, i int, v *view, _ func(view)) error {
		if err := os.WriteFile(p.archive(i), []byte("generic one\n"), 0600); err != nil {
			return err
		}
		err := p.recordOutput(b, i, path)
		if err != nil {
			v.Message = err.Error()
		}
		return err
	})
	got, err := os.ReadFile(path)
	if ev.ok || ev.state.Completed != 0 || err != nil || string(got) != "personal file" || ev.end.failure(0) != outputConflict {
		t.Fatal("trusted unverified pre-existing file", ev.state.Message)
	}
}

// 旧版只有 .ids。兼容原序号与归档都匹配的已完成项，不采信其他编号的文件。
func TestDesktopLegacyFinishedWithoutReceipts(t *testing.T) {
	p, b := parallelFixture(t)
	b.ReceiptVersion = 0
	b.Finished[0], b.Finished[1] = true, true
	b.Selection = make([]int, len(b.URLs))
	if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil || p.save(b) != nil {
		t.Fatal("setup")
	}
	for _, name := range []string{"01 - first.mp4", "03 - unrelated.mp4", "2 - wrong-prefix.mp4"} {
		if err := os.WriteFile(filepath.Join(p.out(b), name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range []int{0, 1} {
		if err := os.WriteFile(p.archive(i), []byte("entry\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := p.load()
	if err != nil || !legacy.Legacy {
		t.Fatal("not restored as old desktop batch", err)
	}
	n, changed := p.verifyFinished(&legacy)
	if n != 1 || !changed || !legacy.Finished[0] || legacy.Finished[1] || legacy.failure(1) != outputMissing {
		t.Fatal("matched incorrect legacy files", legacy.Finished, n)
	}
	if _, err := os.Stat(p.receipt(0)); !os.IsNotExist(err) || p.verifiedCount(legacy, 0) != 0 {
		t.Fatal("legacy progress should not create a receipt or history entry")
	}
	// 损坏的新回执不能退回旧版只看序号的逻辑。
	if err := os.WriteFile(p.receipt(0), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, changed := p.verifyFinished(&legacy); !changed || n != 0 || legacy.Finished[0] {
		t.Fatal("corrupt receipt mistaken for an old file")
	}
}

func TestRejectOutputOutsideBatch(t *testing.T) {
	p, b := parallelFixture(t)
	if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil {
		t.Fatal("setup")
	}
	outside := filepath.Join(p.root, "outside.mp4")
	if err := os.WriteFile(outside, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if p.recordOutput(b, 0, outside) == nil || p.verifiedCount(b, 0) != 0 {
		t.Fatal("accepted file outside of batch")
	}
}
