package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDouyinLiveGuardrails(t *testing.T) {
	now := time.Now()
	for _, o := range []liveOptions{
		{Link: 1, Segment: 60}, {Link: 1, Quality: "best", Segment: 0}, {Link: 1, Quality: "best", Segment: 3601},
		{Link: 1, Quality: "best", Segment: 600, StopAfter: -1}, {Link: 1, Quality: "best", Segment: 600, StopAfter: 86401},
		{Link: 1, Quality: "best", Segment: 600, StopAt: now.UnixMilli()},
		{Link: 1, Quality: "best", Segment: 600, StopAt: now.Add(26 * time.Hour).UnixMilli()},
		{Link: 1, Quality: "best", Segment: 600, StopAfter: 30, StopAt: now.Add(time.Hour).UnixMilli()},
	} {
		if o.valid(now) {
			t.Fatal("invalid live options", o)
		}
	}
	for _, o := range []liveOptions{
		{Link: 2, Quality: "best", Segment: 2, StopAt: now.Add(24 * time.Hour).UnixMilli()},
		{Link: 1, Quality: "250", Segment: 3600, StopAfter: 86400},
	} {
		if !o.valid(now) {
			t.Fatal("valid option rejected")
		}
	}
	p, _ := parallelFixture(t)
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	pick := m.choose(c.id, 1, p.root)
	for _, r := range []request{
		{ID: "stale", Rooms: []liveOptions{{Link: 1, Quality: "best", Segment: 60}}},
		{ID: c.id, Rooms: []liveOptions{{Link: 3, Quality: "best", Segment: 60}}},
		{ID: c.id, Rooms: []liveOptions{{Link: 1, Quality: "missing", Segment: 60}}},
		{ID: c.id, Rooms: []liveOptions{{Link: 2, Quality: "best", Segment: 60, Ticket: pick.Ticket}}},
	} {
		var last view
		m.start(t.Context(), p, p.root, r, func(v view) { last = v })
		if last.Status != "liveBatch" || last.Failed != 1 || len(m.jobs) != 0 {
			t.Fatal("started an invalid job")
		}
	}
	if _, err := os.Stat(p.root); !os.IsNotExist(err) {
		t.Fatal("created folder without starting")
	}
}
func TestDouyinLiveTerminalStates(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	// A result cannot authorize a different session even in the same room.
	for _, body := range []string{livePage("321", 4, "{}"), livePage("322", 2, "{}"), "安全验证", strings.ReplaceAll(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://foo.douyincdn.com/a.flv"}}`), "9876543210123456789", "1100")} {
		http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "live.douyin.com" {
				t.Error("media request after room changed")
			}
			return liveResponse(body), nil
		})
		p, _ := parallelFixture(t)
		c := liveCatalogFixture()
		m := liveManager{catalog: &c}
		m.start(t.Context(), p, p.root, request{ID: c.id, Rooms: []liveOptions{{Link: 2, Segment: 60, Quality: "best"}}}, func(v view) {})
		select {
		case v := <-m.updates:
			m.receive(v, func(view) {})
			if v.Phase != "failed" || v.Completed != 0 || len(m.jobs) > 0 {
				t.Fatal("invalid final state", v.Phase)
			}
			if m.row(c.id, 2) != nil || c.rows[1].item.Message == "" {
				t.Error("the original search result still allows a stale broadcast")
			}
		case <-time.After(5 * time.Second):
			m.close()
			t.Fatal("timeout")
		}
		m.close()
		if entries, _ := p.history().read(); len(entries) > 0 {
			t.Fatal("empty live entry")
		}
	}
}
func TestDouyinLiveChunkBoundaries(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, header := range []string{"", "FLV", "HTML<html>", "FLV\x01\x04\x00\x00\x00\x09", "FLV\x01\x05\x00\x00\x00\x09"} {
		http.DefaultTransport = liveTransportFunc(func(*http.Request) (*http.Response, error) { return liveResponse(header), nil })
		src, _ := openLiveInput(t.Context(), liveRoom{liveDouyin, "321"}, []string{"https://foo.douyincdn.com/x.flv"})
		if (src != nil) != (len(header) > 8 && header[4] == 5) {
			t.Fatal("header guard")
		}
		if src != nil {
			b, _ := io.ReadAll(src.reader)
			src.close()
			if string(b) != header {
				t.Fatal("header consumed")
			}
		}
	}
}

func TestLiveInputStopsOnPlatformRestrictions(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, code := range []int{401, 403, 412, 429} {
		calls := 0
		http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			res := liveResponse("")
			res.StatusCode = code
			return res, nil
		})
		src, problem := openLiveInput(t.Context(), liveRoom{liveDouyin, "321"}, []string{"https://a.douyincdn.com/x.flv", "https://b.douyincdn.com/x.flv"})
		if src != nil || problem != "verify" || calls != 1 {
			t.Errorf("HTTP %d: status=%q, attempts=%d", code, problem, calls)
		}
	}
}

func TestLiveRefreshKeepsDisplayFieldsBounded(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	flv := liveFixtureFLV(t, p)
	opened := false
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "live.douyin.com" {
			if opened {
				return liveResponse(livePage("321", 4, "{}")), nil
			}
			page := livePage("321", 2, `{"flv_pull_url":{"HD1":"https://a.douyincdn.com/x.flv"}}`)
			return liveResponse(strings.NewReplacer("灯光秀", strings.Repeat("标题", 900), "主播", "甲\u200b乙").Replace(page)), nil
		}
		opened = true
		return liveResponse(string(flv)), nil
	})
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	m.start(t.Context(), p, p.root, request{ID: c.id, Rooms: []liveOptions{{Link: 2, Segment: 60, Quality: "best"}}}, func(view) {})
	bad := false
	timer := time.After(10 * time.Second)
	for len(m.jobs) != 0 {
		select {
		case v := <-m.updates:
			m.receive(v, func(s view) {
				if len([]rune(s.Title)) > 120 || strings.Contains(s.Author, "\u200b") {
					bad = true
				}
			})
		case <-timer:
			t.Fatal("recording did not stop")
		}
	}
	entries, err := p.history().read()
	if bad || err != nil || len(entries) != 1 || len([]rune(entries[0].Details.Title)) > 150 {
		t.Fatalf("refreshed fields not suitable for progress or history: bounded=%t entries=%d error=%v", !bad, len(entries), err)
	}
}
func TestLiveRedirectOnlyTrustedCDNs(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, target := range []string{"https://127.0.0.1/out", "file:///c:/not-media", "https://bad.com/", "https://user@cdn.douyincdn.com/a", "https://secure.douyincdn.com:1234/a.flv", "https://cdn.bilivideo.com/out.flv"} {
		http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "foo.douyincdn.com" {
				t.Fatal("followed untrusted URL")
			}
			res := liveResponse("")
			res.StatusCode = 302
			res.Header.Set("Location", target)
			return res, nil
		})
		if src, _ := openLiveInput(t.Context(), liveRoom{liveDouyin, "321"}, []string{"https://foo.douyincdn.com/x.flv"}); src != nil {
			src.close()
			t.Fatal("bad redirect")
		}
	}
}
func TestDouyinLiveTimerAndDisconnect(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, manual := range []bool{true, false} {
		p, _ := parallelFixture(t)
		c := liveCatalogFixture()
		m := liveManager{catalog: &c}
		started := make(chan struct{})
		http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
			close(started)
			<-r.Context().Done()
			return nil, context.Canceled
		})
		id := ""
		m.start(t.Context(), p, p.root, request{ID: c.id, Rooms: []liveOptions{{Link: 1, Quality: "best", Segment: 60, StopAt: time.Now().Add(550 * time.Millisecond).UnixMilli()}}}, func(v view) {
			if v.Status == "live" {
				id = v.ID
			}
		})
		<-started
		if manual {
			m.requestStop(id)
		}
		select {
		case v := <-m.updates:
			if v.Phase != "done" || strings.Contains(v.Message, "手动") != manual || v.Completed != 0 {
				t.Fatal("stop did not cancel lookup", v.Message)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("stop timeout")
		}
		m.close()
	}
}
