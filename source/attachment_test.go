package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func attachmentPNG(t *testing.T) []byte {
	t.Helper()
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return imageData.Bytes()
}

func TestAttachmentGenericPage(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for local extractor and FFmpeg")
	}
	t.Setenv("NO_PROXY", "*")
	pngData := attachmentPNG(t)
	var covers, subs, movies atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><head><title>fixture</title></head><body><video poster='/image.jpg' controls><source src='/video.mp4' type='video/mp4'><track kind='subtitles' src='/english.vtt' srclang='en' label='English'></video></body></html>")
		case "/image.jpg":
			covers.Add(1)
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngData)
		case "/english.vtt":
			subs.Add(1)
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00:01.100 --> 00:00:02.500\nHello!\n\n")
		case "/video.mp4":
			movies.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "not a real movie")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p, _ := parallelFixture(t)
	p.bin = bin
	b := newTask([]string{server.URL + "/page"})
	b.Expanded, b.Selection = true, []int{0}
	b.Mode, b.Cover, b.Subtitles = "extras", true, []string{"en", "ja"}
	b.Naming, b.Names = "{标题}", []nameFields{{Episode: "01", Title: "样例 01"}}
	if os.MkdirAll(p.out(b), 0700) != nil || p.prepareParts() != nil {
		t.Fatal("setup")
	}
	save := func() string { return p.saveExtras(t.Context(), b, 0, &view{}, func(view) {}) }
	if got := save(); got != "日语字幕未提供。" {
		t.Fatal("missing track status", got)
	}
	if got, err := os.ReadFile(filepath.Join(p.out(b), "样例 01.cover.png")); err != nil || !bytes.Equal(got, pngData) {
		t.Fatal("not the original PNG", err)
	}
	if got, err := os.ReadFile(filepath.Join(p.out(b), "样例 01.en.srt")); err != nil || !bytes.Contains(got, []byte("00:00:01,100 --> 00:00:02,500")) || !bytes.Contains(got, []byte("Hello!")) {
		t.Fatal("not valid SRT", string(got), err)
	}
	if got := save(); got != "日语字幕未提供。" || covers.Load() != 1 || subs.Load() != 1 || movies.Load() != 0 {
		t.Fatal("retry repeated successful requests or fetched video", got, covers.Load(), subs.Load(), movies.Load())
	}
}

func TestAttachmentBiliLanguages(t *testing.T) {
	p, b := parallelFixture(t)
	if err := os.MkdirAll(p.out(b), 0700); err != nil {
		t.Fatal(err)
	}
	s := attachmentSource{site: "bili", cover: "https://i0.hdslb.com/a.jpg"}
	for _, lang := range []string{"en-US", "zh-tw", "zh_CN", "ai-zh", "ja", "ko"} {
		s.tracks = append(s.tracks, attachmentTrack{lang: lang, Ext: "bcc", URL: "https://aisubtitle.hdslb.com/" + lang + "?fixture=1", auto: lang == "ai-zh"})
	}
	pngData := attachmentPNG(t)
	client := s.client()
	client.Transport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Referer") != biliHome || r.Header.Get("Cookie") != "" {
			t.Error("unexpected headers")
		}
		data := pngData
		if r.URL.Hostname() == "aisubtitle.hdslb.com" {
			data = []byte(fmt.Sprintf("{\"body\":[{\"from\":59.9999,\"to\":3600.501,\"content\":\"%s\\n字幕\"},{\"from\":-1,\"to\":1,\"content\":\"invalid\"}]}", r.URL.Path[1:]))
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	names := map[string]string{}
	record := func(kind, name string) error { names[kind] = name; return nil }
	needed := []string{"en", "zh-Hans", "zh-Hant", "ja", "ko", "cover"}
	if msg := s.save(t.Context(), p, b, "第一集", needed, record, client); msg != "" {
		t.Fatal(msg)
	}
	if len(names) != 6 || names["cover"] != "第一集.cover.png" {
		t.Fatal(names)
	}
	for kind, lang := range map[string]string{"en": "en-US", "zh-Hans": "zh_CN", "zh-Hant": "zh-tw", "ja": "ja", "ko": "ko"} {
		got, err := os.ReadFile(filepath.Join(p.out(b), names[kind]))
		if err != nil || string(got) != "1\r\n00:01:00,000 --> 01:00:00,501\r\n"+lang+"\r\n字幕\r\n\r\n" {
			t.Fatal(kind, string(got), err)
		}
	}
	data, msg := s.subtitle(t.Context(), p, client, "auto")
	if msg != "" || !bytes.Contains(data, []byte("zh")) || bytes.Contains(data, []byte("ai-zh")) {
		t.Fatal("Chinese priority", msg, string(data))
	}
	s.tracks = s.tracks[1:2]
	if data, msg := s.subtitle(t.Context(), p, client, "zh-Hans"); len(data) != 0 || msg == "" {
		t.Fatal("traditional subtitles mislabeled")
	}
}

func TestAttachmentNoOverwriteAndInterruptedReceipt(t *testing.T) {
	p, b := parallelFixture(t)
	dir := p.out(b)
	if os.MkdirAll(dir, 0700) != nil {
		t.Fatal("setup")
	}
	s := attachmentSource{tracks: []attachmentTrack{{Ext: "bcc", lang: "en", Data: "{\"body\":[{\"from\":0,\"to\":1,\"content\":\"OK\"}]}"}}}
	count := 0
	record := func(kind, name string) error {
		count++
		if count == 1 {
			return errors.New("simulated checkpoint failure")
		}
		return nil
	}
	save := func(ctx context.Context) string {
		return s.save(ctx, p, b, "sample", []string{"en"}, record, s.client())
	}
	if save(t.Context()) == "" || save(t.Context()) != "" || count != 2 {
		t.Fatal("receipt not repairable")
	}
	name := filepath.Join(dir, "sample.en.srt")
	if err := os.WriteFile(name, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if msg := save(t.Context()); !strings.Contains(msg, "同名文件") || count != 2 {
		t.Fatal("unexpected replacement", msg)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if save(ctx) == "" || count != 2 {
		t.Fatal("cancelled attachment published")
	}
	files, _ := os.ReadDir(dir)
	if data, err := os.ReadFile(name); err != nil || string(data) != "mine" || len(files) != 1 {
		t.Fatal("changed user data", err)
	}
	if saveAttachmentIn(t.Context(), p, b, p.out(b), "../overrun.srt", []byte("x")) == "" {
		t.Fatal("path escape")
	}
}

func TestAttachmentBoundaries(t *testing.T) {
	for _, site := range []string{"bili", "douyin"} {
		s := attachmentSource{site: site}
		for _, raw := range []string{"file:///C:/input", "http://i.hdslb.com/a", "https://a.hdslb.com.bad.example/a", "https://a.byteimg.com.bad.example/a", "https://i.hdslb.com:444/a", "https://test@i.hdslb.com/a"} {
			if s.allowed(raw) {
				t.Fatal("unexpected address", site, raw)
			}
		}
	}
	s := attachmentSource{page: webURL("https://example.test/page")}
	for _, raw := range []string{"https://127.0.0.1/a", "https://[::1]/a", "https://100.64.0.1/a", "https://192.168.0.1/a", "https://169.254.169.254/a"} {
		if s.allowed(raw) {
			t.Fatal("accepted non-public attachment origin", raw)
		}
	}
	if s.allowed("http://localhost/test") || s.allowed("https://cdn.example.test:8443/test") || !s.allowed("https://cdn.example.test/image") {
		t.Fatal("cross-origin check")
	}
	client := s.client()
	client.Transport = dyTestHTTP(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: -1, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("too much data"))}, nil
	})
	if s.read(t.Context(), client, "https://cdn.example.test/a", 4) != nil {
		t.Fatal("accepted oversized response")
	}
	if attachmentImageExt([]byte("<html>not a cover</html>")) != "" || len(biliAttachmentSRT([]byte("{\"body\":[]}"))) > 0 {
		t.Fatal("accepted invalid attachment")
	}
	if msg := s.save(t.Context(), locations{}, task{}, "sample", []string{"cover", "auto"}, nil, client); msg != "封面未提供。字幕未提供。" {
		t.Fatal("no attachment message", msg)
	}
}
