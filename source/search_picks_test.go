package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSavedPicksSurviveFastReopenRestartAndClear(t *testing.T) {
	root := t.TempDir()
	p := startSearchTest(t, root)
	job := p.add("https://fixtures.invalid/first.mp4", "https://fixtures.invalid/second.mp4")
	p.wait("searchQueue", "", "saved")
	open := func(fresh bool) searchTestEvent {
		p.send(request{Action: "searchOpen", ID: job.ID, Fresh: fresh, Confirmed: true})
		p.wait("searchQueue", "searchOpen", "ok")
		page := p.wait("catalog", "", "searching")
		p.wait("catalog", "", "results")
		return page
	}
	page := open(true)
	p.send(request{Action: "searchPick", ID: page.ID, Selected: []int{2}})
	next := open(true)
	if !next.Restored || next.Items[0].Preselected || !next.Items[1].Preselected {
		t.Fatal("open overtook pending selection write", next)
	}
	p.send(request{Action: "searchPick", ID: page.ID, Selected: []int{1}})
	p.wait("searchQueue", "searchPick", "error")
	p.close()
	p = startSearchTest(t, root)
	next = open(false)
	if !next.Items[1].Preselected || next.Items[0].Preselected || next.Items[1].Status != "pending" {
		t.Fatal("offline selection lost", next)
	}
	p.send(request{Action: "searchPick", ID: next.ID, Selected: []int{2, 2}})
	p.wait("searchQueue", "searchPick", "error")
	p.send(request{Action: "searchPick", ID: next.ID, Selected: []int{}})
	p.close()
	p = startSearchTest(t, root)
	next = open(false)
	if !next.SelectionSaved || next.Items[0].Preselected || next.Items[1].Preselected {
		t.Fatal("clearing all did not survive pipe close", next)
	}
	p.send(request{Action: "searchForget", ID: job.ID, Confirmed: true})
	p.wait("searchQueue", "searchForget", "ok")
	p.send(request{Action: "searchPick", ID: next.ID, Selected: []int{1}})
	p.wait("searchQueue", "searchPick", "error")
	dir := filepath.Join(root, "DSH-Go", stateDirectory, "search-results")
	if _, err := os.Stat(filepath.Join(dir, job.ID+".picks")); !os.IsNotExist(err) {
		t.Fatal("removed record left a selection")
	}
}

func TestSavedPicksMapValidRowsAndMatchTracksByContent(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(3, 3)
	s.Rows[0].item.Status = "error"
	item := &s.Rows[2].item
	item.Status = "resolved"
	item.Options = []formatOption{{selector: "LOW", Height: 360}, {selector: "PRIVATE+A", Video: &videoMetrics{}, Height: 1080, Codec: "avc1"}}
	item.AudioTracks = []audioOption{{selector: "A", AudioRate: 64}, {selector: "PRIVATE_AUDIO", AudioRate: 128, Language: "zh"}}
	if _, err := p.commitSearchRecord(&s); err != nil {
		t.Fatal(err)
	}
	c := videoCatalog{id: "session", searchID: s.Summary.ID, rows: s.Rows, phase: "resolved"}
	c.preparePicks(s)
	picks, err := c.capturePicks(request{ID: c.id, Selected: []int{3}, Formats: map[int]int{3: 2}, AudioTracks: map[int]int{3: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if err = p.savePicks(c.searchID, picks); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(p.stateRoot(), "search-results", s.Summary.ID+".picks")
	raw, err := os.ReadFile(name)
	if err != nil || bytes.Contains(raw, []byte("PRIVATE")) || bytes.Contains(raw, []byte("https")) {
		t.Fatal("selection data not minimal", err)
	}
	restored, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || len(restored.Rows) != 2 || restored.Rows[0].item.Preselected || !restored.Rows[1].item.Preselected {
		t.Fatal("failed link shifted the saved selection", err)
	}
	front := videoCatalog{id: "new", rows: restored.Rows, restored: true, phase: "results", searchID: c.searchID}
	front.preparePicks(restored)
	// Editing checkboxes before resolution must retain the track identities.
	if _, err = front.capturePicks(request{ID: front.id, Selected: []int{1, 2}}); err != nil {
		t.Fatal(err)
	}
	updated := *item
	updated.Link = 2
	updated.Options = slices.Clone(updated.Options)
	updated.AudioTracks = slices.Clone(updated.AudioTracks)
	slices.Reverse(updated.Options)
	slices.Reverse(updated.AudioTracks)
	updated.Options[0].selector = "PRIVATE+NEWDEFAULT"
	front.applyPicks(&updated)
	if updated.OriginalFormat != 1 || updated.OriginalAudio != 1 || updated.PickChanged {
		t.Fatal("menu order changed the chosen streams", updated)
	}
	updated.Options[0].Height = 720
	updated.AudioTracks[0].Language = "en"
	front.applyPicks(&updated)
	if updated.OriginalFormat != 0 || updated.OriginalAudio != 0 || !updated.PickChanged {
		t.Fatal("different quality or language silently substituted", updated)
	}
	if err = os.WriteFile(name, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	clean, err := p.loadSearchRecord(s.Summary.ID)
	if err != nil || clean.Warning == "" || clean.Rows[1].item.Preselected {
		t.Fatal("damaged selection should not hide or select results", err)
	}
}

func TestSavedPicksDoNotFollowReplacedOrExpiredRecord(t *testing.T) {
	p, _ := parallelFixture(t)
	first := exampleSearchRecord(1, 2)
	second := exampleSearchRecord(2, 2)
	if _, err := p.commitSearchRecord(&first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.commitSearchRecord(&second); err != nil {
		t.Fatal(err)
	}
	c := videoCatalog{id: "view", rows: first.Rows, phase: "results", searchID: first.Summary.ID}
	c.preparePicks(first)
	pick, err := c.capturePicks(request{ID: c.id, Selected: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	if p.savePicks(second.Summary.ID, pick) == nil {
		t.Fatal("picks crossed record digest")
	}
	if err = p.savePicks(first.Summary.ID, pick); err != nil {
		t.Fatal(err)
	}
	if err = p.setSearchLimit(1, true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(p.stateRoot(), "search-results", first.Summary.ID+".picks")); !os.IsNotExist(err) {
		t.Fatal("expired picks retained")
	}
}
