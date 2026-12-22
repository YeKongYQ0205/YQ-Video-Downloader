package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFollowCaptureUsesOwnRoomAndCurrentSession(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	flv := liveFixtureFLV(t, p)
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var opened atomic.Int32
	var changeGrade atomic.Bool
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.live.bilibili.com" {
			if r.URL.Path == "/room/v1/Room/get_info" {
				return liveResponse(`{"code":0,"data":{"room_id":321,"title":"演示"}}`), nil
			}
			on := 1
			if opened.Load() > 0 {
				if changeGrade.Load() {
					page := strings.Replace(liveBiliFixture(1, "private-param"), `"room_id":321`, `"room_id":321,"uid":42`, 1)
					return liveResponse(strings.Replace(page, `"current_qn":250`, `"current_qn":150`, 1)), nil
				}
				on = 0
			}
			return liveResponse(strings.Replace(liveBiliFixture(on, "private-param"), `"room_id":321`, `"room_id":321,"uid":42`, 1)), nil
		}
		if r.URL.Host == "stream.bilivideo.com" {
			opened.Add(1)
			return liveResponse(string(flv)), nil
		}
		return nil, io.EOF
	})
	c := liveCatalogFixture()
	c.id = "unrelated"
	live := liveManager{catalog: &c}
	defer live.close()
	user := followPerson{Mid: "42", Name: "演示主播", Face: "https://i0.hdslb.com/avatar.jpg"}
	room := followRoom{Room: "321", Start: 123456, State: "online", Title: "测试画面", Cover: "https://i1.hdslb.com/cover.jpg"}
	settings := followOptions{Quality: "10000", Segment: 60, Folder: p.root, priority: defaultFollowSettings().Priority}
	var last view
	send := func(v view) {
		last = v
		data, _ := json.Marshal(v)
		var rendered struct{ Avatar, Thumbnail, Author, Title string }
		if json.Unmarshal(data, &rendered) != nil || rendered.Avatar != user.Face || rendered.Thumbnail != room.Cover || rendered.Author != user.Name || rendered.Title == "" {
			t.Errorf("missing live card identity in phase %s", v.Phase)
		}
		if strings.Contains(string(data), "private-param") {
			t.Fatal("leaked private playback data")
		}
	}
	start := func() {
		if err := live.startFollow(t.Context(), p, "9", user, room, settings, send); err != "" || last.Status != "live" || last.Phase != "starting" {
			t.Fatal("did not launch direct follow capture", err)
		}
		if err := live.startFollow(t.Context(), p, "9", user, room, settings, send); err == "" {
			t.Fatal("duplicate room started")
		}
		for len(live.jobs) > 0 {
			select {
			case v := <-live.updates:
				live.receive(v, send)
			case <-time.After(15 * time.Second):
				t.Fatal("capture timed out")
			}
		}
	}
	user.Mid = "41"
	start()
	if opened.Load() != 0 || last.Phase != "failed" {
		t.Fatal("wrong owner recorded")
	}
	user.Mid = "42"
	room.Start = 123455
	start()
	if opened.Load() != 0 || last.Phase != "failed" {
		t.Fatal("wrong broadcast recorded")
	}
	room.Start = 123456
	settings.priority = legacyFollowPriority("400", "strict")
	start()
	if opened.Load() != 0 || last.Phase != "failed" || last.LiveState != "quality" || !strings.Contains(last.Message, "跳过") {
		t.Fatal("opened disabled grade", last)
	}
	settings.priority = defaultFollowSettings().Priority
	start()
	if opened.Load() != 1 || last.Phase != "done" || last.Completed == 0 || last.Quality != "超清（首选不可用）" || last.Author != "演示主播" {
		t.Fatalf("invalid recording result %+v", last)
	}
	if c.id != "unrelated" || c.rows[0].item.LiveState != "online" || last.Link != 0 {
		t.Fatal("front search was touched")
	}
	entries, err := p.history().read()
	if err != nil || len(entries) != 1 || entries[0].Details.Author != "演示主播" {
		t.Fatal("recording not saved to history", err)
	}
	files, err := filepath.Glob(filepath.Join(last.Folder, "*.mkv"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing saved file")
	}
	// Start with exactly one enabled grade. It disappears before the next
	// lookup for the same broadcast. The first file must remain usable.
	opened.Store(0)
	changeGrade.Store(true)
	settings.Quality = ""
	settings.priority = legacyFollowPriority("250", "strict")
	start()
	if opened.Load() != 1 || last.LiveState != "quality" || last.Completed != 1 ||
		!strings.Contains(last.Message, "重连") || !strings.Contains(last.Message, "已保留 1 段") {
		t.Fatalf("reconnect lost the completed segment or used a disabled grade: %+v", last)
	}
	files, err = filepath.Glob(filepath.Join(last.Folder, "*.mkv"))
	if err != nil || len(files) != 1 {
		t.Fatal("first file missing after reconnect")
	}
}
