package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

func TestCatalogPreviewAndSelection(t *testing.T) {
	const source = "https://host.test/videos?page=4"
	first, ok := metadataRow("{\"url\":\"https://host.test/watch?v=3\",\"_type\":\"url\",\"title\":\"红叶\",\"playlist_index\":1,\"duration\":125}\t\"https://img.test/poster.jpg\"", videoTarget{url: source}, true)
	if !ok || first.item.Duration != "02:05" || first.item.Thumbnail != "https://img.test/poster.jpg" || first.target.url != "https://host.test/watch?v=3" || first.target.index != 0 {
		t.Fatal(first)
	}
	second, ok := metadataRow("{\"title\":\"街景\",\"playlist_index\":2,\"webpage_url\":\""+source+"\",\"url\":\"https://cdn.test/out.mp4?expires=123\"}", videoTarget{url: source}, true)
	if !ok || second.target.index != 2 || second.target.url != source {
		t.Fatal(second)
	}
	third, ok := metadataRow("{\"title\":\"海岸\",\"url\":\"https://cdn.test/clip.mp4\",\"ext\":\"mp4\",\"filesize\":900}", videoTarget{url: "https://host.test/three"}, true)
	if !ok || third.item.Size != 900 {
		t.Fatal(third)
	}
	c := videoCatalog{id: "one", phase: "searching", total: 2, groups: make([]inspection, 2)}
	send := func(v view) {}
	c.receive(inspectionUpdate{1, inspection{rows: []candidate{first, third}}}, send)
	c.receive(inspectionUpdate{0, inspection{rows: []candidate{first, second}}}, send)
	if len(c.rows) != 3 || c.rows[1].item.Link != 2 || c.rows[1].item.Title != "街景" || c.phase != "results" {
		t.Fatalf("unstable ordering or deduplication: %+v", c.rows)
	}
	for _, req := range []request{{ID: "one"}, {ID: "other", Selected: []int{1}}, {ID: "one", Selected: []int{1, 1}}, {ID: "one", Selected: []int{-1}}, {ID: "one", Selected: []int{4}}} {
		if _, ok := c.selection(req); ok {
			t.Error("invalid selection accepted", req)
		}
	}
	c.completed, c.phase, c.quality = 0, "resolving", "720"
	resolved, ok := metadataRow("{\"title\":\"街景\",\"playlist_index\":2,\"height\":720,\"duration_string\":\"1:10\",\"filesize_approx\":200000,\"protocol\":\"m3u8_native\"}", second.target, false)
	if !ok {
		t.Fatal("indexed entry not resolved")
	}
	c.receive(inspectionUpdate{1, inspection{rows: []candidate{resolved}}}, send)
	c.receive(inspectionUpdate{0, inspection{warning: resolveWarning}}, send)
	c.receive(inspectionUpdate{2, inspection{rows: []candidate{third}}}, send)
	if c.phase != "resolved" || c.rows[0].item.Status != "error" || c.rows[1].item.Height != 720 || c.rows[1].item.Format != "M3U8" || !c.rows[1].item.Estimated {
		t.Fatal("resolution lost a field or updated the wrong row")
	}
	selected, ok := c.selection(request{ID: "one", Selected: []int{3, 2}})
	if !ok || !selected.Expanded || !slices.Equal(selected.URLs, []string{source, third.target.url}) || !slices.Equal(selected.Selection, []int{2, 0}) {
		t.Fatal("selected queue changed", selected)
	}
	p, _ := parallelFixture(t)
	if os.MkdirAll(p.work, 0700) != nil || p.save(selected) != nil {
		t.Fatal("save failed")
	}
	recovered, err := p.load()
	if err != nil || !slices.Equal(recovered.Selection, selected.Selection) {
		t.Fatal("lost selection across resume", err)
	}
	if args := strings.Join(downloadArgs(p, recovered, 0), " "); !strings.Contains(args, "--yes-playlist --playlist-items 2") {
		t.Error("playlist not restricted to selected index")
	}
	if args := strings.Join(downloadArgs(p, recovered, 1), " "); !strings.Contains(args, "--no-playlist --playlist-items 1") {
		t.Error("single video could expand again")
	}
	recovered.Selection = []int{-2, 1}
	if recovered.validSelection() {
		t.Error("bad checkpoint accepted")
	}
}

// Only the completed catalog may introduce a shared heading. Streaming chunks,
// mixed works and repeated episode links must not attach a poster to each row.
func TestCatalogCollection(t *testing.T) {
	var season biliSeason
	if err := json.Unmarshal([]byte(`{"result":{"title":"海岸线","cover":"//i0.hdslb.com/show.jpg?cache=1",
		"evaluate":"潮起\n潮落","episodes":[{"id":701,"title":"1","cover":"//i0.hdslb.com/one.jpg"},
		{"id":702,"title":"2","long_title":"灯塔"}]}}`), &season); err != nil {
		t.Fatal(err)
	}
	read := func(groups ...inspection) map[string]string {
		t.Helper()
		c := videoCatalog{id: "show", phase: "searching", total: len(groups), groups: make([]inspection, len(groups))}
		var info map[string]string
		for i := len(groups) - 1; i >= 0; i-- {
			c.receive(inspectionUpdate{i, groups[i]}, func(v view) {
				data, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var packet struct {
					Collection map[string]string
				}
				if err := json.Unmarshal(data, &packet); err != nil {
					t.Fatal(err)
				}
				if v.Phase != "results" {
					if packet.Collection != nil || strings.Contains(string(data), "show.jpg") {
						t.Fatal("collection repeated during streaming")
					}
					return
				}
				info = packet.Collection
			})
		}
		return info
	}
	all := season.list(0)
	info := read(all, season.list(702))
	if info["kind"] != "season" || info["title"] != "海岸线" || info["intro"] != "潮起 潮落" ||
		info["thumbnail"] != "https://i0.hdslb.com/show.jpg" || all.rows[0].item.Thumbnail != "https://i0.hdslb.com/one.jpg" {
		t.Errorf("wrong series summary or episode art: %v", info)
	}
	season.Result.Episodes[0].ID = 801
	season.Result.Cover = "https://not-a-cover.test/invalid.jpg"
	if read(all, season.list(0)) != nil || read(all, inspection{rows: []candidate{{target: videoTarget{url: "https://other.test"}}}}) != nil {
		t.Error("unrelated results inherited a series")
	}
	if other := read(season.list(0)); other["title"] != "海岸线" || other["thumbnail"] != "" {
		t.Error("invalid poster should not remove the title")
	}
	var parts biliVideo
	if err := json.Unmarshal([]byte(`{"data":{"title":"旅途","bvid":"BV1GJ411x7h7","desc":"两段旅程",
		"pages":[{"page":1,"cid":91,"part":"开场"},{"page":2,"cid":92,"part":"正文"}]}}`), &parts); err != nil {
		t.Fatal(err)
	}
	if info := read(parts.list(1), parts.list(2)); info["kind"] != "parts" || info["title"] != "旅途" || info["intro"] != "两段旅程" {
		t.Errorf("parts of one work should share a header: %v", info)
	}
	list := inspection{rows: []candidate{
		{target: videoTarget{url: "https://example.test/a"}, item: itemView{Source: "example.test", Series: "旅途"}},
		{target: videoTarget{url: "https://example.test/b"}, item: itemView{Source: "example.test", Series: "旅途"}},
	}}
	if info := read(list); info["kind"] != "playlist" || info["title"] != "旅途" {
		t.Errorf("missing playlist summary: %v", info)
	}
	list.rows[1].item.Series = "另一部作品"
	if read(list) != nil {
		t.Fatal("different titles within the same source inherited the first playlist")
	}
}

func TestCatalogDouyinLiveShareAndRoom(t *testing.T) {
	const current = "9876543210123456789"
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch raw := r.URL.String(); raw {
		case dyReflowBase + "123", dyReflowBase + current:
			data, _ := json.Marshal([]any{1, fmt.Sprintf(`d:["$","$L",null,{"data":{"room":{"idStr":"%s","owner":{"webRid":"321"}}}}]`, strings.TrimPrefix(raw, dyReflowBase))})
			return liveResponse("<script>self.__rsc_f.push(" + string(data) + ")</script>"), nil
		case dyLiveBase + "321":
			return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/live.flv"}}`)), nil
		default:
			t.Fatal("unexpected request")
			return nil, context.Canceled
		}
	})
	read := func(raw, label string) inspection {
		t.Helper()
		g := inspect(t.Context(), locations{}, videoTarget{url: raw}, true, "")
		if len(g.rows) != 1 || g.rows[0].target.url != dyLiveBase+"321" {
			t.Fatalf("missing room for %s", label)
		}
		g.rows[0].item.Title = label // Distinguish which lookup supplied the final card.
		return g
	}
	stale := read(dyReflowBase+"123", "old")
	direct := read(dyLiveBase+"321", "direct")
	share := read(dyReflowBase+current, "share")
	for _, tc := range []struct {
		name   string
		groups []inspection
		want   string
	}{
		{"old then room", []inspection{stale, direct}, "direct"},
		{"room then old", []inspection{direct, stale}, "direct"},
		{"old only", []inspection{stale}, "old"},
		{"two old shares", []inspection{stale, stale}, "old"},
		{"two valid links", []inspection{share, direct}, "share"},
		{"two valid links reversed", []inspection{direct, share}, "direct"},
		{"old and current shares", []inspection{stale, share}, "share"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := videoCatalog{id: "live", phase: "searching", total: len(tc.groups), groups: make([]inspection, len(tc.groups))}
			for i := len(tc.groups) - 1; i >= 0; i-- {
				c.receive(inspectionUpdate{i, tc.groups[i]}, func(view) {})
			}
			if len(c.rows) != 1 || c.rows[0].item.Link != 1 || c.rows[0].item.Title != tc.want {
				t.Fatalf("wrong room count, order or source: %+v", c.rows)
			}
			m := liveManager{catalog: &c}
			row := m.row(c.id, 1)
			if tc.want == "old" {
				if row != nil || c.rows[0].item.LiveState != "changed" || len(c.rows[0].item.LiveQualities) != 0 {
					t.Fatal("stale share enabled a different broadcast")
				}
			} else if row == nil || row.liveSession != current || len(row.LiveQualities) != 1 || row.Message != "" {
				t.Fatal("current broadcast is not available for recording")
			}
		})
	}
	t.Run("other rooms and restrictions", func(t *testing.T) {
		card := func(platform, id, problem string) inspection {
			return liveInfo{liveRoom: liveRoom{platform, id}, problem: problem, session: current}.inspection()
		}
		c := videoCatalog{groups: []inspection{
			card(liveBili, "321", "changed"), stale, card(liveDouyin, "654", "denied"),
			direct, card(liveBili, "321", ""), card(liveDouyin, "654", ""),
		}}
		c.combine()
		if len(c.rows) != 3 || c.rows[0].item.Source != liveBili || c.rows[0].item.LiveState != "changed" ||
			c.rows[1].item.Link != 2 || c.rows[1].item.Title != "direct" || c.rows[2].item.LiveState != "denied" {
			t.Fatal("replacement changed row order, another platform, or an access restriction")
		}
	})
}

func TestCatalogLargeBatch(t *testing.T) {
	c := videoCatalog{id: "many", phase: "searching", total: 1, groups: make([]inspection, 1)}
	var rows []candidate
	for i := range maxExpandedLinks + 1 {
		rows = append(rows, candidate{videoTarget{url: fmt.Sprintf("https://host.test/video/%d", i)}, itemView{Title: strings.Repeat("文", 120), Thumbnail: "https://host.test/img?" + strings.Repeat("&", 2010)}})
	}
	count := 0
	c.receive(inspectionUpdate{0, inspection{rows: rows}}, func(v view) {
		data, _ := json.Marshal(v)
		if len(data) > maxFrame {
			t.Fatal("oversized frame", len(data))
		}
		count += len(v.Items)
	})
	if count != maxExpandedLinks || c.warning != limitWarning {
		t.Fatalf("unreported truncation, %d rows, %s", count, c.warning)
	}
	selected := make([]int, count)
	for i := range selected {
		selected[i] = i + 1
	}
	if b, ok := c.selection(request{ID: c.id, Selected: selected}); !ok || len(b.URLs) != count {
		t.Fatal("expanded list restricted to 50")
	}
}

func TestCatalogResolveSelection(t *testing.T) {
	var season biliSeason
	season.Result.Episodes = []biliEpisode{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	c, _ := episodeChoices(t, season.list(0))
	defer c.close()
	c.rows[0].item.Status = "preview"
	c.rows[2].item.Status, c.rows[2].item.Message = "error", resolveWarning
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	bridge := newBrowserBridge()
	ctx = usingBili(ctx, bridge.play)
	var last view
	send := func(v view) { last = v }
	for _, selected := range [][]int{nil, {2, 2}, {2, 0}, {2, 5}, {2, 1}} {
		req := request{Action: "resolve", ID: c.id, Selected: selected}
		var note string
		c.handle(ctx, locations{}, req, send, func(msg string) { note = msg })
		if note == "" || c.updates != nil || c.phase != "results" || last.Status != "" {
			t.Fatalf("invalid resolution started: %v", selected)
		}
	}
	run := func(action string, selected ...int) {
		t.Helper()
		req := request{Action: action, ID: c.id, Selected: selected, Quality: "720", Concurrency: 2}
		if !c.handle(ctx, locations{}, req, send, func(msg string) { t.Fatal(msg) }) {
			t.Fatal("unhandled", action)
		}
	}
	query := func() view {
		t.Helper()
		select {
		case v := <-bridge.requests:
			return v
		case <-ctx.Done():
			t.Fatal("missing playback request")
			return view{}
		}
	}
	finish := func(q view) {
		t.Helper()
		result := sampleBili(t)
		bridge.receive(request{ID: q.ID, Bili: &result})
		select {
		case update := <-c.updates:
			c.receive(update, send)
		case <-ctx.Done():
			t.Fatal("missing resolution update")
		}
	}
	run("resolve", 4, 2)
	if last.Phase != "resolving" || last.Total != 2 || last.Completed != 0 {
		t.Fatal("wrong resolution progress", last)
	}
	second, fourth := query(), query()
	if second.Bili.Ep == 4 {
		second, fourth = fourth, second
	}
	if second.Bili.Ep != 2 || fourth.Bili.Ep != 4 {
		t.Fatal("queried unselected episodes", second.Bili.Ep, fourth.Bili.Ep)
	}
	finish(fourth)
	if last.Completed != 1 || last.Total != 2 || len(last.Items) != 1 || last.Items[0].Link != 4 || last.Items[0].Height != 720 {
		t.Fatal("out-of-order result assigned to wrong row", last)
	}
	run("stopResolve")
	if last.Phase != "results" || c.updates != nil {
		t.Fatal("did not stop")
	}
	run("resolve", 2)
	if next := query(); next.Bili.Ep != 2 || next.ID == second.ID {
		t.Fatal("did not restart only the selected episode")
	} else {
		finish(next)
	}
	if last.Phase != "resolved" || last.Total != 1 || last.Completed != 1 || len(last.Items) != 1 || last.Items[0].Link != 2 {
		t.Fatal("wrong final resolution progress", last)
	}
	if c.rows[0].item.Status != "preview" || c.rows[2].item.Message != resolveWarning || c.rows[3].item.Height != 720 {
		t.Fatal("changed unselected episode status or quality")
	}
	if _, ok := c.selection(request{ID: c.id, Selected: []int{4}, Formats: map[int]int{4: 2}}); !ok {
		t.Fatal("previously resolved formats lost")
	}
}

func TestCatalogLocalDownloadOnlySelected(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN to test local search, resolution and selected download")
	}
	t.Setenv("NO_PROXY", "*")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p, _ := parallelFixture(t)
	p.bin = bin
	var first, second atomic.Int32
	clip := fastStartFixture(t, "320x180")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/list?page=4":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html><head><title>景色</title></head><body><video controls src='/first.mp4?part=1'></video><video controls src='/second.mp4?part=2'></video></body></html>")
		case "/first.mp4?part=1", "/second.mp4?part=2":
			w.Header().Set("Content-Type", "video/mp4")
			if r.Method == http.MethodHead {
				w.Header().Set("Content-Length", fmt.Sprint(len(clip)))
				return
			}
			if r.URL.Path == "/first.mp4" {
				first.Add(1)
			} else {
				second.Add(1)
			}
			http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(clip))
		default:
			t.Errorf("unexpected path %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	var c videoCatalog
	defer c.close()
	send := func(v view) {}
	run := func(req request) {
		t.Helper()
		if !c.handle(ctx, p, req, send, func(msg string) { t.Fatal(msg) }) {
			t.Fatal("unhandled", req.Action)
		}
		for c.updates != nil {
			select {
			case u := <-c.updates:
				c.receive(u, send)
			case <-ctx.Done():
				t.Fatal("inspection timed out")
			}
		}
	}
	run(request{Action: "search", URLs: []string{server.URL + "/list?page=4"}, Concurrency: 1})
	if len(c.rows) != 2 || c.rows[1].target.index != 2 {
		t.Fatalf("expected two indexed videos: %+v / %s", c.rows, c.warning)
	}
	run(request{Action: "resolve", ID: c.id, Selected: []int{1, 2}, Concurrency: 2, Quality: "720"})
	for _, row := range c.rows {
		if row.item.Status != "resolved" || row.item.Title == "" || row.item.Format != "MP4" || row.item.Size != int64(len(clip)) {
			t.Errorf("metadata missing: %+v", row)
		}
	}
	for _, dir := range []string{p.root, p.work} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("inspection created a directory")
		}
	}
	if first.Load() != 0 || second.Load() != 0 {
		t.Fatal("inspection transferred media")
	}
	b, ok := c.selection(request{ID: c.id, Selected: []int{2}})
	if !ok {
		t.Fatal("cannot choose second video")
	}
	b.Concurrency, b.Quality = 2, "720"
	events := make(chan event, 16)
	go prepareBatch(ctx, p, b, events)
	for {
		select {
		case e := <-events:
			if e.end == nil {
				continue
			}
			saved, _ := filepath.Glob(filepath.Join(p.out(b), "*.mp4"))
			if !e.ok || len(saved) != 1 || first.Load() != 0 || second.Load() < 1 {
				t.Fatalf("incorrect selection %+v, files=%d requests=%d/%d", e.state, len(saved), first.Load(), second.Load())
			}
			if got, err := os.ReadFile(saved[0]); err != nil || !bytes.Equal(got, clip) {
				t.Fatal("selected clip changed", err)
			}
			return
		case <-ctx.Done():
			t.Fatal("selected download timed out")
		}
	}
}
