package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestChapterBoundaries(t *testing.T) {
	generic := `[
		{"start_time":4.5,"end_time":10.2,"title":"正文"},
		{"start_time":4.5,"end_time":8,"title":"重复起点"},
		{"start_time":0,"title":"开\n头"},
		{"start_time":8.2,"end_time":15,"title":"结束"},
		{"start_time":8.4,"end_time":8.1,"title":"倒序"},
		{"start_time":2,"title":""},
		{"start_time":-1,"title":"片外"},
		{"start_time":19,"title":"片外"},
		{"start_time":1,"title":"https://example.invalid/?token=testangle"},
		{"title":"缺起点"}
	]`
	ch, problem := decodeChapters([]byte(generic), false, 10000)
	expected := []mediaChapter{{0, 4500, "开 头"}, {4500, 8200, "正文"}, {8200, 10000, "结束"}}
	if problem != "" || !slices.Equal(ch, expected) {
		t.Fatalf("chapter dates: %+v %s", ch, problem)
	}
	bili := `[{"from":0,"to":4.5,"content":"开 头"},{"from":4.5,"content":"正文"},{"from":8.2,"content":"结束"}]`
	ch, problem = decodeChapters([]byte(bili), true, 10000)
	if problem != "" || !slices.Equal(ch, expected) {
		t.Fatalf("player chapter points: %+v %s", ch, problem)
	}
	for _, data := range []string{"", "[]", "null", `[{"start_time":0,"title":"开始"}]`} {
		if _, problem := decodeChapters([]byte(data), false, 0); problem != "未提供。" {
			t.Fatalf("not an available chapter: %q", problem)
		}
	}
	for _, data := range []string{`[{"title":12}]`, `[{"from":0`, `[] {}`, `[` + strings.Repeat("{},", chapterLimit) + `{}]`} {
		if _, problem := decodeChapters([]byte(data), false, 0); problem != chapterFailure {
			t.Fatal("malformed or oversize chapter response")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, msg := fetchChapters(ctx, locations{}, videoTarget{url: "https://example.invalid/fixture"}, 0); msg == "" {
		t.Fatal("cancelled request")
	}
}

func TestChapterBiliGuest(t *testing.T) {
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	mode := ""
	http.DefaultTransport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.bilibili.com" || req.Header.Get("Cookie") != "" {
			t.Fatal("wrong request")
		}
		body := ""
		switch req.URL.Path {
		case "/x/web-interface/view":
			body = `{"data":{"bvid":"BV1GJ411x7h7","pages":[{"page":1,"cid":22}]}}`
		case "/x/player/wbi/playurl":
			body = `{"data":{"quality":80,"timelength":60000,"durl":[{"length":60000,"url":"https://a.bilivideo.com/test.mp4"}]}}`
		case "/x/player/wbi/v2":
			if req.URL.Query().Get("cid") != "22" {
				t.Fatal("mismatched request")
			}
			body = `{"data":{"cid":22,"view_points":[{"from":0,"to":10,"content":"序章"},{"from":10,"to":120,"content":"正片"}]}}`
			switch mode {
			case "wrong":
				body = strings.Replace(body, `"cid":22`, `"cid":23`, 1)
			case "none":
				body = `{"data":{"cid":22}}`
			case "preview":
				body = `{"data":{"cid":22,"is_preview":true}}`
			case "denied":
				body = `{"code":-403}`
			}
		default:
			t.Fatal("unexpected route")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	target := videoTarget{url: biliHome + "video/BV1GJ411x7h7", cid: 22}
	ctx := t.Context()
	ch, problem := fetchChapters(ctx, locations{}, target, 0)
	if problem != "" || !slices.Equal(ch, []mediaChapter{{0, 10000, "序章"}, {10000, 60000, "正片"}}) {
		t.Fatalf("guest chapters: %+v %s", ch, problem)
	}
	for _, mode = range []string{"wrong", "none", "denied", "preview"} {
		ch, problem = fetchChapters(ctx, locations{}, target, 0)
		if len(ch) != 0 || problem == "" || (problem == "未提供。") != (mode == "none") {
			t.Fatal(mode, problem)
		}
	}
}

func TestChapterGenericSharedProbe(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("VB_BIN required for local metadata extractor")
	}
	t.Setenv("NO_PROXY", "*")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			requests.Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><title>local</title></head><body><video controls poster="/poster.jpg"><source src="/video.mp4" type="video/mp4"><track kind="subtitles" src="/en.vtt" srclang="en"></video></body></html>`)
		default:
			t.Error("unexpected additional media request")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := withAttachmentCache(t.Context(), []string{"cover", "en", "chapters"})
	p, target := locations{bin: bin}, videoTarget{url: server.URL + "/page"}
	var cover, subs attachmentSource
	if msg := cover.inspect(ctx, p, target, []string{"cover"}); msg != "" || cover.cover != server.URL+"/poster.jpg" {
		t.Fatal("expected cover", msg)
	}
	first := requests.Load()
	if msg := subs.inspect(ctx, p, target, []string{"en"}); msg != "" || len(subs.tracks) != 1 || subs.tracks[0].lang != "en" {
		t.Fatal("expected subtitle", msg)
	}
	if ch, msg := fetchChapters(ctx, p, target, 10000); len(ch) != 0 || msg != "未提供。" {
		t.Fatal("unexpected chapter status", msg)
	}
	if first == 0 || requests.Load() != first {
		t.Fatal("mixed export used multiple probes", first, requests.Load())
	}
	other := videoTarget{url: server.URL + "/page?next=2"}
	if _, msg := fetchChapters(ctx, p, other, 10000); msg != "未提供。" || requests.Load() <= first {
		t.Fatal("another item reused the previous probe", msg)
	}
}
