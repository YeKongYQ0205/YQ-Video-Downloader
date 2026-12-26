package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Fixtures can edit the returned receipts without changing the shared snapshot.
func (h downloadHistory) read() ([]historyEntry, error) {
	s, err := h.snapshot()
	if err != nil {
		return nil, err
	}
	rows := slices.Clone(s.rows)
	for i := range rows {
		rows[i] = rows[i].clone()
	}
	return rows, nil
}

func (h downloadHistory) duplicates(t task, selected []int) ([]int, error) {
	report, err := h.checkDuplicates(t, selected)
	return report.Duplicates, err
}

func TestHistoryKeepsPublicTitles(t *testing.T) {
	for _, title := range []string{"Design: 配色练习", "设计教程 https://example.test/lesson", "Session 2"} {
		d := mediaDetails{Page: "https://media.example/lesson", Title: title, Author: "作者"}
		if d.forHistory(d.Page) != d {
			t.Error("changed a public title", title)
		}
	}
	for _, title := range []string{"https://media.example/token/PRIVATE", "https://media.example/lesson?expires=PRIVATE", "access_token=PRIVATE", "Bearer PRIVATE"} {
		d := mediaDetails{Title: title, Author: title}
		got := d.forHistory("")
		if got.Author != "" || got.Title == title {
			t.Error("history retained a credential-bearing label")
		}
	}
}

func TestHistoryProtectsTemporarySourceAndKeepsDedupe(t *testing.T) {
	for _, tc := range []struct {
		name, link string
		public     bool
	}{
		{"path", "https://media.example/token/PRIVATE.mp4", false},
		{"escaped", "https://media.example/%74oken/PRIVATE.mp4?expires=1", false},
		{"parameter", "https://media.example/path;signature=PRIVATE/one.mp4", false},
		{"metadata", "https://media.example/clip", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := parallelFixture(t)
			b := newTask([]string{tc.link})
			b.Expanded, b.Selection, b.Finished[0] = true, []int{0}, true
			v := b.target(0)
			row := candidate{target: v, item: fallbackItem(v)}
			if tc.public {
				row.item.Title, row.item.Author = "token=PRIVATE", "Bearer PRIVATE"
			}
			b.Details = []mediaDetails{row.details(formatOption{})}
			if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil || fakeSave(p, b, 0) != nil {
				t.Fatal("fixture")
			}
			h := p.history()
			if err := h.remember(b); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(h.path); err != nil || bytes.Contains(raw, []byte("PRIVATE")) {
				t.Error("sensitive source persisted in history", err)
			}
			rows, err := h.read()
			if err != nil || len(rows) != 1 {
				t.Fatal("missing history", err)
			}
			e := rows[0]
			copyPage := func() string {
				return h.perform(t.Context(), request{Action: "historyCopy", Record: e.recordID()}).NativeValue
			}
			if tc.public {
				if copyPage() != tc.link {
					t.Fatal("public source was lost")
				}
			} else if tc.name == "path" {
				// Legacy receipts must still work. A read should not change the file.
				e.Details.Page, e.Details.Title = tc.link, "PRIVATE.mp4"
				if err := saveJSON(h.path, []historyEntry{e}); err != nil {
					t.Fatal(err)
				}
				before, _ := os.ReadFile(h.path)
				if copyPage() != "" {
					t.Error("offered to copy an old temporary address")
				}
				if after, err := os.ReadFile(h.path); err != nil || !bytes.Equal(before, after) {
					t.Error("read changed the old receipt", err)
				}
				if err := h.remember(b); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(h.path); err != nil || bytes.Contains(data, []byte("PRIVATE")) {
					t.Error("rewrote the sensitive source", err)
				}
			}
			if got, err := h.duplicates(b, []int{1}); err != nil || !slices.Equal(got, []int{1}) {
				t.Error("duplicate detection lost the original identity", err)
			}
		})
	}
}

func TestHistoryVerifiedOnly(t *testing.T) {
	p, _ := parallelFixture(t)
	var b task
	b = newTask([]string{"https://example.test/long?token=PRIVATE", ep34489})
	b.Expanded, b.Selection = true, []int{5, 0}
	h := p.history()
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	if os.MkdirAll(p.out(b), 0700) != nil || os.MkdirAll(p.work, 0700) != nil {
		t.Fatal("mkdir")
	}
	dst := filepath.Join(p.out(b), "第一话.mp4")
	if os.WriteFile(dst, []byte("video"), 0600) != nil || p.recordOutput(b, 0, dst) != nil {
		t.Fatal("save output")
	}
	b.Finished[0] = true
	if err := h.remember(b); err != nil {
		t.Fatal(err)
	}
	if err := h.remember(b); err != nil {
		t.Fatal(err)
	}
	rows, err := h.read()
	if err != nil || len(rows) != 1 {
		t.Fatal("unexpected entries", len(rows), err)
	}
	raw, _ := os.ReadFile(h.path)
	if bytes.Contains(raw, []byte("PRIVATE")) || bytes.Contains(raw, []byte("example.test")) {
		t.Fatal("raw links in history")
	}
	check := func(h downloadHistory, want ...int) {
		t.Helper()
		got, err := h.duplicates(b, []int{9, 2})
		if err != nil || !slices.Equal(got, want) {
			t.Fatal("duplicates", got, err)
		}
	}
	check(h, 2)

	b.Selection[0] = 6
	check(h)
	b.Selection[0] = 5
	if os.WriteFile(dst, []byte("replaced"), 0600) != nil {
		t.Fatal("replace")
	}
	check(h)
	if os.Rename(dst, dst+".moved") != nil {
		t.Fatal("move")
	}
	check(h)
	if err := os.WriteFile(h.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.duplicates(b, []int{1, 2}); err == nil {
		t.Fatal("accepted corrupt history")
	}
	if content, _ := os.ReadFile(h.path); string(content) != "{" {
		t.Fatal("corrupt data overwritten")
	}
}

func TestHistoryStableIdentity(t *testing.T) {
	u := biliHome + "video/BV1234567890"
	if historyKey(u+"?p=1", 0, 31) != historyKey(u+"?p=5", 0, 31) || historyKey(u+"?p=1", 0, 31) == historyKey(u+"?p=1", 0, 34) {
		t.Fatal("CID identity")
	}
	if historyKey(ep34489, 0, 0) != historyKey(ep34489+"?from=link", 0, 0) {
		t.Fatal("episode params")
	}
	if historyKey("https://www.douyin.com/video/1234567890", 0, 0) != historyKey("https://www.douyin.com/?modal_id=1234567890", 0, 0) {
		t.Fatal("Douyin URL variants")
	}
	if historyKey("https://example.test/a?clip=1", 0, 0) == historyKey("https://example.test/a?clip=2", 0, 0) {
		t.Fatal("query identifies content")
	}
}

func TestSpaceDownloadedVideoRequiresIntactLocalMedia(t *testing.T) {
	p, _ := parallelFixture(t)
	h := p.history()
	const video = biliHome + "video/BV1234567890"
	const other = biliHome + "video/BV9876543210"
	b := newTask([]string{video + "?p=2", ep34489})
	b.Expanded, b.Selection, b.CIDs = true, []int{0, 0}, []int64{89, 0}
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	if os.MkdirAll(p.out(b), 0700) != nil || os.MkdirAll(p.work, 0700) != nil {
		t.Fatal("mkdir")
	}
	dst := filepath.Join(p.out(b), "clip.mp4")
	if os.WriteFile(dst, []byte("clip"), 0600) != nil || p.recordOutput(b, 0, dst) != nil {
		t.Fatal("save test output")
	}
	b.Finished[0] = true
	if err := h.remember(b); err != nil {
		t.Fatal(err)
	}
	check := func(known map[string]string, want ...int) {
		t.Helper()
		req := request{URLs: []string{other, video, ep34489}, Ticket: 32}
		res := <-h.coverView(req, workIndex{legacy: known}, nil)
		if res.Status != "spaceSaved" || res.Ticket != 32 || !slices.Equal(res.Finished, want) || res.Folder != "" || res.ID != "" {
			t.Fatal("saved work positions", res.Finished, want)
		}
	}
	check(nil, 2)
	if raw, err := os.ReadFile(h.path); err != nil || bytes.Contains(raw, []byte("BV1234567890")) {
		t.Fatal("raw BV leaked")
	}
	rows, err := h.read()
	if err != nil || len(rows) != 1 {
		t.Fatal("expected exactly one receipt", err)
	}
	row := rows[0]
	save := func(e historyEntry) {
		t.Helper()
		if err := saveJSON(h.path, []historyEntry{e}); err != nil {
			t.Fatal(err)
		}
	}
	audio := row
	audio.Mode = "audio"
	save(audio)
	check(nil)
	legacy := row
	legacy.Work = ""
	save(legacy)
	check(nil)
	known := make(map[string]string)
	indexSpaceVideos(known, []candidate{{target: videoTarget{url: video + "?p=2", cid: 89}}})
	check(known, 2)
	save(row)
	if os.Rename(dst, dst+".moved") != nil {
		t.Fatal("move test output")
	}
	check(known)
	if os.WriteFile(dst, []byte("new unrelated file"), 0600) != nil {
		t.Fatal("replace test output")
	}
	check(nil)
}
