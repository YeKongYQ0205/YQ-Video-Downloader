package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSearchTextPrivacySeparators(t *testing.T) {
	for _, text := range []string{"https://media.example/a", "?x=1", "Access_Token: example", "signature=example"} {
		if searchText(text) != "" {
			t.Fatal("saved a link or credential field")
		}
	}
	for _, space := range " \t\n\f\r" {
		if searchText("BeArEr"+string(space)+"example") != "" {
			t.Errorf("missed bearer separator %U", space)
		}
	}
	for _, text := range []string{"摄影与实景练习", "AAC 64 kbps", "15:32", "Session 2", "MP4"} {
		if searchText(text) != text {
			t.Errorf("changed public label %q", text)
		}
	}
}

func TestSearchRecordOfflinePrivacyAndFreshResolution(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(1, 0)
	s.Summary.Source, s.Summary.Status, s.Summary.Completed = "space", "stopped", 0
	s.Summary.Title = "原始分享文案 https://share.example/?token=PRIVATE"
	s.Warning = "Cookie: PRIVATE"
	parts := exampleParts().list(0)
	s.Rows, s.Collection = parts.rows, parts.collection
	s.Collection.Thumbnail, s.Collection.Intro = "https://img.example/PRIVATE", "PRIVATE"
	s.Rows[0].target.url += "&token=PRIVATE"
	s.Rows[0].item.Preselected, s.Rows[0].item.Status = true, "resolved"
	s.Rows[0].item.Thumbnail = "https://img.example/cover?token=PRIVATE"
	s.Rows[0].item.BiliAccess = "login"
	s.Rows[0].item.Options = []formatOption{{selector: "PRIVATE", Height: 1080}}
	s.Rows[0].item.AudioTracks = []audioOption{{selector: "PRIVATE"}}
	s.Rows[0].item.Preferred = 1
	s.Rows = append(s.Rows,
		candidate{target: videoTarget{url: "https://media.example/v.mp4?sig=PRIVATE"}, item: itemView{Title: "临时链接", Status: "pending"}},
		candidate{target: videoTarget{url: "https://media.example/v.m3u8"}, item: itemView{Title: "直播流", Status: "pending"}},
		candidate{target: videoTarget{url: dyLiveBase + "123"}, item: itemView{Title: "直播间", Source: liveDouyin, Status: "live", LiveID: "123", LiveState: "online", liveSession: "PRIVATE"}},
		candidate{target: videoTarget{url: dyNoteBase + "456?share=PRIVATE"}, item: itemView{Title: "图集", Source: "抖音", ImageCount: 2, albumDigest: strings.Repeat("a", 64), Status: "resolved", HasCaption: true}},
		candidate{target: videoTarget{url: "https://media.example/work"}, item: itemView{Title: "https://cdn.example/video?token=PRIVATE", Author: "Cookie: PRIVATE", Series: "Bearer PRIVATE", Status: "pending"}},
	)
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.stateRoot(), "search-results", s.Summary.ID+".json"))
	if err != nil || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), ".m3u8") || strings.Contains(string(raw), "login") {
		t.Fatal("unsafe or missing search snapshot", err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 8 || got.Summary.Status != "stopped" || got.Collection == nil || got.Collection.Title != "镜头语言" {
		t.Fatal("partial results or collection missing", err)
	}
	row := got.Rows[0]
	if row.target.cid != 20 || row.target.url != statusVideo+"?p=1" || row.item.Status != "pending" ||
		row.item.Preselected || row.item.Thumbnail != "" || row.item.Preferred != 0 || len(row.item.Options) != 0 ||
		row.item.BiliAccess != "" || row.item.work == nil || row.item.work.alias != "av170001" ||
		row.item.work.total != 3 || len(row.item.work.members) != 3 || row.item.work != got.Rows[2].item.work {
		t.Fatal("lost episode identity or restored stale permission/choices", row)
	}
	for _, row := range got.Rows[3:5] {
		if row.target.url != "" || row.item.Status != "protected" || row.item.Message == "" {
			t.Fatal("unsafe URL can be replayed", row)
		}
	}
	live := got.Rows[5].item
	if live.Status != "live" || live.LiveID != "123" || live.LiveState == "online" || live.liveSession != "" {
		t.Fatal("historical room is recordable", live)
	}
	for _, row := range got.Rows[3:6] {
		wire, _ := json.Marshal(row.item)
		var item struct{ ReadOnly bool }
		if json.Unmarshal(wire, &item) != nil || !item.ReadOnly {
			t.Fatal("history cannot distinguish expired links from protected material", row.item)
		}
	}
	note := got.Rows[6]
	if note.target.url != dyNoteBase+"456" || note.item.Status != "pending" || !note.item.HasCaption || note.item.ImageCount != 2 {
		t.Fatal("lost public album identifiers", note)
	}
	if !s.Rows[0].item.Preselected || s.Rows[0].item.Thumbnail == "" || s.Rows[0].item.Status != "resolved" {
		t.Fatal("saving mutated active search")
	}
}

func TestSearchRestoreRejectsReorderedGenericAndChangedAlbums(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(1, 0)
	s.Rows = []candidate{
		{target: videoTarget{url: "https://media.example/list", index: 1}, item: itemView{Title: "首条", sourceID: searchSourceID("first-PRIVATE", videoTarget{index: 1}, "https://media.example/one.mp4?token=PRIVATE")}},
		{target: videoTarget{url: "https://media.example/list", index: 2}, item: itemView{Title: "次条"}},
		{target: videoTarget{url: dyNoteBase + "456"}, item: itemView{Title: "相册", ImageCount: 2, albumDigest: strings.Repeat("a", 64)}},
		{target: videoTarget{url: statusVideo + "?p=2", cid: 21}, item: itemView{Title: "分 P"}},
		{target: videoTarget{url: "https://media.example/featured"}, item: itemView{Title: "推荐作品", sourceID: searchSourceID("first-feature", videoTarget{}, "")}},
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 5 || got.Rows[1].item.Status != "protected" {
		t.Fatal("allowed replay by unstable list position", err)
	}
	check := func(i int, next candidate, ok bool) {
		t.Helper()
		next.item.Status = "resolved"
		verified := verifySearchResolution(got.Rows[i], inspection{rows: []candidate{next}})
		if (len(verified.rows) == 1 && verified.warning == "") != ok {
			t.Fatalf("row %d, wanted success %v, got %+v", i, ok, verified)
		}
	}
	next := got.Rows[0]
	check(0, next, true)
	next.item.sourceID = searchSourceID("second", next.target, "https://media.example/one.mp4")
	check(0, next, false)
	next.item.sourceID = searchIdentity{}
	check(0, next, false)
	next = got.Rows[2]
	check(2, next, true)
	next.item.albumDigest = strings.Repeat("b", 64)
	check(2, next, false)
	next = got.Rows[3]
	next.target.url = statusVideo + "?p=3"
	check(3, next, true)
	next.target.cid = 22
	check(3, next, false)
	next = got.Rows[4]
	next.item.sourceID = searchSourceID("next-feature", next.target, "")
	check(4, next, false)
}

func TestSearchRestoreMP4OnlyReadsSelectedFile(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	clip := fastStartFixture(t, "160x90")
	var requests, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/two.mp4" {
			t.Errorf("probed or downloaded unselected file %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "two.mp4", time.Time{}, bytes.NewReader(clip))
	}))
	defer srv.Close()
	s := exampleSearchRecord(7, 0)
	s.Summary.Total, s.Summary.Completed = 2, 2
	for _, name := range []string{"one.mp4", "two.mp4"} {
		result := inspect(t.Context(), p, videoTarget{url: srv.URL + "/" + name}, true, "")
		s.Rows = append(s.Rows, result.rows...)
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 2 || got.Rows[0].item.Title != "one.mp4" || got.Rows[1].item.Title != "two.mp4" || requests.Load() != 0 {
		t.Fatal("offline search lost filenames or made network requests", err)
	}
	c := videoCatalog{id: "after-restart", rows: got.Rows, phase: "results", restored: true}
	defer c.close()
	req := request{Action: "resolve", ID: c.id, Selected: []int{2}, Quality: "best", Concurrency: 1}
	send := func(view) {}
	if !c.handle(t.Context(), p, req, send, func(msg string) { t.Fatal(msg) }) {
		t.Fatal("resolve was not handled")
	}
	select {
	case update := <-c.updates:
		c.receive(update, send)
	case <-time.After(15 * time.Second):
		t.Fatal("resolve timed out")
	}
	if c.rows[0].item.Status != "pending" || c.rows[1].item.Status != "resolved" || gets.Load() != 0 {
		t.Fatal("analysis transferred media or resolved unintended rows")
	}
	if err := p.deleteSearchRecord(s.Summary.ID); err != nil {
		t.Fatal(err)
	}
	b, ok := c.selection(req)
	if !ok || len(b.URLs) != 1 || b.URLs[0] != srv.URL+"/two.mp4" {
		t.Fatal("removing the record disturbed the open selection")
	}
	b.Concurrency, b.Quality = 1, "best"
	if ev := runBatchTest(t, p, b, attempt); !ev.ok || gets.Load() == 0 {
		t.Fatal("restored selection was not downloaded", ev.state.Message)
	}
	files, _ := filepath.Glob(filepath.Join(p.out(b), "*.mp4"))
	if len(files) != 1 {
		t.Fatal("unexpected output count", len(files))
	}
	if raw, err := os.ReadFile(files[0]); err != nil || !bytes.Equal(raw, clip) {
		t.Fatal("wrong output", err)
	}
	if _, count, _, err := p.listSearchRecords(1); err != nil || count != 0 {
		t.Fatal("download recreated deleted history", err)
	}
}

func TestSearchRestoreOnlyDownloadsFreshSelections(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(2, 0)
	s.Rows = exampleParts().list(0).rows
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 3 {
		t.Fatal(err)
	}
	c := videoCatalog{id: "new-session", rows: got.Rows, restored: true, phase: "results"}
	q := request{ID: c.id, Selected: []int{2}, Quality: "best"}
	if _, ok := c.selection(q); ok {
		t.Fatal("allowed stale download before fresh resolution")
	}
	c.phase, c.total = "resolving", 1
	next := c.rows[1]
	next.item.Status = "resolved"
	c.receive(inspectionUpdate{1, inspection{rows: []candidate{next}}}, func(view) {})
	b, ok := c.selection(q)
	if !ok || len(b.URLs) != 1 || b.URLs[0] != statusVideo+"?p=2" || len(b.CIDs) != 1 || b.CIDs[0] != 21 {
		t.Fatal("selected a different video after restoring", b)
	}
	q.Selected = []int{1, 2}
	if _, ok := c.selection(q); ok {
		t.Fatal("mixed unverified rows into a verified selection")
	}
}

func TestSearchRestoreSpaceAndSeriesCheckCurrentAccess(t *testing.T) {
	p, saved, initial, _ := exampleEdition(t)
	if err := p.save(saved); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{p.history().path: nil, filepath.Join(p.work, "task.json"): nil}
	for name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	var season biliSeason
	if err := json.Unmarshal([]byte(`{"result":{"season_id":1177,"title":"连续剧","episodes":[{"id":34489,"title":"1"},{"id":34500,"title":"2"}]}}`), &season); err != nil {
		t.Fatal(err)
	}
	s := exampleSearchRecord(1, 0)
	s.Summary.Source = "space"
	s.Rows = append(initial.rows, season.list(34500).rows...)
	for i := range s.Rows {
		s.Rows[i].item.Preselected = true
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 5 {
		t.Fatal("lost space works", err)
	}
	c := videoCatalog{id: "space", phase: "results", rows: got.Rows, restored: true}
	if rows := p.history().episodeView(c, request{ID: c.id}, nil).Episodes; len(rows) != 5 || rows[0].State != "saved" || rows[1].State != "new" {
		t.Fatal("restored rows no longer match the user's download receipts", rows)
	}
	for _, row := range c.rows {
		if row.item.Status != "pending" || row.item.Preselected || row.item.Preferred != 0 {
			t.Fatal("reused an old choice", row)
		}
	}
	moved := exampleParts()
	moved.Data.Pages[0].CID, moved.Data.Pages[2].CID = 22, 20
	ctx := context.WithValue(t.Context(), biliDetailsKey{}, biliDetails{"BV1GJ411x7h7": func() (biliVideo, error) { return moved, nil }})
	ctx = usingBili(ctx, func(_ context.Context, q biliQuery) biliResult {
		switch {
		case q.CID == 20 && q.BVID == "BV1GJ411x7h7", q.Ep == 34500:
			return sampleBili(t)
		case q.Ep == 34489:
			return biliResult{Access: "guest", Preview: true}
		}
		t.Fatal("looked up an unselected or reordered episode", q)
		return biliResult{}
	})
	c.phase, c.total = "resolving", 3
	for _, i := range []int{0, 3, 4} {
		c.receive(inspectionUpdate{i, inspect(ctx, p, c.rows[i].target, false, "720")}, func(view) {})
	}
	if c.rows[3].item.Status != "preview" {
		t.Fatal("lost current preview restriction")
	}
	if _, ok := c.selection(request{ID: c.id, Selected: []int{4}}); ok {
		t.Fatal("allowed a preview after account change")
	}
	req := request{ID: c.id, Action: "startSelected", Selected: []int{1, 5}, Formats: map[int]int{1: 2, 5: 1}, Quality: "720", Concurrency: 1}
	// Explicitly requesting H.265 instead of the saved H.264 is a distinct
	// download. Reverting the first row to automatic should request review.
	if _, plan := p.review(&c, req, p.root, p.history()); plan.Block != "" || len(plan.Duplicates) != 0 {
		t.Fatal("ignored an explicit change of codec")
	}
	delete(req.Formats, 1)
	task, plan := p.review(&c, req, p.root, p.history())
	if !plan.Confirm || len(plan.Duplicates) != 1 || plan.Duplicates[0] != 1 || len(task.URLs) != 2 ||
		len(task.CIDs) != 2 || task.CIDs[0] != 20 || task.URLs[1] != biliHome+"bangumi/play/ep34500" || task.Details[1].Season != "ss1177" {
		t.Fatal("wrong duplicate review or media identity", plan.Duplicates, task.URLs)
	}
	if err := p.deleteSearchRecord(s.Summary.ID); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		got, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("modified an existing download record", name, err)
		}
	}
}

func TestSearchRestoreDouyinBasketRequiresFreshWorkAndTracks(t *testing.T) {
	p, _ := parallelFixture(t)
	allowed := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult {
		if q.ID == dyOne && q.Kind == "video" {
			return dySample()
		}
		if q.ID == dyTwo && q.Kind == "note" {
			r := dyAlbumSample()
			r.ID = dyTwo
			return r
		}
		t.Fatal("requested a different work", q)
		return douyinResult{}
	})
	s := exampleSearchRecord(1, 0)
	s.Summary.Source = "basket"
	for _, link := range []string{dyPage, dyNoteBase + dyTwo} {
		s.Rows = append(s.Rows, inspect(allowed, p, videoTarget{url: link}, true, "best").rows...)
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.stateRoot(), "search-results", s.Summary.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"douyinvod.com", "douyinpic.com", "ephemeral", "temporary", "第一行", "pic1", "largeH"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatal("saved temporary resources, image keys or caption")
		}
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 2 {
		t.Fatal(err)
	}
	c := videoCatalog{id: "basket", phase: "resolving", rows: got.Rows, restored: true, total: 1}
	denied := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return douyinResult{State: "permission"} })
	c.receive(inspectionUpdate{0, inspect(denied, p, c.rows[0].target, false, "720")}, func(view) {})
	if _, ok := c.selection(request{ID: c.id, Selected: []int{1}}); ok || c.rows[0].item.Message != dyPermission {
		t.Fatal("reused stale permission")
	}
	c.phase, c.completed, c.total = "resolving", 0, 2
	for i := range c.rows {
		c.receive(inspectionUpdate{i, inspect(allowed, p, c.rows[i].target, false, "720")}, func(view) {})
	}
	b, ok := c.selection(request{ID: c.id, Selected: []int{1, 2}, Formats: map[int]int{1: 3}, Caption: true})
	if !ok || !b.album(1) || !b.Caption || b.Details[1].ImageCount != 4 {
		t.Fatal("failed to restore album or quality choices")
	}
	if plan, msg := douyinPrepare(allowed, b, 0); msg != "" || plan.track.Width != 720 {
		t.Fatal("lost selected quality", msg)
	}
	if _, msg := douyinPrepare(denied, b, 0); msg != dyPermission {
		t.Fatal("download ignored revoked permission")
	}
}

func TestSearchRecordDoesNotKeepCredentialsInPath(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(1, 0)
	for _, link := range []string{"https://media.example/token/PRIVATE.mp4", "https://media.example/path;signature=PRIVATE/one.mp4", "https://media.example/user?auth=PRIVATE"} {
		v := videoTarget{url: link}
		s.Rows = append(s.Rows, candidate{target: v, item: fallbackItem(v)})
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.stateRoot(), "search-results", s.Summary.ID+".json"))
	if err != nil || bytes.Contains(raw, []byte("PRIVATE")) {
		t.Fatal("leaked path credential through page or generated title", err)
	}
}

func TestSearchRestoreGenericPageReorderedPlayers(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	clip := fastStartFixture(t, "160x90")
	var swap atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			a, b := "one.mp4?part=1", "two.mp4?part=2"
			if swap.Load() {
				a, b = b, a
			}
			_, _ = w.Write([]byte("<html><head><title>演示</title></head><body><video controls src='/" + a + "'></video><video controls src='/" + b + "'></video></body></html>"))
		case "/one.mp4", "/two.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(clip))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	s := exampleSearchRecord(8, 0)
	list := inspect(t.Context(), p, videoTarget{url: srv.URL + "/list"}, true, "")
	if len(list.rows) != 2 || list.rows[1].target.index != 2 {
		t.Fatal("generic probe returned no indexed players", list.warning)
	}
	s.Rows = list.rows
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 2 {
		t.Fatal(err)
	}
	selected := got.Rows[1]
	if selected.item.ReadOnly {
		t.Fatal("a distinct player with a recognizable media path should remain usable")
	}
	check := func() inspection {
		return verifySearchResolution(selected, inspect(t.Context(), p, selected.target, false, "best"))
	}
	if resolved := check(); len(resolved.rows) != 1 || resolved.warning != "" {
		t.Fatal("unchanged indexed player failed verification", resolved.warning)
	}
	swap.Store(true)
	if resolved := check(); len(resolved.rows) != 0 || resolved.warning == "" {
		t.Fatal("a different player at the same position passed verification")
	}
}

func TestSearchRestorePlayerKeysIgnoreSignaturesButRejectAmbiguousPaths(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(1, 0)
	const parent = "https://site.example/watch"
	player := func(i int, id, raw string, flat bool) candidate {
		t.Helper()
		data, err := json.Marshal(map[string]any{"id": id, "url": raw, "webpage_url": parent, "playlist_index": i, "title": "嵌入式视频"})
		if err != nil {
			t.Fatal(err)
		}
		target := videoTarget{url: parent}
		if !flat {
			target.index = i
		}
		row, ok := metadataRow(string(data), target, flat)
		if !ok || row.target.index != i {
			t.Fatal("missing indexed player", i)
		}
		return row
	}
	s.Rows = []candidate{
		player(1, "source-one", "https://cdn.example/watch.mp4?token=PRIVATE-1", true),
		player(2, "source-two", "https://cdn.example/watch.mp4?token=PRIVATE-2", true),
		player(3, "source-three", "https://cdn.example/three.mp4?token=PRIVATE-3", true),
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.stateRoot(), "search-results", s.Summary.ID+".json"))
	if err != nil || bytes.Contains(raw, []byte("PRIVATE")) || bytes.Contains(raw, []byte("cdn.example")) || bytes.Contains(raw, []byte("source-three")) {
		t.Fatal("stored playback URL, signature or raw ID", err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 3 {
		t.Fatal(err)
	}
	for _, ambiguous := range got.Rows[:2] {
		if !ambiguous.item.ReadOnly || ambiguous.target.url != "" {
			t.Fatal("indexed children that differ only by query can be replayed")
		}
	}
	next := player(3, "source-three", "https://cdn.example/three.mp4?token=NEW", false)
	if checked := verifySearchResolution(got.Rows[2], inspection{rows: []candidate{next}}); checked.warning != "" || len(checked.rows) != 1 {
		t.Fatal("refreshing the signature disabled a stable media path", checked.warning)
	}
}

func TestSearchRestoreSinglePagePlayer(t *testing.T) {
	const page = "https://media.example/watch"
	const original = "https://media.example/one.mp4?token=PRIVATE"
	const refreshed = "https://media.example/one.mp4?token=NEW"
	const replaced = "https://media.example/two.mp4"
	probe := func(media string, flat bool) candidate {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"id": "watch", "url": media, "webpage_url": page, "title": "演示"})
		if err != nil {
			t.Fatal(err)
		}
		row, ok := metadataRow(string(raw)+"\t\"\"\t[{\"format_id\":\"mp4\"}]", videoTarget{url: page}, flat)
		if !ok || row.target.url != page || row.target.index != 0 {
			t.Fatal("invalid single-page fixture")
		}
		return row
	}
	reopen := func(row candidate) candidate {
		t.Helper()
		s := exampleSearchRecord(1, 0)
		s.Rows = []candidate{row}
		f, err := newSearchFile(s)
		if err != nil || bytes.Contains(f.Data, []byte("one.mp4")) || bytes.Contains(f.Data, []byte("PRIVATE")) {
			t.Fatal("failed to store a safe page identity", err)
		}
		got, err := f.restore()
		if err != nil || len(got.Rows) != 1 || got.Rows[0].item.ReadOnly {
			t.Fatal("could not reopen the page", err)
		}
		return got.Rows[0]
	}
	check := func(name string, row, next candidate, ok bool) {
		t.Helper()
		result := verifySearchResolution(row, inspection{rows: []candidate{next}})
		if (len(result.rows) == 1 && result.warning == "") != ok {
			t.Errorf("%s: expected verification success=%t, got warning %q", name, ok, result.warning)
		}
	}
	saved := reopen(probe(original, true))
	check("rotating signature", saved, probe(refreshed, false), true)
	check("replacement under the same page ID", saved, probe(replaced, false), false)
	check("missing original media", saved, probe("", false), false)
	check("flat work page without media", reopen(probe("", true)), probe(refreshed, false), true)
	check("different CDN hosts", reopen(probe("https://a.example/one.mp4", true)), probe("https://b.example/two.mp4", false), true)
	check("different ports", reopen(probe("https://media.example:8443/one.mp4", true)), probe(replaced, false), true)

	// A playlist's independent work page and a page with several qualities
	// must not inherit whichever file happened to be selected on the first probe.
	for _, tc := range []struct {
		name, source, formats string
		index                 int
	}{
		{"playlist child", "https://media.example/list", "[{\"format_id\":\"mp4\"}]", 1},
		{"multiple qualities", page, "[{\"format_id\":\"720p\"},{\"format_id\":\"1080p\"}]", 0},
		{"no format information", page, "", 0},
	} {
		raw, err := json.Marshal(map[string]any{"id": "watch", "url": original, "webpage_url": page, "playlist_index": tc.index})
		if err != nil {
			t.Fatal(err)
		}
		row, ok := metadataRow(string(raw)+"\t\"\"\t"+tc.formats, videoTarget{url: tc.source}, true)
		if !ok || row.target.url != page || row.item.sourceID.Player != "" {
			t.Fatalf("%s: saved an unstable path", tc.name)
		}
		selected := reopen(row)
		first := verifySearchResolution(selected, inspection{rows: []candidate{probe(refreshed, false)}})
		if first.warning != "" || len(first.rows) != 1 {
			t.Fatalf("%s: failed to resolve initial quality", tc.name)
		}
		check(tc.name, first.rows[0], probe(replaced, false), true)
	}
}

func TestSearchRestoreSinglePageExtractor(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	clip := fastStartFixture(t, "160x90")
	var stage atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/watch":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			file := "/one.mp4?token=OLD"
			switch stage.Load() {
			case 1:
				file = "/one.mp4?token=NEW"
			case 2:
				file = "/two.mp4?token=NEW"
			}
			_, _ = w.Write([]byte("<html><title>节目</title><video controls src='" + file + "'></video></html>"))
		case "/qualities":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><title>多画质</title><video controls>" +
				"<source src='/one.mp4' type='video/mp4' label='720p' data-res='720'>" +
				"<source src='/two.mp4' type='video/mp4' label='1080p' data-res='1080'></video></html>"))
		case "/one.mp4", "/two.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(clip))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	page := videoTarget{url: srv.URL + "/watch"}
	probe := func(page videoTarget, flat bool, quality string) candidate {
		t.Helper()
		result := inspect(t.Context(), p, page, flat, quality)
		if result.warning != "" || len(result.rows) != 1 || result.rows[0].target != page {
			t.Fatal("single-player page not recognized", result.warning)
		}
		return result.rows[0]
	}
	s := exampleSearchRecord(1, 0)
	s.Rows = []candidate{probe(page, true, "best")}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(got.Rows) != 1 || got.Rows[0].item.ReadOnly {
		t.Fatal("could not restore single-player page", err)
	}
	selected := got.Rows[0]
	stage.Store(1)
	if checked := verifySearchResolution(selected, inspection{rows: []candidate{probe(page, false, "best")}}); checked.warning != "" {
		t.Fatal("a refreshed signature on the same path was rejected")
	}
	stage.Store(2)
	if checked := verifySearchResolution(selected, inspection{rows: []candidate{probe(page, false, "best")}}); checked.warning == "" || len(checked.rows) != 0 {
		t.Fatal("a new video on the same page passed verification")
	}

	qualities := videoTarget{url: srv.URL + "/qualities"}
	row := probe(qualities, true, "best")
	if row.item.sourceID.Player != "" {
		t.Fatal("a multi-format page was pinned to one file")
	}
	var last string
	for _, quality := range []string{"720", "1080"} {
		next := probe(qualities, false, quality)
		if next.item.sourceID.Player == "" || next.item.sourceID.Player == last {
			t.Fatal("fixture did not switch video files", quality, next.item.Height, len(next.item.Options))
		}
		last = next.item.sourceID.Player
		checked := verifySearchResolution(row, inspection{rows: []candidate{next}})
		if checked.warning != "" || len(checked.rows) != 1 || checked.rows[0].item.sourceID.Player != "" {
			t.Fatal("different qualities could not be selected on the same page", quality)
		}
		row = checked.rows[0]
	}
}
