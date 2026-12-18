package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBatchControlsAreIndependent(t *testing.T) {
	p, _ := parallelFixture(t)
	m := newBatchManager(p, t.Context(), func(view) {})
	m.pool.resize(2)
	release := make(chan struct{})
	attempts := 0
	m.run = func(ctx context.Context, dir locations, batch task, events chan<- event) {
		runDownloads(ctx, dir, batch, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
			v.Status = "downloading"
			v.Bytes = 128
			if err := os.WriteFile(filepath.Join(p.parts(), "clip.part"), []byte(b.ID), 0600); err != nil {
				return err
			}
			report(*v)
			if b.Quality == "720" {
				attempts++
				if attempts == 2 {
					v.Message = "测试失败"
					return errors.New("fixture")
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-release:
				}
				if err := os.WriteFile(filepath.Join(p.out(b), "saved.mp4"), []byte("saved"), 0600); err != nil {
					return err
				}
				if err := p.recordOutput(b, i, filepath.Join(p.out(b), "saved.mp4")); err != nil {
					return err
				}
				return os.WriteFile(p.archive(0), []byte("test 1\n"), 0600)
			}
			<-ctx.Done()
			return ctx.Err()
		})
	}
	defer m.shutdown()
	a := newTask([]string{"https://a.example/same.mp4"})
	b := newTask([]string{"https://b.example/same.mp4"})
	a.Quality, b.Quality = "720", "1080"
	a.Notify = true
	a.Concurrency, b.Concurrency = 2, 2
	b.Root = filepath.Join(p.bin, "custom")
	if err := os.Mkdir(b.Root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := m.start(a, "start"); err != nil {
		t.Fatal(err)
	}
	if err := m.start(b, "start"); err != nil {
		t.Fatal(err)
	}
	wait := func(id, status string) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			job := m.jobs[id]
			if job == nil && status == "removed" || job != nil && job.state.Status == status {
				return
			}
			select {
			case ev := <-m.events:
				m.receive(ev)
			case <-timeout:
				t.Fatalf("waiting for %s", status)
			}
		}
	}
	act := func(id, kind string) { m.command(request{ID: id, Action: kind, Confirmed: true}) }
	wait(a.ID, "downloading")
	wait(b.ID, "downloading")
	if m.running != 2 {
		t.Fatal("batches serialized")
	}
	if m.jobs[a.ID].state.Folder != p.out(a) || m.jobs[b.ID].state.Folder != p.out(b) {
		t.Fatal("folder drift")
	}
	part := filepath.Join(m.jobs[b.ID].paths.parts(), "clip.part")
	act(a.ID, "pause")
	wait(a.ID, "paused")
	if m.running != 1 || m.jobs[b.ID].state.Status != "downloading" {
		t.Fatal("pause affected B")
	}
	act(a.ID, "resume")
	wait(a.ID, "failed")
	if data, err := os.ReadFile(part); err != nil || string(data) != b.ID || m.running != 1 {
		t.Fatal("failure affected B")
	}
	act(a.ID, "resume")
	wait(a.ID, "downloading")
	m.command(request{ID: b.ID, Action: "cancel"})
	act("unknown", "cancel")
	if m.running != 2 || m.jobs[b.ID].state.Status != "downloading" {
		t.Fatal("cancelled without matching confirmed id")
	}
	act(b.ID, "cancel")
	wait(b.ID, "removed")
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal("B checkpoint survived cancellation")
	}
	if m.running != 1 || m.jobs[a.ID].state.Status != "downloading" {
		t.Fatal("B cancellation affected A")
	}
	close(release)
	wait(a.ID, "done")
	if m.jobs[a.ID].state.ID != a.ID || m.jobs[a.ID].state.Completed != 1 || !m.jobs[a.ID].state.Notify || m.running != 0 || attempts != 3 {
		t.Fatal("wrong A completion")
	}
	act(a.ID, "reset")
	if len(m.jobs) != 0 || mediaCount(p.out(a)) != 1 {
		t.Fatal("clearing receipts lost files")
	}
}

func TestExitStopsAllWorkersAndRestoresPaused(t *testing.T) {
	base, sample := parallelFixture(t)
	m := newBatchManager(base, t.Context(), func(view) {})
	const limit, count = 3, 12
	m.pool.resize(limit)
	started := make(chan struct{}, count*len(sample.URLs))
	m.run = func(ctx context.Context, dir locations, b task, out chan<- event) {
		runDownloads(ctx, dir, b, out, func(ctx context.Context, _ locations, _ task, _ int, v *view, report func(view)) error {
			v.Status = "downloading"
			report(*v)
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
	}
	defer m.shutdown()
	for i := 0; i < count; i++ {
		b := newTask(sample.URLs)
		b.Expanded, b.Concurrency = true, maxConcurrency
		if err := m.start(b, "start"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < limit; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("did not fill all shared slots")
		}
	}
	// Stop with active workers, queued tickets and progress still in the pipe.
	m.shutdown()
	if m.running != 0 || m.pool.used != 0 || len(m.pool.queue) != 0 || len(m.pool.running) != 0 || len(m.pool.last) != 0 {
		t.Fatal("shutdown leaked active or queued transfers")
	}
	restored := newBatchManager(base, t.Context(), func(view) {})
	if msg := restored.restore(); msg != "" {
		t.Fatal(msg)
	}
	if len(restored.jobs) != count || restored.running != 0 {
		t.Fatal("not all paused after restart")
	}
	numbers := map[int]bool{}
	for id, job := range restored.jobs {
		if job.state.Status != "paused" || job.state.ID != id || job.task.Batch == 0 || numbers[job.task.Batch] {
			t.Fatal("lost batch identity")
		}
		numbers[job.task.Batch] = true
	}
}

func TestMixedVersionBatchNumbersStableAcrossRestarts(t *testing.T) {
	p, old := parallelFixture(t)
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.save(old); err != nil {
		t.Fatal(err)
	}
	m := newBatchManager(p, t.Context(), func(view) {})
	if msg := m.restore(); msg != "" || m.jobs[old.ID].task.Batch != 1 {
		t.Fatal("legacy must be selectable as batch 1")
	}
	for _, n := range []int{2, 3, 3} {
		b := newTask(old.URLs)
		b.Batch = n
		if _, err := p.createBatch(b); err != nil {
			t.Fatal(err)
		}
	}
	other := newBatchManager(p, t.Context(), func(view) {})
	if msg := other.restore(); msg != "" || len(other.jobs) != 4 || other.jobs[old.ID].task.Batch != 1 {
		t.Fatal("legacy label shifted after creating newer batches")
	}
	seen := map[int]bool{}
	for _, j := range other.jobs {
		if n := j.task.Batch; n <= 0 || n > other.serial || seen[n] {
			t.Fatal("duplicate or missing label", n)
		} else {
			seen[n] = true
		}
	}
}
