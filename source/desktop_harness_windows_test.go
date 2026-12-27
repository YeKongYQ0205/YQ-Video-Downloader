//go:build windows && uitest

package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Compiled only by the UI test suite. Use the same framing, selection,
// checkpoint and process code as the release, under an isolated temp root.
func TestDesktopHarness(t *testing.T) {
	root := os.Getenv("YQ_TEST_PROFILE")
	if !filepath.IsAbs(root) || !strings.HasPrefix(filepath.Base(filepath.Dir(root)), "UITest-") {
		t.Fatal("missing test root")
	}
	p := locations{
		root: filepath.Join(root, "保存位置"),
		work: filepath.Join(root, "DSH-Go", stateDirectory, "active"),
		bin:  os.Getenv("VB_BIN"),
	}
	owner, err := strconv.ParseUint(os.Getenv("YQ_TEST_OWNER"), 10, 64)
	if err != nil || owner == 0 || !filepath.IsAbs(p.bin) {
		t.Fatal("invalid desktop test environment")
	}
	clip, err := os.ReadFile(filepath.Join(root, "fixture.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	phase := os.Getenv("YQ_TEST_PHASE")
	if phase == "episodes" {
		seedEpisodes(t, p, root, clip)
	}
	if phase == "recovery" {
		p.root = filepath.Join(root, "恢复测试")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
	}
	if phase == "queue-v14" {
		p.root = filepath.Join(root, "队列样例")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
	}
	if phase == "local-history" || phase == "history-restart" {
		p.root = filepath.Join(root, "历史样例")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, "episodes.txt")); os.IsNotExist(err) && phase == "local-history" {
			seedEpisodes(t, p, root, clip)
		}
	}
	if phase == "space" {
		// Seed one verified local video in this isolated UI profile. Existing
		// receipts from the preceding phases remain available to the engine.
		const video = biliHome + "video/BV0000000101"
		task := newTask([]string{video})
		// Keep badge fixtures outside the directory where the download
		// tests count and inspect the three actual media outputs.
		task.Root = filepath.Join(root, "投稿标记")
		dir := p.out(task)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fixture.mp4"), clip, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := outputInfo(dir, "fixture.mp4")
		if err != nil {
			t.Fatal(err)
		}
		h := p.history()
		rows, err := h.read()
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, historyEntry{Key: historyKey(video, 0, 1101), Work: submissionKey(video), ID: task.ID, Root: task.Root, File: file})
		if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
			t.Fatal(err)
		}
		if err := saveJSON(h.path, rows); err != nil {
			t.Fatal(err)
		}
	}
	chooseFolder := pickFolder
	// Keep the native dialog suite opt-in on hosts without an interactive
	// shell. Ordinary preference commands still traverse the real pipe.
	if phase == "first" && os.Getenv("YQ_UI_ISOLATE_SHELL") == "1" {
		chooseFolder = func(initial string, window uintptr) (string, error) {
			if initial == "" || window != uintptr(owner) {
				return "", fmt.Errorf("invalid picker request")
			}
			time.Sleep(200 * time.Millisecond)
			return "", nil
		}
	}
	if phase == "follow-live" || phase == "follow-restart" {
		p.root = filepath.Join(root, "关注默认")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
		useLiveFixtures(t, p, root, phase)
		if phase == "follow-restart" {
			b, err := p.loadFollowBook()
			if err != nil {
				t.Fatal(err)
			}
			// Inspect the file before the next engine can clear stale reservations.
			if b.rule("100", "205").Plan != "" || b.rule("100", "207").Plan != "" || b.rule("100", "206").Plan != "always" {
				t.Fatal("desktop exit did not clear only the one-shot reservations")
			}
		}
		chooseFolder = func(initial string, window uintptr) (string, error) {
			custom := filepath.Join(root, "关注单独")
			return custom, os.MkdirAll(custom, 0700)
		}
	}
	if phase == "douyin-record" || phase == "douyin-timer" {
		useLiveFixtures(t, p, root, phase)
		p.root = filepath.Join(root, "直播默认")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
		chooseFolder = func(initial string, window uintptr) (string, error) {
			custom := filepath.Join(root, "录制位置")
			return custom, os.MkdirAll(custom, 0700)
		}
	}
	if phase == "destination" || phase == "destination-restart" {
		p.root = filepath.Join(root, "初始下载目录")
		once, saved := filepath.Join(root, "本次位置"), filepath.Join(root, "新默认位置")
		if phase == "destination" {
			if err := p.saveRoot(p.root); err != nil {
				t.Fatal(err)
			}
			if _, err := p.rememberFolder(p.loadRecentFolders(), filepath.Join(root, "离线目录")); err != nil {
				t.Fatal(err)
			}
			for _, folder := range []string{once, saved} {
				if err := os.MkdirAll(folder, 0700); err != nil {
					t.Fatal(err)
				}
			}
		}
		// Substitute only the shell's final choice. Use the real native picker
		// in the separate owner, cancellation and Explorer tests.
		chooseFolder = func(initial string, window uintptr) (string, error) {
			if window != uintptr(owner) {
				return "", fmt.Errorf("wrong picker owner")
			}
			switch initial {
			case p.root:
				return once, nil
			case once:
				return saved, nil
			default:
				return p.work, nil
			}
		}
	}
	if phase == "tracks" {
		p.root = filepath.Join(root, "音轨选择")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
	}
	if phase == "media" {
		p.root = filepath.Join(root, "媒体选择")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
	}
	if phase == "plan" {
		p.root = filepath.Join(root, "预检测试")
		if err := p.saveRoot(p.root); err != nil {
			t.Fatal(err)
		}
	}
	if phase == "multi" || phase == "multi-restart" {
		p.root = filepath.Join(root, "并行下载")
		if phase == "multi" {
			initial := filepath.Join(root, "首批位置")
			if err := os.MkdirAll(initial, 0700); err != nil {
				t.Fatal(err)
			}
			if err := p.saveRoot(initial); err != nil {
				t.Fatal(err)
			}
		}
	}
	if phase == "folders" || phase == "batch-folders" {
		p.root = filepath.Join(root, "YQFolder-"+filepath.Base(filepath.Dir(root)))
	}
	var flakyRequests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(phase, "search-") {
			// Hold one input after earlier links have produced real results.
			// Cancel must release the extractor without starting a queued job on exit.
			if r.URL.Path == "/wait-for-stop" {
				select {
				case <-r.Context().Done():
				case <-time.After(45 * time.Second):
					http.Error(w, "test did not stop the search", http.StatusRequestTimeout)
				}
				return
			}
			if r.URL.Path == "/must-not-start" {
				_ = os.WriteFile(filepath.Join(root, "unexpected-request"), []byte("started"), 0600)
				http.NotFound(w, r)
				return
			}
			if r.URL.Path == "/seaside" || r.URL.Path == "/sunrise" || r.URL.Path == "/sunset" {
				// Let the UI test decide exactly when this scan completes.
				// It must not navigate away from a restored list or dialog.
				for {
					if _, err := os.Stat(filepath.Join(root, "release-"+r.URL.Path[1:])); err == nil {
						w.Header().Set("Content-Type", "text/html; charset=utf-8")
						fmt.Fprint(w, "<html><head><title>海岸风光</title></head><body><video src='/recent.mp4'></video></body></html>")
						return
					}
					select {
					case <-r.Context().Done():
						return
					case <-time.After(50 * time.Millisecond):
					}
				}
			}
		}
		if phase == "recovery" && r.URL.Path == "/interrupted.mp4" {
			w.Header().Set("ETag", `"fixture-video"`)
			w.Header().Set("Content-Type", "video/mp4")
			if r.Method == http.MethodGet {
				if _, err := os.Stat(filepath.Join(root, "online")); os.IsNotExist(err) {
					if r.Header.Get("Range") == "" {
						// A real truncated HTTP body leaves a resumable, verified prefix.
						w.Header().Set("Content-Length", strconv.Itoa(len(clip)))
						w.Header().Set("Accept-Ranges", "bytes")
						w.Header().Set("Connection", "close")
						_, _ = w.Write(clip[:512<<10])
					} else if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
						_ = conn.Close()
					}
					return
				}
				if log, err := os.OpenFile(filepath.Join(root, "recovery-ranges.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
					fmt.Fprintln(log, r.Header.Get("Range"))
					log.Close()
				}
			}
			http.ServeContent(w, r, "interrupted.mp4", time.Time{}, bytes.NewReader(clip))
			return
		}
		if phase == "resolution" {
			switch r.URL.Path {
			case "/暂时不可用.m3u8":
				if flakyRequests.Add(1) == 1 {
					http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
					return
				}
			case "/需确认权限.m3u8":
				if _, err := os.Stat(filepath.Join(root, "allow-retry")); err != nil {
					http.Error(w, "denied", http.StatusForbidden)
					return
				}
			case "/等待重试.m3u8":
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		if strings.HasPrefix(phase, "search-") && r.URL.Path == "/practice" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html><head><title>海岸摄影实习</title></head><body><video controls><source src='/dash/tracks.mpd' type='application/dash+xml'></video></body></html>")
			return
		}
		if (phase == "tracks" || phase == "resolution" || strings.HasPrefix(phase, "search-")) && strings.HasPrefix(r.URL.Path, "/dash/") {
			name := filepath.Base(r.URL.Path)
			if name == "tracks.mpd" {
				w.Header().Set("Content-Type", "application/dash+xml")
				if phase == "search-cleared" {
					// Same work and menu position, but the previously saved audio changed.
					mpd, err := os.ReadFile(filepath.Join(root, "dash", name))
					if err != nil {
						http.NotFound(w, r)
						return
					}
					_, _ = w.Write(bytes.ReplaceAll(mpd, []byte(`bandwidth="64000"`), []byte(`bandwidth="96000"`)))
					return
				}
			} else if strings.HasSuffix(name, ".m4s") {
				w.Header().Set("Content-Type", "application/octet-stream")
			} else {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(root, "dash", name))
			return
		}
		switch r.URL.Path {
		case "/media180", "/shoreline140":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			name := "Shoreline"
			if r.URL.Path == "/shoreline140" {
				name += " 140"
			}
			fmt.Fprintf(w, "<html><head><title>%s</title></head><body><video controls poster='/poster180.png'><source src='/one.mp4' type='video/mp4'><track kind='subtitles' src='/english.vtt' srclang='en' label='English'></video></body></html>", name)
		case "/poster180.png":
			w.Header().Set("Content-Type", "image/png")
			im := image.NewRGBA(image.Rect(0, 0, 32, 18))
			im.Set(0, 0, color.RGBA{R: 196, G: 16, B: 39, A: 255})
			_ = png.Encode(w, im)
		case "/english.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00:00.500 --> 00:00:01.950\nThe tide comes in.\n")
		case "/list":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html><head><title>本地视频列表</title></head><body><video controls src='/one.mp4'></video><video controls src='/two.mp4'></video></body></html>")
		case "/quality.m3u8", "/暂时不可用.m3u8", "/需确认权限.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n"+
				"#EXT-X-STREAM-INF:BANDWIDTH=350000,RESOLUTION=320x180,CODECS=\"avc1.42e01e,mp4a.40.2\"\nlow.m3u8\n"+
				"#EXT-X-STREAM-INF:BANDWIDTH=1100000,RESOLUTION=640x360,CODECS=\"avc1.42e01e,mp4a.40.2\"\nhigh.m3u8\n")
		case "/low.m3u8", "/high.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			segment := strings.TrimSuffix(r.URL.Path, ".m3u8") + ".ts"
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:2.0,\n%s\n#EXT-X-ENDLIST\n", segment)
		case "/high.ts", "/low.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			http.ServeFile(w, r, filepath.Join(root, filepath.Base(r.URL.Path)))
		case "/destination.mp4", "/recent.mp4", "/plan-a.mp4", "/plan-b.mp4", "/long.mp4", "/other.mp4", "/one.mp4", "/two.mp4", "/batch-a.mp4", "/batch-b.mp4", "/batch-c.mp4",
			"/摄影基础-第一讲.mp4", "/摄影基础-第二讲.mp4", "/海岸晨光.mp4", "/山间日落.mp4":
			if phase == "multi-restart" && r.URL.Path == "/batch-b.mp4" {
				if _, err := os.Stat(filepath.Join(root, "retry-b")); os.IsNotExist(err) {
					http.Error(w, "temporarily unavailable", http.StatusForbidden)
					return
				}
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("ETag", `"fixture-video"`)
			if r.Method == http.MethodGet && (r.URL.Path == "/long.mp4" || r.URL.Path == "/other.mp4" || strings.HasPrefix(r.URL.Path, "/batch-")) {
				if log, err := os.OpenFile(filepath.Join(root, "requests.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
					fmt.Fprintln(log, phase, r.URL.Path, r.Header.Get("Range"))
					log.Close()
				}
				delay := 110 * time.Millisecond
				// Keep the same pacing after restart. Otherwise the short tail
				// of B can finish while the extractor is still starting for A.
				if phase == "multi" || phase == "multi-restart" || phase == "douyin-pause" {
					delay = 380 * time.Millisecond
				}
				w = slowTestWriter{w, delay}
				if phase == "first" && r.URL.Path == "/other.mp4" {
					// The UI removes this transfer after exercising menus and
					// confirmation. Keep it in flight even on a slow desktop.
					w = &pendingTestWriter{ResponseWriter: w, ctx: r.Context()}
				}
			}
			http.ServeContent(w, r, "sample.mp4", time.Time{}, bytes.NewReader(clip))
		default:
			http.NotFound(w, r)
		}
	}))
	// On the second launch listen at the URL saved in the checkpoint.
	endpoint := filepath.Join(root, "port.txt")
	if raw, err := os.ReadFile(endpoint); err == nil {
		port, err := strconv.ParseUint(string(raw), 10, 16)
		if err != nil || port < 1024 {
			t.Fatal("invalid fixture port")
		}
		_ = server.Listener.Close()
		server.Listener, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
	}
	server.Start()
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(endpoint, []byte(strconv.Itoa(port)), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if phase == "douyin" || phase == "douyin-works" || phase == "douyin-gallery" || phase == "douyin-pause" || phase == "douyin-resume" {
		p.root = filepath.Join(root, "抖音测试")
		if phase == "douyin-works" || phase == "douyin-gallery" {
			p.root = filepath.Join(root, "抖音作品")
			if err := p.saveRoot(p.root); err != nil {
				t.Fatal(err)
			}
		} else if phase != "douyin" {
			p.root = filepath.Join(root, "抖音续传")
		}
		vertical, err := os.ReadFile(filepath.Join(root, "vertical.mp4"))
		if err != nil {
			t.Fatal(err)
		}
		transport := http.DefaultTransport
		pic := attachmentPNG(t)
		var tried [5]atomic.Int32
		var galleryAttempts [1029]atomic.Int32
		http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
			if phase == "douyin-gallery" && strings.HasPrefix(r.URL.String(), dyPicRoot+"large") {
				n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/large"))
				if err != nil || n < 1 || n >= len(galleryAttempts) || r.URL.Query().Get("extra") != "ok" || len(r.URL.Query().Get("q")) != 660 {
					return dyHTTPBody(400, nil), nil
				}
				if galleryAttempts[n].Add(1) == 1 && n != 1 && n != 1028 {
					return dyHTTPBody(403, nil), nil
				}
				if n == 1027 {
					return &http.Response{StatusCode: 200, ContentLength: int64(dyLargeGIFSize), Body: io.NopCloser(dyLargeGIF())}, nil
				}
				return dyHTTPBody(200, pic), nil
			}
			switch r.URL.String() {
			case dyPicRoot + "cover.png", dyPicRoot + "2.png":
				return dyHTTPBody(200, pic), nil
			case dyPicRoot + "pic1", dyPicRoot + "pic2", dyPicRoot + "pic3", dyPicRoot + "pic4":
				n := int(r.URL.Path[len(r.URL.Path)-1] - '0')
				if tried[n].Add(1) == 1 && n%2 == 0 {
					return dyHTTPBody(403, nil), nil
				}
				return dyHTTPBody(200, pic), nil
			case "https://v.douyin.com/AbC123/":
				reply := dyHTTPBody(302, nil)
				reply.Header.Set("Location", "https://www.iesdouyin.com/share/video/"+dyOne+"/?from=app")
				return reply, nil
			case dyFile:
				if phase == "douyin-resume" {
					return dyHTTPBody(403, nil), nil
				}
				reply := dyHTTPBody(200, vertical)
				if phase == "douyin-pause" {
					reply.Body = slowDyReader{reply.Body}
				}
				return reply, nil
			case dyFile + "-refreshed":
				raw, err := os.ReadFile(filepath.Join(root, "dy-offset.txt"))
				offset, parseErr := strconv.Atoi(string(raw))
				if phase != "douyin-resume" || err != nil || parseErr != nil || offset <= 0 || offset >= len(vertical) ||
					r.Header.Get("Range") != fmt.Sprintf("bytes=%d-", offset) {
					return dyHTTPBody(416, nil), nil
				}
				reply := dyHTTPBody(206, vertical[offset:])
				reply.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(vertical)-1, len(vertical)))
				return reply, nil
			default:
				if r.URL.Hostname() == "127.0.0.1" {
					return transport.RoundTrip(r)
				}
				return dyHTTPBody(403, nil), nil
			}
		})
		if phase == "douyin-works" || phase == "douyin-gallery" {
			ctx = context.WithValue(ctx, attachmentTransportKey{}, http.DefaultTransport)
		}
		defer func() { http.DefaultTransport = transport }()
	}
	installBiliFixtures(t)
	sessionContext(ctx, p, uintptr(owner), chooseFolder)
}

type slowDyReader struct{ io.ReadCloser }

func (r slowDyReader) Read(data []byte) (int, error) {
	time.Sleep(80 * time.Millisecond)
	return r.ReadCloser.Read(data[:min(len(data), 8192)])
}

type slowTestWriter struct {
	http.ResponseWriter
	delay time.Duration
}

func (w slowTestWriter) Write(data []byte) (int, error) {
	time.Sleep(w.delay)
	return w.ResponseWriter.Write(data)
}

type pendingTestWriter struct {
	http.ResponseWriter
	ctx  context.Context
	sent int
}

func (w *pendingTestWriter) Write(data []byte) (int, error) {
	if w.sent >= 768<<10 {
		select {
		case <-w.ctx.Done():
			return 0, w.ctx.Err()
		case <-time.After(30 * time.Second):
			return 0, io.ErrClosedPipe
		}
	}
	n, err := w.ResponseWriter.Write(data)
	w.sent += n
	return n, err
}
