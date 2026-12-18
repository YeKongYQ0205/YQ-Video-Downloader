package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const ss1177 = "https://www.bilibili.com/bangumi/play/ss1177?spm_id_from=333.337.0.0"
const ep34489 = "https://www.bilibili.com/bangumi/play/ep34489"

// 原有权限、选轨和本地合并用例只检查首条命令，备用线路另有独立测试。
func biliDownload(ctx context.Context, p locations, t task, i int) ([]string, []byte, string) {
	routes, msg := biliDownloads(ctx, p, t, i)
	if len(routes) == 0 {
		return nil, nil, msg
	}
	return routes[0].args, routes[0].payload, msg
}

func TestBiliInvalidReplyDoesNotDisconnect(t *testing.T) {
	var frames bytes.Buffer
	for _, body := range []string{
		`{"action":"biliResult","id":"3","bili":{"access":"login","info":{"quality":"bad"}}}`,
		`{"action":"pause","id":"batch"}`,
	} {
		_ = binary.Write(&frames, binary.LittleEndian, uint32(len(body)))
		frames.WriteString(body)
	}
	if msg, err := readMessage(&frames); err != nil || msg.ID != "3" || msg.Bili == nil || msg.Bili.Access != "error" {
		t.Fatal("invalid playback metadata should fail only the pending lookup", err)
	}
	if msg, err := readMessage(&frames); err != nil || msg.Action != "pause" {
		t.Fatal("subsequent command lost", err)
	}
}

func TestBiliBrowserRoundTrip(t *testing.T) {
	b := newBrowserBridge()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	out := make(chan biliResult, 2)
	go func() { out <- b.play(ctx, biliQuery{Ep: 34489}) }()
	first := <-b.requests
	go func() { out <- b.play(ctx, biliQuery{Ep: 34500, Download: true}) }()
	second := <-b.requests
	if first.ID == second.ID || first.Status != "bili" || first.Bili.Ep != 34489 || !second.Bili.Download {
		t.Fatal("lost request identity")
	}
	b.receive(request{ID: second.ID, Bili: &biliResult{Access: "login", Preview: true}})
	if reply := <-out; !reply.Preview {
		t.Fatal("out-of-order reply lost")
	}
	b.receive(request{ID: second.ID, Bili: &biliResult{Access: "login"}})
	cancel()
	if reply := <-out; reply.Access == "login" {
		t.Fatal("accepted cancelled request")
	}
	b.receive(request{ID: first.ID, Bili: &biliResult{Access: "login"}})
}
func TestBiliTarget(t *testing.T) {
	for raw, want := range map[string]string{
		ss1177: "ss1177", ep34489: "ep34489", "https://m.bilibili.com/video/BV1GJ411x7h7?p=3": "BV1GJ411x7h7",
		"https://bilibili.com/video/av123": "av123", "https://www.bilibili.com.bad.test/bangumi/play/ep1": "",
		"https://www.bilibili.com:9000/bangumi/play/ep1": "", "https://other.test/?url=" + ep34489: "",
		"https://www.bilibili.com@other.test/bangumi/play/ep2": "", "https://www.bilibili.com/bangumi/play/ep2/junk": "",
	} {
		if got := biliTarget(raw); got != want {
			t.Errorf("%q -> %q, want %q", raw, got, want)
		}
	}
}
func TestBiliSeason(t *testing.T) {
	var s biliSeason
	if err := json.Unmarshal([]byte(`{"result":{"episodes":[{"id":34489,"title":"1","long_title":"第一话","duration":1450000},{"id":34500,"title":"12","badge":"会员","duration":1449661}]}}`), &s); err != nil {
		t.Fatal(err)
	}
	all := s.list(0)
	if len(all.rows) != 2 || all.rows[0].target.url != ep34489 || all.rows[1].item.Duration != "24:09" || all.rows[0].item.Title != "1 第一话" {
		t.Fatal("season entries")
	}
	if byEpisode := s.list(34500); len(byEpisode.rows) != 2 || byEpisode.rows[0].target.url != ep34489 ||
		byEpisode.rows[1].target.url != "https://www.bilibili.com/bangumi/play/ep34500" {
		t.Fatalf("episode link must keep both episodes in season order, got %d", len(byEpisode.rows))
	}
}

// Observe only the initial selection that actually crosses the native port.
func episodeChoices(t *testing.T, groups ...inspection) (videoCatalog, []int) {
	t.Helper()
	c := videoCatalog{id: "show", phase: "searching", total: len(groups), groups: make([]inspection, len(groups))}
	var selected []int
	for i := len(groups) - 1; i >= 0; i-- {
		c.receive(inspectionUpdate{i, groups[i]}, func(v view) {
			data, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var sent struct {
				Items []struct {
					Link        int
					Preselected bool
				}
			}
			if err := json.Unmarshal(data, &sent); err != nil {
				t.Fatal(err)
			}
			for _, row := range sent.Items {
				if row.Preselected {
					selected = append(selected, row.Link)
				}
			}
		})
	}
	return c, selected
}

func TestBiliEpisodeSelection(t *testing.T) {
	var s biliSeason
	if err := json.Unmarshal([]byte(`{"result":{"episodes":[{"id":34489,"title":"1"},{"id":34500,"title":"12"},{"id":35555,"title":"SP"}]}}`), &s); err != nil {
		t.Fatal(err)
	}
	season, current := s.list(0), s.list(34500)
	const ep12 = "https://www.bilibili.com/bangumi/play/ep34500"
	for _, test := range []struct {
		name   string
		groups []inspection
		want   []int
	}{
		{"season", []inspection{season}, nil},
		{"middle episode", []inspection{current}, []int{2}},
		{"season then episode", []inspection{season, current}, []int{2}},
		{"episode then season", []inspection{current, season}, []int{2}},
		{"multiple episodes", []inspection{current, s.list(34489), current}, []int{1, 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, selected := episodeChoices(t, test.groups...)
			if len(c.rows) != 3 || !slices.Equal(selected, test.want) {
				t.Fatalf("rows=%d selected=%v, want 3 rows selected=%v", len(c.rows), selected, test.want)
			}
			if len(selected) == 1 {
				task, ok := c.selection(request{ID: c.id, Selected: selected})
				if !ok || !slices.Equal(task.URLs, []string{ep12}) {
					t.Fatal("auto selection did not queue only the requested episode")
				}
			}
		})
	}
}

func TestBiliUnlistedEpisode(t *testing.T) {
	var s biliSeason
	if err := json.Unmarshal([]byte(`{"result":{"episodes":[{"id":34489,"title":"1"}]}}`), &s); err != nil {
		t.Fatal(err)
	}
	c, picks := episodeChoices(t, s.list(34500))
	if len(c.rows) != 2 || c.rows[0].target.url != ep34489 || !slices.Equal(picks, []int{2}) ||
		c.rows[1].target.url != "https://www.bilibili.com/bangumi/play/ep34500" {
		t.Fatalf("missing special / wrong selection: rows=%d picks=%v", len(c.rows), picks)
	}
	c, picks = episodeChoices(t, biliSeason{}.list(34489))
	if len(c.rows) != 1 || c.rows[0].target.url != ep34489 || !slices.Equal(picks, []int{1}) || c.warning == "" {
		t.Fatal("a failed season lookup must keep the exact episode with a visible warning")
	}
}

func TestBiliSpecialEpisodeDetails(t *testing.T) {
	var s biliSeason
	data := `{"result":{"episodes":[{"id":23,"title":"1"}],"section":[
		{"episodes":[{"id":4,"title":"预告"}]},
		{"episodes":[{"id":82,"title":"幕后SP","long_title":"花絮","duration":1156739},{"id":85,"title":"彩蛋"}]}
	]}}`
	if err := json.Unmarshal([]byte(data), &s); err != nil {
		t.Fatal(err)
	}
	if rows := s.list(0).rows; len(rows) != 1 || rows[0].item.Title != "1" {
		t.Fatal("season unexpectedly included unrelated extras")
	}
	c, selected := episodeChoices(t, s.list(82))
	if len(c.rows) != 2 || !slices.Equal(selected, []int{2}) || c.rows[1].item.Title != "幕后SP 花絮" ||
		c.rows[1].item.Duration != "19:16" || c.rows[1].target.url != "https://www.bilibili.com/bangumi/play/ep82" {
		t.Fatal("missing metadata for the linked special")
	}
}

func TestBiliSeasonLimit(t *testing.T) {
	var s biliSeason
	for id := int64(1); id <= 1001; id++ {
		s.Result.Episodes = append(s.Result.Episodes, biliEpisode{ID: id})
	}
	for _, groups := range [][]inspection{{s.list(1001)}, {s.list(0), s.list(1001)}} {
		c, picks := episodeChoices(t, groups...)
		if len(c.rows) != 1000 || c.warning != limitWarning || !slices.Equal(picks, []int{1000}) ||
			c.rows[999].target.url != "https://www.bilibili.com/bangumi/play/ep1001" {
			t.Fatalf("the requested episode was dropped at the limit: groups=%d rows=%d picks=%v", len(groups), len(c.rows), picks)
		}
	}
}

func sampleBili(t *testing.T) biliResult {
	t.Helper()
	var r biliResult
	err := json.Unmarshal([]byte(`{"access":"login","title":"第一话","info":{"timelength":1449822,"quality":32,
 "accept_quality":[120,112,80,64,32],
 "dash":{"video":[
 {"id":80,"width":1920,"height":1080,"size":88000000,"codecs":"avc1.4d","codecid":7,"bandwidth":1100000,"base_url":"https://a.bilivideo.com/v.m4s?test=shortlived"},
 {"id":112,"width":1920,"height":1080,"size":98000000,"codecs":"avc1.6d","codecid":7,"bandwidth":2100000,"base_url":"https://a.bilivideo.com/plus.m4s?test=shortlived"},
 {"id":32,"width":852,"height":480,"size":38000000,"codecs":"av01","codecid":13,"bandwidth":350000,"base_url":"https://a.bilivideo.com/480.m4s"},
 {"id":64,"width":1280,"height":720,"size":56000000,"codecs":"hev1","codecid":12,"bandwidth":900000,"base_url":"https://a.bilivideo.com/720.m4s"}],
 "audio":[
 {"id":30280,"codecs":"mp4a.40.2","size":18000000,"bandwidth":192000,"base_url":"https://a.bilivideo.com/a.m4s"},
 {"id":30216,"codecs":"mp4a.40.2","size":9000000,"bandwidth":64000,"base_url":"https://a.bilivideo.com/b.m4s"}]}}}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func usingBili(ctx context.Context, play biliPlay) context.Context {
	return context.WithValue(ctx, biliSessionKey{}, play)
}
func TestBiliResolutionAndRenewal(t *testing.T) {
	calls := 0
	ctx := usingBili(t.Context(), func(ctx context.Context, q biliQuery) biliResult {
		calls++
		if q.Ep != 34489 || q.Download != (calls > 1) {
			t.Fatal("wrong playback query")
		}
		return sampleBili(t)
	})
	target := videoTarget{url: ep34489}
	inspection := inspect(ctx, locations{}, target, false, "best")
	if len(inspection.rows) != 1 {
		t.Fatal("not resolved")
	}
	row := inspection.rows[0]
	item := row.item
	if item.Status != "resolved" || item.Height != 1080 || item.Preferred != 1 || len(item.Options) != 3 ||
		item.Options[0].Size != 116000000 || item.Options[1].Height != 720 || item.BiliAccess != "login" {
		t.Fatal("bad authorized formats", item)
	}
	encoded, _ := json.Marshal(item)
	if strings.Contains(string(encoded), "shortlived") || strings.Contains(string(encoded), "bilivideo") {
		t.Fatal("short-lived URL in UI")
	}
	c := videoCatalog{id: "one", rows: []candidate{row}}
	batch, ok := c.selection(request{ID: "one", Selected: []int{1}, Formats: map[int]int{1: 1}})
	if !ok {
		t.Fatal("selection")
	}
	saved, _ := json.Marshal(batch)
	if strings.Contains(string(saved), "shortlived") || strings.Contains(string(saved), "bilivideo") || strings.Contains(string(saved), "login") {
		t.Fatal("private data in checkpoint")
	}
	args, body, message := biliDownload(ctx, locations{}, batch, 0)
	if message != "" || calls != 2 || !strings.Contains(string(body), "/plus.m4s") || !strings.Contains(string(body), "/a.m4s") ||
		strings.Contains(string(body), "/v.m4s") || strings.Contains(strings.Join(args, " "), "bilivideo") ||
		!strings.Contains(strings.Join(args, " "), "--load-info-json -") {
		t.Fatal("did not refresh or select the best real tracks", message)
	}
	batch.FormatIDs = nil
	batch.Quality = "720"
	_, body, message = biliDownload(ctx, locations{}, batch, 0)
	if message != "" || !strings.Contains(string(body), "/720.m4s") {
		t.Fatal("unresolved download ignored cap")
	}
	batch.Quality = "best"
	_, body, message = biliDownload(ctx, locations{}, batch, 0)
	if message != "" || !strings.Contains(string(body), "/plus.m4s") {
		t.Fatal("best not selected")
	}
	batch.FormatIDs = []string{"b120-12+a30280"}
	_, body, message = biliDownload(ctx, locations{}, batch, 0)
	if message == "" || len(body) > 0 {
		t.Fatal("silently downgraded selected quality")
	}
}

func TestBiliPreviewNeverDownloads(t *testing.T) {
	for _, result := range []biliResult{{Preview: true, Access: "login"}, {Info: biliInfo{Preview: true}, Access: "guest"},
		{Access: "guest", Info: biliInfo{Duration: 1449661, Durl: []biliDirect{{Length: 360193, URL: "https://a.bilivideo.com/clip.mp4"}}}}} {
		ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return result })
		target := videoTarget{url: ep34489}
		answer := inspect(ctx, locations{}, target, false, "best")
		if len(answer.rows) != 1 || answer.rows[0].item.Status != "preview" || !strings.Contains(answer.rows[0].item.Message, "仅可试看") {
			t.Fatal("not labeled as preview")
		}
		c := videoCatalog{id: "one", rows: answer.rows}
		if _, ok := c.selection(request{ID: "one", Selected: []int{1}}); ok {
			t.Fatal("preview selectable")
		}
		var v view
		if err := attempt(ctx, locations{}, newTask([]string{ep34489}), 0, &v, func(view) {}); err == nil || !strings.Contains(v.Message, "仅可试看") {
			t.Fatal("preview not stopped before downloader launch")
		}
	}
}

func TestBiliResumeChecksCurrentAccess(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	batch := newTask([]string{ep34489})
	batch.Expanded, batch.Selection = true, []int{0}
	batch.FormatIDs = []string{"b112-7+a30280"}
	if err := p.save(batch); err != nil {
		t.Fatal(err)
	}
	reloaded, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	answer := sampleBili(t)
	ctx := usingBili(t.Context(), func(ctx context.Context, q biliQuery) biliResult {
		if !q.Download || q.Ep != 34489 {
			t.Fatal("resume did not check the original episode")
		}
		return answer
	})
	if _, body, reason := biliDownload(ctx, p, reloaded, 0); reason != "" || !bytes.Contains(body, []byte("plus.m4s")) {
		t.Fatal("checkpoint lost format choice")
	}
	if b, err := os.ReadFile(filepath.Join(p.work, "task.json")); err != nil || bytes.Contains(b, []byte("bilivideo")) ||
		bytes.Contains(b, []byte("shortlived")) || bytes.Contains(b, []byte("login")) {
		t.Fatal("session or media details leaked to disk", err)
	}
	answer.Preview = true
	if _, body, reason := biliDownload(ctx, p, reloaded, 0); body != nil || reason != biliPreview {
		t.Fatal("retry reused expired access")
	}
	answer.Preview = false
	reloaded.FormatIDs = []string{"old-format+audio"}
	if _, body, reason := biliDownload(ctx, p, reloaded, 0); body != nil || reason != biliChanged {
		t.Fatal("unknown legacy format silently replaced")
	}
}

func TestBiliProtectedNeverSelectable(t *testing.T) {
	for _, mode := range []string{"whole", "tracks"} {
		answer := sampleBili(t)
		if mode == "whole" {
			answer.Protected = true
		} else {
			for i := range answer.Info.Dash.Video {
				answer.Info.Dash.Video[i].DRM = true
			}
		}
		ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return answer })
		inspection := inspect(ctx, locations{}, videoTarget{url: ep34489}, false, "best")
		if len(inspection.rows) != 1 || inspection.rows[0].item.Status != "protected" ||
			inspection.rows[0].item.Message != biliProtected {
			t.Fatal("missing DRM status", mode)
		}
		c := videoCatalog{id: "one", rows: inspection.rows}
		if _, ok := c.selection(request{ID: "one", Selected: []int{1}}); ok {
			t.Fatal("protected video selectable", mode)
		}
		if args, body, reason := biliDownload(ctx, locations{}, newTask([]string{ep34489}), 0); args != nil || body != nil || reason != biliProtected {
			t.Fatal("direct download did not reject DRM", mode)
		}
	}
}
func TestBiliNoGuestFallbackOrUntrustedStreams(t *testing.T) {
	for _, mode := range []string{"error", "protected", "invalid-url", "missing-audio", "bad-response"} {
		result := sampleBili(t)
		switch mode {
		case "error":
			result.Access = "error"
		case "protected":
			result.Protected = true
		case "invalid-url":
			for i := range result.Info.Dash.Video {
				result.Info.Dash.Video[i].URL = "https://bilivideo.com.bad.test/item"
			}
		case "missing-audio":
			result.Info.Dash.Audio = nil
		case "bad-response":
			result.Access = ""
		}
		ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return result })
		_, body, msg := biliDownload(ctx, locations{}, newTask([]string{ep34489}), 0)
		if len(body) != 0 || msg == "" {
			t.Fatal("unsafe download", mode)
		}
	}
}

func TestBiliMismatchedSession(t *testing.T) {
	for _, preview := range []bool{false, true} {
		ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult {
			return biliResult{Access: "mismatch", Preview: preview}
		})
		plan := biliResolve(ctx, videoTarget{url: ep34489}, "best", false)
		if (plan.item.Status == "preview") != preview || !strings.Contains(plan.item.Message, "登录") {
			t.Fatal("missing session warning", plan.item.Message)
		}
		_, body, reason := biliDownload(ctx, locations{}, newTask([]string{ep34489}), 0)
		if body != nil || !strings.Contains(reason, "登录") {
			t.Fatal("invalid playback state allowed")
		}
	}
}

func TestBiliPlayChoices(t *testing.T) {
	r := sampleBili(t)
	track := r.Info.Dash.Video[0]
	track.ID, track.Height, track.Width, track.Codecid = 120, 2160, 3840, 12
	track.URL = "https://example.bilivideo.com/4k.m4s"
	r.Info.Dash.Video = append(r.Info.Dash.Video, track)
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return r })
	for q, h := range map[string]int{"best": 2160, "720": 720, "1080": 1080} {
		plan := biliResolve(ctx, videoTarget{url: ep34489}, q, false)
		if len(plan.item.Options) != 4 || plan.item.Height != h {
			t.Fatalf("preference %s, height %d", q, plan.item.Height)
		}
	}
	r.Preview = true
	_, body, reason := biliDownload(ctx, locations{}, newTask([]string{ep34489}), 0)
	if len(body) > 0 || !strings.Contains(reason, "仅可试看") {
		t.Fatal("stale access after account change")
	}
}
