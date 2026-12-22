package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const statusVideo = biliHome + "video/BV1GJ411x7h7"

func exampleParts() biliVideo {
	var data biliVideo
	data.Data.BVID = "BV1GJ411x7h7"
	data.Data.Aid = 170001
	data.Data.Title, data.Data.Owner.Name = "镜头语言", "小林"
	for i := range 3 {
		data.Data.Pages = append(data.Data.Pages, struct {
			Page          int
			CID, Duration int64
			Part          string
		}{i + 1, int64(20 + i), 60, "构图"})
	}
	return data
}

func exampleEdition(t *testing.T) (locations, task, videoCatalog, request) {
	t.Helper()
	p, _ := parallelFixture(t)
	c := videoCatalog{id: "edition", phase: "results", groups: []inspection{exampleParts().list(0)}}
	c.combine()
	for i := range c.rows {
		row := &c.rows[i].item
		row.Status = "resolved"
		row.AudioTracks = []audioOption{{selector: "a1", AudioCodec: "AAC", AudioRate: 192}, {selector: "a2", AudioCodec: "AAC", AudioRate: 64}}
		for _, quality := range []formatOption{{selector: "v", Codec: "H.264", Height: 1080}, {selector: "lo", Codec: "H.264", Height: 720}, {selector: "x", Codec: "H.265", Height: 1080}} {
			row.Options = append(row.Options, combineAudio(quality, row.AudioTracks[0]))
		}
	}
	req := request{ID: c.id, Selected: []int{1}, Quality: "best", Formats: map[int]int{1: 1}, AudioTracks: map[int]int{1: 1}}
	b, ok := c.selection(req)
	if !ok {
		t.Fatal("fixture selection")
	}
	if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil {
		t.Fatal("fixture paths")
	}
	if err := os.WriteFile(filepath.Join(p.out(b), "part.mp4"), []byte("fixture media"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.recordMedia(b, 0, filepath.Join(p.out(b), "part.mp4"), 1080, "H.264", ""); err != nil {
		t.Fatal(err)
	}
	b.Finished[0] = true
	if err := p.history().remember(b); err != nil {
		t.Fatal(err)
	}
	return p, b, c, req
}

func TestEpisodeStatusAndStableMerge(t *testing.T) {
	p, b, c, req := exampleEdition(t)
	h := p.history()
	rows, err := h.read()
	if err != nil || len(rows) != 1 || rows[0].Details.Author != "小林" || rows[0].Details.Alias != "av170001" {
		t.Fatal("metadata", rows, err)
	}
	check := func(want string) {
		t.Helper()
		got := h.episodeView(c, req, nil)
		if len(got.Episodes) != 3 || got.Episodes[0].State != want || got.Episodes[1].State != "new" {
			t.Fatalf("want %s, got %+v", want, got.Episodes)
		}
	}
	check("saved")
	req.Formats[1] = 2
	check("different")
	req.Formats[1] = 3
	check("different")
	req.Formats[1] = 1
	req.AudioTracks[1] = 2
	check("different")
	req.AudioTracks[1] = 1
	moved := exampleParts()
	moved.Data.Pages[0].CID, moved.Data.Pages[2].CID = 22, 20
	// A bare BV and an av lookup can complete on opposite sides of a reorder.
	combined := videoCatalog{groups: []inspection{exampleParts().list(1), moved.list(0)}}
	combined.combine()
	if len(combined.rows) != 3 {
		t.Fatal("duplicate CIDs from aliases", len(combined.rows))
	}
	c.rows[0].target = moved.list(3).rows[0].target
	check("saved")
	for _, mode := range []string{"audio", "extras"} {
		copy := rows[0]
		copy.Mode = mode
		if mode == "extras" {
			copy.Extras = sidecarFiles{"cover": {Name: "part.cover.jpg", Size: 12}}
		}
		if saveJSON(h.path, []historyEntry{copy}) != nil {
			t.Fatal("write")
		}
		check("new")
	}
	if saveJSON(h.path, rows) != nil {
		t.Fatal("restore")
	}
	file := filepath.Join(p.out(b), "part.mp4")
	if os.Rename(file, file+".moved") != nil {
		t.Fatal("move")
	}
	check("missing")
	rows[0].Volume ^= 1
	if saveJSON(h.path, rows) != nil {
		t.Fatal("simulate replaced drive")
	}
	check("unverified")
	if err := os.WriteFile(h.path, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := h.episodeView(c, req, nil); len(got.Episodes) != 3 || got.Episodes[1].State != "unverified" {
		t.Fatal("corrupt history looked empty")
	}
}

func TestReopenHistoryResolvesStablePartAfterReorder(t *testing.T) {
	p, _, original, _ := exampleEdition(t)
	entries, err := p.history().read()
	if err != nil || len(entries) != 1 {
		t.Fatal("history", err)
	}
	entry := entries[0]
	moved := exampleParts()
	moved.Data.Pages[0].CID, moved.Data.Pages[2].CID = 22, 20
	c := videoCatalog{reopen: &entry, reuseSpec: true, groups: []inspection{moved.list(0)}}
	c.combine()
	for i, row := range c.rows {
		if row.item.Preselected != (i == 2) {
			t.Fatal("selected a different part", i)
		}
	}
	c.phase, c.total = "resolving", 1
	resolved := original.rows[0]
	opts := resolved.item.Options
	opts[0], opts[2] = opts[2], opts[0]
	resolved.item.Preselected = false
	c.receive(inspectionUpdate{number: 2, result: inspection{rows: []candidate{resolved}}}, func(view) {})
	got := c.rows[2].item
	if !got.Preselected || got.OriginalFormat != 3 || got.OriginalAudio != 1 {
		t.Fatal("did not restore original variant", got.OriginalFormat, got.OriginalAudio)
	}
	moved.Data.Pages = moved.Data.Pages[:2]
	c = videoCatalog{reopen: &entry, groups: []inspection{moved.list(0)}}
	c.combine()
	if c.warning == "" || c.rows[0].item.Preselected || c.rows[1].item.Preselected {
		t.Fatal("missing episode matched by old position")
	}
}

func TestCoverUsesDistinctVideoReceiptsAndCompleteDirectory(t *testing.T) {
	p, _, c, _ := exampleEdition(t)
	h := p.history()
	entries, _ := h.read()
	if err := saveJSON(h.path, append(entries, entries...)); err != nil {
		t.Fatal(err)
	}
	dir := newWorkIndex()
	dir.observe(c.rows)
	links := []string{statusVideo, biliHome + "video/av170001", biliHome + "video/av999"}
	got := <-h.coverView(request{Ticket: 7, URLs: links}, dir, nil)
	if !slices.Equal(got.Finished, []int{1, 2}) || len(got.Covers) != 3 || got.Covers[0].Count != 1 || got.Covers[0].Total != 3 || got.Covers[1].Total != 3 || got.Covers[2].Count != 0 {
		t.Fatal(got.Covers)
	}
	changed := exampleParts()
	changed.Data.Pages = changed.Data.Pages[1:]
	dir.observe(changed.list(0).rows)
	if got := (<-h.coverView(request{URLs: links}, dir, nil)).Covers[0]; got.Count != 0 || got.Total != 2 {
		t.Fatal("deleted CID was counted", got)
	}
}
