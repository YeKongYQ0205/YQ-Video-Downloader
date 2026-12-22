package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (p locations) count() int {
	dir := p.parts()
	if p.checkWork() != nil || storagePath(dir) != nil {
		return 0
	}
	entries, _ := os.ReadDir(dir)
	n := 0
	for _, item := range entries {
		if !item.IsDir() && filepath.Ext(item.Name()) == ".ids" {
			if info, err := item.Info(); err == nil && info.Mode().IsRegular() && !storageLink(info) {
				n += archiveCount(filepath.Join(dir, item.Name()))
			}
		}
	}
	return n
}

// mediaCount 用于检查目录内容。任务结算由 verifiedCount 按每一项的文件清单决定。
func mediaCount(path string) int {
	entries, _ := os.ReadDir(path)
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if savedMedia(ext) {
			if info, err := entry.Info(); err == nil && info.Size() > 0 {
				count++
			}
		}
	}
	return count
}

func TestSettingsFolderDraft(t *testing.T) {
	p, _ := parallelFixture(t)
	first, second := t.TempDir(), t.TempDir()
	if err := p.saveRoot(first); err != nil {
		t.Fatal(err)
	}
	var d folderDraft
	check := func(want string) {
		t.Helper()
		if got, err := p.loadRoot(); err != nil || got != want {
			t.Fatalf("saved folder %q, want %q (%v)", got, want, err)
		}
	}
	v := d.preview(p, "choose", folderResult{folder: second})
	if v.Folder != second || v.Ticket == 0 || !v.Custom || v.Status != "folderDraft" {
		t.Fatal(v)
	}
	check(first)
	cancelled := d.preview(p, "choose", folderResult{})
	if cancelled.Folder != "" || cancelled.Warning != "" {
		t.Fatal(cancelled)
	}
	if root, err := d.apply(p, v.Ticket); err != nil || root != second {
		t.Fatal(root, err)
	}
	check(second)
	if _, err := d.apply(p, v.Ticket); err == nil {
		t.Fatal("consumed ticket")
	}
	old := d.preview(p, "choose", folderResult{folder: first})
	v = d.preview(p, "defaultFolder", folderResult{folder: p.root})
	if v.Custom || v.Folder != p.root {
		t.Fatal(v)
	}
	if _, err := d.apply(p, old.Ticket); err == nil {
		t.Fatal("stale choice")
	}
	check(second)
	if _, err := d.apply(p, v.Ticket); err != nil {
		t.Fatal(err)
	}
	check(p.root)
}

func TestFrames(t *testing.T) {
	var buf bytes.Buffer
	want := request{Action: "start", URLs: []string{"https://example.test/链接"}}
	body, _ := json.Marshal(want)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(body)))
	buf.Write(body)
	got, err := readMessage(&buf)
	if err != nil || got.Action != want.Action || got.URLs[0] != want.URLs[0] {
		t.Fatal(got, err)
	}
	_ = binary.Write(&buf, binary.LittleEndian, uint32(maxFrame+1))
	if _, err := readMessage(&buf); err == nil {
		t.Fatal("oversize accepted")
	}
	if err := writeMessage(&buf, view{Status: "done", Completed: 40, Message: "完成"}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	if len(data)-4 != int(binary.LittleEndian.Uint32(data)) || !json.Valid(data[4:]) {
		t.Fatal("invalid UTF-8 frame")
	}
}

func TestLinks(t *testing.T) {
	if !validLinks([]string{"https://example.test/playlist?page=5&lang=zh", "http://localhost:8888/clip.mp4"}) {
		t.Fatal("urls")
	}
	for _, s := range []string{"", "file:///etc/hosts", "--exec", "https://test.example/\n--new", "https://user:pwd@example.org/", "http://", "ftp://example.org/"} {
		if validLinks([]string{s}) {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestTemporaryState(t *testing.T) {
	root := t.TempDir()
	p := locations{root: filepath.Join(root, "Downloads"), work: filepath.Join(root, "Local", "DSH-Go", stateDirectory, "active"), bin: root}
	if err := os.MkdirAll(filepath.Join(p.work, "parts"), 0700); err != nil {
		t.Fatal(err)
	}
	task := newTask([]string{"https://video.example/clip.mp4", "https://cdn.example/clip.mp4"})
	if err := p.save(task); err != nil {
		t.Fatal(err)
	}
	task.Finished[0] = true
	if err := p.save(task); err != nil {
		t.Fatal(err)
	}
	if got, err := p.load(); err != nil || got.ID != task.ID || !got.Finished[0] || got.Finished[1] {
		t.Fatal("checkpoint")
	}
	for i := 0; i < 2; i++ {
		if err := os.WriteFile(p.archive(i), []byte("generic clip\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if p.count() != 2 {
		t.Fatal("same basename collision")
	}
	if err := os.MkdirAll(p.out(task), 0755); err != nil {
		t.Fatal(err)
	}
	media := filepath.Join(p.out(task), "sample.mp4")
	if err := os.WriteFile(media, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	unsafe := p
	unsafe.work = p.out(task)
	if unsafe.cleanup() == nil {
		t.Fatal("cleanup accepted media path")
	}
	if err := p.cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, e := os.Stat(p.work); !os.IsNotExist(e) {
		t.Fatal("state left behind")
	}
	if mediaCount(p.out(task)) != 1 {
		t.Fatal("media removed")
	}
}

func TestTransferIsNotBatchCompletion(t *testing.T) {
	v := view{Links: 1}
	p := locations{work: t.TempDir()}
	if !line("VB:B\t40\tNA\t\"测试标题\"", &v, p) || v.Total != 40 || v.Title != "测试标题" {
		t.Fatal(v)
	}
	if !line("VB:P\tfinished\t4096\t4096\tNA\t1024\t0", &v, p) || v.Status != "merging" || v.Completed != 0 {
		t.Fatal(v)
	}
}

func TestFolderPreferenceAndResume(t *testing.T) {
	base := t.TempDir()
	p := locations{
		root:       filepath.Join(base, "YQ_Downloads"),
		legacyRoot: filepath.Join(base, "Downloads", "DSH-Go", "VideoBatch"),
		work:       filepath.Join(base, "DSH-Go", stateDirectory, "active"),
		bin:        base,
	}
	if got, err := p.loadRoot(); err != nil || got != p.root {
		t.Fatal("missing default", err)
	}
	fresh := newTask([]string{"https://example.test/new.mp4"})
	if p.taskRoot(fresh) != p.root {
		t.Fatal("new task must use the current default")
	}
	fresh.Root = p.root
	if _, err := p.createBatch(fresh); err != nil {
		t.Fatal("create default destination", err)
	}
	selected := filepath.Join(base, "视频 收藏")
	if err := os.Mkdir(selected, 0755); err != nil {
		t.Fatal(err)
	}
	if err := p.saveRoot(selected); err != nil {
		t.Fatal(err)
	}
	if got, err := p.loadRoot(); err != nil || got != selected {
		t.Fatal("selection not persisted", err)
	}
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	batch := newTask([]string{"https://example.test/video.mp4"})
	// Old checkpoints have no root, even when a new preference exists.
	if err := p.save(batch); err != nil {
		t.Fatal(err)
	}
	if got, err := p.load(); err != nil || p.out(got) != filepath.Join(p.legacyRoot, batch.ID) {
		t.Fatal("legacy checkpoint moved", err)
	}
	offline := p
	offline.root = p.legacyRoot
	saved, warning := offline.restoreBatches()
	if len(saved) != 2 || warning != "" {
		t.Fatal("missing checkpoints after default change", warning)
	}
	destinations := map[string]string{batch.ID: p.legacyRoot, fresh.ID: p.root}
	for _, job := range saved {
		if job.paths.taskRoot(job.task) != destinations[job.task.ID] {
			t.Fatal("default change redirected a saved task")
		}
	}
	batch.Root = selected
	if err := p.save(batch); err != nil {
		t.Fatal(err)
	}
	if err := p.saveRoot(p.root); err != nil {
		t.Fatal(err)
	}
	if got, err := p.loadRoot(); err != nil || got != p.root {
		t.Fatal("reset failed", err)
	}
	if got, err := p.load(); err != nil || p.out(got) != filepath.Join(selected, batch.ID) {
		t.Fatal("resume changed destination", err)
	}
	if err := p.saveRoot(selected); err != nil {
		t.Fatal(err)
	}
	if err := p.cleanup(); err != nil {
		t.Fatal(err)
	}
	if got, err := p.loadRoot(); err != nil || got != selected {
		t.Fatal("cleanup cleared selection", err)
	}
}

func TestInvalidDestinations(t *testing.T) {
	base := t.TempDir()
	p := locations{root: filepath.Join(base, "Downloads"), work: filepath.Join(base, "DSH-Go", stateDirectory, "active"), bin: base}
	parts := filepath.Join(p.work, "parts")
	if err := os.MkdirAll(parts, 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.saveRoot(base); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(base, "missing")
	for _, path := range []string{"", "relative", missing, p.work, parts, p.preference()} {
		if err := p.saveRoot(path); err == nil {
			t.Errorf("accepted invalid folder %q", path)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("unavailable custom folder recreated")
	}
	if got, err := p.loadRoot(); err != nil || got != base {
		t.Fatal("invalid selection changed preference", err)
	}
}

func TestPreviewFields(t *testing.T) {
	var v view
	setPreview(&v, `{"thumbnail":"https://cdn.example/cover.jpg","duration_string":"15:39","protocol":"m3u8_native","ext":"mp4"}`)
	if v.Thumbnail != "https://cdn.example/cover.jpg" || v.Format != "M3U8" || v.Duration != "15:39" {
		t.Fatal("missing preview fields")
	}
	setPreview(&v, `{"thumbnail":"file:///private","protocol":"https","ext":"mp4","duration_string":"unknown"}`)
	if v.Thumbnail != "" || v.Duration != "" || v.Format != "MP4" {
		t.Fatal("invalid thumbnail or stale preview")
	}
}

func TestBatchLimits(t *testing.T) {
	if !validOptions(1, "720") || !validOptions(8, "1080") || !validOptions(5, "best") ||
		validOptions(-1, "best") || validOptions(9, "best") || validOptions(5, "other") {
		t.Fatal("unexpected download options")
	}
	urls := make([]string, maxExpandedLinks+1)
	for i := range urls {
		urls[i] = "https://example.test/video"
	}
	if !validLinks(urls[:50]) || validLinks(urls[:51]) || !validQueue(urls[:maxExpandedLinks]) || validQueue(urls) {
		t.Fatal("input and resolved list limits")
	}
}
