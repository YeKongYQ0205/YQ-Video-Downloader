package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSourceNamingFields(t *testing.T) {
	var v biliVideo
	if err := json.Unmarshal([]byte(`{"data":{"bvid":"BV1xx411c7mD","title":"散步","owner":{"name":"小林"},"pubdate":1735660800,"pages":[{"page":1,"cid":1}]}}`), &v); err != nil {
		t.Fatal(err)
	}
	b := v.list(0).rows[0].item
	if b.Author != "小林" || b.Published != "2025-01-01" {
		t.Fatal("bili author/date", b)
	}
	var season biliSeason
	if err := json.Unmarshal([]byte(`{"result":{"episodes":[{"id":34489,"title":"1","pub_time":"未定"}]}}`), &season); err != nil || len(season.list(0).rows) != 1 {
		t.Fatal("unknown optional publish time rejected an episode", err)
	}
	var d douyinResult
	if err := json.Unmarshal([]byte(`{"author":"小州","published":1735660800}`), &d); err != nil {
		t.Fatal(err)
	}
	src := dySample()
	d.Title, d.ID, d.Duration, d.Tracks, d.State = src.Title, src.ID, src.Duration, src.Tracks, src.State
	ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return d })
	p := inspect(ctx, locations{}, videoTarget{url: dyPage}, false, "best")
	if len(p.rows) != 1 || p.rows[0].item.Author != "小州" || p.rows[0].item.Published != "2025-01-01" {
		t.Fatal("douyin author/date", p.warning)
	}
}

func TestMetadataNamingAcrossSelectionAndRestore(t *testing.T) {
	row, ok := metadataRow(`{"title":"航行","uploader":"灯塔/工作室","release_date":"20251230","upload_date":"20251231","episode_number":9,"series":"星河"}`, videoTarget{url: "https://example.test/page"}, false)
	if !ok {
		t.Fatal("row")
	}
	row.item.Options = []formatOption{{selector: "V+A", Height: 720, Codec: "H.265", AudioRate: 192, AudioCodec: "AAC", Video: &videoMetrics{Size: 100}}}
	row.item.AudioTracks = []audioOption{{selector: "A", AudioRate: 192, AudioCodec: "AAC"}, {selector: "B", AudioRate: 96, AudioCodec: "AAC"}}
	c := videoCatalog{id: "x", rows: []candidate{row}}
	r := request{ID: "x", Selected: []int{1}, Formats: map[int]int{1: 1}, AudioTracks: map[int]int{1: 2}, Naming: "{作者} - {发布日期} - {来源} - {标题} [{画质} {编码} {音质}]"}
	b, ok := c.selection(r)
	if !ok {
		t.Fatal("metadata template was rejected")
	}
	raw, err := json.Marshal(b)
	var restored task
	if err != nil || json.Unmarshal(raw, &restored) != nil || !restored.validSelection() {
		t.Fatal("invalid restore")
	}
	if got := restored.stem(0, 0, ""); got != "灯塔_工作室 - 2025-12-30 - example.test - 航行 [720P H.265 AAC 96 kbps]" {
		t.Fatal(got)
	}
	r.Mode = "audio"
	r.Formats = nil
	if job, valid := c.selection(r); !valid || !strings.HasSuffix(job.stem(0, 0, ""), "[音频 AAC AAC 96 kbps]") {
		t.Fatal("audio choice was ignored")
	}
	r.Naming = "{作者} - {发布日期} - {音质}"
	r.AudioTracks = nil
	r.Mode = ""
	c.rows[0].item = itemView{Title: "片名"}
	if job, valid := c.selection(r); !valid || job.stem(0, 0, "") != "未知作者 - 未知日期 - 音质未知" {
		t.Fatal("missing metadata")
	}
}

func TestNamingOriginalEpisodeAndCodec(t *testing.T) {
	var season biliSeason
	season.Result.Title = "星河：旅程"
	for _, num := range []string{"1", "3", "11", "18"} {
		season.Result.Episodes = append(season.Result.Episodes, biliEpisode{ID: int64(100 + len(season.Result.Episodes)), Title: num, LongTitle: "片名"})
	}
	c := videoCatalog{id: "id", rows: season.list(0).rows}
	c.phase, c.total = "resolving", 2
	for _, j := range []int{3, 1} {
		ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return sampleBili(t) })
		result := inspect(ctx, locations{}, c.rows[j].target, false, "best")
		c.receive(inspectionUpdate{number: j, result: result}, func(view) {})
	}
	req := request{ID: c.id, Selected: []int{4, 2}, Formats: map[int]int{2: 2, 4: 1}, Naming: "{剧名} - 第{集号}集 [{画质} {编码}]"}
	b, ok := c.selection(req)
	if !ok || b.stem(0, 0, "") != "星河：旅程 - 第3集 [720P H.265]" || b.stem(1, 0, "") != "星河：旅程 - 第18集 [1080P H.264]" {
		t.Fatal("wrong season, episode, quality or codec", ok, b.Names)
	}
	if b.stem(1, 2160, "av01.0") != "星河：旅程 - 第18集 [2160P AV1]" {
		t.Fatal("final track ignored")
	}
	data, _ := json.Marshal(b)
	var saved task
	if json.Unmarshal(data, &saved) != nil || !saved.validSelection() || b.stem(1, 0, "") != saved.stem(1, 0, "") {
		t.Fatal("lost custom filename on resume")
	}
	saved.Names = saved.Names[:1]
	if saved.validSelection() {
		t.Fatal("misaligned names")
	}
	saved = b
	saved.Naming = "../{标题}"
	if saved.validSelection() {
		t.Fatal("unsafe restored template")
	}
	req.Naming = ""
	old, ok := c.selection(req)
	if !ok || len(old.Names) > 0 || old.Naming != "" {
		t.Fatal("changed default naming")
	}
}

func TestNamingSanitizeAndParts(t *testing.T) {
	for _, template := range []string{`..\{标题}`, "{格式}", "{标题}{", "{标题}}", "a:b", "{标题}\n{画质}", "%(title)s", "...", "{剧名}*", strings.Repeat("字", 81)} {
		if validNaming(template) {
			t.Errorf("accepted %q", template)
		}
	}
	var v biliVideo
	if err := json.Unmarshal([]byte(`{"data":{"title":"CON","bvid":"BV1234567890","pages":[{"page":4,"cid":41,"part":"A/B"},{"page":20,"cid":421,"part":"C:D"}]}}`), &v); err != nil {
		t.Fatal(err)
	}
	c := videoCatalog{id: "id", rows: v.list(0).rows}
	b, ok := c.selection(request{ID: c.id, Selected: []int{2}, Naming: "{剧名} - P{集号}"})
	if !ok || b.stem(0, 0, "") != "CON - P20" {
		t.Fatal("used filtered index instead of original P", b.Names)
	}
	b, ok = c.selection(request{ID: c.id, Selected: []int{1, 2}, Naming: "{剧名}"})
	if !ok || b.stem(0, 0, "") == b.stem(1, 0, "") || !filepath.IsLocal(b.stem(0, 0, "")+".mp4") {
		t.Fatal("colliding names or reserved device")
	}
	b, ok = c.selection(request{ID: c.id, Selected: []int{1}, Naming: "{标题}"})
	if !ok || strings.ContainsAny(b.stem(0, 0, ""), `\/:*?"<>|`) {
		t.Fatal("unsafe generated path")
	}
	b.Names[0].Title = strings.Repeat("长", 115)
	if len([]rune(b.stem(0, 0, ""))) > 90 {
		t.Fatal("unbounded")
	}
	b.Naming = "{序号}-{标题}-{画质}-{编码}"
	plan := douyinPlan{item: itemView{Title: "视频"}, track: douyinTrack{Codec: "hevc", Width: 1080, Height: 1920}}
	if got := dyName(b, 0, plan); !strings.HasSuffix(got, "-1080P-H.265.mp4") {
		t.Fatal("vertical name", got)
	}
}

func TestNamedFileFromDirectVideo(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for custom file naming")
	}
	t.Setenv("NO_PROXY", "*")
	p, _ := parallelFixture(t)
	p.bin = bin
	file := filepath.Join(t.TempDir(), "clip.mp4")
	if err := exec.Command(filepath.Join(bin, "ffmpeg.exe"), "-v", "error", "-f", "lavfi", "-i", "color=blue:s=320x180:r=12:d=0.4", "-c:v", "mpeg4", file).Run(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }))
	defer srv.Close()
	c := videoCatalog{id: "test", rows: []candidate{{target: videoTarget{url: srv.URL + "/clip.mp4"}, item: itemView{Title: "片名 / 测试", Series: "星河", Episode: "19"}}}}
	req := request{ID: c.id, Selected: []int{1}, Naming: "{剧名} - {集号} - {画质} - {编码}"}
	b, ok := c.selection(req)
	if !ok {
		t.Fatal("rejected request")
	}
	b.Concurrency = 1
	e := runBatchTest(t, p, b, attempt)
	path := filepath.Join(p.out(b), "星河 - 19 - 180P - MPEG-4.mp4")
	got, err := os.ReadFile(path)
	want, _ := os.ReadFile(file)
	if !e.ok || err != nil || string(want) != string(got) || p.verifiedCount(b, 0) != 1 {
		t.Fatal("unexpected name or bytes", e.ok, e.state.Message, err)
	}
}

// 1000 行的预检不能在桌面窗口等待时反复分配大型替换器。长标题仍要保留集号和技术参数。
func TestNamingLargePlan(t *testing.T) {
	p, _ := parallelFixture(t)
	c := videoCatalog{id: "many"}
	r := request{Action: "plan", ID: c.id, Naming: "{剧名} - {标题} - 第{集号}集 [{画质} {编码}]", Concurrency: 5}
	for i := 1; i <= 1000; i++ {
		u := "https://example.test/" + strconv.Itoa(i)
		row := candidate{target: videoTarget{url: u}, item: itemView{Link: i, Title: strings.Repeat("演示标题", 28), Series: strings.Repeat("系列", 55), Height: 1080, Codec: "avc1", Size: 5120}}
		c.rows = append(c.rows, row)
		r.Selected = append(r.Selected, i)
	}
	t0 := time.Now()
	b, plan := p.review(&c, r, p.root, p.history())
	t.Logf("1000 selected items: %v", time.Since(t0))
	if plan.Block != "" || len(b.Names) != 1000 || plan.OutputNeed != 5120000 || !strings.Contains(b.stem(999, 0, ""), "第1000集 [1080P H.264]") {
		t.Fatal("large plan or long template", plan.Block)
	}
	if validNaming("{集{剧名}号}") {
		t.Fatal("nested mixed field")
	}
}
