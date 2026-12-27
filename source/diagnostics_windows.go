package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/windows"
)

// The checks take an immutable snapshot on the command loop. The only
// response fields are an internal correlation number and two fixed codes.
type diagnosticTarget struct {
	p                        locations
	job                      task
	pool                     *transferSlots
	root                     string
	i                        int
	issue, status            string
	selected, active, parked bool
}

func (m *batchManager) diagnosticTarget(r request, root string) diagnosticTarget {
	a := diagnosticTarget{p: m.base, root: root, pool: m.pool, i: r.Link - 1}
	if r.Mode == "queue" {
		// Waiting for a drive or the network returns the slot, but there
		// is still a running batch. Capture this on the command loop.
		for _, batch := range m.jobs {
			if batch.cancel != nil && batch.stop == "" && batch.state.Status == "reconnecting" {
				a.parked = true
				break
			}
		}
	}
	b := m.jobs[r.ID]
	if b == nil || a.i < 0 || a.i >= len(b.task.URLs) {
		return a
	}
	a.selected, a.active = true, b.cancel != nil
	a.job, a.p, a.root = b.task, b.paths, b.paths.taskRoot(b.task)
	a.job.Finished = slices.Clone(b.task.Finished)
	a.job.Removed = slices.Clone(b.task.Removed)
	a.job.Paused = slices.Clone(b.task.Paused)
	if b.state.Link == r.Link || len(b.task.URLs) == 1 {
		a.status, a.issue = b.state.Status, b.state.Issue
	}
	for _, row := range b.state.knownItems() {
		if row.Link == r.Link {
			a.status, a.issue = row.Status, row.Issue
			if a.issue == "" {
				a.issue = failureCode(row.Message)
			}
			break
		}
	}
	if a.issue == "" {
		a.issue = failureCode(b.task.failure(a.i))
	}
	return a
}

func diagnosticPhase(mode string) bool {
	switch mode {
	case "engine", "storage", "network", "media", "queue", "progress":
		return true
	}
	return false
}

func (a diagnosticTarget) run(ctx context.Context, r request) view {
	v := view{Status: "diagnostic", Ticket: r.Ticket}
	if !diagnosticPhase(r.Mode) {
		v.Issue = "not-checked"
		return v
	}
	v.Phase = r.Mode
	if r.ID != "" && !a.selected {
		v.Issue = "task-ended"
		return v
	}
	switch r.Mode {
	case "engine":
		v.Reply = "2.2.0"
		v.Issue = "engine-ok"
	case "network":
		switch a.issue {
		case "login", "denied", "limited", "missing", "network", "timeout", "server", "later", "protected", "format-changed", "source-changed", "resume-unsupported":
			v.Issue = a.issue
		default:
			v.Issue = "no-request"
			if a.status == "downloading" && a.issue == "" {
				v.Issue = "receiving"
			}
		}
	case "storage":
		v.Issue = a.storage()
	case "media", "progress":
		v.Issue = a.progress(ctx, r.Mode == "media")
	case "queue":
		v.Issue = a.pool.queueSignal()
		if a.parked && v.Issue == "queue-idle" {
			v.Issue = "queue-waiting"
		}
	}
	return v
}

func (p *transferSlots) queueSignal() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.used == 0 && len(p.queue) == 0 {
		return "queue-idle"
	}
	if p.policy.reason != "" {
		return p.policy.reason
	}
	for _, v := range p.policy.volumes {
		if v.limited {
			return "slow-storage"
		}
	}
	if p.policy.mode == "eco" && len(p.queue) > 0 && p.used < p.limit {
		return "eco-limit"
	}
	p.bandwidth.mu.Lock()
	rate := p.bandwidth.rate
	p.bandwidth.mu.Unlock()
	if rate > 0 {
		return "rate-limited"
	}
	if len(p.queue) > 0 {
		return "queue-full"
	}
	return "queue-active"
}

// Open the directory with the right to create a file, without actually
// creating one. An absent built-in default is checked at its parent.
func writeAccess(path string, allowParent bool) error {
	for {
		name, err := windows.UTF16PtrFromString(extendedName(path))
		if err != nil {
			return err
		}
		h, err := windows.CreateFile(name, windows.FILE_WRITE_DATA, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err == nil {
			windows.CloseHandle(h)
			return nil
		}
		if !allowParent || !os.IsNotExist(err) || path == filepath.Dir(path) {
			return err
		}
		path = filepath.Dir(path)
	}
}

func (a diagnosticTarget) storage() string {
	p, b, dir := a.p, a.job, a.root
	if a.selected {
		if b.Destination != "" {
			if e := p.checkDestination(b); e != nil {
				return storageReason(e)
			}
			dir = p.out(b)
		} else if b.ParentIdentity != "" {
			if id, e := folderIdentity(dir); e != nil {
				return storageReason(e)
			} else if id != b.ParentIdentity {
				return "destination-changed"
			}
		}
	} else {
		b.Root = dir
	}
	if !p.safeRoot(dir) || storagePath(dir) != nil {
		return "output-unknown"
	}
	if e := writeAccess(dir, dir == p.root); e != nil {
		return storageReason(e)
	}
	if p.checkWork() != nil || writeAccess(p.parts(), true) != nil {
		return "temp-denied"
	}
	plan := p.resumeSpace(b, readSpace)
	if plan.Block != "" {
		if code := failureCode(plan.Block); code != "unknown" {
			return code
		}
		return "output-unknown"
	}
	if plan.fileWarning != "" {
		return "size-warning"
	}
	if plan.Unknown > 0 {
		return "size-unknown"
	}
	return "storage-ok"
}

func (a diagnosticTarget) progress(ctx context.Context, media bool) string {
	if !a.selected {
		return "no-selection"
	}
	p, t, i := a.p, a.job, a.i
	if p.ownedParts(t.ID) != nil {
		return "progress-write"
	}
	if !media {
		s, e := p.readPendingSave(t, i)
		if e == nil {
			src, err := p.pendingSource(t, i, s.Source)
			if err != nil {
				return "output-conflict"
			}
			// A cross-volume save can leave the entire source in place
			// until the receipt is durable. Inspect the final name first.
			if err = p.checkDestination(t); err != nil {
				return storageReason(err)
			}
			if actual, e := outputInfo(p.out(t), s.File.Name); e == nil {
				if actual.Size == s.File.Size {
					if sum, e := mediaDigest(ctx, p.out(t), actual); e == nil && sum == s.File.Hash {
						return "receipt-pending"
					}
				}
				return "output-conflict"
			} else if !os.IsNotExist(e) {
				return "output-conflict"
			}
			before, err := regularFileInfo(filepath.Dir(src), filepath.Base(src))
			if err == nil && before.Size == s.File.Size {
				if sum, e := regularDigest(ctx, filepath.Dir(src), before); e == nil && sum == s.File.Hash {
					if s.Copy != nil && (!a.active || a.status == "paused" || a.status == "failed" || a.status == "reconnecting") {
						return p.copyStatus(ctx, t, s, src)
					}
					return "staged"
				}
			}
			return "output-conflict"
		}
		if !os.IsNotExist(e) {
			return "output-conflict"
		}
	}
	if e := p.checkDestination(t); e != nil {
		return storageReason(e)
	}
	if t.album(i) || t.Mode == "extras" {
		if media {
			return "no-media"
		}
		if p.completeCount(t, i) > 0 {
			return "verified"
		}
		return "partial"
	}
	files := p.verifiedMedia(t, i)
	if len(files) == 0 {
		if _, err := os.Stat(p.receipt(i)); err == nil {
			return "output-conflict"
		}
		if media {
			return "no-media"
		}
		if name := t.directName(i); name != "" && (!a.active || a.status == "paused" || a.status == "failed" || a.status == "waiting") {
			part, proof := p.directParts(t, i)
			dir := p.readyDir(t, i)
			record := t.newDirectProof(i)
			if storagePath(dir) != nil {
				return "fragment-conflict"
			}
			ready, err := directPrefix(ctx, part, filepath.Join(dir, name), proof, &record, sha256.New(), t.Estimates[i].Bytes)
			if err != nil {
				return "fragment-conflict"
			}
			if ready || record.Written == t.Estimates[i].Bytes {
				return "transfer-complete"
			}
			if record.Written > 0 {
				return "fragments"
			}
		}
		if partialCredits(p.parts(), len(t.URLs))[i] > 0 {
			return "fragments"
		}
		return "no-progress"
	}
	if len(files) != 1 {
		return "multiple-files"
	}
	f := files[0]
	dir := p.mediaDir(t, i, f)
	if !media {
		if f.Hash != "" {
			sum, err := mediaDigest(ctx, dir, f)
			if err != nil || sum != f.Hash {
				return "output-conflict"
			}
		}
		if f.Staged {
			return "needs-mux"
		}
		if p.completeCount(t, i) == 0 {
			return "partial"
		}
		if f.Hash == "" {
			return "attributes-only"
		}
		return "verified"
	}
	path := filepath.Join(dir, f.Name)
	sample := sampleMedia(ctx, p, path, mediaDemuxer(path))
	height, _, audio := sample.tracks()
	if height == 0 && !audio {
		return "media-invalid"
	}
	if height == 0 {
		if t.Mode != "audio" && videoFile(filepath.Ext(path)) {
			return "media-invalid"
		}
		return "audio-ok"
	}
	if !audio {
		return "video-silent"
	}
	if t.expectedCodec(i) != "" && f.Codec != "" && t.expectedCodec(i) != f.Codec {
		return "format-changed"
	}
	if p.completeCount(t, i) == 0 {
		return "partial"
	}
	return "media-ok"
}

type diagnosticCheck struct {
	ticket int
	cancel context.CancelFunc
}
type diagnosticReply struct {
	owner  *diagnosticCheck
	result view
}
type diagnosticRunner struct {
	done   chan diagnosticReply
	slots  map[string]chan struct{}
	checks map[string]*diagnosticCheck
}

func newDiagnosticRunner() *diagnosticRunner {
	return &diagnosticRunner{make(chan diagnosticReply, 16), make(map[string]chan struct{}), make(map[string]*diagnosticCheck)}
}
func (d *diagnosticRunner) stop() { d.cancel(0) }
func (d *diagnosticRunner) cancel(ticket int) {
	for key, w := range d.checks {
		if ticket == 0 || w.ticket == ticket {
			w.cancel()
			delete(d.checks, key)
		}
	}
}
func (d *diagnosticRunner) start(parent context.Context, r request, run func(context.Context, request) view) {
	if r.Ticket <= 0 || !diagnosticPhase(r.Mode) {
		return
	}
	if old := d.checks[r.Mode]; old != nil {
		old.cancel()
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	current := &diagnosticCheck{ticket: r.Ticket, cancel: cancel}
	d.checks[r.Mode] = current
	// Limit long-running calls per check. A disconnected share must not
	// consume the slots needed for the engine handshake or other checks.
	slots := d.slots[r.Mode]
	if slots == nil {
		slots = make(chan struct{}, 2)
		d.slots[r.Mode] = slots
	}
	go func() {
		result := view{Ticket: r.Ticket, Status: "diagnostic", Phase: r.Mode, Issue: "check-timeout"}
		select {
		case slots <- struct{}{}:
			// An OS call can outlive its deadline. Retain its slot until
			// it really exits and discard any later reply.
			replies := make(chan view, 1)
			go func() {
				defer func() { <-slots }()
				if ctx.Err() == nil {
					replies <- run(ctx, r)
				}
			}()
			select {
			case v := <-replies:
				if ctx.Err() == nil {
					result = v
				}
			case <-ctx.Done():
			}
		default:
			result.Issue = "check-busy"
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		select {
		case d.done <- diagnosticReply{current, result}:
		case <-parent.Done():
		}
	}()
}
func (d *diagnosticRunner) receive(reply diagnosticReply) (view, bool) {
	if d.checks[reply.result.Phase] != reply.owner {
		return view{}, false
	}
	reply.owner.cancel()
	delete(d.checks, reply.result.Phase)
	return reply.result, true
}
