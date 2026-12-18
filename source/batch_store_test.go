package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A legacy job and two newer jobs may all use link number 1. The caller must
// never have to rename a directory, or rebuild a previous download's index.
func TestBatchStoreKeepsLegacyAndIndependentParts(t *testing.T) {
	base, legacy := parallelFixture(t)
	first, second := newTask(legacy.URLs[:1]), newTask(legacy.URLs[1:2])
	first.Quality, second.Quality = "720", "1080"
	if err := os.MkdirAll(base.root, 0755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base.bin, "另一个目录")
	if err := os.MkdirAll(other, 0755); err != nil {
		t.Fatal(err)
	}
	second.Root = other
	original := map[string]task{legacy.ID: legacy, first.ID: first, second.ID: second}
	for _, batch := range []task{legacy, first, second} {
		dir := base
		if batch.ID != legacy.ID {
			var err error
			dir, err = base.createBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := dir.prepareParts(); err != nil {
			t.Fatal(err)
		}
		if err := dir.save(batch); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir.archive(0), []byte(batch.ID+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir.parts(), "clip.part"), []byte(batch.ID), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := base.createBatch(first); err == nil {
		t.Fatal("overwrote an existing batch")
	}
	loaded, warning := base.restoreBatches()
	if len(loaded) != 3 || warning != "" {
		t.Fatalf("expected 3 jobs, got %d %s", len(loaded), warning)
	}
	for _, job := range loaded {
		b := original[job.task.ID]
		if job.task.Quality != b.Quality || job.paths.out(job.task) != base.out(b) || job.paths.count() != 1 {
			t.Fatal("mixed folders, formats or indexes")
		}
		if b.ID == first.ID {
			if err := job.paths.cleanup(); err != nil {
				t.Fatal(err)
			}
		}
	}
	loaded, warning = base.restoreBatches()
	if len(loaded) != 2 || warning != "" {
		t.Fatal("did not recover the two remaining checkpoints")
	}
	for _, job := range loaded {
		data, err := os.ReadFile(filepath.Join(job.paths.parts(), "clip.part"))
		if err != nil || string(data) != job.task.ID || job.task.ID == first.ID {
			t.Fatal("removed another job's partial file")
		}
		if job.task.ID == legacy.ID && job.paths.work != base.work {
			t.Fatal("legacy checkpoint moved")
		}
	}
	if err := base.saveRoot(other); err != nil {
		t.Fatal(err)
	}
	if root, err := base.loadRoot(); err != nil || root != other {
		t.Fatal("folder preference lost")
	}
}

func TestBatchStoreRejectsForeignOrDamagedJobs(t *testing.T) {
	p, b := parallelFixture(t)
	dir, err := p.createBatch(b)
	if err != nil {
		t.Fatal(err)
	}
	bad := newTask(b.URLs[:1])
	if dir.save(bad) == nil {
		t.Fatal("accepted a different checkpoint id")
	}
	for _, id := range []string{"", "..", "active", "../active", "not-a-job", filepath.Join("bad", b.ID)} {
		invalid := bad
		invalid.ID = id
		if _, err := p.createBatch(invalid); err == nil {
			t.Fatal("unsafe ID", id)
		}
	}
	for _, root := range []string{p.work, filepath.Join(p.work, "parts"), dir.work, filepath.Dir(dir.work), filepath.Join(dir.work, "parts")} {
		if p.safeRoot(root) || dir.safeRoot(root) {
			t.Fatal("allowed temporary data as a destination")
		}
	}
	foreign := filepath.Join(filepath.Dir(dir.work), bad.ID)
	if err := os.MkdirAll(foreign, 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(filepath.Join(foreign, "task.json"), b); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.work, "task.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, warn := p.restoreBatches()
	if len(loaded) != 1 || loaded[0].task.ID != b.ID || loaded[0].paths.work != dir.work || warn == "" {
		t.Fatal("damaged input suppressed a healthy batch or was silently accepted")
	}
	if _, err := os.Stat(filepath.Join(foreign, "task.json")); err != nil {
		t.Fatal("modified unreadable batch")
	}
}

func TestBadLegacyPathDoesNotBlockSettingsOrNewBatches(t *testing.T) {
	p, b := parallelFixture(t)
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.work, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.saveRoot(p.bin); err != nil {
		t.Fatal("unrelated preference blocked", err)
	}
	if got, err := p.loadRoot(); err != nil || got != p.bin {
		t.Fatal("lost settings", got, err)
	}
	if _, err := p.createBatch(b); err != nil {
		t.Fatal(err)
	}
	jobs, warn := p.restoreBatches()
	if len(jobs) != 1 || warn == "" {
		t.Fatal("legacy warning or independent batch missing")
	}
	if raw, err := os.ReadFile(p.work); err != nil || string(raw) != "preserve" {
		t.Fatal("modified legacy data")
	}
}

func TestFailedStartPreservesExistingOutputAndNoEmptyCheckpoint(t *testing.T) {
	p, b := parallelFixture(t)
	if err := os.MkdirAll(p.root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.out(b), []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.createBatch(b); err == nil {
		t.Fatal("reused existing destination")
	}
	if raw, err := os.ReadFile(p.out(b)); err != nil || string(raw) != "saved" {
		t.Fatal("changed existing file")
	}
	if _, err := os.Stat(filepath.Join(p.stateRoot(), "batches", b.ID)); !os.IsNotExist(err) {
		t.Fatal("empty checkpoint left behind")
	}
}
