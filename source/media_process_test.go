//go:build windows

package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Exercise the actual frozen executable, its progress callbacks and the
// engine's shared budget. Measure from the server's first body write so
// process unpacking time cannot pass as throttling.
func TestExternalMediaRebalancesWhileRunning(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for external bandwidth checks")
	}
	t.Setenv("NO_PROXY", "*")
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	payload := bytes.Repeat([]byte("yq-video"), 32768)
	started := make(chan time.Time, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		if r.Method == "GET" {
			select {
			case started <- time.Now():
			default:
			}
		}
		http.ServeContent(w, r, "sample.mp4", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	dir := t.TempDir()
	output := filepath.Join(dir, "media.mp4")
	var budget mediaBudget
	budget.configure(1024)
	cmd := downloader(locations{bin: bin}, []string{"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-part", "--no-mtime", "--batch-file", "-", "--progress-delta", "0.5", "-o", output})
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(server.URL + "/sample.mp4\n")
	closeMeter, err := meterDownloader(ctx, cmd, &budget)
	if err != nil {
		t.Fatal(err)
	}
	defer closeMeter()
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("no request: %v", err)
	case <-ctx.Done():
		t.Fatal("timeout")
	}
	select {
	case err := <-done:
		t.Fatalf("ignored 1 KiB/s cap: %v", err)
	case <-time.After(700 * time.Millisecond):
	}
	budget.configure(256 << 10)
	start := time.Now()
	select {
	case err := <-done:
		elapsed := time.Since(start)
		if err != nil || elapsed < 850*time.Millisecond || elapsed > 8*time.Second {
			t.Fatalf("after rate increase: %v %v", elapsed, err)
		}
		t.Logf("256 KiB, 1 → 256 KiB/s, finished in %v after change", elapsed)
	case <-time.After(10 * time.Second):
		cancel()
		<-done
		t.Fatal("running extractor did not respond to limit increase")
	}
	got, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatal("wrong media bytes", err)
	}
}

// A single aggregate limit must also cover concurrently fetched HLS fragments.
func TestExternalMediaMetersParallelHLSFragments(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for HLS checks")
	}
	t.Setenv("NO_PROXY", "*")
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	dir := t.TempDir()
	sample := filepath.Join(dir, "one.ts")
	generate := exec.CommandContext(ctx, filepath.Join(bin, "ffmpeg.exe"), "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=480x270:rate=24:duration=1", "-c:v", "libopenh264", "-b:v", "700k", "-f", "mpegts", sample)
	generate.Dir = dir
	generate.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := generate.Run(); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(sample)
	if err != nil || len(payload) < 8192 {
		t.Fatal("invalid generated fixture", err)
	}
	started := make(chan time.Time, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/video.m3u8" {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:1.0,\n1.ts\n#EXTINF:1.0,\n2.ts\n#EXTINF:1.0,\n3.ts\n#EXTINF:1.0,\n4.ts\n#EXT-X-ENDLIST\n"))
			return
		}
		if !strings.HasSuffix(r.URL.Path, ".ts") {
			http.NotFound(w, r)
			return
		}
		if r.Method == "GET" {
			select {
			case started <- time.Now():
			default:
			}
		}
		w.Header().Set("Content-Type", "video/mp2t")
		http.ServeContent(w, r, "one.ts", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	var budget mediaBudget
	budget.configure(2 * int64(len(payload)))
	output := filepath.Join(dir, "hls.ts")
	cmd := downloader(locations{bin: bin}, []string{"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--hls-use-mpegts", "--fixup", "never", "--no-mtime", "--batch-file", "-", "--concurrent-fragments", "3", "--progress-delta", "0.5", "-o", output})
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(server.URL + "/video.m3u8\n")
	closeMeter, err := meterDownloader(ctx, cmd, &budget)
	if err != nil {
		t.Fatal(err)
	}
	defer closeMeter()
	if err = cmd.Run(); err != nil {
		t.Fatal("HLS download failed", err)
	}
	var elapsed time.Duration
	select {
	case when := <-started:
		elapsed = time.Since(when)
	default:
		t.Fatal("did not ask for HLS segments")
	}
	if elapsed < 1750*time.Millisecond || elapsed > 9*time.Second {
		t.Fatalf("unexpected HLS pacing %v", elapsed)
	}
	data, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(data, bytes.Repeat(payload, 4)) {
		t.Fatal("incorrect merged fragment sequence", err, len(data), len(payload)*4)
	}
	t.Logf("4 fragments, 3 parallel connections, %d KiB/s cap, took %v", 2*len(payload)/1024, elapsed)
}

func TestProcessBudgetEarlyExitDoesNotHangOrExposeUserPlugins(t *testing.T) {
	t.Setenv("YTDLP_NO_PLUGINS", "true")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var budget mediaBudget
	cmd := downloader(locations{bin: t.TempDir()}, []string{"--no-plugin-dirs"})
	stop, err := meterDownloader(ctx, cmd, &budget)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	var pipe, dir string
	for _, v := range cmd.Env {
		if name, ok := strings.CutPrefix(v, "YQ_MEDIA_PIPE="); ok {
			pipe = name
		}
	}
	for i, v := range cmd.Args {
		if v == "--plugin-dirs" {
			dir = cmd.Args[i+1]
		}
	}
	if pipe == "" || dir == "" {
		t.Fatal("missing private pipe or plugin")
	}
	client, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Disconnecting the server must work before any client data arrives.
	cancel()
	stop()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("left plugin directory behind", err)
	}
	stop, err = meterDownloader(t.Context(), downloader(locations{}, nil), &budget)
	if err != nil {
		t.Fatal(err)
	}
	stop()
}
