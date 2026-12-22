package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A well-formed short MP4 decodes successfully on its own. It must still
// match the duration of the specific episode that was resolved for download.
func TestBiliShortResponseNeverCountsAsComplete(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	short := fastStartFixture(t, "320x180")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(short))
	}))
	defer s.Close()
	for _, mode := range []string{"", "audio"} {
		p, _ := parallelFixture(t)
		p.bin = os.Getenv("VB_BIN")
		b := newTask([]string{ep34489})
		b.Expanded, b.Selection, b.Mode = true, []int{0}, mode
		ev := runBatchTest(t, p, b, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
			ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult {
				info := biliInfo{Duration: 10000, Quality: 80, Durl: []biliDirect{{URL: "https://a.bilivideo.com/clip.mp4", Length: 10000}}}
				return biliResult{Title: "完整性检查", Access: "guest", Info: info}
			})
			routes, msg := biliDownloads(ctx, p, b, i)
			if msg != "" || len(routes) != 1 {
				t.Error("unable to create test route", msg)
				return errors.New("invalid test route")
			}
			c := routes[0]
			c.payload = bytes.ReplaceAll(c.payload, []byte("https://a.bilivideo.com"), []byte(s.URL))
			return runDownloadCommand(ctx, p, b, i, v, report, c)
		})
		if ev.ok || p.verifiedCount(b, 0) != 0 || mediaCount(p.out(b)) != 0 || ev.state.Message != errMediaInvalid.Error() {
			t.Errorf("%q accepted a two-second sample for a ten-second episode or reported the wrong failure: ok=%t message=%q", mode, ev.ok, ev.state.Message)
		}
	}
}

func TestRouteFailureIgnoresUnrelatedNumbers(t *testing.T) {
	for _, message := range []string{
		"ERROR: IncompleteRead(403 bytes read, 40100 more expected)",
		"ERROR: [BiliBili] ep404123: HTTP Error 503: Service Unavailable",
		"ERROR: 1401123: connection timed out",
	} {
		if _, err := downloadFailure(message, "failed"); !errors.Is(err, errRouteNetwork) {
			t.Errorf("network failure misclassified as a restriction: %s", message)
		}
	}
	for _, message := range []string{"HTTP Error 403: network access forbidden", "HTTP Error 404: not found", "HTTP Error 429: Too Many Requests", "HTTP Error 401: login required"} {
		if _, err := downloadFailure(message, "failed"); err != nil {
			t.Errorf("access or rate limit should not trigger an automatic retry: %s", message)
		}
	}
}

// 每次只交付一个音视频组合，交叉验证两条轨道分别只有一个可用节点的情况。
func TestBiliBackupTracks(t *testing.T) {
	r := sampleBili(t)
	primary := r.Info.Dash.Video[1].URL
	r.Info.Dash.Video[1].Backup = []string{"http://a.bilivideo.com/no", "https://a.bilivideo.com.invalid/invalid", primary, "https://v.bilivideo.cn/plus.m4s?key=one", "https://v.bilivideo.cn/plus.m4s?key=one", "https://v2.bilivideo.com/plus.m4s", "https://unused.bilivideo.com/x"}
	r.Info.Dash.Audio[0].Backup = []string{"https://a.bilivideo.cn/a.m4s", "https://a.bilivideo.cn:8443/a.m4s"}
	calls := 0
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { calls++; return r })
	b := newTask([]string{ep34489})
	routes, msg := biliDownloads(ctx, locations{}, b, 0)
	if msg != "" || calls != 1 || len(routes) != 6 {
		t.Fatal("bounded combinations", msg, calls, len(routes))
	}
	seen := map[string]bool{}
	for i, c := range routes {
		var desc struct{ Formats []biliFormat }
		if err := json.Unmarshal(c.payload, &desc); err != nil || len(desc.Formats) != 2 {
			t.Fatal("invalid payload", i)
		}
		v, a := desc.Formats[0], desc.Formats[1]
		if v.ID != "b112-7" || a.ID != "a30280" || !slices.Contains([]string{primary, r.Info.Dash.Video[1].Backup[3], r.Info.Dash.Video[1].Backup[5]}, v.URL) || !slices.Contains([]string{r.Info.Dash.Audio[0].URL, r.Info.Dash.Audio[0].Backup[0]}, a.URL) || (i == 0 && v.URL != primary) {
			t.Fatal("changed track or untrusted URL", i)
		}
		if strings.Contains(strings.Join(c.args, " "), "bilivideo") || strings.Contains(strings.Join(c.args, " "), "key=") || bytes.Contains(c.payload, []byte("backup")) {
			t.Fatal("leaked backup URLs")
		}
		seen[v.URL+" "+a.URL] = true
	}
	if len(seen) != 6 {
		t.Fatal("duplicates")
	}
	for _, s := range []string{"HTTP Error 403: Forbidden", "HTTP Error 401", "HTTP Error 404: Not Found", "permission denied", "No space left on device", "DRM", "unknown"} {
		_, err := downloadFailure(s, "failed")
		n := 0
		runRoutes(ctx, routes, &view{}, func(view) {}, func(downloadCommand) error { n++; return errors.Join(errors.New("process failed"), err) })
		if n != 1 {
			t.Errorf("%s: retried %d", s, n)
		}
	}
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	n := 0
	_, retry := downloadFailure("HTTP Error 503: Service Unavailable", "failed")
	err := runRoutes(stop, routes, &view{}, func(view) {}, func(downloadCommand) error { n++; cancel(); return retry })
	if n != 1 || !errors.Is(err, context.Canceled) {
		t.Fatal("did not stop on cancellation", n, err)
	}
}

// 仅在测试进程中把已核验的地址改成本机服务。实际启动随包下载器，核对 503 后备线接手的成品字节。
func TestBiliBackupTransfer(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for local Bili route test")
	}
	t.Setenv("NO_PROXY", "*")
	var first, second atomic.Int32
	content := fastStartFixture(t, "320x180")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/primary.mp4" {
			first.Add(1)
			http.Error(w, "unavailable", 503)
			return
		}
		if r.URL.Path != "/backup.mp4" {
			http.NotFound(w, r)
			return
		}
		second.Add(1)
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(content))
	}))
	defer s.Close()
	p, _ := parallelFixture(t)
	p.bin = bin
	b := newTask([]string{ep34489})
	b.Expanded, b.Selection = true, []int{0}
	switched := 0
	ev := runBatchTest(t, p, b, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		info := biliInfo{Duration: 2000, Quality: 80, Durl: []biliDirect{{URL: "https://a.bilivideo.com/primary.mp4", Backup: []string{"https://b.bilivideo.cn/backup.mp4"}, Size: int64(len(content))}}}
		ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult {
			return biliResult{Title: "线路测试", Access: "login", Info: info}
		})
		routes, msg := biliDownloads(ctx, p, b, i)
		if msg != "" || len(routes) != 2 {
			v.Message = "invalid routes"
			return errors.New(v.Message)
		}
		return runRoutes(ctx, routes, v, func(u view) {
			if strings.Contains(u.Message, "备用线路") {
				switched++
			}
			report(u)
		}, func(c downloadCommand) error {
			c.payload = bytes.ReplaceAll(c.payload, []byte("https://a.bilivideo.com"), []byte(s.URL))
			c.payload = bytes.ReplaceAll(c.payload, []byte("https://b.bilivideo.cn"), []byte(s.URL))
			return runDownloadCommand(ctx, p, b, i, v, report, c)
		})
	})
	files, _ := filepath.Glob(filepath.Join(p.out(b), "*.mp4"))
	if !ev.ok || first.Load() != 1 || second.Load() != 1 || switched != 1 || len(files) != 1 {
		t.Fatal("switch", ev.ok, ev.state.Message, first.Load(), second.Load(), switched, len(files))
	}
	got, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("wrong contents", err)
	}
}

// 音轨在视频传完后失败。必须使用同一格式的备用音轨，合并后的文件仍应有完整的音视频和时长。
func TestBiliDASHBackupTransfer(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Skip("set VB_BIN for DASH backup test")
	}
	t.Setenv("NO_PROXY", "*")
	dir := t.TempDir()
	media := func(name, input, codec string) []byte {
		dst := filepath.Join(dir, name)
		cmd := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", input, "-c", codec, dst)
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	video := media("clip.mp4", "testsrc2=size=320x180:rate=12:duration=2", "mpeg4")
	audio := media("clip.m4a", "sine=frequency=440:duration=2", "aac")
	var videos, primary, backup atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v.m4s":
			videos.Add(1)
			http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(video))
		case "/a.m4s":
			primary.Add(1)
			http.Error(w, "interrupted", 502)
		case "/second.m4s":
			backup.Add(1)
			http.ServeContent(w, r, "clip.m4a", time.Time{}, bytes.NewReader(audio))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	info := biliInfo{Duration: 2000, Quality: 80}
	info.Dash.Video = []biliTrack{{ID: 80, Width: 320, Height: 180, Codecid: 7, Codecs: "mp4v", Size: int64(len(video)), URL: "https://a.bilivideo.com/v.m4s"}}
	info.Dash.Audio = []biliTrack{{ID: 30280, Codecs: "mp4a.40.2", Size: int64(len(audio)), URL: "https://a.bilivideo.com/a.m4s", Backup: []string{"https://b.bilivideo.cn/second.m4s"}}}
	c := videoCatalog{id: "dash", rows: []candidate{{target: videoTarget{url: ep34489}, item: itemView{Series: "星河", Episode: "15", Title: "线路测试"}}}}
	b, ok := c.selection(request{ID: c.id, Selected: []int{1}, Naming: "{剧名} {集号} [{画质} {编码}]"})
	if !ok {
		t.Fatal("selection")
	}
	b.Concurrency = 1
	ev := runBatchTest(t, p, b, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult {
			return biliResult{Title: "线路测试", Access: "login", Info: info}
		})
		routes, msg := biliDownloads(ctx, p, b, i)
		if msg != "" || len(routes) != 2 {
			v.Message = "invalid routes"
			return errors.New(v.Message)
		}
		return runRoutes(ctx, routes, v, report, func(c downloadCommand) error {
			c.payload = bytes.ReplaceAll(c.payload, []byte("https://a.bilivideo.com"), []byte(server.URL))
			c.payload = bytes.ReplaceAll(c.payload, []byte("https://b.bilivideo.cn"), []byte(server.URL))
			return runDownloadCommand(ctx, p, b, i, v, report, c)
		})
	})
	if !ev.ok || videos.Load() != 1 || primary.Load() != 1 || backup.Load() != 1 {
		t.Fatal("unexpected DASH result", ev.ok, ev.state.Message, videos.Load(), primary.Load(), backup.Load())
	}
	out := filepath.Join(p.out(b), "星河 15 [180P MPEG-4].mp4")
	want := douyinPlan{track: douyinTrack{Width: 320, Height: 180, Split: true}, duration: 2000}
	if _, valid := dyProbe(t.Context(), p, want, out); p.verifiedCount(b, 0) != 1 || !valid {
		t.Fatal("missing audio, mismatched dimensions or incomplete mux")
	}
}

func TestBiliPublicCamelCaseBackups(t *testing.T) {
	var info biliInfo
	if err := json.Unmarshal([]byte(`{"quality":80,"dash":{"video":[{"id":80,"width":1920,"height":1080,"codecs":"h264","codecid":7,"baseUrl":"https://a.bilivideo.com/v.m4s","backupUrl":["https://b.bilivideo.com/v.m4s"]}],"audio":[{"id":30280,"codecs":"aac","base_url":"https://a.bilivideo.com/a.m4s","backupUrl":["https://b.bilivideo.com/a.m4s"]}]}}`), &info); err != nil {
		t.Fatal(err)
	}
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return biliResult{Access: "guest", Info: info} })
	routes, msg := biliDownloads(ctx, locations{}, newTask([]string{ep34489}), 0)
	if msg != "" || len(routes) != 4 {
		t.Fatal("camelCase aliases missing", msg, len(routes))
	}
	dirs := map[string]bool{}
	for _, route := range routes {
		for _, arg := range route.args {
			if strings.HasPrefix(arg, "temp:") {
				dirs[arg] = true
			}
		}
	}
	if len(dirs) != 4 {
		t.Fatal("shared partial directories for distinct endpoints")
	}
}

func TestBiliSpaceAfterRefresh(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = t.TempDir() // 禁止启动真实下载器。体积要在取回播放元数据后、发起传输前重新核对。
	b := newTask([]string{ep34489})
	b.Expanded, b.Selection = true, []int{0}
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	info := biliInfo{Duration: 120000, Quality: 80, Durl: []biliDirect{{URL: "https://a.bilivideo.com/v.mp4", Size: 8e15}}}
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return biliResult{Access: "guest", Info: info} })
	v := view{}
	err := attempt(ctx, p, b, 0, &v, func(view) {})
	if err == nil || !strings.Contains(v.Message, "空间不足") || errors.Is(err, errDownloaderStart) {
		t.Fatal("unresolved track started without capacity", v.Message)
	}
}

// 画质菜单只显示同尺寸下的首选轨。重试仍须匹配旧轨道，并使用它本轮返回的大小。
func TestBiliSelectedVariantEstimate(t *testing.T) {
	result := sampleBili(t)
	result.Info.Dash.Video[0].Backup = []string{"https://backup.bilivideo.com/v.m4s"}
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return result })
	b := newTask([]string{ep34489})
	b.FormatIDs = []string{"b80-7+a30280"}
	routes, msg := biliDownloads(ctx, locations{}, b, 0)
	if msg != "" || len(routes) != 2 {
		t.Fatal("lost a non-default variant", msg)
	}
	for _, c := range routes {
		if c.estimate != (sizeEstimate{Bytes: 106000000, Merge: true}) || !bytes.Contains(c.payload, []byte("b80-7")) ||
			bytes.Contains(c.payload, []byte("plus.m4s")) {
			t.Error("size or track changed", c.estimate)
		}
	}
	// 已选轨受保护后，不能改用同分辨率的另一条可播放轨。
	result.Info.Dash.Video[0].ContentProtection = true
	if routes, msg := biliDownloads(ctx, locations{}, b, 0); len(routes) != 0 || msg != biliChanged {
		t.Fatal("protected track fallback", msg)
	}
}

func TestBiliRouteIdentity(t *testing.T) {
	part := biliFormat{ID: "b80-7", URL: "https://a.bilivideo.com/part.m4s?sign=first", Size: 12345, Vcodec: "avc1"}
	key := func(id string, f biliFormat) string { return biliRouteKey(id, []biliFormat{f}) }
	first := key("ep1", part)
	part.URL = "https://a.bilivideo.com/part.m4s?sign=next"
	if key("ep1", part) != first || key("ep2", part) == first || strings.Contains(first, "sign") {
		t.Fatal("unstable or exposed URL")
	}
	for _, change := range []func(*biliFormat){
		func(f *biliFormat) { f.URL = "https://b.bilivideo.com/part.m4s" },
		func(f *biliFormat) { f.URL = "https://a.bilivideo.com/other.m4s" },
		func(f *biliFormat) { f.Size++ },
		func(f *biliFormat) { f.Vcodec = "av01" },
		func(f *biliFormat) { f.ID = "b112-7" },
	} {
		other := part
		change(&other)
		if key("ep1", other) == first {
			t.Error("different resources share a partial directory")
		}
	}
	part.Size = 0
	unknown := key("ep1", part)
	part.URL += "2"
	if unknown == key("ep1", part) {
		t.Fatal("unverified resource reused after URL change")
	}
}
