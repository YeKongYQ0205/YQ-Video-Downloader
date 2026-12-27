package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func directFixture(t *testing.T, url string, size int) (locations, task) {
	t.Helper()
	p, _ := parallelFixture(t)
	c := videoCatalog{id: "file", rows: []candidate{{target: videoTarget{url: url}, item: itemView{Status: "resolved", Size: int64(size), Format: "MP4", Title: "直链样本", direct: true}}}}
	b, ok := c.selection(request{ID: c.id, Selected: []int{1}})
	if !ok || b.directName(0) != "clip.mp4" {
		t.Fatal("direct catalog selection")
	}
	b.Concurrency = 5
	dir, err := p.createBoundBatch(&b)
	if err != nil || dir.prepareParts() != nil {
		t.Fatal("setup", err)
	}
	job, err := dir.load()
	if err != nil || job.directName(0) == "" {
		t.Fatal("lost direct evidence", err)
	}
	return dir, job
}
func TestDirectRequiresConfirmedStandaloneAndNoFormatChanges(t *testing.T) {
	_, b := directFixture(t, "https://example.org/clip.mp4", 12345)
	for _, change := range []func(*task){
		func(b *task) { b.Direct = nil },
		func(b *task) { b.Selection = []int{1} },
		func(b *task) { b.Mode = "audio" },
		func(b *task) { b.FormatIDs = []string{"123+abc"} },
		func(b *task) { b.URLs = []string{"https://example.org/video.m3u8"} },
		func(b *task) { b.URLs = []string{"https://example.org/../x%5cclip.mp4"} },
		func(b *task) { b.Estimates = []sizeEstimate{{Estimated: true, Bytes: 123}} },
	} {
		cp := b
		change(&cp)
		if cp.directName(0) != "" {
			t.Fatal("unsafe direct choice")
		}
	}
}

func TestDirectResumeVerifiedOffsetAndBody(t *testing.T) {
	raw := bytes.Repeat([]byte("0123456789"), 102400)
	for _, scenario := range []string{"ok", "ignored", "changed", "bad-offset", "tampered", "limited"} {
		t.Run(scenario, func(t *testing.T) {
			var requests atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("ETag", `"fixture-secret"`)
				if n == 1 {
					w.Header().Set("Content-Length", fmt.Sprint(len(raw)))
					w.Write(raw[:65536])
					return
				}
				if n == 2 && r.Header.Get("Range") != "bytes=65536-" {
					t.Errorf("missed offset: %s", r.Header.Get("Range"))
				}
				switch scenario {
				case "ignored":
					r.Header.Del("Range")
				case "bad-offset":
					r.Header.Set("Range", "bytes=100-")
				case "changed":
					w.Header().Set("ETag", `"second"`)
				case "limited":
					w.WriteHeader(429)
					return
				}
				http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(raw))
			}))
			defer s.Close()
			dir, b := directFixture(t, s.URL+"/clip.mp4?private=demo", len(raw))
			get := func() (string, error) { return dir.receiveDirect(t.Context(), b, 0, func(int64) {}) }
			if _, err := get(); !errors.Is(err, errDisconnected) {
				t.Fatal("cut transfer", err)
			}
			part, journal := dir.directParts(b, 0)
			proof, e := os.ReadFile(journal)
			if e != nil || bytes.Contains(proof, []byte("fixture-secret")) || bytes.Contains(proof, []byte("private=")) {
				t.Fatal("unsafe checkpoint", e)
			}
			if scenario == "tampered" {
				if e = os.WriteFile(part, bytes.Repeat([]byte("a"), 65536), 0600); e != nil {
					t.Fatal(e)
				}
			}
			a := diagnosticTarget{selected: true, p: dir, job: b}
			want := "fragments"
			if scenario == "tampered" {
				want = "fragment-conflict"
			}
			if got := a.progress(t.Context(), false); got != want {
				t.Errorf("checkpoint check got %s, expected %s", got, want)
			}
			file, err := get()
			if scenario == "ignored" {
				if !errors.Is(err, errNoRange) {
					t.Fatal("silent full restart", err)
				}
				if st, e := os.Stat(part); e != nil || st.Size() != 65536 {
					t.Fatal("old partial lost")
				}
				file, err = get()
			}
			switch scenario {
			case "ok", "ignored":
				data, e := os.ReadFile(file)
				if err != nil || e != nil || !bytes.Equal(data, raw) {
					t.Fatal(err, e, "wrong bytes")
				}
				before := requests.Load()
				if again, e := get(); e != nil || again != file || requests.Load() != before {
					t.Fatal("full stage refetched")
				}
			case "tampered":
				if err == nil || requests.Load() != 1 {
					t.Fatal("unsafe partial resumed")
				}
			case "limited":
				if !errors.Is(err, issueLimited) {
					t.Fatal("rate limit not propagated", err)
				}
			default:
				if !errors.Is(err, errDirectChanged) {
					t.Fatal("mixed resources", err)
				}
			}
		})
	}
}

func TestDirectEngineMeterAndReceipt(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("requires bundled tools")
	}
	file := filepath.Join(t.TempDir(), "clip.mp4")
	if err := exec.Command(filepath.Join(bin, "ffmpeg.exe"), "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=12:duration=2", "-c:v", "mpeg4", file).Run(); err != nil {
		t.Fatal(err)
	}
	data, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	var gets atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("ETag", `"proof"`)
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	dir, b := directFixture(t, s.URL+"/clip.mp4", len(data))
	dir.bin = bin
	b.pool = newSlots(5)
	b.pool.setPolicy(5, 1, "balanced")
	ctx, stop := context.WithTimeout(t.Context(), 12*time.Second)
	defer stop()
	ready := make(chan event, 32)
	go runDownloads(ctx, dir, b, ready, attempt)
	time.Sleep(150 * time.Millisecond)
	b.pool.setPolicy(5, 128, "eco")
	time.Sleep(200 * time.Millisecond)
	b.pool.setPolicy(5, 0, "performance")
	for ev := range ready {
		if ev.end != nil {
			saved, e := os.ReadFile(filepath.Join(dir.out(b), "clip.mp4"))
			if !ev.ok || e != nil || !bytes.Equal(saved, data) || gets.Load() != 1 || b.pool.bandwidth.transferred.Load() != int64(len(data)) || strings.Contains(ev.state.Message, "http") {
				t.Fatal(ev.state.Message, ev.end.Failures, e, gets.Load())
			}
			break
		}
	}
}

func TestDirectDiagnosticSignals(t *testing.T) {
	for err, want := range map[error]string{errDirectChanged: "source-changed", errNoRange: "resume-unsupported", errDirectPart: "fragment-conflict"} {
		if got := failureCode(err.Error()); got != want {
			t.Errorf("%v: %s", err, got)
		}
		if err != errDirectPart {
			a := diagnosticTarget{selected: true, issue: want}
			if got := a.run(t.Context(), request{Mode: "network"}).Issue; got != want {
				t.Errorf("network: %s", got)
			}
		}
	}
	for _, tag := range []string{`W/"weak"`, `"a","b"`, `"two words"`, "\"\t\""} {
		h := http.Header{}
		h.Set("ETag", tag)
		if directValidator(h) != "" {
			t.Error("accepted unreliable ETag")
		}
	}
}
