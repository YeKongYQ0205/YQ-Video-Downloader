package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestItemControlsWaitForStablePlaylistPositions(t *testing.T) {
	p, _ := parallelFixture(t)
	var reply view
	m := newBatchManager(p, t.Context(), func(v view) { reply = v })
	job := newTask([]string{"https://media.example/playlist", "https://media.example/b.mp4"})
	job.Concurrency = 2
	job.controls = make(chan itemControl, 4)
	b := &batchJob{savedBatch: savedBatch{p, job}, state: p.batchView(job, "preparing"), cancel: func() {}}
	m.jobs[job.ID] = b
	req := request{Link: 2, ID: job.ID, Confirmed: true}
	for _, action := range []string{"pauseItem", "resumeItem", "removeItem"} {
		req.Action = action
		m.command(req)
		if len(job.controls) != 0 || reply.Status != "note" || reply.Reply != action {
			t.Fatal("queued a control against a playlist that can change order", action)
		}
	}
	// The second input has become the third row. Once the first queue
	// snapshot is visible, actions may use its resolved positions.
	b.state.Links = 3
	b.state.queue = &queueSnapshot{}
	req.Action, req.Link = "removeItem", 3
	m.command(req)
	if len(job.controls) != 1 {
		t.Fatal("the resolved queue no longer accepts item controls")
	}
	if got := <-job.controls; !got.Remove || got.Link != 3 {
		t.Error("wrong resolved input", got)
	}
}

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
	if _, err := os.Stat(p.out(b)); !os.IsNotExist(err) {
		t.Fatal("cancelled batch left an empty destination")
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

func TestCancelKeepsPublishedAndUnrelatedFiles(t *testing.T) {
	base, b := parallelFixture(t)
	b.Selection, b.Finished[0] = []int{0, 0, 0, 0}, true
	p, err := base.createBatch(b)
	if err != nil || p.prepareParts() != nil || fakeSave(p, b, 0) != nil {
		t.Fatal("setup", err)
	}
	keep := []string{"01 - sample.mp4", "02 - sample.en.srt", ".yq-123.tmp", "personal.part"}
	for _, name := range keep[1:] {
		if err := os.WriteFile(filepath.Join(p.out(b), name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	temp := filepath.Join(p.parts(), "02", "ready", "media.mp4")
	if os.MkdirAll(filepath.Dir(temp), 0700) != nil || os.WriteFile(temp, []byte("partial"), 0600) != nil {
		t.Fatal("partial fixture")
	}
	m := newBatchManager(base, t.Context(), func(view) {})
	if m.restore() != "" || len(m.jobs) != 1 {
		t.Fatal("restore failed")
	}
	m.command(request{ID: b.ID, Action: "cancel", Confirmed: true})
	if _, err := os.Stat(p.work); !os.IsNotExist(err) || len(m.jobs) != 0 {
		t.Fatal("unfinished task or private files survived cancellation", err)
	}
	for _, name := range keep {
		if got, err := os.ReadFile(filepath.Join(p.out(b), name)); err != nil || string(got) != "video" {
			t.Fatal("cancellation touched saved file", name, err)
		}
	}
	if entries, err := base.history().read(); err != nil || len(entries) != 1 || entries[0].ID != b.ID {
		t.Fatal("verified file missing from download history", err)
	}
}

func TestCancelledCleanupRetriesAfterRestart(t *testing.T) {
	base, b := parallelFixture(t)
	p, err := base.createBatch(b)
	if err != nil || p.prepareParts() != nil {
		t.Fatal("setup", err)
	}
	locked, err := os.Create(filepath.Join(p.parts(), "busy.part"))
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	m := newBatchManager(base, t.Context(), func(view) {})
	m.restore()
	m.command(request{ID: b.ID, Action: "cancel", Confirmed: true})
	if j := m.jobs[b.ID]; j == nil || j.state.Status != "cleanup" {
		t.Fatal("no retry offered for locked partial")
	}
	reopened := newBatchManager(base, t.Context(), func(view) {})
	reopened.restore()
	if j := reopened.jobs[b.ID]; j == nil || j.state.Status != "cleanup" {
		t.Fatal("cancelled download appeared as resumable after restart")
	}
	if err := locked.Close(); err != nil {
		t.Fatal(err)
	}
	reopened.command(request{ID: b.ID, Action: "clean"})
	if len(reopened.jobs) != 0 {
		t.Fatal("retry did not clear cancelled task")
	}
	for _, path := range []string{p.work, p.out(b)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("cancelled data left after retry", path, err)
		}
	}
}

func TestCancelWithLockedCheckpoint(t *testing.T) {
	base, b := parallelFixture(t)
	p, err := base.createBatch(b)
	if err != nil || p.prepareParts() != nil {
		t.Fatal("setup", err)
	}
	if err := os.WriteFile(filepath.Join(p.parts(), "unfinished.part"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	m := newBatchManager(base, t.Context(), func(view) {})
	m.restore()
	lock, err := os.Open(filepath.Join(p.work, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	m.command(request{ID: b.ID, Action: "cancel", Confirmed: true})
	if _, err := os.Stat(p.parts()); !os.IsNotExist(err) {
		t.Error("locking the checkpoint blocked cleanup of unrelated partial files")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := newBatchManager(base, t.Context(), func(view) {})
	if reopened.restore() != "" || len(reopened.jobs) != 0 {
		t.Error("cancelled job became resumable after a locked checkpoint")
	}
	for _, dir := range []string{p.work, p.out(b)} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("left cancelled directory", dir, err)
		}
	}
}

func TestExitDuringCancellationCleansAfterWriterStops(t *testing.T) {
	base, b := parallelFixture(t)
	m := newBatchManager(base, t.Context(), func(view) {})
	m.run = func(ctx context.Context, p locations, job task, out chan<- event) {
		<-ctx.Done()
		if p.prepareParts() != nil || os.WriteFile(filepath.Join(p.parts(), "last.part"), []byte("last"), 0600) != nil {
			t.Error("worker lost its work directory too early")
		}
		out <- event{state: p.batchView(job, "paused"), end: &job}
	}
	if err := m.start(b, "start"); err != nil {
		t.Fatal(err)
	}
	dir := m.jobs[b.ID].paths.work
	m.command(request{ID: b.ID, Action: "cancel", Confirmed: true})
	m.shutdown()
	for _, path := range []string{dir, base.out(b)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("cancelled task survived exit: %s (%v)", path, err)
		}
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

func TestRestoredHighNumberCannotBreakLaterCheckpoints(t *testing.T) {
	p, sample := parallelFixture(t)
	for _, number := range []int{1, 3, 1_000_000_000} {
		b := newTask(sample.URLs[:1])
		b.Batch = number
		if _, err := p.createBatch(b); err != nil {
			t.Fatal(err)
		}
	}
	m := newBatchManager(p, t.Context(), func(view) {})
	m.run = func(ctx context.Context, p locations, job task, events chan<- event) {
		<-ctx.Done()
		events <- event{end: &job}
	}
	defer m.shutdown()
	if warning := m.restore(); warning != "" || len(m.jobs) != 3 {
		t.Fatal("valid upper boundary did not restore", warning)
	}
	for range 2 {
		if err := m.start(newTask(sample.URLs[:1]), "start"); err != nil {
			t.Fatal(err)
		}
	}
	got, warning := p.restoreBatches()
	if warning != "" || len(got) != 5 {
		t.Fatalf("only %d of 5 jobs could be reopened: %s", len(got), warning)
	}
	seen := map[int]bool{}
	for _, entry := range got {
		n := entry.task.Batch
		if n < 1 || seen[n] || n != m.jobs[entry.task.ID].task.Batch {
			t.Fatal("missing, duplicate or changed batch number", n)
		}
		seen[n] = true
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
