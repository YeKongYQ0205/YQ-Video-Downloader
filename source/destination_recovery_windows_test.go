package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestOfflineDestinationRetainsVerifiedProgress(t *testing.T) {
	p, seed := parallelFixture(t)
	b := newTask(seed.URLs[:1])
	b.Selection, b.Expanded = []int{0}, true
	d, err := p.createBatch(b)
	if err != nil || d.prepareParts() != nil || fakeSave(d, b, 0) != nil {
		t.Fatal("fixture", err)
	}
	b, err = d.load()
	if err != nil {
		t.Fatal(err)
	}
	b.Finished[0] = true
	b.Recorded = []bool{true}
	out := d.out(b)
	if err := os.Rename(out, out+"-offline"); err != nil {
		t.Fatal(err)
	}
	if count, changed := d.verifyFinished(&b); count != 0 || changed || !b.Finished[0] || !b.Recorded[0] || b.failure(0) != "" {
		t.Fatal("offline storage erased verification or reported a missing file")
	}
	if err := os.Rename(out+"-offline", out); err != nil {
		t.Fatal(err)
	}
	if n, changed := d.verifyFinished(&b); n != 1 || changed {
		t.Fatal("original folder no longer verifies", n)
	}
}

func TestReplacedDirectoryNeverReceivesResumedMedia(t *testing.T) {
	p, seed := parallelFixture(t)
	b := newTask(seed.URLs[:1])
	b.Selection, b.Expanded = []int{0}, true
	d, err := p.createBatch(b)
	if err != nil {
		t.Fatal(err)
	}
	b, err = d.load()
	if err != nil {
		t.Fatal(err)
	}
	out := d.out(b)
	if err := os.Rename(out, out+"-away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(out, 0755); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	ev := runBatchTest(t, d, b, func(_ context.Context, p locations, t task, i int, v *view, report func(view)) error {
		attempts++
		return fakeSave(p, t, i)
	})
	entries, err := os.ReadDir(filepath.Clean(out))
	if ev.ok || attempts != 0 || len(entries) != 0 || ev.state.Message == "" || err != nil {
		t.Fatal("wrote to replacement", attempts, len(entries), ev.state.Message, err)
	}
}

func TestStorageRecoveryDoesNotRefetchOrOccupySlot(t *testing.T) {
	p, b, src, f := pendingFixture(t)
	b.pool = newSlots(1)
	synctest.Test(t, func(t *testing.T) {
		b.controls = make(chan itemControl, 1)
		events := make(chan event, 32)
		count := 0
		start := time.Now()
		dir := p.out(b)
		go runDownloads(t.Context(), p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, _ func(view)) error {
			count++
			if err := os.Rename(dir, dir+"-removed"); err != nil {
				return err
			}
			return p.publishMedia(ctx, b, i, src, f)
		})
		waiting := false
		for ev := range events {
			if ev.state.Status == "reconnecting" && !waiting {
				synctest.Wait()
				if ev.state.Issue != "output-offline" || b.pool.used != 0 {
					t.Fatal("no storage wait", ev.state.Issue, b.pool.used)
				}
				waiting = true
				if err := os.Rename(dir+"-removed", dir); err != nil {
					t.Fatal(err)
				}
				b.controls <- itemControl{Wake: true}
			}
			if ev.end != nil {
				if !waiting || !ev.ok || count != 1 || time.Since(start) > time.Second {
					t.Fatalf("wait=%v ok=%v requests=%d %s", waiting, ev.ok, count, ev.state.Message)
				}
				break
			}
		}
	})
}

func TestStorageBusyIsBoundedAndPauseWins(t *testing.T) {
	for _, pause := range []bool{false, true} {
		p, b, _, _ := pendingFixture(t)
		synctest.Test(t, func(t *testing.T) {
			b.controls = make(chan itemControl, 3)
			events := make(chan event, 32)
			calls := 0
			go runDownloads(t.Context(), p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, _ func(view)) error {
				calls++
				return windows.ERROR_SHARING_VIOLATION
			})
			for ev := range events {
				if ev.state.Status == "reconnecting" && pause {
					b.controls <- itemControl{Link: 1, Pause: true}
					b.controls <- itemControl{Wake: true}
				}
				if ev.end != nil {
					if ev.ok || pause && (calls != 1 || !ev.end.Paused[0]) || !pause && (calls != 4 || ev.end.failure(0) != storageAdvice("output-busy")) {
						t.Fatalf("pause=%v calls=%d message=%s", pause, calls, ev.end.failure(0))
					}
					break
				}
			}
		})
	}
}

func TestStorageCauseAndCanonicalShare(t *testing.T) {
	for err, want := range map[error]string{
		windows.ERROR_DISK_QUOTA_EXCEEDED: "output-full", windows.ERROR_ACCESS_DENIED: "output-denied",
		windows.ERROR_SHARING_VIOLATION: "output-busy", windows.ERROR_BAD_NETPATH: "share-offline", windows.ERROR_NOT_READY: "output-offline",
	} {
		if got := storageReason(&os.PathError{Op: "write", Path: "private", Err: err}); got != want {
			t.Error(got, want)
		}
	}
	if normalizeFolder(`\\?\UNC\Server\Share\dir`) != normalizeFolder(`\\server\share\DIR`) {
		t.Fatal("UNC mismatch")
	}
}

func TestLiveStorageDoesNotCrossShowsOrOverwriteGap(t *testing.T) {
	p, b, _, _ := pendingFixture(t)
	s := liveCapture{job: b, paths: p, state: view{Folder: p.out(b)}, updates: make(chan view, 8), opened: time.Now()}
	folder := s.state.Folder
	if err := os.Rename(folder, folder+"-away"); err != nil {
		t.Fatal(err)
	}
	if !transientStorage(s.storageStatus()) {
		t.Fatal("did not detect device removal")
	}
	if os.Mkdir(folder, 0755) != nil {
		t.Fatal("fixture")
	}
	if s.storageStatus() != "destination-changed" || s.resumeStorage(t.Context()) {
		t.Fatal("accepted replacement")
	}
	if os.Rename(folder, folder+"-other") != nil || os.Rename(folder+"-away", folder) != nil {
		t.Fatal("restore")
	}
	if os.WriteFile(s.partPath(1), []byte("truncated"), 0600) != nil {
		t.Fatal("part")
	}
	s.paths.bin = t.TempDir()
	if !s.resumeStorage(t.Context()) || s.parts != 1 || s.state.Completed != 0 || s.warning == "" {
		t.Fatal("failed to reserve next segment", s.parts, s.state.Completed, s.warning)
	}
	if data, _ := os.ReadFile(s.partPath(1)); string(data) != "truncated" {
		t.Fatal("overwrote incomplete segment")
	}
	s.until = time.Now().Add(-time.Second)
	if s.resumeStorage(t.Context()) {
		t.Fatal("recording restarted after stop deadline")
	}
}

func TestBusyReceiptIsUnverifiedNotMissing(t *testing.T) {
	p, b, src, f := pendingFixture(t)
	if err := p.publishMedia(t.Context(), b, 0, src, f); err != nil {
		t.Fatal(err)
	}
	b.Finished[0] = true
	b.Recorded = []bool{true}
	locked, _ := windows.UTF16PtrFromString(p.receipt(0))
	h, e := windows.CreateFile(locked, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		t.Fatal(e)
	}
	n, changed := p.verifyFinished(&b)
	var got view
	m := newBatchManager(p, t.Context(), func(s view) { got = s })
	m.stopped(&batchJob{savedBatch: savedBatch{p, b}, state: view{Status: "paused"}}, "")
	windows.CloseHandle(h)
	if got.Issue != "output-busy" || got.Status == "done" || got.Message == "" {
		t.Errorf("busy receipt status: %s/%s", got.Issue, got.Status)
	}
	if n != 0 || changed || !b.Recorded[0] || !b.Finished[0] || b.failure(0) != "" {
		t.Fatal("locked receipt lost completion")
	}
	if n, changed = p.verifyFinished(&b); changed || n != 1 {
		t.Fatal("did not revalidate after release")
	}
}

func TestPendingSaveRechecksActualRemainingBytes(t *testing.T) {
	p, b, src, f := pendingFixture(t)
	b.Estimates = []sizeEstimate{{Bytes: 5000, Merge: true}}
	saved, err := p.beginSave(t.Context(), b, 0, src, f)
	if err != nil {
		t.Fatal(err)
	}
	probe := func(path string, _ bool) (volumeSpace, error) {
		if path == p.parts() {
			return volumeSpace{"temp", 1}, nil
		}
		return volumeSpace{"media", uint64(saved.File.Size)}, nil
	}
	plan := p.resumeSpace(b, probe)
	if plan.Block != "" || plan.TempNeed != 0 || plan.OutputNeed != uint64(saved.File.Size) || plan.SharedNeed != 0 {
		t.Fatalf("reallocated existing staged file %#v", plan)
	}
	if err = os.Rename(src, filepath.Join(p.out(b), f.Name)); err != nil {
		t.Fatal(err)
	}
	plan = p.resumeSpace(b, probe)
	if plan.Block != "" || plan.TempNeed != 0 || plan.OutputNeed != 0 || plan.Unknown != 0 {
		t.Fatalf("reallocated published file %#v", plan)
	}
	if b.Estimates[0].Bytes != 5000 || b.Finished[0] {
		t.Fatal("space check changed job")
	}
}

func TestInterruptedCopyReusesSourceAndKeepsOnlyOneResult(t *testing.T) {
	p, b, src, f := pendingFixture(t)
	data := make([]byte, 2<<20)
	if os.WriteFile(src, data, 0600) != nil {
		t.Fatal("write source")
	}
	job, e := p.beginSave(t.Context(), b, 0, src, f)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dst := filepath.Join(p.out(b), f.Name)
	interrupted := interruptCopy{ctx, p.out(b), cancel}
	if e = p.copyAndCommit(interrupted, b, src, dst, job); e == nil || ctx.Err() == nil {
		t.Fatal("did not interrupt a real copy")
	}
	if _, e = os.Stat(dst); !os.IsNotExist(e) {
		t.Fatal("reported a partial as final")
	}
	if n, e := os.ReadDir(p.out(b)); e != nil || len(n) != 0 {
		t.Fatal("stale temporary destination")
	}
	b, e = p.load()
	if e != nil {
		t.Fatal(e)
	}
	for range 2 {
		ev := runBatchTest(t, p, b, func(_ context.Context, _ locations, _ task, _ int, _ *view, _ func(view)) error {
			t.Error("source was fetched again")
			return os.ErrNotExist
		})
		if !ev.ok {
			t.Fatal(ev.state.Message)
		}
		b = *ev.end
		if e = p.history().remember(b); e != nil {
			t.Fatal(e)
		}
	}
	entries, e := p.history().read()
	if e != nil || len(entries) != 1 || entries[0].File.Hash != job.File.Hash {
		t.Fatal("history duplication or missing receipt", len(entries), e)
	}
}
