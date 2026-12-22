package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Exercise the real pipe framing in a child process: the host disappears
// while an open segment still needs its index and history receipt.
func TestSessionBrokenPipeFinalizesLive(t *testing.T) {
	root := os.Getenv("YQ_TEST_PIPE_ROOT")
	child := root != ""
	if !child {
		root = t.TempDir()
	}
	p := locations{root: filepath.Join(root, "output"), work: filepath.Join(root, "DSH-Go", stateDirectory, "active"), bin: os.Getenv("VB_BIN")}
	if p.bin == "" {
		t.Skip("requires bundled FFmpeg")
	}
	if child {
		var ended atomic.Bool
		var opened atomic.Int32
		http.DefaultTransport = liveFixtureTransport(liveFixtureFLV(t, p), &ended, &opened)
		session(p, 1, nil)
		// The engine pipe was closed on purpose. The Go test runner still
		// needs a working stream for its own end-of-process coverage report.
		os.Stdout = os.Stderr
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSessionBrokenPipeFinalizesLive$")
	cmd.Env = append(os.Environ(), "YQ_TEST_PIPE_ROOT="+root)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	send := func(req request) {
		t.Helper()
		data, err := json.Marshal(req)
		if err != nil || binary.Write(in, binary.LittleEndian, uint32(len(data))) != nil {
			t.Fatal("write request header", err)
		}
		if _, err := in.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	send(request{Action: "search", URLs: []string{biliLiveBase + "321"}, Concurrency: 1})
	for {
		var size uint32
		if err := binary.Read(out, binary.LittleEndian, &size); err != nil || size > maxFrame {
			t.Fatal("read response", err)
		}
		data := make([]byte, size)
		var v view
		if _, err := io.ReadFull(out, data); err != nil || json.Unmarshal(data, &v) != nil {
			t.Fatal("invalid response", err)
		}
		if v.Status == "catalog" && v.Phase == "results" {
			send(request{Action: "liveStart", ID: v.ID, Rooms: []liveOptions{{Link: 1, Quality: "best", Segment: 60}}})
		}
		if v.Status == "live" && v.Phase == "recording" && v.Bytes > 65536 {
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("engine shutdown: %v %s", err, diagnostics.String())
	}
	entries, err := p.history().read()
	if err != nil || len(entries) != 1 || entries[0].File.Hash == "" || entries[0].Mode != "live" {
		t.Fatalf("host disconnected before a segment was sealed: receipts=%d err=%v", len(entries), err)
	}
	e := entries[0]
	path := filepath.Join(e.Root, e.ID, e.File.Name)
	if err := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-i", path, "-map", "0:v", "-map", "0:a", "-f", "null", "-").Run(); err != nil {
		t.Fatal("incomplete last segment", err)
	}
}
