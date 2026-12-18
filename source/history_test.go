package main

import (
	"bytes"

	"os"
	"path/filepath"
	"slices"

	"testing"
)

func (h downloadHistory) duplicates(t task, selected []int) ([]int, error) {
	report, err := h.checkDuplicates(t, selected)
	return report.Duplicates, err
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
