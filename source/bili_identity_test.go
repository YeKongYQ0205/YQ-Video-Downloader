package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 模拟用户选中第二 P 后，投稿者交换分 P 顺序、撤下该 P 或将投稿改为跳转。
// 解析、直接下载、重启和重试都要找回同一 CID，不能按当前位置下载另一个视频。
func TestBiliPartIdentity(t *testing.T) {
	before := http.DefaultTransport
	defer func() { http.DefaultTransport = before }()
	const bv = "BV1GJ411x7h7"
	const url = "https://www.bilibili.com/video/" + bv
	pages := `"pages":[{"page":1,"cid":101,"part":"甲"},{"page":2,"cid":202,"part":"乙"}]`
	http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/x/web-interface/view" || r.URL.Query().Get("bvid") != bv {
			t.Fatal("unexpected metadata request")
		}
		body := `{"code":0,"data":{"bvid":"` + bv + `","title":"投稿",` + pages + `}}`
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	var calls []int64
	ctx := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
		calls = append(calls, q.CID)
		if q.CID != 202 || q.BVID != bv {
			t.Errorf("unexpected playback target: %s %d", q.BVID, q.CID)
		}
		sample := sampleBili(t)
		sample.Title = ""
		return sample
	})
	list := inspect(ctx, locations{}, videoTarget{url: url}, true, "best")
	if len(list.rows) != 2 {
		t.Fatal("unexpected parts", list.warning)
	}
	c := videoCatalog{id: "batch", groups: []inspection{list}}
	c.combine()
	b, ok := c.selection(request{ID: c.id, Selected: []int{2}})
	if !ok || !slices.Equal(b.CIDs, []int64{202}) || c.rows[1].item.Series != "投稿" || c.rows[1].item.Episode != "2" {
		t.Fatal("selection failed")
	}
	p, _ := parallelFixture(t)
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.save(b); err != nil {
		t.Fatal(err)
	}
	b, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	pages = `"pages":[{"page":1,"cid":202,"part":"乙"},{"page":2,"cid":101,"part":"甲"}]`
	row := biliResolve(ctx, c.rows[1].target, "best", false).item
	if !strings.Contains(row.Title, "乙") || row.Status != "resolved" {
		t.Error("resolution lost original part", row.Title)
	}
	_, data, msg := biliDownload(ctx, p, b, 0)
	var desc struct{ ID, Title string }
	if msg != "" || json.Unmarshal(data, &desc) != nil || !strings.Contains(desc.Title, "乙") || desc.ID != bv+"-cid202" || len(calls) != 2 {
		t.Error("direct download lost original part", msg)
	}
	for _, changed := range []string{
		`"pages":[{"page":2,"cid":101,"part":"甲"}]`,
		`"redirect_url":"https://www.bilibili.com/bangumi/play/ep34489"`,
	} {
		pages = changed
		_, payload, msg := biliDownload(ctx, p, b, 0)
		if msg != biliPartChanged || len(payload) != 0 || len(calls) != 2 {
			t.Error("unexpected fallback for removed part")
		}
	}
}

// 同 BV 中只勾选两项，每轮请求一次公共目录、各一次播放信息。正式下载须再独立核验。
func TestBiliPartLookupScope(t *testing.T) {
	before := http.DefaultTransport
	defer func() { http.DefaultTransport = before }()
	const bv = "BV1GJ411x7h7"
	var lookups, plays atomic.Int32
	http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/x/web-interface/view" || r.URL.Query().Get("bvid") != bv {
			t.Error("unexpected metadata request")
			return nil, io.ErrUnexpectedEOF
		}
		lookups.Add(1)
		// 选中第 1、3 P 后投稿调整顺序，原第 3 P 现在排在第 2 P。
		body := `{"data":{"bvid":"BV1GJ411x7h7","title":"合集","pages":[{"page":1,"cid":11},{"page":2,"cid":33},{"page":3,"cid":22}]}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	answer := sampleBili(t)
	ctx = usingBili(ctx, func(_ context.Context, q biliQuery) biliResult {
		plays.Add(1)
		if q.BVID != bv || q.CID != 11 && q.CID != 33 {
			t.Errorf("unexpected CID %d", q.CID)
		}
		return answer
	})
	var video biliVideo
	if err := json.Unmarshal([]byte(`{"data":{"bvid":"BV1GJ411x7h7","title":"合集","pages":[{"page":1,"cid":11},{"page":2,"cid":22},{"page":3,"cid":33}]}}`), &video); err != nil {
		t.Fatal(err)
	}
	c := videoCatalog{id: "batch", phase: "results", groups: []inspection{video.list(0)}}
	c.combine()
	defer c.close()
	c.rows[1].item.Size = 8000
	req := request{ID: c.id, Action: "resolve", Quality: "best", Concurrency: 2, Selected: []int{3, 1}}
	for i := 1; i <= 2; i++ {
		c.handle(ctx, locations{}, req, func(view) {}, func(msg string) { t.Fatal(msg) })
		for c.phase == "resolving" {
			select {
			case update := <-c.updates:
				c.receive(update, func(view) {})
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if int(lookups.Load()) != i || int(plays.Load()) != i*2 || c.rows[1].item.Size != 8000 || c.rows[2].item.Episode != "3" {
			t.Fatalf("round %d: details=%d playback=%d", i, lookups.Load(), plays.Load())
		}
	}
	b, ok := c.selection(request{ID: c.id, Selected: []int{3}})
	if !ok || !slices.Equal(b.CIDs, []int64{33}) {
		t.Fatal("selection lost the original CID")
	}
	if _, msg := biliDownloads(ctx, locations{}, b, 0); msg != "" || lookups.Load() != 3 || plays.Load() != 5 {
		t.Fatal("download skipped independent check", msg)
	}
}

// 缺少标识的旧记录仍可恢复。错位的、新增在非 BV 条目上的标识不得参与恢复。
func TestBiliSavedIdentityValidation(t *testing.T) {
	b := newTask([]string{"https://example.test/1.mp4", "https://www.bilibili.com/video/BV1GJ411x7h7?p=2"})
	b.Selection = []int{0, 0}
	b.Expanded = true
	data, _ := json.Marshal(b)
	for _, tc := range []struct {
		ids string
		ok  bool
	}{
		{"", true}, {"[0,202]", true}, {"[1,202]", false}, {"[0]", false}, {"[0,-2]", false}, {"[0,9007199254740992]", false},
	} {
		raw := string(data)
		if tc.ids != "" {
			raw = raw[:len(raw)-1] + `,"cids":` + tc.ids + "}"
		}
		var got task
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatal(err)
		}
		if got.validSelection() != tc.ok {
			t.Errorf("unexpected validation for cids %s", tc.ids)
		}
	}
}

func TestSelectionRequiresCanonicalPageAndMatchingIdentity(t *testing.T) {
	b := newTask([]string{statusVideo + "?p=1"})
	b.Expanded, b.Selection, b.CIDs = true, []int{0}, []int64{21}
	for _, tc := range []struct {
		page string
		cid  int64
		ok   bool
	}{
		{statusVideo + "?p=1", 21, true},
		{statusVideo + "?p=3", 21, true}, // same part after a reorder
		{statusVideo + "?p=1", 22, false},
		{statusVideo + "?p=1&token=private", 21, false},
		{statusVideo + "?p=1", -1, false},
		{"", 0, true}, // legacy metadata with no page
	} {
		b.Details = []mediaDetails{{Page: tc.page, CID: tc.cid}}
		if b.validSelection() != tc.ok {
			t.Errorf("page %q with CID %d, want %t", tc.page, tc.cid, tc.ok)
		}
	}
}
