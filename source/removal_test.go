package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestRemoveIndependently(t *testing.T) {
	p, b := parallelFixture(t)
	b.Selection = []int{2, 3, 5, 7}
	b.FormatIDs = []string{"hd", "low", "hd", "full+audio"}
	b.Concurrency = 1
	controls := make(chan itemControl, 8)
	b.controls = controls
	events := make(chan event)
	running := make(chan int, 4)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	doNotRemove := filepath.Join(p.work, "parts", "04", "safe.part")
	remove := filepath.Join(p.work, "parts", "01", "owner.part")
	go runDownloads(ctx, p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		running <- i
		if i == 0 {
			for _, n := range []string{doNotRemove, remove} {
				if err := os.MkdirAll(filepath.Dir(n), 0700); err != nil {
					t.Error(err)
				}
				if err := os.WriteFile(n, []byte("unmerged"), 0600); err != nil {
					t.Error(err)
				}
			}
			v.Status = "downloading"
			report(*v)
			<-ctx.Done()
			if _, err := os.Stat(remove); err != nil {
				t.Error("partial cleaned before worker stopped")
			}
			return ctx.Err()
		}
		if i != 3 || b.FormatIDs[i] != "full+audio" || b.Selection[i] != 7 {
			t.Error("wrong surviving task", i)
		}
		return fakeSave(p, b, i)
	})
	step := 0
	for ev := range events {
		if ev.end != nil {
			if !ev.ok || step != 4 || ev.state.Completed != 1 || ev.state.Removed != 3 || !slices.Equal(ev.state.Finished, []int{4}) {
				t.Fatal("invalid result", step, ev.state)
			}
			break
		}
		items := ev.state.Items
		switch {
		case step == 0 && len(items) == 4 && items[0].Status == "downloading" && items[1].Status == "queued":
			controls <- itemControl{Link: 2, Pause: true}
			step++
		case step == 1 && items[1].Status == "paused":
			controls <- itemControl{Link: 2, Remove: true}
			step++
		case step == 2 && ev.state.Removed == 1:
			controls <- itemControl{Link: 3, Remove: true}
			step++
		case step == 3 && ev.state.Removed == 2:
			controls <- itemControl{Link: 1, Remove: true}
			step++
		}
	}
	if len(running) != 2 || <-running != 0 || <-running != 3 {
		t.Fatal("unexpected workers")
	}
	if _, err := os.Stat(remove); !os.IsNotExist(err) {
		t.Fatal("removed input still has private parts", err)
	}
	if _, err := os.Stat(doNotRemove); err != nil {
		t.Fatal("unrelated partial lost", err)
	}
	recovered, err := p.load()
	if err != nil || !slices.Equal(recovered.Removed, []bool{true, true, true, false}) || !slices.Equal(recovered.FormatIDs, b.FormatIDs) || !slices.Equal(recovered.Selection, b.Selection) {
		t.Fatal("incorrect checkpoint", err, recovered)
	}
	if recovered.remove(p, -1) || recovered.remove(p, 0) || recovered.remove(p, 3) || recovered.remove(p, 4) {
		t.Fatal("invalid removal accepted")
	}
	go runDownloads(ctx, p, recovered, events, func(context.Context, locations, task, int, *view, func(view)) error {
		t.Error("removed or completed download restarted")
		return nil
	})
	if ev := <-events; ev.end == nil || !ev.ok {
		t.Fatal("empty resume")
	}
}

func TestRemoveRacingCompletion(t *testing.T) {
	p, b := parallelFixture(t)
	b = newTask(b.URLs[:1])
	controls := make(chan itemControl, 1)
	b.controls = controls
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan event)
	go runDownloads(ctx, p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		v.Status = "merging"
		report(*v)
		<-ctx.Done()
		return fakeSave(p, b, i)
	})
	for ev := range events {
		if ev.end != nil {
			if !ev.ok || ev.end.removed(0) || !ev.end.Finished[0] || mediaCount(p.out(b)) != 1 {
				t.Fatal("lost completion", ev.state)
			}
			break
		}
		if ev.state.Status == "merging" {
			controls <- itemControl{Link: 1, Remove: true}
		}
	}
}

// The final move can succeed before the downloader notices cancellation.
// Only an explicit, fully verified selection may win this race.
func TestCancelAfterPublishingSelection(t *testing.T) {
	for _, test := range []struct {
		name string
		done bool
	}{
		{"remove", true},
		{"pause", true},
		{"before-archive", true},
		{"missing-cover", false},
		{"changed-file", false},
		{"legacy-playlist", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, seed := parallelFixture(t)
			b := newTask(seed.URLs[:1])
			if test.name != "legacy-playlist" {
				b.Expanded, b.Selection = true, []int{0}
			}
			b.Cover = test.name == "missing-cover"
			controls := make(chan itemControl, 1)
			b.controls = controls
			events := make(chan event)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			go runDownloads(ctx, p, b, events, func(child context.Context, p locations, job task, i int, v *view, report func(view)) error {
				path := filepath.Join(p.out(job), "01 - sample.mp4")
				var err error
				if test.name == "before-archive" {
					if err = os.WriteFile(path, []byte("video"), 0600); err == nil {
						err = p.recordOutput(job, i, path)
					}
				} else {
					err = fakeSave(p, job, i)
				}
				if err != nil {
					t.Error(err)
					return err
				}
				if test.name == "changed-file" {
					if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
						t.Error(err)
					}
				}
				v.Status = "merging"
				report(*v)
				<-child.Done()
				return child.Err()
			})
			sent := false
			for ev := range events {
				if ev.end != nil {
					if !sent || ctx.Err() != nil || ev.ok != test.done || ev.end.Finished[0] != test.done || ev.end.removed(0) == test.done {
						t.Fatalf("finished=%v removed=%v saved=%v", ev.end.Finished[0], ev.end.removed(0), ev.ok)
					}
					rows, err := p.history().read()
					if err != nil || test.done && (len(rows) != 1 || rows[0].ID != b.ID) || !test.done && len(rows) != 0 {
						t.Fatalf("history count=%d err=%v", len(rows), err)
					}
					if mediaCount(p.out(b)) != 1 {
						t.Fatal("published file not retained")
					}
					return
				}
				if !sent && ev.state.Status == "merging" {
					sent = true
					controls <- itemControl{Link: 1, Remove: test.name != "pause", Pause: test.name == "pause"}
				}
			}
		})
	}
}

func TestRemoveWhileStopped(t *testing.T) {
	p, b := parallelFixture(t)
	if b.remove(p, 1) || b.removed(1) {
		t.Fatal("removal allowed with no checkpoint directory")
	}
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	b.Finished[0] = true
	if !b.remove(p, 1) {
		t.Fatal("removal failed")
	}
	var v = view{Status: "paused", Items: []itemView{{Link: 3, Bytes: 42, Size: 100, Title: "sample"}}}
	b.showStopped(&v, nil)
	if v.Removed != 1 || v.Link != 3 || len(v.Items) != 2 || v.Items[0].Bytes != 42 || v.Items[1].Link != 4 || !slices.Equal(v.Finished, []int{1}) {
		t.Fatal(v)
	}
	b.Removed = []bool{false}
	if p.save(b) != nil {
		t.Fatal("setup failed")
	}
	if _, err := p.load(); err == nil {
		t.Fatal("corrupt removed array accepted")
	}
}

func TestRemoveCleansOnlyOwnedSlotAndIndexes(t *testing.T) {
	base, b := parallelFixture(t)
	p, err := base.createBatch(b)
	if err != nil || p.prepareParts() != nil {
		t.Fatal("setup", err)
	}
	drop := []string{"02/b-123/part.m4s", "02/ready/media.mp4", "02.ids", "02.files.json", "02.extras.json",
		"02.files.json.tmp", "02.extras.json.tmp", "02.files.json.stale-123", "02.ids.stale-456"}
	keep := []string{"01/keep.part", "03.ids", "03.files.json", "03.extras.json", "02.notes", "02.ids.stale-text", "020.ids"}
	for _, name := range append(slices.Clone(drop), keep...) {
		path := filepath.Join(p.parts(), name)
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, []byte(name), 0600) != nil {
			t.Fatal("fixture", name)
		}
	}
	m := newBatchManager(base, t.Context(), func(view) {})
	m.restore()
	m.command(request{ID: b.ID, Action: "removeItem", Confirmed: true, Link: 2})
	for _, name := range drop {
		if _, err := os.Stat(filepath.Join(p.parts(), name)); !os.IsNotExist(err) {
			t.Error("removed item left", name, err)
		}
	}
	for _, name := range keep {
		if data, err := os.ReadFile(filepath.Join(p.parts(), name)); err != nil || string(data) != name {
			t.Error("unrelated file lost", name, err)
		}
	}
	// A crash between checkpointing the removal and releasing the file must be recoverable.
	if err := os.WriteFile(p.archive(1), []byte("late"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened := newBatchManager(base, t.Context(), func(view) {})
	if reopened.restore() != "" || reopened.jobs[b.ID].state.Paused != 3 {
		t.Fatal("wrong remaining task count")
	}
	if _, err := os.Stat(p.archive(1)); !os.IsNotExist(err) {
		t.Fatal("restart did not retry item cleanup")
	}
}

func TestRemovingOnlyItemRemovesEmptyBatchFolder(t *testing.T) {
	base, sample := parallelFixture(t)
	b := newTask(sample.URLs[:1])
	p, err := base.createBatch(b)
	if err != nil || p.prepareParts() != nil {
		t.Fatal("setup", err)
	}
	m := newBatchManager(base, t.Context(), func(view) {})
	m.restore()
	m.command(request{ID: b.ID, Action: "removeItem", Confirmed: true, Link: 1})
	for _, path := range []string{p.work, p.out(b)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("single removal left a directory", path, err)
		}
	}
	if err := p.finishBatch(b, true); err != nil {
		t.Fatal("repeating finished cleanup failed", err)
	}
}

func TestDownloadsStageBeforeCrossVolumePublish(t *testing.T) {
	p, sample := parallelFixture(t)
	b := newTask(sample.URLs[:1])
	b.Selection = []int{0}
	b.Root = "Z:\\Target"
	if filepath.VolumeName(p.work) == "Z:" {
		b.Root = "Y:\\Target"
	}
	if !slices.Contains(downloadArgs(p, b, 0), "home:"+p.readyDir(b, 0)) {
		t.Fatal("an interrupted cross-volume copy could leave truncated media in the output folder")
	}
	b.Selection = nil
	if !slices.Contains(downloadArgs(p, b, 0), "home:"+p.readyDir(b, 0)) {
		t.Fatal("legacy link downloads must also stage before crossing volumes")
	}
}

// 暂停期间移走了成品，移除最后一个排队项时也必须复核，不能直接宣布整批完成。
func TestRecheckWhenRemovingLastPending(t *testing.T) {
	base, seed := parallelFixture(t)
	b := newTask(seed.URLs[:2])
	b.Expanded, b.Concurrency, b.Selection, b.Finished[0] = true, 1, []int{0, 0}, true
	p, err := base.createBatch(b)
	if err != nil || p.prepareParts() != nil || fakeSave(p, b, 0) != nil {
		t.Fatal("setup", err)
	}
	var last view
	m := newBatchManager(base, t.Context(), func(v view) { last = v })
	defer m.shutdown()
	if m.restore() != "" || last.Completed != 1 || len(last.Items) != 1 {
		t.Fatal("unexpected restored batch")
	}
	if err := os.Rename(filepath.Join(p.out(b), "01 - sample.mp4"), filepath.Join(p.out(b), "other.mp4")); err != nil {
		t.Fatal(err)
	}
	m.command(request{Action: "removeItem", ID: b.ID, Confirmed: true, Link: 2})
	if last.Status != "failed" || last.Completed != 0 || last.Failed != 1 || len(last.Items) != 1 || last.Items[0].Link != 1 {
		t.Fatal("missing file incorrectly treated as complete", last.Status, last.Completed)
	}
}
