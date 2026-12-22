package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// All recordings in the default suite use locally generated pictures and silence.
func liveFixtureFLV(t *testing.T, p locations) []byte {
	t.Helper()
	if p.bin == "" {
		t.Skip("VB_BIN is required to check live muxing")
	}
	cmd := dyTool(t.Context(), p, "ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=15", "-f", "lavfi", "-i", "anullsrc=channel_layout=stereo:sample_rate=44100", "-t", "6", "-vcodec", "libopenh264", "-b:v", "550k", "-g", "15", "-acodec", "aac", "-f", "flv", "pipe:1")
	out, err := cmd.Output()
	if err != nil || !bytes.HasPrefix(out, []byte("FLV")) {
		t.Fatal("fixture creation failed", err)
	}
	return out
}

func TestLiveRecoversBeforeFirstFrame(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	flv := liveFixtureFLV(t, p)
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var primary, backup atomic.Int32
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.live.bilibili.com":
			on := 1
			if backup.Load() > 0 || primary.Load() >= 2 {
				on = 0
			}
			reply := strings.Replace(liveBiliFixture(on, "fixture"), `"url_info":[`, `"url_info":[{"host":"https://primary.bilivideo.com"},`, 1)
			return liveResponse(reply), nil
		case "primary.bilivideo.com":
			primary.Add(1)
			return liveResponse(string(flv[:400])), nil // 只收到元数据和部分首帧便中断
		case "stream.bilivideo.com":
			backup.Add(1)
			return liveResponse(string(flv)), nil
		}
		return nil, io.EOF
	})
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	m.start(t.Context(), p, p.root, request{ID: c.id, Rooms: []liveOptions{{Link: 1, Quality: "best", Segment: 60}}}, func(view) {})
	var last view
	timer := time.After(12 * time.Second)
	for len(m.jobs) > 0 {
		select {
		case v := <-m.updates:
			m.receive(v, func(s view) { last = s })
		case <-timer:
			t.Fatal("reconnect timed out")
		}
	}
	entries, err := p.history().read()
	if err != nil || primary.Load() != 1 || backup.Load() != 1 || last.Phase != "done" || last.Completed != 1 || len(entries) != 1 {
		t.Fatalf("interrupted first connection did not recover, primary=%d backup=%d saved=%d phase=%s %s", primary.Load(), backup.Load(), len(entries), last.Phase, last.Message)
	}
}

func TestLiveTimedStopDoesNotReplayBufferedFrames(t *testing.T) {
	for _, mode := range []string{"duration", "clock", "manual"} {
		t.Run(mode, func(t *testing.T) { checkLiveBufferedStop(t, mode) })
	}
}

func checkLiveBufferedStop(t *testing.T, mode string) {
	t.Helper()
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	flv := liveFixtureFLV(t, p)
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var opens atomic.Int32
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.live.bilibili.com" {
			return liveResponse(liveBiliFixture(1, "fixture")), nil
		}
		if r.URL.Host == "stream.bilivideo.com" {
			opens.Add(1)
			return liveResponse(string(flv)), nil
		}
		return nil, io.EOF
	})
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	started := time.Now()
	opt := liveOptions{Link: 1, Quality: "best", Segment: 60, StopAfter: 3}
	if mode == "clock" {
		opt.StopAfter, opt.StopAt = 0, started.Add(3*time.Second).UnixMilli()
	}
	m.start(t.Context(), p, p.root, request{ID: c.id, Rooms: []liveOptions{opt}}, func(view) {})
	var last view
	timer := time.After(12 * time.Second)
	for len(m.jobs) > 0 {
		select {
		case v := <-m.updates:
			m.receive(v, func(s view) { last = s })
			if mode == "manual" && v.Phase == "recording" && v.Completed == 1 {
				m.requestStop(v.ID)
			}
		case <-timer:
			t.Fatal("timed stop did not complete")
		}
	}
	entries, err := p.history().read()
	reason := "已到停止时间"
	if mode == "manual" {
		reason = "已手动停止"
	}
	if err != nil || opens.Load() != 1 || last.Phase != "done" || last.Completed != 1 || len(entries) != 1 || !strings.Contains(last.Message, reason) {
		t.Fatalf("reopened a recording after reaching its media limit, opens=%d receipts=%d phase=%s %s", opens.Load(), len(entries), last.Phase, last.Message)
	}
	if last.StopAt == 0 || mode == "duration" && time.Since(started) < 3*time.Second ||
		mode == "clock" && (last.StopAt != opt.StopAt || time.Now().UnixMilli() < opt.StopAt) {
		t.Fatal("buffered frames ended the recording before its deadline")
	}
}

func liveCatalogFixture() videoCatalog {
	var c videoCatalog
	c.id = "test-catalog"
	c.phase = "results"
	for i, host := range []string{"bilibili", "抖音"} {
		url := "https://live.bilibili.com/321"
		if i == 1 {
			url = dyLiveBase + "321"
		}
		session := "123456"
		if i == 1 {
			session = "9876543210123456789"
		}
		c.rows = append(c.rows, candidate{target: videoTarget{url: url}, item: itemView{Link: i + 1, Status: "live", LiveState: "online", liveSession: session, Title: "本地直播", LiveID: "321", Source: host, LiveQualities: []liveQuality{{"250", "超清"}}}})
	}
	return c
}
func TestLiveRouteFailureKeepsAlternativeQuality(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "live.douyin.com":
			return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://pull-q5.douyincdn.com/third/stream-test_hd.flv","SD1":"https://pull-q5.douyincdn.com/third/stream-test_sd.flv"}}`)), nil
		case "pull-q5.douyincdn.com":
			res := liveResponse("")
			res.StatusCode = 302
			res.Header.Set("Location", "https://unknown.invalid"+r.URL.Path)
			return res, nil
		default:
			t.Error("followed an untrusted redirect")
			return nil, io.EOF
		}
	})
	p, _ := parallelFixture(t)
	c := liveCatalogFixture()
	c.rows[1].item.LiveQualities = []liveQuality{{"HD1", "高清"}, {"SD1", "标清"}}
	m := liveManager{catalog: &c}
	defer m.close()
	m.start(t.Context(), p, p.root, request{ID: c.id, Rooms: []liveOptions{{Link: 2, Quality: "best", Segment: 60}}}, func(view) {})
	select {
	case v := <-m.updates:
		m.receive(v, func(view) {})
		row := m.row(c.id, 2)
		if v.Phase != "failed" || !strings.Contains(v.Message, "线路") || row == nil || len(row.LiveQualities) != 2 {
			t.Errorf("route failure should leave other qualities selectable, got %q: %s", v.Phase, v.Message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no route failure reported")
	}
}

func TestBatchLiveDirectStartAndDuplicate(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	p, _ := parallelFixture(t)
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	var req request
	if json.Unmarshal([]byte(`{"id":"test-catalog","rooms":[{"link":1,"quality":"best","segment":60},{"link":2,"quality":"best","segment":120}]}`), &req) != nil {
		t.Fatal("input")
	}
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, io.EOF })
	var jobs []string
	send := func(v view) {
		if v.Status == "live" && v.Phase == "starting" {
			jobs = append(jobs, v.ID)
		}
	}
	m.start(t.Context(), p, p.root, req, send)
	if len(jobs) != 2 || jobs[0] == jobs[1] {
		t.Fatalf("expected one unique job per platform, got %v", jobs)
	}
	m.start(t.Context(), p, p.root, req, send)
	if len(jobs) != 2 {
		t.Fatal("duplicate room started twice")
	}
}
func liveFixtureTransport(flv []byte, stopped *atomic.Bool, opens *atomic.Int32) http.RoundTripper {
	return liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		status := !stopped.Load()
		switch r.URL.Host {
		case "api.live.bilibili.com":
			if r.URL.Path == "/room/v1/Room/get_info" {
				return liveResponse(`{"code":0,"data":{"room_id":321,"title":"本地录像"}}`), nil
			}
			if !status {
				return liveResponse(liveBiliFixture(0, "stop")), nil
			}
			return liveResponse(liveBiliFixture(1, "mediaSecret")), nil
		case "live.douyin.com":
			if !status {
				return liveResponse(livePage("321", 4, "{}")), nil
			}
			return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/live/abc.flv?token=mediaSecret"}}`)), nil
		case "stream.bilivideo.com", "pull.douyincdn.com":
			if r.Header.Get("Referer") == "" {
				return nil, fmt.Errorf("missing referer")
			}
			opens.Add(1)
			rd, wr := io.Pipe()
			go func() {
				defer wr.Close()
				for off := 0; off < len(flv); off += 8192 {
					if _, err := wr.Write(flv[off:min(off+8192, len(flv))]); err != nil {
						return
					}
					select {
					case <-r.Context().Done():
						return
					case <-time.After(30 * time.Millisecond):
					}
				}
				select {
				case <-r.Context().Done():
				case <-time.After(4 * time.Second):
					stopped.Store(true)
				}
			}()
			res := liveResponse("")
			res.Body = rd
			return res, nil
		}
		return nil, fmt.Errorf("unexpected request")
	})
}
func TestParallelLiveWritesAndStopsIndependently(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	flv := liveFixtureFLV(t, p)
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var ended atomic.Bool
	var opens atomic.Int32
	http.DefaultTransport = liveFixtureTransport(flv, &ended, &opens)
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	var req request
	_ = json.Unmarshal([]byte(`{"id":"test-catalog","rooms":[{"link":1,"quality":"best","segment":2},{"link":2,"quality":"best","segment":3}]}`), &req)
	jobs := map[string]view{}
	accept := func(v view) {
		raw, _ := json.Marshal(v)
		if bytes.Contains(raw, []byte("mediaSecret")) {
			t.Fatal("playback URL in IPC")
		}
		if v.Status == "live" {
			jobs[v.ID] = v
		}
	}
	m.start(t.Context(), p, p.root, req, accept)
	if len(jobs) != 2 {
		t.Fatal("batch did not start both streams")
	}
	manual := false
	timer := time.After(20 * time.Second)
	for {
		select {
		case <-timer:
			t.Fatal("direct live timeout")
		case v := <-m.updates:
			m.receive(v, accept)
			if v.Phase == "failed" {
				t.Fatal(v.Message)
			}
			if v.Phase == "recording" && v.Segment == 2 && v.Completed >= 1 && !manual {
				m.requestStop(v.ID)
				manual = true
			}
		}
		done := 0
		for _, v := range jobs {
			if v.Phase == "done" {
				done++
			}
		}
		if done == 2 {
			break
		}
	}
	if !manual || opens.Load() != 2 {
		t.Error("an interrupted job disturbed another one", manual, opens.Load())
	}
	history, err := p.history().read()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, e := range history {
		if e.Mode != "live" || e.File.Hash == "" || e.File.Height != 180 || e.File.Audio == "" || !strings.HasSuffix(e.Details.Page, "/321") || e.Details.workID() != "321" || !strings.Contains(e.File.Name, e.Details.Platform) {
			t.Errorf("invalid history for %s", e.Details.Platform)
		}
		counts[e.Details.Platform]++
		path := filepath.Join(e.Root, e.ID, e.File.Name)
		if output, err := dyTool(t.Context(), p, "ffmpeg", "-v", "error", "-xerror", "-i", path, "-map", "0:v", "-map", "0:a", "-f", "null", "-").CombinedOutput(); err != nil {
			t.Errorf("unplayable segment %s, %d bytes, error %v %s", e.File.Name, e.File.Size, err, output)
		}
	}
	if counts["bilibili"] < 2 || counts["抖音"] != 2 {
		t.Error("segment counts", counts)
	}
}
