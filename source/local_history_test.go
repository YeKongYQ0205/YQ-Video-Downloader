package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentHistoryReadsDuringCompletions(t *testing.T) {
	p, _, _, _ := exampleEdition(t)
	h := p.history()
	seed, err := h.read()
	if err != nil || len(seed) != 1 {
		t.Fatal("history fixture", err)
	}
	// Updating the history replaces a file on Windows. Even short-lived
	// readers in the episode list or on the history page can hold it open.
	const workers, per = 8, 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			for j := range per {
				entry := seed[0]
				entry.Receipt = fmt.Sprintf("%064x", 1+i*per+j)
				if err := h.add([]historyEntry{entry}); err != nil {
					t.Errorf("completion %d.%d: %v", i, j, err)
					return
				}
			}
		})
	}
	for worker := range 4 {
		wg.Go(func() {
			<-start
			for i := range 100 {
				var err error
				switch worker {
				case 0:
					_, err = h.read()
				case 1:
					_, err = h.byKey([]string{"", "audio"}[i%2])
				default:
					_, err = h.list(historyFilter{Query: "不存在的作者"}, 1)
				}
				if err != nil {
					t.Error("reading a snapshot", err)
					return
				}
			}
		})
	}
	wg.Go(func() {
		<-start
		if err := h.forget(request{Confirmed: true, Records: []string{seed[0].recordID()}}); err != nil {
			t.Error("removing the original receipt", err)
		}
	})
	close(start)
	wg.Wait()
	rows, err := h.read()
	if err != nil || len(rows) != workers*per {
		t.Fatal("lost completions", len(rows), err)
	}
	seen := map[string]bool{seed[0].recordID(): true}
	for _, e := range rows {
		if seen[e.recordID()] {
			t.Fatal("removed or duplicate receipt")
		}
		seen[e.recordID()] = true
	}
}

func TestHistoryAllAttachmentKindsAndInvalidChangeRollback(t *testing.T) {
	p, _, _, _ := exampleEdition(t)
	h := p.history()
	old, err := h.read()
	if err != nil || len(old) != 1 {
		t.Fatal("fixture", err)
	}
	id := old[0].recordID()
	for _, kind := range []string{"auto", "en", "ko", "ja", "zh-Hans", "zh-Hant", "cover"} {
		receipt, err := h.find(id)
		if err != nil {
			t.Fatal(err)
		}
		ext := ".srt"
		if kind == "cover" {
			ext = ".png"
		}
		if err := h.revise(receipt, func(row *historyEntry) {
			if row.Extras == nil {
				row.Extras = sidecarFiles{}
			}
			row.Extras[kind] = savedOutput{Name: "sample." + kind + ext, Size: 100}
		}); err != nil {
			t.Fatal(kind, err)
		}
	}
	got, err := h.find(id)
	if err != nil || len(got.Extras) != 7 {
		t.Fatal("lost extras", err)
	}
	if h.revise(got, func(row *historyEntry) { row.Extras["bad"] = savedOutput{Name: "bad.txt", Size: 1} }) == nil {
		t.Fatal("accepted invalid metadata")
	}
	after, err := h.find(id)
	if err != nil || len(after.Extras) != 7 || after.File != got.File {
		t.Fatal("overwrote intact history", err)
	}
	if saveBoundedJSON(h.path, old, 10) == nil {
		t.Fatal("accepted oversized update")
	}
	if _, err = h.find(id); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryReadsIsolateEditsAndNoticeSameSizeReplacement(t *testing.T) {
	p, _, _, _ := exampleEdition(t)
	h := p.history()
	read := func() historyEntry {
		t.Helper()
		rows, err := h.read()
		if err != nil || len(rows) != 1 {
			t.Fatal("missing receipt", err)
		}
		return rows[0]
	}
	entry := read()
	entry.Extras = sidecarFiles{"cover": {Name: "cover.png", Size: 123}}
	if err := h.add([]historyEntry{entry}); err != nil {
		t.Fatal(err)
	}
	delete(entry.Extras, "cover")
	entry = read()
	if entry.Extras["cover"].Size != 123 {
		t.Fatal("writer changed an already saved receipt")
	}
	for range 2 {
		rows, err := h.read()
		if err != nil || len(rows) != 1 || rows[0].Details.Author != "小林" || rows[0].Extras["cover"].Size != 123 {
			t.Fatal("a reader changed a later snapshot", err)
		}
		rows[0].Details.Author = "未保存"
		delete(rows[0].Extras, "cover")
	}
	before, err := os.Stat(h.path)
	if err != nil {
		t.Fatal(err)
	}
	checkAuthor := func(want string) {
		t.Helper()
		page, err := h.list(historyFilter{Query: want}, 1)
		if err != nil || page.Count != 1 || page.Rows[0].Author != want {
			t.Fatal("stale search results", err)
		}
		index, err := h.byKey("")
		if err != nil || len(index[entry.Key]) != 1 || index[entry.Key][0].Details.Author != want {
			t.Fatal("stale media index", err)
		}
	}
	checkAuthor("小林")
	entry.Details.Author = "小陈"
	if err := saveJSON(h.path, []historyEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(h.path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	checkAuthor("小陈")
	if got := read(); got.Details.Author != "小陈" || got.Extras["cover"].Size != 123 {
		t.Fatal("stale history after replacement")
	}
	entry.Key = strings.Repeat("0", 64)
	if h.add([]historyEntry{entry}) == nil || read().Key == entry.Key {
		t.Fatal("invalid addition changed existing history")
	}
	if err := saveJSON(h.path, []historyEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.read(); err == nil {
		t.Fatal("unvalidated replacement was accepted")
	}
}

func TestHistoryLookupSurvivesEditsAndInvalidatesIndexes(t *testing.T) {
	p, job, _, _ := exampleEdition(t)
	h := p.history()
	entries, err := h.read()
	if err != nil || len(entries) != 1 {
		t.Fatal("fixture", err)
	}
	e := entries[0]
	e.Extras = sidecarFiles{"cover": {Name: "cover.png", Size: 123}}
	if err := h.add([]historyEntry{e}); err != nil {
		t.Fatal(err)
	}
	check := func(query string, count int) {
		t.Helper()
		page, err := h.list(historyFilter{Query: query}, 1)
		if err != nil || page.Count != count {
			t.Fatalf("query %q: expected %d matches, got %v, %v", query, count, page, err)
		}
	}
	check("小林", 1)
	previous, err := h.byKey("")
	if err != nil || len(previous[e.Key]) != 1 {
		t.Fatal("missing video", err)
	}
	if audio, err := h.byKey("audio"); err != nil || len(audio) != 0 {
		t.Fatal("matched a video in audio mode", err)
	}
	if video, err := h.byKey(""); err != nil || len(video[e.Key]) != 1 || len(previous[e.Key]) != 1 {
		t.Fatal("mode change invalidated a video lookup", err)
	}
	found, err := h.find(e.recordID())
	if err != nil {
		t.Fatal(err)
	}
	delete(found.Extras, "cover")
	if err := h.revise(e, func(row *historyEntry) {
		row.Details.Author = "小陈"
		row.Extras["cover"] = savedOutput{Name: "cover.png", Size: 456}
	}); err != nil {
		t.Fatal(err)
	}
	if before := previous[e.Key][0]; before.Details.Author != "小林" || before.Extras["cover"].Size != 123 {
		t.Fatal("a pending lookup saw a later change")
	}
	check("小林", 0)
	check("小陈", 1)
	if err := h.forget(request{Records: []string{e.recordID()}, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	check("小陈", 0)
	if got, err := h.duplicates(job, []int{1}); err != nil || len(got) != 0 {
		t.Fatal("removed receipt still participates in duplicate detection", err)
	}
}

func TestHistoryFilterAndSafeRemoval(t *testing.T) {
	p, b, _, _ := exampleEdition(t)
	h := p.history()
	old, err := h.read()
	if err != nil {
		t.Fatal(err)
	}
	first := old[0]
	when := time.Date(2026, 12, 18, 23, 59, 59, 0, time.Local)
	first.CompletedAt = when.UnixMilli()
	second := first
	second.CompletedAt = when.Add(time.Second).UnixMilli()
	second.Mode = "audio"
	second.Receipt = strings.Repeat("d", 64)
	second.Details.Author = "编辑部"
	third := historyEntry{ID: first.ID, Root: first.Root, Key: strings.Repeat("0", 64), File: first.File}
	if saveJSON(h.path, []historyEntry{second, first, third}) != nil {
		t.Fatal("seed")
	}
	for _, q := range []string{"镜头", "林", "bv1gj411x7h7", "AV170001"} {
		f := historyFilter{Query: q, Platform: "bilibili", Type: "video", From: "2026-12-18", To: "2026-12-18"}
		page, err := h.list(f, 1)
		if err != nil || page.Count != 1 || len(page.Rows) != 1 || page.Rows[0].Record != first.recordID() || page.Rows[0].State != "saved" ||
			page.Rows[0].Date != first.CompletedAt || page.Rows[0].Height != 1080 || page.Rows[0].Path != filepath.Join(p.out(b), "part.mp4") {
			t.Fatal(q, page, err)
		}
	}
	page, err := h.list(historyFilter{Type: "audio", From: "2026-12-19"}, 1)
	if err != nil || page.Count != 1 || page.Rows[0].Record != second.Receipt {
		t.Fatal("date range", page, err)
	}
	if _, err := h.list(historyFilter{From: "2026-12-19", To: "2026-12-18"}, 1); err == nil {
		t.Fatal("reversed range")
	}
	page, err = h.list(historyFilter{}, 1)
	if err != nil || page.Count != 3 || page.Rows[2].Date != 0 || page.Rows[2].Title != "" || page.Rows[2].CanSearch {
		t.Fatal("legacy data replaced with guessed values", page, err)
	}
	remove := request{Records: []string{second.Receipt, third.recordID()}}
	if h.forget(remove) == nil {
		t.Fatal("unconfirmed removal")
	}
	remove.Confirmed = true
	if err := h.forget(remove); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.duplicates(b, []int{1}); len(got) != 1 {
		t.Fatal("other records deleted")
	}
	remove.Records = []string{first.Receipt, second.Receipt}
	if err := h.forget(remove); err == nil {
		t.Fatal("partial removal accepted")
	}
	remove.Records = []string{first.Receipt}
	if err := h.forget(remove); err != nil {
		t.Fatal(err)
	}
	if got, err := h.duplicates(b, []int{1}); err != nil || len(got) != 0 {
		t.Fatal("removed receipt still deduplicates", got, err)
	}
	if raw, err := os.ReadFile(filepath.Join(p.out(b), "part.mp4")); err != nil || string(raw) != "fixture media" {
		t.Fatal("file was touched")
	}
}

func TestHistoryRelinkProvesIdentityAndRestoresDedupe(t *testing.T) {
	p, b, c, req := exampleEdition(t)
	h := p.history()
	rows, _ := h.read()
	e := rows[0]
	old := filepath.Join(e.dir(), e.File.Name)
	good := filepath.Join(t.TempDir(), "renamed.mp4")
	if err := os.Rename(old, good); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "same-size.mp4")
	if os.WriteFile(bad, []byte("wrong content"), 0600) != nil {
		t.Fatal("fixture")
	}
	if err := h.relink(t.Context(), e.recordID(), good); err == nil {
		t.Fatal("legacy metadata not enough to prove identity")
	}
	hash := sha256.Sum256([]byte("fixture media"))
	rows[0].File.Hash = hex.EncodeToString(hash[:])
	if saveJSON(h.path, rows) != nil {
		t.Fatal("hash fixture")
	}
	if err := h.relink(t.Context(), e.recordID(), bad); err == nil {
		t.Fatal("accepted different content with same length")
	}
	if latest, _ := h.find(e.recordID()); latest.dir() != e.dir() {
		t.Fatal("failed link modified history")
	}
	if err := h.relink(t.Context(), e.recordID(), good); err != nil {
		t.Fatal(err)
	}
	latest, err := h.find(e.recordID())
	if err != nil || latest.dir() != filepath.Dir(good) || latest.File.Name != "renamed.mp4" || latest.File.Height != 1080 || latest.CompletedAt != e.CompletedAt {
		t.Fatal(latest, err)
	}
	if got := h.episodeView(c, req, nil).Episodes[0].State; got != "saved" {
		t.Fatal(got)
	}
	if got, err := h.duplicates(b, []int{1}); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := mediaDigest(ctx, latest.dir(), latest.File); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestRemovedHistoryDoesNotReturnWhenAnotherItemFinishes(t *testing.T) {
	p, b, _, _ := exampleEdition(t)
	h := p.history()
	if err := h.recordFinished(&b, 0); err != nil {
		t.Fatal(err)
	}
	if p.save(b) != nil {
		t.Fatal("checkpoint")
	}
	rows, _ := h.read()
	if err := h.forget(request{Confirmed: true, Records: []string{rows[0].recordID()}}); err != nil {
		t.Fatal(err)
	}
	restarted, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.remember(restarted); err != nil {
		t.Fatal(err)
	}
	if got, err := h.read(); err != nil || len(got) != 0 {
		t.Fatal("cleared history resurrected", got, err)
	}
}

func originalPage(raw string) string {
	page, _ := pageDetails(raw, webURL(raw))
	return page
}

func TestHistorySafeSourcesAndPageLimit(t *testing.T) {
	for _, s := range []string{"file:///c:/bad.exe", "https://u:p@example.org/test", "https://example.org/watch?token=abc", "https://example.org/view#secret", "https://example.org/live?expires=40"} {
		if originalPage(s) != "" {
			t.Errorf("saved a sensitive or non-web address")
		}
	}
	if got := originalPage(statusVideo + "?p=2&token=hidden"); got != statusVideo+"?p=2" {
		t.Fatal("canonical link", got)
	}
	p, _, _, _ := exampleEdition(t)
	h := p.history()
	rows, _ := h.read()
	for i := range historyPageSize + 2 {
		e := rows[0]
		e.Receipt = fmt.Sprintf("%064x", i+1)
		if i%2 == 0 {
			e.File.Name = "missing.mp4"
		}
		rows = append(rows, e)
	}
	if saveJSON(h.path, rows) != nil {
		t.Fatal("seed")
	}
	page, err := h.list(historyFilter{}, 9999)
	if err != nil || page.Page != 2 || len(page.Rows) != 3 {
		t.Fatal("page", page.Page, len(page.Rows), err)
	}
	first, err := h.list(historyFilter{}, 1)
	if err != nil || len(first.Rows) != historyPageSize {
		t.Fatal("first page", err)
	}
	// Equal completion times retain the original order across both pages,
	// even when saved and missing files finish their checks out of order.
	for i, row := range append(first.Rows, page.Rows...) {
		want := "saved"
		if i%2 == 1 {
			want = "missing"
		}
		if row.Record != rows[i].recordID() || row.State != want {
			t.Fatal("history row moved or took another file's state", i, row.State)
		}
	}
}

func TestPlayRejectsSameLengthAndTimestampReplacement(t *testing.T) {
	p, _, _, _ := exampleEdition(t)
	h := p.history()
	rows, _ := h.read()
	f := &rows[0].File
	sum := sha256.Sum256([]byte("fixture media"))
	f.Hash = hex.EncodeToString(sum[:])
	if saveJSON(h.path, rows) != nil {
		t.Fatal("fixture")
	}
	path := filepath.Join(rows[0].dir(), f.Name)
	r := request{Action: "historyPlay", Record: rows[0].recordID()}
	if v := h.perform(t.Context(), r); v.NativeValue != path {
		t.Fatal("intact file rejected")
	}
	ts := time.Unix(0, f.Modified)
	if os.WriteFile(path, []byte("wrong content"), 0600) != nil || os.Chtimes(path, ts, ts) != nil {
		t.Fatal("replace")
	}
	if v := h.perform(t.Context(), r); v.NativeValue != "" || v.Message == "" {
		t.Fatal("started playback for replaced content")
	}
}

func TestHistoryPageRechecksFolderAndVolumeAfterReconnection(t *testing.T) {
	p, b, _, _ := exampleEdition(t)
	h := p.history()
	old, err := h.read()
	if err != nil {
		t.Fatal(err)
	}
	first := old[0]
	second := first.clone()
	second.Receipt = strings.Repeat("d", 64)
	second.CompletedAt = first.CompletedAt - 1
	second.Volume = first.Volume ^ 1
	if second.Volume == 0 {
		second.Volume = 2
	}
	if err = saveJSON(h.path, []historyEntry{first, second}); err != nil {
		t.Fatal(err)
	}
	assertRows := func(expected string) {
		t.Helper()
		page, err := h.list(historyFilter{}, 1)
		if err != nil || len(page.Rows) != 2 || page.Rows[0].State != expected || page.Rows[1].State != "unverified" || page.Rows[0].Record != first.recordID() {
			t.Fatal("folder or volume incorrectly reused", page, err)
		}
	}
	assertRows("saved")
	dir := p.out(b)
	if err = os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	assertRows("missing")
	if err = os.Rename(dir+"-away", dir); err != nil {
		t.Fatal(err)
	}
	assertRows("saved")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := h.perform(ctx, request{Action: "historyList"}); got.History != nil || got.Message == "" {
		t.Fatal("history lookup ignored cancellation")
	}
}
