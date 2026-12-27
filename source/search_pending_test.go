package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestExitCheckpointRebuildsLostPendingFileButLateProgressCannotReviveCancelledJob(t *testing.T) {
	p, _ := parallelFixture(t)
	j := newSearchJob("20261226-040000-0000abab", 1, searchInput{source: "home", urls: []string{"https://fixtures.invalid/one.mp4"}, concurrency: 1})
	pending := j.checkpoint(nil)
	dir, err := p.searchDirectory(true)
	if err != nil {
		t.Fatal(err)
	}
	if r := p.searchIO(searchIO{pause: pending}); r.err != nil {
		t.Fatal(r.err)
	}
	if _, err = p.readPending(dir, j.ID); err != nil {
		t.Fatal("exit acknowledged missing queue snapshot")
	}
	if err = p.retirePending(j.ID); err != nil {
		t.Fatal(err)
	}
	if r := p.searchIO(searchIO{progress: pending}); r.err != nil {
		t.Fatal(r.err)
	}
	if _, err = os.Stat(filepath.Join(dir, j.ID+".queue")); !os.IsNotExist(err) {
		t.Fatal("late checkpoint resurrected cancelled batch")
	}
}

func TestPendingSearchProtectsInputAndHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	p := startSearchTest(t, root)
	a := p.add(blockedURL)
	p.wait("douyin", "", "")
	b := p.add("https://fixtures.invalid/b.mp4?token=synthetic-private-test")
	c := p.add("https://fixtures.invalid/never.mp4")
	p.send(request{Action: "searchStop", ID: c.ID, Mode: "cancel"})
	p.wait("searchQueue", "", "cancelled")
	dir := filepath.Join(root, "DSH-Go", stateDirectory, "search-results")
	raw, err := os.ReadFile(filepath.Join(dir, b.ID+".queue"))
	if err != nil || len(raw) == 0 || bytes.Contains(raw, []byte("synthetic-private-test")) || bytes.Contains(raw, []byte("fixtures.invalid")) {
		t.Fatal("queue not committed privately before acknowledgement", err)
	}
	// An interrupted host pipe skips the normal exit dialog.
	p.close()
	if _, err := os.Stat(filepath.Join(dir, c.ID+".queue")); !os.IsNotExist(err) {
		t.Fatal("cancelled waiter still present")
	}
	p = startSearchTest(t, root)
	snap := p.wait("searchQueue", "", "restored")
	if len(snap.SearchJobs) != 2 || snap.SearchJobs[0].ID != a.ID || snap.SearchJobs[1].ID != b.ID {
		t.Fatal("wrong FIFO after host interruption")
	}
	p.wait("douyin", "", "")
	p.send(request{Action: "searchStop", ID: a.ID, Mode: "stop"})
	p.wait("searchQueue", "", "cancelled")
	if v := p.wait("searchQueue", "", "saved"); v.ID != b.ID || v.SearchBusy {
		t.Fatal("cancel or advance failed")
	}
	p.close()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.queue"))
	if len(paths) != 0 {
		t.Fatal("retired input not cleared")
	}
	for _, name := range []string{a.ID, b.ID} {
		f, _ := os.ReadFile(filepath.Join(dir, name+".json"))
		if strings.Contains(string(f), "synthetic-private-test") {
			t.Fatal("credential in saved result")
		}
	}
}

func TestPendingLargeBasketPartialGroupsAndExactOrder(t *testing.T) {
	p, _ := parallelFixture(t)
	inputs := make([]string, maxExpandedLinks)
	groups := make([]inspection, len(inputs))
	for n := range inputs {
		inputs[n] = dyPageURL("video", strconv.Itoa(123456780+n))
		groups[n] = inspection{rows: []candidate{{target: videoTarget{url: inputs[n]}, item: itemView{Status: "pending", Title: "作品 " + strconv.Itoa(n+1), Source: "抖音"}}}}
	}
	groups[10].partial = true
	groups[21].warning = "incomplete"
	groups[32].rows[0].item.Status = "error"
	j := newSearchJob("20261226-040000-0000a9ab", 47, searchInput{source: "basket", urls: inputs, concurrency: 2})
	if err := p.writePending(j.checkpoint(groups), enqueueSearch); err != nil {
		t.Fatal(err)
	}
	dir, err := p.searchDirectory(false)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := p.readPending(dir, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.resume) != len(inputs)-3 || restored.Serial != 47 || restored.Total != len(inputs) {
		t.Fatal("incomplete groups treated as final", len(restored.resume))
	}
	for i, raw := range inputs {
		row, ok := restored.resume[i]
		if i == 10 || i == 21 || i == 32 {
			if ok {
				t.Fatal("partial group restored", i)
			}
			continue
		}
		if !ok || len(row.rows) != 1 || restored.input.urls[i] != raw || row.rows[0].target.url != raw {
			t.Fatal("incorrect saved order", i)
		}
	}
}

func TestPendingCommittedRecordWinsInterruptedRetirement(t *testing.T) {
	p, _ := parallelFixture(t)
	s := exampleSearchRecord(1, 1)
	j := newSearchJob(s.Summary.ID, 1, searchInput{source: "home", urls: []string{s.Rows[0].target.url}, concurrency: 1})
	if err := p.writePending(j.checkpoint(nil), enqueueSearch); err != nil {
		t.Fatal(err)
	}
	if err := p.saveSearchRecord(s); err != nil {
		t.Fatal(err)
	}
	q := newSearchQueue(t.Context(), p, new(videoCatalog), new(workIndex), func(v view) { t.Errorf("unexpected queue replay: %s", v.Phase) }, nil)
	defer q.close()
	q.restore()
	dir, _ := p.searchDirectory(false)
	if _, err := os.Stat(filepath.Join(dir, j.ID+".queue")); !os.IsNotExist(err) || len(q.jobs) != 0 {
		t.Fatal("finished job remained pending")
	}
	if _, err := p.loadSearchRecord(j.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPendingQueueWriteFailureRejectsBeforeStarting(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.stateRoot(), "search-results"), []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	var v view
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := newSearchQueue(ctx, p, new(videoCatalog), new(workIndex), func(s view) { v = s }, nil)
	defer q.close()
	q.handle(request{Action: "searchAdd", URLs: []string{"https://fixtures.invalid/a.mp4"}}, nil)
	if v.Phase != "error" || v.SearchBusy || q.updates != nil || len(q.jobs) != 0 {
		t.Error("acknowledged an unpersisted batch")
	}
}

func TestPendingCorruptJobIsPreservedAndDoesNotHideOthers(t *testing.T) {
	root := t.TempDir()
	p := startSearchTest(t, root)
	a := p.add(blockedURL)
	p.wait("douyin", "", "")
	b := p.add("https://fixtures.invalid/next.mp4")
	p.close()
	path := filepath.Join(root, "DSH-Go", stateDirectory, "search-results", a.ID+".queue")
	if err := os.WriteFile(path, []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	p = startSearchTest(t, root)
	if v := p.wait("searchQueue", "", "restored"); len(v.SearchJobs) != 1 || v.SearchJobs[0].ID != b.ID || v.Message == "" {
		t.Fatal("no warning or lost good job", v)
	}
	p.wait("searchQueue", "", "saved")
	p.close()
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "interrupted" {
		t.Fatal("changed unrecognized file")
	}
}
