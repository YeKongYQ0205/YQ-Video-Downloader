package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func (p locations) saveSearchRecord(s searchSnapshot) error {
	return p.searchIO(searchIO{save: &s}).err
}

func (p locations) listSearchRecords(page int) ([]searchSummary, int, int, error) {
	var v view
	err := p.searchPage(request{Action: "searchList", Page: page}, &v)
	if v.SearchRows == nil {
		return nil, 0, defaultSearchLimit, err
	}
	return *v.SearchRows, v.SearchTotal, v.SearchLimit, err
}

// Exercise the same preview and confirmation path as the desktop client.
func (p locations) setSearchLimit(limit int, confirmed bool) error {
	req := request{Action: "searchLimit", Limit: limit}
	r := p.searchIO(searchIO{req: req})
	if confirmed && r.reply.Phase == "confirm" {
		req.Confirmed, req.Revision = true, r.reply.Revision
		r = p.searchIO(searchIO{req: req})
	}
	if r.reply.Phase == "confirm" {
		return errSearchReview
	}
	return r.err
}

func TestSearchStorageCannotBeDownloadFolder(t *testing.T) {
	p, _ := parallelFixture(t)
	dir := filepath.Join(p.stateRoot(), "search-results")
	for _, root := range []string{dir, filepath.Join(dir, "media"), filepath.Join(p.stateRoot(), "SEARCH-RESULTS", "media")} {
		if p.safeRoot(root) {
			t.Fatalf("accepted result storage as a download destination: %s", root)
		}
	}
	if !p.safeRoot(filepath.Join(p.stateRoot(), "search-results-other")) {
		t.Fatal("blocked an unrelated sibling")
	}
}

// Same-second saves deliberately have descending IDs to detect ordering by name.
func exampleSearchRecord(n, count int) searchSnapshot {
	id := fmt.Sprintf("20261226-040000-%08x", 10000-n)
	s := searchSnapshot{Summary: searchSummary{ID: id, Source: "home", Status: "complete",
		Created: 1798257600, Total: 1, Completed: 1, Count: count}}
	for i := range count {
		s.Rows = append(s.Rows, candidate{
			target: videoTarget{url: fmt.Sprintf("https://media.example/%d/%d.mp4", n, i)},
			item:   itemView{Status: "pending", Link: i + 1, Title: fmt.Sprintf("第 %d 批 · 作品 %d", n, i+1), Source: "media.example"},
		})
	}
	return s
}

func TestSearchRecordRetentionOnlyAfterCommit(t *testing.T) {
	p, _ := parallelFixture(t)
	var first string
	for n := 1; n <= 20; n++ {
		s := exampleSearchRecord(n, 1000)
		if n == 1 {
			first = s.Summary.ID
		}
		if err := p.saveSearchRecord(s); err != nil {
			t.Fatal(n, err)
		}
	}
	next := exampleSearchRecord(21, 1000)
	dir := filepath.Join(p.stateRoot(), "search-results")
	if err := os.Mkdir(filepath.Join(dir, next.Summary.ID+".json.tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	if p.saveSearchRecord(next) == nil {
		t.Fatal("accepted blocked staging file")
	}
	open, err := p.loadSearchRecord(first)
	if err != nil || len(open.Rows) != 1000 {
		t.Fatal("evicted a full batch before committing the new one", err)
	}
	last := exampleSearchRecord(22, 1000)
	if r := p.searchIO(searchIO{save: &last}); r.err != nil || r.keep != defaultSearchLimit {
		t.Fatal("wrong retention after commit", r.keep, r.err)
	}
	if _, err := p.loadSearchRecord(first); err == nil {
		t.Fatal("retained oldest record after 21 successful saves")
	}
	rows, total, limit, err := p.listSearchRecords(1)
	if err != nil || limit != 20 || total != 20 || len(rows) != 20 || rows[0].ID != last.Summary.ID || rows[19].ID != exampleSearchRecord(2, 1).Summary.ID {
		t.Fatal("retained wrong records", rows, total, limit, err)
	}
	got, err := p.loadSearchRecord(last.Summary.ID)
	if err != nil || len(got.Rows) != 1000 || got.Rows[999].item.Link != 1000 || got.Rows[999].item.Title != "第 22 批 · 作品 1000" {
		t.Fatal("last batch was split or reordered", err)
	}
	if open.Rows[999].item.Title != "第 1 批 · 作品 1000" {
		t.Fatal("overwrote open batch when expiring it")
	}
}

func TestSearchRecordLimitAndManualDelete(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := p.setSearchLimit(200, false); err != nil {
		t.Fatal(err)
	}
	for i := range 22 {
		if err := p.saveSearchRecord(exampleSearchRecord(i, 1)); err != nil {
			t.Fatal(err)
		}
	}
	if p.setSearchLimit(0, true) == nil || p.setSearchLimit(201, true) == nil || p.setSearchLimit(1, false) == nil {
		t.Fatal("accepted invalid or unconfirmed destructive change")
	}
	rows, count, limit, err := p.listSearchRecords(2)
	if err != nil || count != 22 || limit != 200 || len(rows) != 2 || rows[0].Title != "第 1 批 · 作品 1" {
		t.Fatal("wrong second page after rejected change", rows, count, limit, err)
	}
	if err := p.setSearchLimit(2, true); err != nil {
		t.Fatal(err)
	}
	if p.saveSearchRecord(exampleSearchRecord(21, 2)) == nil {
		t.Fatal("overwrote a saved batch with a colliding id")
	}
	if p.saveSearchRecord(exampleSearchRecord(22, 0)) == nil {
		t.Fatal("accepted an empty record")
	}
	opened, err := p.loadSearchRecord(exampleSearchRecord(20, 1).Summary.ID)
	if err != nil || len(opened.Rows) != 1 {
		t.Fatal(err)
	}
	if err := p.deleteSearchRecord(opened.Summary.ID); err != nil {
		t.Fatal(err)
	}
	opened.Rows[0].item.Title = "已在内存修改"
	if _, err := p.loadSearchRecord(opened.Summary.ID); err == nil {
		t.Fatal("resurrected a manually removed record")
	}
	rows, count, limit, err = p.listSearchRecords(1)
	if err != nil || count != 1 || limit != 2 || len(rows) != 1 || rows[0].Count != 1 || rows[0].Title != "第 21 批 · 作品 1" {
		t.Fatal("lost unrelated batch or setting", rows, count, limit, err)
	}
}

func TestSearchRecordPreservesUnownedAndDamagedFiles(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := p.setSearchLimit(1, true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(p.stateRoot(), "search-results")
	foreign := exampleSearchRecord(99, 1).Summary.ID
	name := filepath.Join(dir, foreign+".json")
	if err := os.WriteFile(name, []byte("unrecognized"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "..", "../history", "settings", "..\\" + foreign, foreign} {
		if p.deleteSearchRecord(id) == nil {
			t.Fatal("allowed unsafe deletion", id)
		}
		if _, err := p.loadSearchRecord(id); err == nil {
			t.Fatal("loaded an invalid search", id)
		}
	}
	for n := range 2 {
		if err := p.saveSearchRecord(exampleSearchRecord(n, 2)); err != nil {
			t.Fatal(err)
		}
	}
	if raw, err := os.ReadFile(name); err != nil || string(raw) != "unrecognized" {
		t.Fatal("touched an unrecognized file", err)
	}
	rows, count, limit, err := p.listSearchRecords(1)
	if err == nil || count != 1 || limit != 1 || len(rows) != 1 || rows[0].Title != "第 1 批 · 作品 1" {
		t.Fatal("bad record hid a healthy one or failed to surface a warning", rows, count, limit, err)
	}
}

func TestSearchRecordConcurrentAccess(t *testing.T) {
	p, _ := parallelFixture(t)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			s := exampleSearchRecord(i, 3)
			if err := p.saveSearchRecord(s); err != nil {
				t.Error(err)
			}
			if _, _, _, err := p.listSearchRecords(1); err != nil {
				t.Error(err)
			}
			if i%2 == 0 {
				if err := p.deleteSearchRecord(s.Summary.ID); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	rows, count, _, err := p.listSearchRecords(1)
	if err != nil || count != 6 || len(rows) != 6 {
		t.Fatal("concurrent updates lost or resurrected a record", err)
	}
	for _, row := range rows {
		if strings.HasPrefix(row.Title, "第 0 批") {
			t.Fatal("brought back a deleted batch")
		}
	}
}

func TestSearchRecordRejectsChangedLimitReview(t *testing.T) {
	p, _ := parallelFixture(t)
	for i := range 2 {
		if err := p.saveSearchRecord(exampleSearchRecord(i, 1)); err != nil {
			t.Fatal(err)
		}
	}
	prompt := p.searchIO(searchIO{req: request{Action: "searchLimit", Limit: 1}})
	if prompt.err != nil || prompt.reply.Phase != "confirm" || prompt.reply.SearchRemove != 1 || prompt.reply.Revision == "" {
		t.Fatal("missing count or token for shrink confirmation", prompt.err)
	}
	if err := p.saveSearchRecord(exampleSearchRecord(2, 1)); err != nil {
		t.Fatal(err)
	}
	review := p.searchIO(searchIO{req: request{Action: "searchLimit", Limit: 1, Confirmed: true, Revision: prompt.reply.Revision}})
	if review.err != nil || review.reply.Phase != "confirm" || review.reply.Message != errSearchReview.Error() ||
		review.reply.Revision == prompt.reply.Revision || review.reply.SearchRemove != 2 {
		t.Fatal("old confirmation accepted a different set of records", review.err)
	}
	if _, count, limit, err := p.listSearchRecords(1); err != nil || count != 3 || limit != 20 {
		t.Fatal("stale confirmation changed the setting or lost data", count, limit, err)
	}
	// A replacement can preserve the ID, order and number of rows.
	first := exampleSearchRecord(0, 1)
	first.Rows[0].item.Title = "已更换的作品"
	file, err := newSearchFile(first)
	if err != nil {
		t.Fatal(err)
	}
	file.Order = 1
	file.Digest = file.digest()
	if err := saveJSON(filepath.Join(p.stateRoot(), "search-results", first.Summary.ID+".json"), file); err != nil {
		t.Fatal(err)
	}
	retry := p.searchIO(searchIO{req: request{Action: "searchLimit", Limit: 1, Confirmed: true, Revision: review.reply.Revision}})
	if retry.err != nil || retry.reply.Phase != "confirm" || retry.reply.SearchRemove != 2 ||
		retry.reply.Revision == review.reply.Revision || retry.reply.SearchTotal != 3 || retry.reply.SearchLimit != 20 {
		t.Fatal("old confirmation accepted a replacement", retry.err)
	}
	if got, err := p.loadSearchRecord(first.Summary.ID); err != nil || got.Rows[0].item.Title != first.Rows[0].item.Title {
		t.Fatal("changed batch was not preserved", err)
	}
}

func TestSearchRecordPartialCleanupShowsActualRows(t *testing.T) {
	p, _ := parallelFixture(t)
	for i := range 3 {
		if err := p.saveSearchRecord(exampleSearchRecord(i, 1)); err != nil {
			t.Fatal(err)
		}
	}
	// The oldest batch can go, but the open handle blocks the second removal.
	middle := exampleSearchRecord(1, 1).Summary.ID
	file, err := os.Open(filepath.Join(p.stateRoot(), "search-results", middle+".json"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	req := request{Action: "searchLimit", Limit: 1}
	prompt := p.searchIO(searchIO{req: req})
	req.Confirmed, req.Revision = true, prompt.reply.Revision
	result := p.searchIO(searchIO{req: req})
	v := result.reply
	if result.err != nil || v.Warning != errSearchCleanup.Error() || v.SearchLimit != 1 || v.SearchTotal != 2 ||
		v.SearchRows == nil || len(*v.SearchRows) != 2 || (*v.SearchRows)[1].ID != middle {
		t.Fatal("partial cleanup hid a retained batch", result.err, v.Warning)
	}
}

func TestSearchRecordSettingsFailureCannotExpireOldBatches(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := p.setSearchLimit(30, false); err != nil {
		t.Fatal(err)
	}
	for i := range 21 {
		if err := p.saveSearchRecord(exampleSearchRecord(i, 1)); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(p.stateRoot(), "search-results", "settings.json")
	if err := os.Mkdir(settings+".tmp", 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.setSearchLimit(1, true); err == nil {
		t.Fatal("changed the limit even though it could not be saved")
	}
	if _, count, limit, err := p.listSearchRecords(1); err != nil || count != 21 || limit != 30 {
		t.Fatal("lost the previous setting or results", count, limit, err)
	}
	if err := os.WriteFile(settings, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	last := exampleSearchRecord(21, 1)
	if r := p.searchIO(searchIO{save: &last}); !errors.Is(r.err, errSearchCleanup) || r.keep != 0 {
		t.Fatal("failed to distinguish a saved record from a failed cleanup", r.keep, r.err)
	}
	if _, count, _, err := p.listSearchRecords(1); err == nil || count != 22 {
		t.Fatal("unreadable setting silently applied the smaller default", count, err)
	}
}

func TestSearchRecordTamperAndHardLinkIsolation(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := p.setSearchLimit(1, true); err != nil {
		t.Fatal(err)
	}
	a := exampleSearchRecord(1, 1)
	if err := p.saveSearchRecord(a); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(p.stateRoot(), "search-results", a.Summary.ID+".json")
	original, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(original, []byte("/1/0.mp4"), []byte("/1/1.mp4"), 1)
	if bytes.Equal(original, changed) {
		t.Fatal("missing fixture target")
	}
	if err := os.WriteFile(name, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.loadSearchRecord(a.Summary.ID); err == nil || p.deleteSearchRecord(a.Summary.ID) == nil {
		t.Fatal("accepted changed download target or removed damaged file")
	}
	if err := os.WriteFile(name, original, 0600); err != nil {
		t.Fatal(err)
	}
	copyName := filepath.Join(p.bin, "other.json")
	if err := os.Link(name, copyName); err != nil {
		t.Skip("hard links unavailable on this volume", err)
	}
	if p.deleteSearchRecord(a.Summary.ID) == nil {
		t.Fatal("accepted shared record for deletion")
	}
	if err := p.saveSearchRecord(exampleSearchRecord(2, 1)); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{name, copyName} {
		if raw, err := os.ReadFile(file); err != nil || !bytes.Equal(raw, original) {
			t.Fatal("touched shared state", err)
		}
	}
}

func TestSearchRecordListValidatesSameSizeChangesAndFilenames(t *testing.T) {
	p, _ := parallelFixture(t)
	first := exampleSearchRecord(1, 2)
	if err := p.saveSearchRecord(first); err != nil {
		t.Fatal(err)
	}
	if _, total, _, err := p.listSearchRecords(1); err != nil || total != 1 {
		t.Fatal("cannot list initial record", err)
	}
	dir := filepath.Join(p.stateRoot(), "search-results")
	name := filepath.Join(dir, first.Summary.ID+".json")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, exampleSearchRecord(2, 1).Summary.ID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte("/1/0.mp4"), []byte("/1/9.mp4"), 1)
	if err := os.WriteFile(name, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, total, _, err := p.listSearchRecords(1); !errors.Is(err, errSearchSkipped) || total != 0 {
		t.Fatal("listed a renamed copy or changed content with unchanged size and time", total, err)
	}
}

func TestSearchRecordScanKeepsGoodRowsAndClearsBuffers(t *testing.T) {
	p, _ := parallelFixture(t)
	var ids [10]string
	for i := range ids {
		s := exampleSearchRecord(i, 2)
		ids[i] = s.Summary.ID
		if err := p.saveSearchRecord(s); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(p.stateRoot(), "search-results")
	// Adjacent names are checked by different readers. Neither a damaged
	// file nor a copy with the wrong ID may hide the other valid rows.
	file := func(i int) string { return filepath.Join(dir, ids[i]+".json") }
	raw, err := os.ReadFile(file(2))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file(3), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file(4), bytes.Repeat([]byte("x"), searchBufferBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		rows, total, _, err := p.listSearchRecords(1)
		if !errors.Is(err, errSearchSkipped) || total != 8 || len(rows) != total {
			t.Fatal("bad files changed the valid count or warning", total, err)
		}
		for i, n := range []int{9, 8, 7, 6, 5, 2, 1, 0} {
			if rows[i].ID != ids[n] {
				t.Fatal("changed record order", i)
			}
		}
	}
	searchAccess.Lock()
	defer searchAccess.Unlock()
	for _, b := range searchAccess.scratch {
		if cap(b) > searchBufferBytes+1 || len(bytes.Trim(b[:cap(b)], "\x00")) != 0 {
			t.Fatal("oversized or uncleared search buffer")
		}
	}
}

// The list page displays 20 summaries, even at the maximum retention limit.
// Exercise production files and validation with 1,000 display rows per batch.
func BenchmarkSearchRecordRead(b *testing.B) {
	for _, count := range []int{20, 200} {
		b.Run(fmt.Sprintf("%dx1000", count), func(b *testing.B) {
			base := b.TempDir()
			p := locations{root: filepath.Join(base, "Downloads"), work: filepath.Join(base, "DSH-Go", stateDirectory, "active")}
			if err := p.setSearchLimit(count, false); err != nil {
				b.Fatal(err)
			}
			dir, err := p.searchDirectory(false)
			if err != nil {
				b.Fatal(err)
			}
			s := exampleSearchRecord(1, 1000)
			for i := range s.Rows {
				row := &s.Rows[i].item
				row.Series, row.Author, row.Published, row.Duration, row.Format = "摄影基础与实景练习", "小林", "2026-10-04", "15:32", "MP4"
				row.Episode = fmt.Sprint(i + 1)
			}
			f, err := newSearchFile(s)
			if err != nil {
				b.Fatal(err)
			}
			for i := range count {
				f.Order = int64(i + 1)
				f.Summary.ID = fmt.Sprintf("20261226-043000-%08x", i)
				f.Digest = f.digest()
				if err := saveBoundedJSON(filepath.Join(dir, f.Summary.ID+".json"), f, maxSearchBytes); err != nil {
					b.Fatal(err)
				}
			}
			b.Run("List", func(b *testing.B) {
				if _, n, _, err := p.listSearchRecords(1); err != nil || n != count {
					b.Fatal("fixture", n, err)
				}
				for b.Loop() {
					if rows, n, _, err := p.listSearchRecords(1); err != nil || n != count || len(rows) != 20 {
						b.Fatal("incomplete list", n, err)
					}
				}
			})
			b.Run("Open", func(b *testing.B) {
				for b.Loop() {
					if got, err := p.loadSearchRecord(f.Summary.ID); err != nil || len(got.Rows) != 1000 {
						b.Fatal("incomplete record", err)
					}
				}
			})
		})
	}
}
