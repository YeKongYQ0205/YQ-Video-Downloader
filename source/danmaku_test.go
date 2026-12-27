package main

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const sampleDanmakuXML = `<?xml version="1.0" encoding="UTF-8"?><i>
<chatserver>unused</chatserver><chatid>22</chatid><maxlimit>1000</maxlimit>
<d p="5.100,4,25,65280,123,0,private_id,8877">固定 &amp; &lt;信息&gt;</d>
<d p="0.021,1,25,16711680,456,0,private_id,1122">弹幕{\r}\N
Dialogue: hi</d>
<d p="0.1,6,36,16777215,567,0,private_id,2233">反向</d>
<d p="3.5,5,18,16777215,234,0,private_id,5566">顶部</d>
<d p="8.8,1,25,0">已超出时长</d>
<d p="0.8,8,25,0">脚本内容</d>
<d p="0.8,1,25,0">https://invalid.example/?token=redacted</d>
</i>`

func TestDanmakuBiliProjection(t *testing.T) {
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	target := videoTarget{url: biliHome + "video/BV1GJ411x7h7?p=1", cid: 22}
	views, plays, subtitles, comments := 0, 0, 0, 0
	mode := ""
	http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected credentials")
		}
		var body string
		status := 200
		switch r.URL.Host + r.URL.Path {
		case "api.bilibili.com/x/web-interface/view":
			views++
			body = `{"data":{"bvid":"BV1GJ411x7h7","pages":[{"page":1,"cid":11},{"page":2,"cid":22}]}}`
		case "comment.bilibili.com/22.xml":
			comments++
			body = sampleDanmakuXML
			switch mode {
			case "empty":
				body = `<i><chatid>22</chatid></i>`
			case "limited":
				status = 429
			case "bad":
				body = `<html>error</html>`
			}
		default:
			t.Fatal("wrong host or part")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	base := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
		if q.CID != 22 || q.BVID != "BV1GJ411x7h7" || q.Download {
			t.Fatal("wrong playback identity")
		}
		if q.Subtitles {
			subtitles++
			if mode == "logout" {
				return biliResult{Access: "public"}
			}
			return biliResult{Access: "login", ViewPoints: json.RawMessage(`[{"from":0,"to":6,"content":"第一章"}]`)}
		}
		plays++
		r := sampleBili(t)
		r.Preview, r.Protected = mode == "preview", mode == "protected"
		return r
	})
	ctx := withBiliAttachmentCache(base)
	p := locations{}
	formats := []string{"json", "ass", "xml"}
	files, msg := fetchDanmaku(ctx, p, target, formats, 6000)
	if msg != "" || len(files) != 3 {
		t.Fatalf("files=%d, msg=%s", len(files), msg)
	}
	var lines []danmakuLine
	if err := json.Unmarshal(files["json"], &lines); err != nil || len(lines) != 4 {
		t.Fatal("json list", err)
	}
	if lines[0].TimeMS != 21 || lines[3].Text != "固定 & <信息>" {
		t.Fatal("wrong sorting/content")
	}
	back, err := parseDanmakuXML(t.Context(), files["xml"], 22, 6000)
	if err != nil || len(back) != 4 || back[0] != lines[0] || back[3] != lines[3] {
		t.Fatal("xml round trip", err)
	}
	for _, data := range files {
		for _, blocked := range []string{"private_id", "8877", "脚本内容", "已超出时长", "invalid.example", "unused"} {
			if bytes.Contains(data, []byte(blocked)) {
				t.Fatal("unexpected identifying or untrusted field")
			}
		}
	}
	ass := string(files["ass"])
	for _, want := range []string{`\move(1920,122`, `\an8\pos(960,694)`, `\an8\pos(960,14)`, `\1c&H0000FF&`, "0:00:00.02,0:00:06.00", "｛＼r｝＼N"} {
		if !strings.Contains(ass, want) {
			t.Fatal("missing", want)
		}
	}
	if strings.Count(ass, "\nDialogue:") != 4 {
		t.Fatal("untrusted ASS event")
	}
	if _, _, problem := biliAttachmentInfo(ctx, target, true); problem != "" {
		t.Fatal(problem)
	}
	ch, problem := fetchChapters(ctx, p, target, 6000)
	if problem != "" || len(ch) != 1 || ch[0].Title != "第一章" || views != 1 || plays != 1 || subtitles != 1 || comments != 1 {
		t.Fatal("metadata not reused", views, plays, subtitles, comments)
	}
	if _, msg := fetchDanmaku(ctx, p, videoTarget{url: target.url, cid: 123}, formats, 6000); msg == "" || comments != 1 {
		t.Fatal("stale part accepted")
	}
	for _, mode = range []string{"preview", "protected"} {
		if _, msg := fetchDanmaku(withBiliAttachmentCache(base), p, target, formats, 6000); msg == "" || comments != 1 {
			t.Fatal(mode)
		}
	}
	mode = "logout"
	if _, msg := fetchChapters(withBiliAttachmentCache(base), p, target, 6000); msg == "" || msg == "未提供。" {
		t.Fatal("lost session accepted")
	}
	for _, mode = range []string{"empty", "limited", "bad"} {
		got, msg := fetchDanmaku(base, p, target, formats, 6000)
		if len(got) != 0 || msg == "" || (msg == "未提供。") != (mode == "empty") {
			t.Fatal(mode, msg)
		}
	}
}

func TestDanmakuEpisodeCID(t *testing.T) {
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	http.DefaultTransport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host + req.URL.Path {
		case "api.bilibili.com/pgc/view/web/season":
			if req.URL.Query().Get("ep_id") != "34489" {
				t.Fatal("wrong episode")
			}
			body = `{"result":{"episodes":[{"id":34489,"cid":22}]}}`
		case "comment.bilibili.com/22.xml":
			body = sampleDanmakuXML
		default:
			t.Fatal("wrong endpoint")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	base := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
		if q.Ep != 34489 || q.Subtitles || q.Download {
			t.Fatal("wrong episode metadata request")
		}
		return sampleBili(t)
	})
	target := videoTarget{url: ep34489}
	ctx := withAttachmentCache(base, []string{"danmaku-ass", "chapters"})
	files, msg := fetchDanmaku(ctx, locations{}, target, []string{"ass"}, 6000)
	if msg != "" || len(files) != 1 || !bytes.Contains(files["ass"], []byte("反向")) {
		t.Fatal("episode without BV number", msg)
	}
	if _, msg := fetchChapters(ctx, locations{}, target, 6000); msg != "未提供。" {
		t.Fatal("missing chapter status", msg)
	}
}

func TestDanmakuAvoidOverlap(t *testing.T) {
	var rows []danmakuLine
	for _, mode := range []int{1, 4, 5, 6} {
		for range 16 {
			rows = append(rows, danmakuLine{Mode: mode, Size: 25, Text: "密集"})
		}
	}
	// 首批占满 11 条滚动行和 4 条固定行。首条离屏前不能逆向驶入同一行。
	rows = append(rows, danmakuLine{TimeMS: 800, Mode: 6, Size: 25, Text: "反向冲突"})
	rows = append(rows, danmakuLine{TimeMS: 800, Mode: 1, Size: 25, Text: "同向可用"})
	rows = append(rows, danmakuLine{TimeMS: 7000, Mode: 6, Size: 25, Text: "离屏后可用"})
	ass := string(renderDanmakuASS(rows, 0))
	if strings.Count(ass, "\nDialogue:") != 17 || strings.Contains(ass, "反向冲突") ||
		!strings.Contains(ass, "同向可用") || !strings.Contains(ass, "离屏后可用") {
		t.Fatal("overlapping events or stale occupied lanes")
	}
	archived, err := parseDanmakuXML(t.Context(), renderDanmakuXML(rows, 22), 22, 0)
	if err != nil || len(archived) != len(rows) {
		t.Fatal("display density limit applied to archive")
	}
}

func TestDanmakuXMLBounds(t *testing.T) {
	for _, input := range []string{"<i>", "<i/><i/>", "not xml", "<i><chatid>123</chatid></i>", "<!DOCTYPE d><i/>", "<i><d>truncated"} {
		if _, err := parseDanmakuXML(t.Context(), []byte(input), 22, 6000); err == nil {
			t.Fatal("accepted invalid data")
		}
	}
	for _, props := range []string{"", "NaN,1,25,0", "-1,1,25,1234", "1,42,25,1", "1,5,0,1", "1,1,25,16777216"} {
		if _, ok := parseDanmakuLine(props, "test", 6000); ok {
			t.Fatal(props)
		}
	}
	for _, encoding := range []string{"gzip", "deflate", "raw"} {
		var out bytes.Buffer
		var w io.WriteCloser
		switch encoding {
		case "gzip":
			w = gzip.NewWriter(&out)
		case "deflate":
			w = zlib.NewWriter(&out)
		case "raw":
			w, _ = flate.NewWriter(&out, flate.DefaultCompression)
			encoding = "deflate"
		}
		if _, err := io.WriteString(w, sampleDanmakuXML); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		data, err := decodeDanmakuResponse(out.Bytes(), encoding)
		if err != nil || string(data) != sampleDanmakuXML {
			t.Fatal("decompression", err)
		}
	}
	if _, err := decodeDanmakuResponse([]byte("bad"), "gzip"); err == nil {
		t.Fatal("corrupt compression")
	}
}

func TestDanmakuCombinedASS(t *testing.T) {
	rows, err := parseDanmakuXML(t.Context(), []byte(sampleDanmakuXML), 22, 6000)
	if err != nil {
		t.Fatal(err)
	}
	ass := renderDanmakuASS(rows, 6000)
	srt := []byte("\ufeff1\r\n00:00:00,010 --> 00:00:01,990\r\n<i>开头</i>\r\n第二行\r\n\r\n2\r\n00:00:05,100 --> 00:00:08,700\r\n{\\r}last\r\n\r\n")
	combined, err := combineDanmakuASS(ass, srt, 6000)
	if err != nil || bytes.Count(combined, []byte("\nDialogue: 1,")) != 2 || !bytes.HasPrefix(combined, ass) {
		t.Fatal("combination", err)
	}
	for _, want := range []string{`开头\N第二行`, "0:00:05.10,0:00:06.00,Caption", "｛＼r｝last"} {
		if !bytes.Contains(combined, []byte(want)) {
			t.Fatal("missing", want)
		}
	}
	for _, invalid := range []string{"", "x", "1\n00:60:00,000 --> 00:61:00,000\ninvalid\n", "1\n00:01:01,000 --> 00:01:02,000\nout of bounds\n"} {
		if _, err := combineDanmakuASS(ass, []byte(invalid), 6000); err == nil {
			t.Fatal("accepted malformed/empty track")
		}
	}
}

func TestDanmakuFFmpegReadback(t *testing.T) {
	p := locations{bin: os.Getenv("VB_BIN")}
	if p.bin == "" {
		t.Skip("VB_BIN required for local ASS parsing")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ass := renderDanmakuASS([]danmakuLine{{TimeMS: 100, Size: 25, Mode: 1, Color: 0xffffff, Text: "移动弹幕"}}, 4000)
	combined, err := combineDanmakuASS(ass, []byte("1\n00:00:00,000 --> 00:00:03,500\n字幕\n"), 4000)
	if err != nil {
		t.Fatal(err)
	}
	cmd := dyTool(ctx, p, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "pipe", "-f", "ass", "-i", "pipe:0", "-map", "0:s:0", "-c:s", "copy", "-f", "matroska", "pipe:1")
	cmd.Stdin = bytes.NewReader(combined)
	mkv, err := cmd.Output()
	if err != nil {
		t.Fatal("mux", err)
	}
	read := dyTool(ctx, p, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "pipe", "-f", "matroska", "-i", "pipe:0", "-map", "0:s:0", "-c:s", "copy", "-f", "ass", "pipe:1")
	read.Stdin = bytes.NewReader(mkv)
	out, err := read.Output()
	if err != nil || !bytes.Contains(out, []byte("移动弹幕")) || !bytes.Contains(out, []byte("字幕")) || !bytes.Contains(out, []byte(`\move(`)) {
		t.Fatal("read back ASS", err)
	}
}
