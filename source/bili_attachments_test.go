package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// 通过固定元数据响应同时检查游客和登录会话。测试不会访问公网媒体。
func TestBiliAttachmentInfo(t *testing.T) {
	before := http.DefaultTransport
	defer func() { http.DefaultTransport = before }()
	const bv = "BV1GJ411x7h7"
	const url = biliHome + "video/" + bv + "?p=1"
	const cover = "https://i0.hdslb.com/picture.jpg"
	const first = "https://aisubtitle.hdslb.com/caption.json?example=1"
	const second = "https://i0.hdslb.com/en.json"
	const rows = `[
		{"lan":"zh-Hans","subtitle_url":"//aisubtitle.hdslb.com/caption.json?example=1#ignored"},
		{"lan":"en","subtitle_url":"https://i0.hdslb.com/en.json"},
		{"lan":"en","subtitle_url":"https://i0.hdslb.com/duplicate.json"},
		{"lan":"ja","subtitle_url":"https://i0.hdslb.com.evil.test/fake"},
		{"lan":"../file","subtitle_url":"https://i0.hdslb.com/fake"},
		{"lan":"bad","subtitle_url":"https://i0.hdslb.com:8080/fake"},
		{"lan":"ko","subtitle_url":"https://user@i0.hdslb.com/fake"},
		{"lan":"fr","subtitle_url":"http://i0.hdslb.com/fake"},
		{"lan":"de","subtitle_url":"https://i0.hdslb.com/locked","content_protection":1}
	]`
	var direct []biliSubtitle
	if err := json.Unmarshal([]byte(rows), &direct); err != nil {
		t.Fatal(err)
	}
	lookups, plays, subs := 0, 0, 0
	mode := ""
	http.DefaultTransport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.bilibili.com" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected request")
		}
		var body string
		switch req.URL.Path {
		case "/x/web-interface/view":
			lookups++
			body = `{"data":{"bvid":"BV1GJ411x7h7","pic":"//i0.hdslb.com/picture.jpg?ignored=1","pages":[{"page":1,"cid":11},{"page":2,"cid":22}]}}`
		case "/x/player/wbi/playurl":
			plays++
			if req.URL.Query().Get("cid") != "22" {
				t.Fatal("wrong public play CID")
			}
			body = `{"data":{"quality":80,"timelength":60000,"durl":[{"length":60000,"url":"https://a.bilivideo.com/test.mp4"}]}}`
		case "/x/player/wbi/v2":
			subs++
			if req.URL.RawQuery != "bvid="+bv+"&cid=22" {
				t.Fatal("wrong subtitle target")
			}
			body = `{"data":{"cid":22,"subtitle":{"subtitles":` + rows + `}}}`
			if mode == "wrong-cid" {
				body = strings.Replace(body, `"cid":22`, `"cid":23`, 1)
			}
		case "/pgc/view/web/season":
			lookups++
			body = `{"result":{"episodes":[{"id":1,"cover":"https://i0.hdslb.com/other.jpg"}],"section":[{"episodes":[{"id":34489,"cover":"http://i0.hdslb.com/picture.jpg","cid":22,"bvid":"BV1GJ411x7h7"}]}]}}`
			if mode == "missing" {
				body = strings.Replace(body, "34489", "34480", 1)
			}
		default:
			t.Fatal("unexpected route")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	target := videoTarget{url: url, cid: 22}
	check := func(ctx context.Context, v videoTarget, want bool) {
		t.Helper()
		img, lines, msg := biliAttachmentInfo(ctx, v, want)
		if img != cover || msg != "" || want && (len(lines) != 2 || lines["zh-hans"] != first || lines["en"] != second) || !want && len(lines) != 0 {
			t.Fatal("unexpected allowed result", len(lines), msg)
		}
	}
	reject := func(ctx context.Context, v videoTarget) {
		t.Helper()
		img, lines, msg := biliAttachmentInfo(ctx, v, true)
		if img != "" || len(lines) != 0 || msg == "" || strings.Contains(msg, "https:") {
			t.Fatal("unverified links or missing failure")
		}
	}
	check(t.Context(), target, false)
	if lookups != 1 || plays != 1 || subs != 0 {
		t.Fatal("cover-only requested extra data")
	}
	check(t.Context(), target, true)
	if lookups != 2 || plays != 2 || subs != 1 {
		t.Fatal("guest metadata request count")
	}
	mode = "wrong-cid"
	reject(t.Context(), target)
	reject(t.Context(), videoTarget{url: url, cid: 99})
	saved := subs
	session := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
		if q.Download || q.AudioOnly {
			t.Fatal("attachments requested media")
		}
		if q.Subtitles {
			if q.BVID != bv || q.CID != 22 || q.Ep != 0 {
				t.Fatal("wrong subtitle query")
			}
			if mode == "signed-out" {
				return biliResult{Access: "public"}
			}
			return biliResult{Access: "login", Subtitles: direct}
		}
		if q.Ep != 34489 && q.CID != 22 {
			t.Fatal("wrong playback identity")
		}
		r := sampleBili(t)
		r.Preview, r.Protected = mode == "preview", mode == "protected"
		return r
	})
	mode = ""
	check(session, target, true)
	check(session, videoTarget{url: ep34489}, true)
	for _, mode = range []string{"signed-out", "preview", "protected", "missing"} {
		reject(session, videoTarget{url: ep34489})
	}
	if subs != saved {
		t.Error("authenticated lookup leaked into public requests")
	}
}

func TestBiliJSONRoundTrip(t *testing.T) {
	s := "春天 🌱 日本語 Café \"\n\t"
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	data := biliJSON(raw)
	for _, b := range data {
		if b >= 128 {
			t.Fatal("non-ASCII input on tool pipe")
		}
	}
	var got string
	if json.Unmarshal(data, &got) != nil || got != s {
		t.Fatal("title corrupted")
	}
}
