package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const dyCaptionSample = "  第一行 🌊\r\n第二行\n\n#图文 🐱  "
const dyPicRoot = "https://p3.douyinpic.com/"

func TestDouyinLargeGalleryFrame(t *testing.T) {
	album := dyAlbumSample()
	album.Images = nil
	for n := 1; n <= 301; n++ {
		key := fmt.Sprintf("pic-%d", n)
		album.Images = append(album.Images, douyinImage{Key: key, URLs: []string{dyPicRoot + key + "?q=" + strings.Repeat("a", 2700)}})
	}
	album.ImageCount = len(album.Images)
	for _, tc := range []struct {
		action, kind string
		want         bool
	}{
		{"douyinResult", "note", true}, {"douyinResult", "video", false},
		{"biliResult", "note", false}, {"start", "note", false},
	} {
		album.Kind = tc.kind
		data, err := json.Marshal(request{Action: tc.action, ID: "14", Douyin: &album})
		if err != nil || len(data) <= maxFrame {
			t.Fatal("test frame size", len(data), err)
		}
		var buf bytes.Buffer
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
		buf.Write(data)
		got, err := readMessage(&buf)
		if !tc.want {
			if err == nil && (got.Douyin == nil || got.Douyin.State != "error") {
				t.Fatal("unexpected extended message", tc)
			}
			continue
		}
		if err != nil || got.Douyin == nil || got.ID != "14" {
			t.Fatal("gallery could not cross the bridge", err)
		}
		plan, msg := dyImagePlan(*got.Douyin, true)
		if msg != "" || len(plan.images) != 301 || plan.images[300].Key != "pic-301" {
			t.Fatal("incomplete gallery", msg)
		}
	}
}

func TestDouyinAlbumBeyondOldCountAndReceipt(t *testing.T) {
	const count = 5000
	r := dyAlbumSample()
	r.Images = make([]douyinImage, count)
	for i := range r.Images {
		key := fmt.Sprintf("img%d", i+1)
		r.Images[i] = douyinImage{Key: key, URLs: []string{dyPicRoot + key}}
	}
	r.ImageCount = count
	plan, msg := dyImagePlan(r, true)
	if msg != "" || len(plan.images) != count {
		t.Fatal("large image plan", msg)
	}
	ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return dyAlbumSample() })
	p, b := dyAlbumFixture(t, ctx)
	b.Root = p.root
	b.Details[0].ImageCount = count
	b.Details[0].AlbumDigest = plan.item.albumDigest
	if err := p.save(b); err != nil {
		t.Fatal(err)
	}
	b, err := p.load()
	if err != nil {
		t.Fatal("reload", err)
	}
	dir := p.itemDir(b, 0)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := make([]savedOutput, count)
	for _, n := range []int{1, 201, 1000, count} {
		name := fmt.Sprintf("%03d.png", n)
		if err = os.WriteFile(filepath.Join(dir, name), attachmentPNG(t), 0600); err != nil {
			t.Fatal(err)
		}
		if files[n-1], err = sidecarInfo(dir, "cover", name); err != nil {
			t.Fatal(err)
		}
	}
	if err = saveJSON(p.receipt(0), files); err != nil {
		t.Fatal(err)
	}
	if fi, e := os.Stat(p.receipt(0)); e != nil || fi.Size() <= 128<<10 {
		t.Fatal("fixture does not span old receipt budget")
	}
	got, missing, err := p.albumFiles(b, 0)
	if err != nil || !slices.Equal(got, files) || len(missing) != count-4 || slices.Contains(missing, 201) || slices.Contains(missing, 1000) || missing[len(missing)-1] != count-1 {
		t.Fatal("large receipt mismatch", err)
	}
	files[count-1].Name = "001.png"
	if err = saveJSON(p.receipt(0), files); err != nil {
		t.Fatal(err)
	}
	if _, _, err = p.albumFiles(b, 0); err == nil {
		t.Fatal("misnumbered file accepted")
	}
	b.Details[0].ImageCount = int(^uint(0) >> 1)
	if b.Details[0].valid(historyKey(b.URLs[0], 0, 0)) {
		t.Fatal("forged counter accepted")
	}
}

func dyAlbumSample() douyinResult {
	r := douyinResult{State: "ok", ID: dyOne, Kind: "note", Author: "摄影师", Title: "海边 / 旅程", Caption: dyCaptionSample, ImageCount: 4, Cover: dyPicRoot + "cover.png"}
	for n := 1; n <= 4; n++ {
		key := fmt.Sprintf("pic%d", n)
		r.Images = append(r.Images, douyinImage{Key: key, URLs: []string{dyPicRoot + key + "?temporary=test-only"}})
	}
	return r
}

func dyAlbumFixture(t *testing.T, ctx context.Context) (locations, task) {
	t.Helper()
	p, _ := parallelFixture(t)
	matches := douyinInspect(ctx, "note", dyOne, "best")
	if len(matches.rows) != 1 {
		t.Fatal(matches.warning)
	}
	row := matches.rows[0]
	if row.item.ImageCount != 4 || row.item.Author != "摄影师" || !row.item.HasCaption || row.item.Thumbnail == "" {
		t.Fatal("album metadata")
	}
	b := newTask([]string{row.target.url})
	b.Expanded, b.Selection = true, []int{0}
	b.Details = []mediaDetails{row.details(formatOption{})}
	if os.MkdirAll(p.out(b), 0700) != nil || p.prepareParts() != nil {
		t.Fatal("setup")
	}
	return p, b
}

func TestDouyinImagePermissions(t *testing.T) {
	r := dyAlbumSample()
	if _, msg := dyImagePlan(r, false); msg != "" || len(r.Images[0].URLs) == 0 {
		t.Fatal("inspection changed the input")
	}
	r.Images[1].URLs = []string{"https://p3.douyinpic.com.example.org/fake"}
	if _, msg := dyImagePlan(r, true); msg == "" {
		t.Fatal("untrusted picture")
	}
	for _, state := range []string{"denied", "verify", "permission", "protected", "preview", "unavailable"} {
		ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { a := dyAlbumSample(); a.State = state; return a })
		if in := douyinInspect(ctx, "note", dyOne, "best"); len(in.rows) != 0 || in.warning == "" {
			t.Fatal(state)
		}
	}
}

func TestDouyinLongCoverIndependentOfThumbnail(t *testing.T) {
	for _, kind := range []string{"note", "video"} {
		t.Run(kind, func(t *testing.T) {
			cover := dyPicRoot + "cover?q=" + strings.Repeat("a", 2750)
			ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult {
				r := dySample()
				if kind == "note" {
					r = dyAlbumSample()
				}
				r.Cover = cover
				return r
			})
			p, _ := parallelFixture(t)
			url := "https://www.douyin.com/" + kind + "/" + dyOne
			work := douyinInspect(ctx, kind, dyOne, "best")
			if len(work.rows) != 1 || work.rows[0].item.Thumbnail != "" {
				t.Fatal("long cover leaked into card")
			}
			var s attachmentSource
			if msg := s.inspect(ctx, p, videoTarget{url: url}, []string{"cover"}); msg != "" || s.cover != cover {
				t.Fatal("valid original cover lost", msg)
			}
			cover = "https://p3.douyinpic.com.invalid/path"
			if msg := s.inspect(ctx, p, videoTarget{url: url}, []string{"cover"}); msg != "" || s.cover != "" {
				t.Fatal("untrusted cover accepted")
			}
		})
	}
}

func TestDouyinCoverKeepsCallerDeadline(t *testing.T) {
	p, b := dyAlbumFixture(t, dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return dyAlbumSample() }))
	if err := os.MkdirAll(p.itemDir(b, 0), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Minute)
	defer stop()
	deadline, _ := ctx.Deadline()
	ctx = dySession(ctx, func(context.Context, douyinQuery) douyinResult { return dyAlbumSample() })
	image := attachmentPNG(t)
	ctx = context.WithValue(ctx, attachmentTransportKey{}, dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		if until, ok := req.Context().Deadline(); !ok || !until.Equal(deadline) {
			t.Error("unexpected total transfer timeout")
		}
		return dyHTTPBody(200, image), nil
	}))
	if msg := fetchAttachments(ctx, p, b, 0, "作品", []string{"cover"}, func(kind, name string) error { return nil }); msg != "" {
		t.Fatal(msg)
	}
}

func TestDouyinImageOrderAndSingleRetry(t *testing.T) {
	var changed bool
	ctx := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult {
		a := dyAlbumSample()
		if changed {
			slices.Reverse(a.Images)
		}
		if q.Kind != "note" || q.ID != dyOne {
			t.Fatal("unexpected query")
		}
		return a
	})
	p, b := dyAlbumFixture(t, ctx)
	b.Cover, b.Caption = true, true
	png := attachmentPNG(t)
	var count [5]atomic.Int32
	third := make(chan struct{})
	ctx = context.WithValue(ctx, attachmentTransportKey{}, dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "https://www.douyin.com/" {
			t.Error("headers")
		}
		if req.URL.Path == "/cover.png" {
			return dyHTTPBody(200, png), nil
		}
		var number int
		if _, err := fmt.Sscanf(req.URL.Path, "/pic%d", &number); err != nil || number < 1 || number > 4 {
			return dyHTTPBody(404, nil), nil
		}
		first := count[number].Add(1) == 1
		switch number {
		case 1:
			select {
			case <-third:
			case <-time.After(3 * time.Second):
				t.Error("sequential downloads")
			}
		case 3:
			if first {
				close(third)
			}
		default:
			if first && number == 2 {
				return dyHTTPBody(403, nil), nil
			}
			if first {
				return dyHTTPBody(200, png[:len(png)-4]), nil
			}
		}
		return dyHTTPBody(200, png), nil
	}))
	var v view
	var progress []int
	report := func(v view) { progress = append(progress, v.ImageDone) }
	run := func(n int) error { v.picture = n; return downloadAlbum(ctx, p, b, 0, &v, report) }
	if err := run(0); err == nil || v.ImageDone != 2 || !slices.Equal(v.Missing, []int{2, 4}) {
		t.Fatal("partial", err, v.Message, v.ImageDone, v.Missing)
	}
	// A new desktop session has no in-memory preview, selections or media URLs.
	b.Root = p.root
	b.setFailure(0, v.Message)
	if err := p.save(b); err != nil {
		t.Fatal(err)
	}
	restored, err := p.load()
	if err != nil || !restored.Caption || !restored.album(0) {
		t.Fatal("restore", err)
	}
	stopped := p.batchView(restored, "paused")
	restored.showStopped(&stopped, nil, p)
	if len(stopped.Items) != 1 || stopped.Items[0].ImageDone != 2 || !slices.Equal(stopped.Items[0].Missing, []int{2, 4}) {
		t.Fatal("restored missing picture controls", stopped.Items)
	}
	b = restored
	b.setFailure(0, "")
	dir := p.itemDir(b, 0)
	before, missing, err := p.albumFiles(b, 0)
	if err != nil || len(missing) != 2 || before[0].Name != "001.png" || before[2].Name != "003.png" || p.completeCount(b, 0) != 0 {
		t.Fatal("receipt", err, missing, before)
	}
	if _, ok := p.history().capture(b, 0); ok {
		t.Fatal("partial album was counted")
	}
	changed = true
	if err := run(2); err == nil || !strings.Contains(err.Error(), "顺序") {
		t.Fatal("changed images", err)
	}
	changed = false
	if err := run(2); err == nil || v.ImageDone != 3 || !slices.Equal(v.Missing, []int{4}) {
		t.Fatal("single retry", err, v.ImageDone, v.Missing)
	}
	if count[4].Load() != 1 || count[1].Load() != 1 || count[3].Load() != 1 {
		t.Fatal("retried wrong picture")
	}
	if err := run(4); err != nil || v.ImageDone != 4 || len(v.Missing) != 0 || !slices.IsSorted(progress) {
		t.Fatal("last retry", err, progress)
	}
	if !p.finishItem(ctx, b, 0, &v, report) || p.completeCount(b, 0) != 1 {
		t.Fatal("finish", v.Message)
	}
	after, missing, err := p.albumFiles(b, 0)
	if err != nil || len(missing) > 0 || after[0] != before[0] || after[2] != before[2] {
		t.Fatal("altered existing files", err)
	}
	for name, want := range map[string][]byte{"作品.txt": []byte(dyCaptionSample), "作品.cover.png": png, "002.png": png, "004.png": png} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(data, want) {
			t.Fatal("saved attachment", name, err)
		}
	}
	b.Finished = []bool{true}
	h := p.history()
	if err := h.recordFinished(&b, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := h.read()
	if err != nil || len(rows) != 1 || rows[0].Mode != "note" || len(rows[0].Pictures) != 4 || rows[0].dir() != dir {
		t.Fatal("album history", err, len(rows))
	}
	raw, _ := json.Marshal([]any{b, rows})
	if bytes.Contains(raw, []byte("temporary=")) || bytes.Contains(raw, []byte("第一行")) {
		t.Fatal("temporary data was persisted")
	}
	catalog := videoCatalog{id: "mix", rows: []candidate{
		{target: videoTarget{url: b.URLs[0]}, item: itemView{Status: "resolved", ImageCount: 4, albumDigest: b.Details[0].AlbumDigest}},
		{target: videoTarget{url: dyLiveBase + "100"}, item: itemView{Status: "live", LiveID: "100"}},
	}}
	local := h.episodeView(catalog, request{Codec: "H.265"}, nil)
	if local.Episodes[0].State != "saved" {
		t.Fatal("image status in mixed results", local.Episodes[0])
	}
	catalog.rows[0].item.albumDigest = strings.Repeat("a", 64)
	if h.episodeView(catalog, request{}, nil).Episodes[0].State != "different" {
		t.Fatal("image change not shown in results")
	}
	if rows[0].compare(b, 0, 1, 0, "").Status != "same" {
		t.Fatal("duplicate")
	}
	if err := os.WriteFile(filepath.Join(dir, "003.png"), []byte("changed locally"), 0600); err != nil {
		t.Fatal(err)
	}
	if p.completeCount(b, 0) != 0 || run(3) == nil {
		t.Fatal("locally edited file was replaced")
	}
}

func TestDouyinImageHistoryAttach(t *testing.T) {
	ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return dyAlbumSample() })
	p, b := dyAlbumFixture(t, ctx)
	picture := attachmentPNG(t)
	ctx = context.WithValue(ctx, attachmentTransportKey{}, dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		return dyHTTPBody(200, picture), nil
	}))
	if err := downloadAlbum(ctx, p, b, 0, &view{}, func(view) {}); err != nil {
		t.Fatal(err)
	}
	b.Finished[0] = true
	h := p.history()
	if err := h.recordFinished(&b, 0); err != nil {
		t.Fatal(err)
	}
	for _, r := range []request{{Caption: true}, {Cover: true}, {Caption: true}} {
		rows, err := h.read()
		if err != nil || len(rows) != 1 {
			t.Fatal(err)
		}
		r.Record = rows[0].recordID()
		r.Action = "historyAttach"
		if result := h.perform(ctx, r); result.Message != "" {
			t.Fatal(result.Message)
		}
	}
	dir := p.itemDir(b, 0)
	txt, err := os.ReadFile(filepath.Join(dir, "作品.txt"))
	if err != nil || string(txt) != dyCaptionSample {
		t.Fatal(err)
	}
	cover, err := os.ReadFile(filepath.Join(dir, "作品.cover.png"))
	if err != nil || !bytes.Equal(cover, picture) {
		t.Fatal(err)
	}
	rows, err := h.read()
	if err != nil || len(rows) != 1 || len(rows[0].Extras) != 2 {
		t.Fatal("lost attachments", err)
	}
	if h.perform(ctx, request{Record: rows[0].recordID(), Action: "historyPlay"}).Message == "" {
		t.Fatal("image was treated as video")
	}
	if found := h.perform(ctx, request{Record: rows[0].recordID(), Action: "historyLocate"}); found.NativeValue != filepath.Join(dir, "001.png") {
		t.Fatal("wrong image path", found.Message)
	}
}

func TestDouyinCaptionOnly(t *testing.T) {
	var absent bool
	ctx := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult {
		r := dyAlbumSample()
		if q.Download {
			t.Fatal("downloaded images for text")
		}
		if absent {
			r.Caption = ""
		}
		return r
	})
	p, b := dyAlbumFixture(t, ctx)
	b.Mode, b.Caption = "extras", true
	b.Naming, b.Names = "{标题}", []nameFields{{Episode: "01", Title: "图文样例"}}
	absent = true
	if msg := p.saveExtras(ctx, b, 0, &view{}, func(view) {}); !strings.Contains(msg, "文案未提供") {
		t.Fatal(msg)
	}
	absent = false
	if msg := p.saveExtras(ctx, b, 0, &view{}, func(view) {}); msg != "" {
		t.Fatal(msg)
	}
	data, err := os.ReadFile(filepath.Join(p.out(b), "图文样例.txt"))
	if err != nil || string(data) != dyCaptionSample {
		t.Fatal("caption", err)
	}
}
