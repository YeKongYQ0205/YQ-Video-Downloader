//go:build windows && uitest

package main

import (
	"bytes"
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
	chooseFolder := pickFolder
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
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase == "tracks" && strings.HasPrefix(r.URL.Path, "/dash/") {
			name := filepath.Base(r.URL.Path)
			if name == "tracks.mpd" {
				w.Header().Set("Content-Type", "application/dash+xml")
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
		case "/media180":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html><head><title>Shoreline</title></head><body><video controls poster='/poster180.png'><source src='/one.mp4' type='video/mp4'><track kind='subtitles' src='/english.vtt' srclang='en' label='English'></video></body></html>")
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
		case "/quality.m3u8":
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
		case "/destination.mp4", "/recent.mp4", "/plan-a.mp4", "/plan-b.mp4", "/long.mp4", "/other.mp4", "/one.mp4", "/two.mp4", "/batch-a.mp4", "/batch-b.mp4", "/batch-c.mp4":
			if phase == "multi-restart" && r.URL.Path == "/batch-b.mp4" {
				if _, err := os.Stat(filepath.Join(root, "retry-b")); os.IsNotExist(err) {
					http.Error(w, "temporarily unavailable", http.StatusForbidden)
					return
				}
			}
			w.Header().Set("Content-Type", "video/mp4")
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
	if phase == "douyin" || phase == "douyin-pause" || phase == "douyin-resume" {
		p.root = filepath.Join(root, "抖音测试")
		if phase != "douyin" {
			p.root = filepath.Join(root, "抖音续传")
		}
		vertical, err := os.ReadFile(filepath.Join(root, "vertical.mp4"))
		if err != nil {
			t.Fatal(err)
		}
		transport := http.DefaultTransport
		http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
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
		defer func() { http.DefaultTransport = transport }()
	}
	installBiliFixtures(t)
	session(p, uintptr(owner), chooseFolder)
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
