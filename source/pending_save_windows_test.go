package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func pendingFixture(t *testing.T) (locations, task, string, savedOutput) {
	t.Helper()
	p, seed := parallelFixture(t)
	job := newTask(seed.URLs[:1])
	job.Selection, job.Expanded = []int{0}, true
	p, err := p.createBoundBatch(&job)
	if err != nil || p.prepareParts() != nil {
		t.Fatal(err)
	}
	dir := p.readyDir(job, 0)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "media.mp4")
	if err := os.WriteFile(src, []byte("complete media"), 0600); err != nil {
		t.Fatal(err)
	}
	file := savedOutput{Name: "音频 & 视频 [最终].mp4", Height: 720, Codec: "H.264", Audio: "AAC"}
	file.Codec = codecLabel(file.Codec)
	return p, job, src, file
}

func TestResumeInterruptedSaveWithoutSource(t *testing.T) {
	for _, state := range []string{"offline", "moved", "conflict", "damaged", "wrong-link"} {
		t.Run(state, func(t *testing.T) {
			p, b, src, f := pendingFixture(t)
			dst := filepath.Join(p.out(b), f.Name)
			if state == "offline" {
				out := p.out(b)
				if os.Rename(out, out+"-offline") != nil {
					t.Fatal("detach")
				}
				if p.publishMedia(t.Context(), b, 0, src, f) == nil {
					t.Fatal("saved to unplugged target")
				}
				if os.Rename(out+"-offline", out) != nil {
					t.Fatal("restore")
				}
			} else {
				pending, err := p.beginSave(t.Context(), b, 0, src, f)
				if err != nil {
					t.Fatal(err)
				}
				switch state {
				case "moved":
					if os.Rename(src, dst) != nil {
						t.Fatal("move")
					}
				case "conflict":
					if os.WriteFile(dst, []byte("different data"), 0600) != nil {
						t.Fatal("conflict")
					}
				case "damaged":
					if os.WriteFile(src, []byte("different data"), 0600) != nil {
						t.Fatal("damage")
					}
				case "wrong-link":
					pending.Link = 2
					if saveBoundedJSON(p.pending(0), pending, maxOutputBytes) != nil {
						t.Fatal("pending")
					}
				}
			}
			job, err := p.load()
			if err != nil {
				t.Fatal(err)
			}
			attempts := 0
			ev := runBatchTest(t, p, job, func(_ context.Context, _ locations, _ task, _ int, v *view, _ func(view)) error {
				attempts++
				v.Message = "origin unavailable"
				return os.ErrPermission
			})
			success := state == "offline" || state == "moved"
			if attempts != 0 || ev.ok != success {
				t.Fatalf("fetches %d, ok %v: %s", attempts, ev.ok, ev.state.Message)
			}
			if !success {
				if _, err := os.Stat(src); err != nil {
					t.Fatal("lost original")
				}
				if data, err := os.ReadFile(dst); state == "conflict" && string(data) != "different data" || state != "conflict" && !os.IsNotExist(err) {
					t.Fatal("modified destination")
				}
				return
			}
			if data, _ := os.ReadFile(dst); string(data) != "complete media" {
				t.Fatal("payload")
			}
			files := p.verifiedMedia(job, 0)
			if len(files) != 1 || !validTrackDigest(files[0].Hash) || files[0].Audio != "AAC" {
				t.Fatal(files)
			}
			if err := p.recoverSave(t.Context(), job, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(p.pending(0)); !os.IsNotExist(err) {
				t.Fatal("stale pending")
			}
		})
	}
}

func TestPendingOwnershipAndCopyCancellation(t *testing.T) {
	p, b, src, f := pendingFixture(t)
	outside := filepath.Join(filepath.Dir(p.work), "other.mp4")
	if os.WriteFile(outside, []byte("user file"), 0600) != nil {
		t.Fatal("fixture")
	}
	if _, err := p.beginSave(t.Context(), b, 0, outside, f); err == nil {
		t.Fatal("accepted file outside item")
	}
	job, err := p.beginSave(t.Context(), b, 0, src, f)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dst := filepath.Join(p.out(b), f.Name)
	if err := p.copyAndCommit(ctx, b, src, dst, job); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatal("partial destination")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal("lost original")
	}
	if err := p.copyAndCommit(t.Context(), b, src, dst, job); err != nil {
		t.Fatal(err)
	}
	if err := p.recoverSave(t.Context(), b, 0); err != nil {
		t.Fatal(err)
	}
	if p.verifiedCount(b, 0) != 1 {
		t.Fatal("no receipt")
	}
}

func TestCopyAfterRestart(t *testing.T) {
	for _, scenario := range []string{"part", "complete", "replaced", "corrupt", "missing", "invalid-name"} {
		t.Run(scenario, func(t *testing.T) {
			p, b, src, file := pendingFixture(t)
			ctx := t.Context()
			s, err := p.beginSave(ctx, b, 0, src, file)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate loss of the process after the write, without unwinding the
			// publisher's cleanup. The source and both roots are still local.
			tmp, err := p.createCopy(b, &s)
			if err != nil {
				t.Fatal(err)
			}
			prefix := "complete"
			if scenario == "complete" {
				prefix = "complete media"
			}
			if _, err = tmp.WriteString(prefix); err != nil {
				t.Fatal(err)
			}
			if err = tmp.Close(); err != nil {
				t.Fatal(err)
			}
			path := tmp.Name()
			if s.Copy == nil {
				t.Fatal("no file identity recorded")
			}
			switch scenario {
			case "replaced", "missing":
				if err = os.Rename(path, path+".moved"); err != nil {
					t.Fatal(err)
				}
				if scenario == "replaced" {
					if err = os.WriteFile(path, []byte(prefix), 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "corrupt":
				prefix = "changed!"
				if err = os.WriteFile(path, []byte(prefix), 0600); err != nil {
					t.Fatal(err)
				}
			case "invalid-name":
				s.Copy.Name = "../outside.tmp"
				if err = saveBoundedJSON(p.pending(0), s, maxOutputBytes); err != nil {
					t.Fatal(err)
				}
			}
			b, err = p.load()
			if err != nil {
				t.Fatal(err)
			}
			b.Estimates = []sizeEstimate{{Bytes: 500, Merge: true}}
			if scenario == "part" || scenario == "complete" {
				want := uint64(s.File.Size) - uint64(len(prefix))
				plan := p.resumeSpace(b, func(dir string, _ bool) (volumeSpace, error) {
					if dir == p.parts() {
						return volumeSpace{"temp", 1}, nil
					}
					return volumeSpace{"dest", max(1, want)}, nil
				})
				if plan.OutputNeed != want || plan.TempNeed != 0 || plan.Block != "" {
					t.Errorf("budget %#v", plan)
				}
			}
			expected := map[string]string{"part": "copy-partial", "complete": "copy-ready", "missing": "staged",
				"replaced": "output-conflict", "corrupt": "output-conflict", "invalid-name": "output-conflict"}
			a := diagnosticTarget{selected: true, p: p, job: b}
			if got := a.progress(ctx, false); got != expected[scenario] {
				t.Errorf("copy diagnostic %s, want %s", got, expected[scenario])
			}
			err = p.recoverSave(ctx, b, 0)
			target := filepath.Join(p.out(b), file.Name)
			if scenario == "replaced" || scenario == "corrupt" || scenario == "invalid-name" {
				if !errors.Is(err, errOutputConflict) {
					t.Fatalf("accepted changed copy %v", err)
				}
				if data, _ := os.ReadFile(path); string(data) != prefix {
					t.Fatal("rewrote a changed temp file")
				}
				if _, e := os.Lstat(target); !os.IsNotExist(e) {
					t.Fatal("exposed invalid final file")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if data, _ := os.ReadFile(target); string(data) != "complete media" {
					t.Fatal("incorrect final output")
				}
				if _, e := os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("left an extra copy")
				}
				if err = p.recoverSave(ctx, b, 0); err != nil || p.verifiedCount(b, 0) != 1 {
					t.Fatal("not idempotent", err)
				}
			}
			if data, _ := os.ReadFile(src); string(data) != "complete media" {
				t.Fatal("lost validated source")
			}
		})
	}
}
