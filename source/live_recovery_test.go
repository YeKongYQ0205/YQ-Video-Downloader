package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Explicit opt-in only. Use a disposable profile and report no expiring
// addresses, real titles, cookies or local filenames in test output.
func checkPublicCapture(t *testing.T, row candidate) {
	t.Helper()
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Fatal("set VB_BIN to the bundled media tools for a recording check")
	}
	row.item.Link = 1
	c := videoCatalog{id: "public-sample", phase: "results", rows: []candidate{row}}
	m := liveManager{catalog: &c}
	defer m.close()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	m.start(ctx, p, p.root, request{ID: c.id, Rooms: []liveOptions{{Link: 1, Quality: "best", Segment: 60, StopAfter: 8}}}, func(view) {})
	var last view
	for len(m.jobs) > 0 {
		select {
		case v := <-m.updates:
			m.receive(v, func(s view) { last = s })
		case <-ctx.Done():
			t.Fatal("live sample timed out")
		}
	}
	entries, err := p.history().read()
	if err != nil || last.Phase != "done" || last.Completed < 1 || last.Completed != len(entries) {
		t.Errorf("capture phase=%s completed=%d receipts=%d %s", last.Phase, last.Completed, len(entries), last.Message)
		return
	}
	for _, e := range entries {
		path := filepath.Join(last.Folder, e.File.Name)
		if e.File.Hash == "" || e.File.Height <= 0 || dyTool(ctx, p, "ffmpeg", "-v", "error", "-xerror", "-protocol_whitelist", "file", "-f", "matroska", "-i", path, "-map", "0:v", "-map", "0:a?", "-f", "null", "-").Run() != nil {
			t.Error("public sample did not fully decode or has no digest")
			continue
		}
		t.Logf("%s verified %s, audio=%t, bytes=%d", row.item.Source, last.Format, e.File.Audio != "", e.File.Size)
	}
}

func TestLiveMalformedHeaderUsesNextRoute(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	const first = "https://first.bilivideo.com/live.flv"
	const backup = "https://backup.bilivideo.com/live.flv"
	for _, offset := range []uint32{0, 8, 4097} {
		opens := 0
		http.DefaultTransport = liveTransportFunc(func(req *http.Request) (*http.Response, error) {
			opens++
			header := []byte("FLV\x01\x05\x00\x00\x00\x09")
			if req.URL.String() == first {
				binary.BigEndian.PutUint32(header[5:], offset)
			}
			return liveResponse(string(header)), nil
		})
		src, problem := openLiveInput(t.Context(), liveRoom{liveBili, "321"}, []string{first, backup})
		if src != nil {
			src.close()
		}
		if opens != 2 || src == nil || problem != "" {
			t.Errorf("offset=%d calls=%d problem=%q, expected second route", offset, opens, problem)
		}
	}
}

// The public metadata and HTTP bodies are fixtures. Launch, reconnect,
// segment verification and history run through the real recording manager.
func captureFixture(t *testing.T, p locations, opt liveOptions, rt http.RoundTripper) view {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = rt
	defer func() { http.DefaultTransport = old }()
	c := liveCatalogFixture()
	c.rows[1].item.LiveQualities = []liveQuality{{"hd", "超清"}, {"sd", "高清"}}
	m := liveManager{catalog: &c}
	defer m.close()
	var last view
	accept := func(v view) {
		if v.Status == "live" {
			last = v
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	m.start(ctx, p, p.root, request{ID: c.id, Rooms: []liveOptions{opt}}, accept)
	for len(m.jobs) > 0 {
		select {
		case v := <-m.updates:
			m.receive(v, accept)
		case <-ctx.Done():
			t.Fatalf("recording did not settle, last phase %q", last.Phase)
		}
	}
	return last
}

func checkRecoveredSegment(t *testing.T, p locations, last view) {
	t.Helper()
	entries, err := p.history().read()
	if err != nil || last.Phase != "done" || last.Completed != 1 || len(entries) != 1 || entries[0].File.Hash == "" {
		t.Fatalf("phase=%s completed=%d receipts=%d error=%v %s", last.Phase, last.Completed, len(entries), err, last.Message)
	}
	path := filepath.Join(last.Folder, entries[0].File.Name)
	if err := dyTool(t.Context(), p, "ffmpeg", "-v", "error", "-xerror", "-protocol_whitelist", "file", "-i", path, "-map", "0:v", "-map", "0:a", "-f", "null", "-").Run(); err != nil {
		t.Fatal("recovered recording does not fully decode", err)
	}
}

// Some live routes return metadata, codec headers and a short audio lead-in,
// then disconnect before the first video keyframe reaches the muxer.
func livePreroll(t *testing.T, src []byte) []byte {
	t.Helper()
	pos := int(binary.BigEndian.Uint32(src[5:9])) + 4
	var out bytes.Buffer
	out.Write(src[:pos])
	for pos+15 <= len(src) {
		size := int(binary.BigEndian.Uint32(src[pos:pos+4]) & 0xffffff)
		end := pos + 15 + size
		if end > len(src) {
			t.Fatal("invalid fixture")
		}
		if src[pos] != 9 || size > 1 && src[pos+12] == 0 {
			out.Write(src[pos:end])
		}
		pos = end
	}
	return out.Bytes()
}

func TestLiveReconnectAfterAudioPreroll(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := liveFixtureFLV(t, p)
	partial := livePreroll(t, full)
	var opens atomic.Int32
	rt := liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.live.bilibili.com":
			if opens.Load() >= 2 {
				return liveResponse(liveBiliFixture(0, "end")), nil
			}
			return liveResponse(liveBiliFixture(1, "example")), nil
		case "stream.bilivideo.com":
			if opens.Add(1) == 1 {
				// Keep the audio-only route open. The muxer can exit
				// before the read times out if it has no video dimensions.
				reader, writer := io.Pipe()
				go func() {
					defer writer.Close()
					if _, err := writer.Write(partial); err != nil {
						return
					}
					<-r.Context().Done()
				}()
				res := liveResponse("")
				res.Body, res.ContentLength = reader, -1
				return res, nil
			}
			return liveResponse(string(full)), nil
		}
		return nil, io.EOF
	})
	last := captureFixture(t, p, liveOptions{Link: 1, Quality: "best", Segment: 60}, rt)
	checkRecoveredSegment(t, p, last)
}

func TestLiveRefreshSurvivesIncompleteRoomResponse(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := liveFixtureFLV(t, p)
	var requests, opens atomic.Int32
	rt := liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.live.bilibili.com":
			if requests.Add(1) == 2 {
				return liveResponse("{"), nil
			}
			if opens.Load() >= 2 {
				return liveResponse(liveBiliFixture(0, "end")), nil
			}
			return liveResponse(liveBiliFixture(1, "fresh")), nil
		case "stream.bilivideo.com":
			if opens.Add(1) == 1 {
				return liveResponse(string(full[:400])), nil
			}
			return liveResponse(string(full)), nil
		}
		return nil, io.EOF
	})
	last := captureFixture(t, p, liveOptions{Link: 1, Quality: "best", Segment: 60}, rt)
	checkRecoveredSegment(t, p, last)
}

func TestLiveSwitchesAfterEmptyRoute(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := liveFixtureFLV(t, p)
	var headOnly, backup atomic.Int32
	rt := liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "live.douyin.com":
			if headOnly.Load() > 1 || backup.Load() > 0 {
				return liveResponse(livePage("321", 4, "{}")), nil
			}
			return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/hd.flv","SD1":"https://pull.douyincdn.com/sd.flv"}}`)), nil
		case "pull.douyincdn.com":
			if r.URL.Path == "/sd.flv" {
				backup.Add(1)
				return liveResponse(string(full)), nil
			}
			headOnly.Add(1)
			return liveResponse(string(full[:400])), nil
		}
		return nil, io.EOF
	})
	last := captureFixture(t, p, liveOptions{Link: 2, Quality: "best", Segment: 60}, rt)
	checkRecoveredSegment(t, p, last)
	if backup.Load() != 1 || headOnly.Load() != 1 {
		t.Errorf("did not switch after exhausting the top quality, primary=%d alternate=%d", headOnly.Load(), backup.Load())
	}
}

func TestLiveAutomaticQualityOnDeliveryFailure(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := liveFixtureFLV(t, p)
	for _, tc := range []struct {
		name, quality string
		status        int // zero when the first grade vanished before capture
		wantBackup    bool
	}{
		{"automatic", "best", 302, true},
		{"unsupported response", "best", 200, true},
		{"fixed", "hd", 302, false},
		{"login", "best", 403, false},
		{"rate limited", "best", 429, false},
		{"best refreshes removed grade", "best", 0, true},
		{"fixed rejects removed grade", "hd", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := parallelFixture(t)
			p.bin = os.Getenv("VB_BIN")
			var backup atomic.Int32
			rt := liveTransportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "live.douyin.com":
					if backup.Load() > 0 {
						return liveResponse(livePage("321", 4, "{}")), nil
					}
					if tc.status == 0 {
						return liveResponse(livePage("321", 2, `{"flv_pull_url":{"SD1":"https://pull.douyincdn.com/sd.flv"}}`)), nil
					}
					return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/hd.flv","SD1":"https://pull.douyincdn.com/sd.flv"}}`)), nil
				case "pull.douyincdn.com":
					if r.URL.Path == "/sd.flv" {
						backup.Add(1)
						return liveResponse(string(full)), nil
					}
					res := liveResponse("not a supported stream")
					res.StatusCode = tc.status
					res.Header.Set("Location", "https://unavailable.invalid/video")
					return res, nil
				}
				t.Error("unexpected host")
				return nil, io.EOF
			})
			last := captureFixture(t, p, liveOptions{Link: 2, Quality: tc.quality, Segment: 60}, rt)
			if tc.wantBackup {
				checkRecoveredSegment(t, p, last)
				if backup.Load() != 1 || !strings.Contains(last.Quality, "高清") {
					t.Errorf("backup=%d selected=%q", backup.Load(), last.Quality)
				}
			} else if backup.Load() != 0 || last.Phase != "failed" || last.Completed > 0 {
				t.Errorf("changed an explicit choice or access result: backup=%d, phase=%s", backup.Load(), last.Phase)
			} else if tc.status == 0 && last.Message != liveSourceMessage("quality") {
				t.Error("missing grade must prompt a fresh selection")
			}
		})
	}
}

func TestBiliFallbackStopsOnRoomStateChange(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	base := liveBiliFixture(1, "sample")
	for _, tc := range []struct{ problem, body string }{
		{"verify", `{"code":-352}`},
		{"denied", strings.Replace(base, `"live_status"`, `"is_locked":true,"live_status"`, 1)},
		{"changed", strings.Replace(base, "123456", "123457", 1)},
		{"offline", liveBiliFixture(0, "end")},
	} {
		t.Run(tc.problem, func(t *testing.T) {
			var mediaRequests int
			http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.live.bilibili.com" {
					mediaRequests++
					return liveResponse("not a stream"), nil
				}
				if r.URL.Query().Get("qn") == "150" {
					return liveResponse(strings.Replace(base, `"current_qn":250`, `"current_qn":150`, 1)), nil
				}
				return liveResponse(tc.body), nil
			})
			c := liveCapture{room: liveRoom{liveBili, "321"}, opts: liveOptions{Quality: "best"}}
			info := liveInfo{liveRoom: c.room, mid: "0", session: "123456",
				otherQualities: []liveQuality{{"150", "高清"}, {"80", "流畅"}}}
			info.add("250", "超清", "https://primary.bilivideo.com/live.flv")
			_, _, status := c.connect(t.Context(), info, 0)
			if status != tc.problem || mediaRequests != 1 {
				t.Fatalf("room=%s got=%s media requests=%d", tc.problem, status, mediaRequests)
			}
		})
	}
}

func TestBiliAutomaticQualityChecksSession(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := liveFixtureFLV(t, p)
	for _, changed := range []bool{false, true} {
		p, _ := parallelFixture(t)
		p.bin = os.Getenv("VB_BIN")
		var backup atomic.Int32
		rt := liveTransportFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "api.live.bilibili.com":
				if backup.Load() > 0 {
					return liveResponse(liveBiliFixture(0, "end")), nil
				}
				body := liveBiliFixture(1, "example")
				if r.URL.Query().Get("qn") == "150" {
					body = strings.NewReplacer(`"current_qn":250`, `"current_qn":150`, "stream.bilivideo.com", "backup.bilivideo.com").Replace(body)
					if changed {
						body = strings.Replace(body, "123456", "123457", 1)
					}
				}
				return liveResponse(body), nil
			case "stream.bilivideo.com":
				return liveResponse("temporary non-media response"), nil
			case "backup.bilivideo.com":
				backup.Add(1)
				return liveResponse(string(full)), nil
			}
			return nil, io.EOF
		})
		last := captureFixture(t, p, liveOptions{Link: 1, Quality: "best", Segment: 60}, rt)
		if changed {
			if backup.Load() > 0 || last.Completed != 0 || last.Phase != "failed" {
				t.Fatal("used an alternate stream from another broadcast")
			}
			continue
		}
		checkRecoveredSegment(t, p, last)
		if backup.Load() != 1 || !strings.Contains(last.Quality, "高清") {
			t.Errorf("backup=%d quality=%q", backup.Load(), last.Quality)
		}
	}
}
