package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodecAndFrameRateChoice(t *testing.T) {
	raw := `[
      {"format_id":"m4","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2","abr":192,"filesize":250},
      {"format_id":"a","ext":"mp4","width":1920,"height":1080,"fps":30,"vcodec":"avc1.4d","acodec":"none"},
      {"format_id":"b","ext":"mp4","width":1920,"height":1080,"fps":30,"vcodec":"hvc1.1","acodec":"none"},
      {"format_id":"c","ext":"mp4","width":1920,"height":1080,"fps":60,"vcodec":"hvc1.1","acodec":"none"},
      {"format_id":"d","ext":"mp4","width":1920,"height":1080,"fps":30,"vcodec":"av01.0","acodec":"none"}
    ]`
	opts, pref, _ := formatChoices(raw, "b+m4", 1)
	if len(opts) != 4 || pref == 0 || opts[pref-1].selector != "b+m4" || codecPreference(opts, "720", "AV1") != 4 {
		t.Fatalf("merged formats: %+v", opts)
	}
	for _, o := range opts {
		if o.AudioSize != 250 || o.AudioRate != 192 || o.AudioCodec != "AAC" {
			t.Fatal("audio metadata", o)
		}
	}
	row := candidate{target: videoTarget{url: "https://example.test/1"}, item: itemView{Title: "课程", Options: opts, Preferred: pref}}
	c := videoCatalog{id: "c", rows: []candidate{row}}
	req := request{ID: "c", Selected: []int{1}, Codec: "AV1", Formats: map[int]int{1: pref}}
	b, ok := c.selection(req)
	if !ok || b.expectedCodec(0) != "H.265" || b.FormatIDs[0] != "b+m4" {
		t.Fatal("manual override lost")
	}
	data, _ := json.Marshal(b)
	var restored task
	if json.Unmarshal(data, &restored) != nil || !restored.validSelection() || restored.expectedCodec(0) != "H.265" {
		t.Fatal("cannot restore selection")
	}
	req.Mode = "audio"
	if _, ok := c.selection(req); ok {
		t.Fatal("accepted stale video preference")
	}
	req.Codec, req.Formats = " ", nil
	if _, ok := c.selection(req); ok {
		t.Fatal("invalid codec")
	}
	req.Codec = ""
	b, ok = c.selection(req)
	if !ok || b.Estimates[0].Bytes != 250 || len(b.FormatIDs) != 0 {
		t.Fatal("video size used for separate audio")
	}
	req.Mode = "extras"
	if _, ok := c.selection(req); ok {
		t.Fatal("empty extras")
	}
	req.Subtitles = []string{"auto", "en"}
	if _, ok := c.selection(req); ok {
		t.Fatal("auto and language mixed")
	}
	req.Subtitles = []string{"zh-Hans", "en"}
	b, ok = c.selection(req)
	if !ok || b.stem(0, 0, "") != "课程" || b.Estimates[0].Bytes != 0 {
		t.Fatal("bad standalone plan")
	}
	req.Subtitles[0] = "../x"
	if !b.validSelection() {
		t.Fatal("subtitle choice aliased")
	}
	if _, ok := c.selection(req); ok {
		t.Fatal("invalid language")
	}
}

func TestOutputHistoryModesAndCodecs(t *testing.T) {
	p, _ := parallelFixture(t)
	b := newTask([]string{"https://example.test/film"})
	b.Selection = []int{0}
	b.Expanded = true
	b.Codec = "H.265"
	if os.MkdirAll(p.out(b), 0700) != nil || p.prepareParts() != nil {
		t.Fatal("prepare")
	}
	path := filepath.Join(p.out(b), "clip.mp4")
	if os.WriteFile(path, []byte("saved"), 0600) != nil || p.recordOutput(b, 0, path) != nil {
		t.Fatal("record")
	}
	h := p.history()
	if err := h.remember(b); err != nil {
		t.Fatal(err)
	}
	check := func(want ...int) {
		t.Helper()
		got, err := h.duplicates(b, []int{2})
		if err != nil || !slices.Equal(want, got) {
			t.Fatal("duplicate", got, want, err)
		}
	}
	check(2)
	b.Codec = "H.264"
	check()
	b.Codec = ""
	check(2)
	b.Mode = "audio"
	check()
	b.Mode = ""
	b.Cover = true
	check()
	cover := filepath.Join(p.out(b), "clip.cover.png")
	if os.WriteFile(cover, attachmentPNG(t), 0600) != nil {
		t.Fatal("write")
	}
	f, err := sidecarInfo(p.out(b), "cover", filepath.Base(cover))
	if err != nil || saveJSON(p.sidecarPath(0), sidecarFiles{"cover": f}) != nil || h.remember(b) != nil {
		t.Fatal("cover history")
	}
	check(2)
	if err := os.Rename(cover, cover+".moved"); err != nil {
		t.Fatal(err)
	}
	check()
	b.Cover = false
	check(2)
}

func TestDouyinEncodingRemainsBound(t *testing.T) {
	r := dySample()
	ctx := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult { return r })
	b := newTask([]string{dyPage})
	b.Codec = "H.265"
	plan, msg := douyinPrepare(ctx, b, 0)
	if msg != "" || plan.track.Codec != "h265" {
		t.Fatal("wrong codec", msg)
	}
	b.FormatIDs = []string{"dy_1080x1920_h264"}
	b.ChosenCodecs = []string{"H.264"}
	plan, msg = douyinPrepare(ctx, b, 0)
	if msg != "" || plan.track.Codec != "h264" {
		t.Fatal("user choice", msg)
	}
	r.Tracks = r.Tracks[:2]
	if _, msg = douyinPrepare(ctx, b, 0); msg == "" {
		t.Fatal("fell back to other codec")
	}
	b.FormatIDs = []string{"dy_1080x1920"}
	b.ChosenCodecs = nil
	b.Codec = ""
	plan, msg = douyinPrepare(ctx, b, 0)
	if msg != "" || plan.track.Codec != "h265" {
		t.Fatal("legacy choice", msg)
	}
	b.FormatIDs = nil
	b.Codec = "AV1"
	if _, msg = douyinPrepare(ctx, b, 0); !strings.Contains(msg, "编码") {
		t.Fatal("missing codec must fail")
	}
}
