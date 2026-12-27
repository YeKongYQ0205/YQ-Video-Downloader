package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDiagnosticPrivacyAndStorageProof(t *testing.T) {
	p, job, src, file := pendingFixture(t)
	m := newBatchManager(p, t.Context(), func(view) {})
	state := view{ID: job.ID, Title: "敏感标题", Folder: p.out(job), Status: "failed", Message: "Bearer secret https://private.invalid?token=secret", Items: []itemView{{Link: 1, Issue: "login", Status: "failed"}}}
	m.jobs[job.ID] = &batchJob{savedBatch: savedBatch{p, job}, state: state}
	req := request{Action: "diagnose", ID: job.ID, Link: 1, Ticket: 87, Mode: "network"}
	a := m.diagnosticTarget(req, p.root)
	result := a.run(t.Context(), req)
	data, _ := json.Marshal(result)
	if result.Issue != "login" || result.Phase != "network" || result.Ticket != 87 || result.Status != "diagnostic" ||
		strings.Contains(string(data), job.ID) || strings.Contains(string(data), "private") || strings.Contains(string(data), "敏感") || strings.Contains(string(data), "secret") || strings.Contains(string(data), "Downloads") {
		t.Fatal("unsafe result", string(data))
	}
	req.Mode = "progress"
	if code := a.run(t.Context(), req).Issue; code != "no-progress" {
		t.Error(code)
	}
	if _, err := p.beginSave(t.Context(), job, 0, src, file); err != nil {
		t.Fatal(err)
	}
	if code := a.run(t.Context(), req).Issue; code != "staged" {
		t.Error(code)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("diagnostic wrote to target", err)
	}
	if err := os.WriteFile(src, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := a.run(t.Context(), req).Issue; code != "output-conflict" {
		t.Error(code)
	}
	req.Mode = "storage"
	if code := a.run(t.Context(), req).Issue; code != "storage-ok" && code != "size-unknown" {
		t.Error(code)
	}
	if os.Rename(p.out(job), p.out(job)+"-gone") != nil {
		t.Fatal("offline")
	}
	if code := a.run(t.Context(), req).Issue; code != "output-offline" {
		t.Error(code)
	}
	req.Mode = "network"
	req.ID = ""
	if code := m.diagnosticTarget(req, p.root).run(t.Context(), req).Issue; code != "no-request" {
		t.Error(code)
	}
}

func TestDiagnosticCancelAndLateProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDiagnosticRunner()
		defer d.stop()
		start := func(ticket int) {
			req := request{Action: "diagnose", Ticket: ticket, Mode: "storage"}
			d.start(t.Context(), req, func(ctx context.Context, r request) view {
				if ticket == 1 {
					<-ctx.Done()
				}
				return view{Status: "diagnostic", Ticket: ticket, Phase: r.Mode, Issue: "storage-ok"}
			})
		}
		start(1)
		synctest.Wait()
		d.cancel(1)
		start(2)
		synctest.Wait()
		received := 0
		for len(d.done) > 0 {
			if v, ok := d.receive(<-d.done); ok {
				if v.Ticket != 2 {
					t.Fatal("late check")
				}
				received++
			}
		}
		if received != 1 {
			t.Fatal("new check lost", received)
		}
		d.start(t.Context(), request{Ticket: 3, Mode: "media"}, func(ctx context.Context, r request) view {
			<-ctx.Done()
			return view{Phase: r.Mode, Ticket: r.Ticket, Issue: "bad"}
		})
		time.Sleep(15 * time.Second)
		synctest.Wait()
		if v, ok := d.receive(<-d.done); !ok || v.Issue != "check-timeout" {
			t.Fatal("timeout", v.Issue)
		}
	})
}

func TestDiagnosticParkedQueue(t *testing.T) {
	m := newBatchManager(locations{}, t.Context(), func(view) {})
	b := &batchJob{state: view{Status: "reconnecting"}, cancel: func() {}}
	m.jobs["parked"] = b
	q := request{Action: "diagnose", Mode: "queue"}
	check := func(want string) {
		t.Helper()
		if got := m.diagnosticTarget(q, "").run(t.Context(), q).Issue; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check("queue-waiting")
	b.stop = "pause"
	check("queue-idle")
	b.stop, b.cancel = "", nil
	check("queue-idle")
}

func TestDiagnosticUnresponsiveStorage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDiagnosticRunner()
		defer d.stop()
		release := make(chan struct{})
		defer close(release)
		started := make(chan struct{}, 12)
		probe := func(ctx context.Context, r request) view {
			started <- struct{}{}
			// A blocked network filesystem call may ignore cancellation.
			<-release
			return view{Phase: r.Mode, Ticket: r.Ticket, Issue: "storage-ok"}
		}
		start := func(i int) { d.start(t.Context(), request{Mode: "storage", Ticket: i}, probe) }
		start(1)
		synctest.Wait()
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if len(d.done) == 0 {
			t.Error("deadline waited for the filesystem")
		} else if v, ok := d.receive(<-d.done); !ok || v.Issue != "check-timeout" {
			t.Error("expected timeout", v.Issue)
		}
		for i := 2; i <= 10; i++ {
			start(i)
			synctest.Wait()
		}
		d.start(t.Context(), request{Mode: "engine", Ticket: 11}, func(ctx context.Context, r request) view {
			return view{Phase: r.Mode, Ticket: r.Ticket, Issue: "engine-ok"}
		})
		synctest.Wait()
		var engine, limited bool
		for len(d.done) > 0 {
			if v, ok := d.receive(<-d.done); ok {
				engine = engine || v.Ticket == 11 && v.Issue == "engine-ok"
				limited = limited || v.Ticket == 10 && v.Issue == "check-busy"
			}
		}
		if !engine || !limited || len(started) > 2 {
			t.Errorf("engine %v, storage limited %v, stalled probes %d", engine, limited, len(started))
		}
	})
}
