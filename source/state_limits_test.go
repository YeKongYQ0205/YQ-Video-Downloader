package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoveryRejectsOversizeStateWithoutLosingOtherBatches(t *testing.T) {
	p, job := parallelFixture(t)
	bad, err := p.createBatch(job)
	if err != nil {
		t.Fatal(err)
	}
	other := newTask(job.URLs[:1])
	if _, err := p.createBatch(other); err != nil {
		t.Fatal(err)
	}
	// Appending whitespace keeps the JSON valid. An oversized checkpoint
	// must be skipped before decoding, even when its fields look normal.
	name := filepath.Join(bad.work, "task.json")
	f, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	padding := bytes.Repeat([]byte{' '}, 1<<20)
	for range 96 {
		if _, err := f.Write(padding); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, warning := p.restoreBatches()
	if warning == "" || len(got) != 1 || got[0].task.ID != other.ID {
		t.Errorf("restored %d jobs, warning %q", len(got), warning)
	}
	if info, err := os.Stat(name); err != nil || info.Size() <= 96<<20 {
		t.Fatal("original checkpoint was not preserved", err)
	}
}

func TestStateReadLimitsPreserveUserData(t *testing.T) {
	p, job := parallelFixture(t)
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	pref := append([]byte(`""`), bytes.Repeat([]byte{' '}, 256<<10)...)
	if err := os.WriteFile(p.preference(), pref, 0600); err != nil {
		t.Fatal(err)
	}
	if root, err := p.loadRoot(); err == nil || root != p.root {
		t.Error("oversize folder preference did not fall back with a warning")
	}
	raw := append([]byte(`[{"name":"clip.mp4","size":1,"modified":1}]`), bytes.Repeat([]byte{' '}, 4<<20)...)
	if err := os.WriteFile(p.receipt(0), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.readOutputs(job, 0); err == nil {
		t.Error("oversize receipt was accepted")
	}
	if got, err := os.ReadFile(p.receipt(0)); err != nil || !bytes.Equal(raw, got) {
		t.Fatal("failed read changed the receipt", err)
	}
}

func TestRecoveryDoesNotConsumeSharedState(t *testing.T) {
	p, job := parallelFixture(t)
	dir, err := p.createBatch(job)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir.work, "task.json")
	other := filepath.Join(p.bin, "other.json")
	if err := os.Link(name, other); err != nil {
		t.Skip("hard links unavailable", err)
	}
	if jobs, warning := p.restoreBatches(); len(jobs) != 0 || warning == "" {
		t.Error("treated a shared file as a private checkpoint")
	}
	if a, err := os.Stat(name); err != nil {
		t.Fatal(err)
	} else if b, err := os.Stat(other); err != nil || !os.SameFile(a, b) {
		t.Fatal("changed a shared checkpoint", err)
	}
}

func TestConflictingCheckpointCannotDiscardAnotherItem(t *testing.T) {
	p, sample := parallelFixture(t)
	job := newTask(sample.URLs[:2])
	job.Expanded, job.Concurrency = true, 2
	job.Finished[0] = true
	job.Removed = []bool{true, false}
	dir, err := p.createBatch(job)
	if err != nil || dir.prepareParts() != nil || fakeSave(dir, job, 0) != nil {
		t.Fatal("fixture", err)
	}
	// Counting the first item twice would incorrectly complete the batch
	// and remove the second item's resumable data during startup.
	part := filepath.Join(dir.parts(), "02", "movie.part")
	if err := os.MkdirAll(filepath.Dir(part), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, []byte("progress"), 0600); err != nil {
		t.Fatal(err)
	}
	m := newBatchManager(p, t.Context(), func(view) {})
	if warning := m.restore(); warning == "" || len(m.jobs) != 0 {
		t.Error("conflicting completion and removal flags accepted")
	}
	if data, err := os.ReadFile(part); err != nil || string(data) != "progress" {
		t.Error("lost unrelated resume data", err)
	}
	if _, err := os.Stat(filepath.Join(dir.work, "task.json")); err != nil {
		t.Error("lost original checkpoint", err)
	}
}

func TestLegacyArchiveCountsOriginalEntries(t *testing.T) {
	// A single old-style input may stand for an entire playlist. Its
	// existing progress is independent of the limit on new queue slots.
	path := filepath.Join(t.TempDir(), "01.ids")
	const count = maxExpandedLinks + 1
	if err := os.WriteFile(path, bytes.Repeat([]byte("generic clip\n"), count), 0600); err != nil {
		t.Fatal(err)
	}
	if got := archiveCount(path); got != count {
		t.Errorf("legacy progress lost: got %d of %d", got, count)
	}
}

func TestIncompleteArchiveNeverCountsAsVerified(t *testing.T) {
	p, sample := parallelFixture(t)
	job := newTask(sample.URLs[:1])
	job.Expanded, job.Finished[0] = true, true
	dir, err := p.createBatch(job)
	if err != nil || dir.prepareParts() != nil || fakeSave(dir, job, 0) != nil {
		t.Fatal("fixture", err)
	}
	if dir.verifiedCount(job, 0) != 1 {
		t.Fatal("valid receipt was not recognized")
	}
	// An unreadable tail must not turn a valid prefix into proof that all
	// the entries of a legacy playlist are present.
	data := append([]byte("generic clip\n"), bytes.Repeat([]byte{'X'}, 128<<10)...)
	if err := os.WriteFile(dir.archive(0), data, 0600); err != nil {
		t.Fatal(err)
	}
	if n, changed := dir.verifyFinished(&job); !changed || n != 0 || job.Finished[0] {
		t.Error("trusted the readable prefix of an incomplete archive")
	}
	if err := dir.prepareOutput(job, 0); err == nil {
		t.Error("an unreadable archive would be reused on retry")
	}
	if got, err := os.ReadFile(dir.archive(0)); err != nil || !bytes.Equal(got, data) {
		t.Error("changed the damaged archive", err)
	}
}

func TestCheckpointNullEntriesAreNotResumeInstructions(t *testing.T) {
	p, sample := parallelFixture(t)
	job := newTask(sample.URLs[:1])
	job.Selection, job.Expanded = []int{0}, true
	dir, err := p.createBatch(job)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir.work, "task.json")
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ before, after string }{
		{`"finished":[false]`, `"finished":[null]`},
		{`"selection":[0]`, `"selection":[null]`},
	} {
		bad := bytes.Replace(raw, []byte(test.before), []byte(test.after), 1)
		if bytes.Equal(bad, raw) {
			t.Fatal("fixture missing field", test.before)
		}
		if err := os.WriteFile(name, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := dir.load(); err == nil {
			t.Errorf("silently converted %s to a valid instruction", test.after)
		}
	}
}

func TestStateListLimitsDuringDecode(t *testing.T) {
	if got, err := decodeStateList[int]([]byte("[3,0,8]"), 3); err != nil ||
		len(got) != 3 || got[0] != 3 || got[1] != 0 || got[2] != 8 {
		t.Fatal("array growth changed existing entries", err)
	}
	if _, err := decodeStateList[int]([]byte("[3,null,8]"), 3); err == nil {
		t.Fatal("null after a valid entry became a selection")
	}
	// Even a small JSON file can contain too many empty objects. Check at
	// the decoder boundary, before a full list can be built for validation.
	for _, tc := range []struct {
		name  string
		limit int
		dst   any
	}{
		{"details", maxExpandedLinks, new(task)},
		{"cards", maxExpandedLinks, new(searchRecordData)},
		{"pictures", dyMaxImages, new(historyEntry)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := `{"` + tc.name + `":[` + strings.Repeat("{},", tc.limit-1)
			if err := json.Unmarshal([]byte(start+"{}]}"), tc.dst); err != nil {
				t.Fatal("valid array at the limit failed", err)
			}
			if err := json.Unmarshal([]byte(start+"{},{}]}"), tc.dst); err == nil {
				t.Fatal("decoded entries past the limit")
			}
		})
	}
}
