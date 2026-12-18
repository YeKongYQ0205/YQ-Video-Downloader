package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Exercise the release command and stdin payload using only synthetic tracks.
// Loopback addresses are substituted here after all production URL checks.
func TestBiliLocalTransfer(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN to test local Bilibili track transfer and merging")
	}
	t.Setenv("NO_PROXY", "*")
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	tool := func(name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, filepath.Join(bin, name+".exe"), args...)
		cmd.Dir = dir
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd
	}
	const origin = "https://fixture.bilivideo.com"
	video := filepath.Join(dir, "video.mp4")
	audio := filepath.Join(dir, "audio.m4a")
	for _, args := range [][]string{
		{"testsrc2=s=320x180:r=25", "-t", "1", "-c:v", "libopenh264", "-b:v", "250k", video},
		{"sine=frequency=440:sample_rate=44100", "-t", "1", "-c:a", "aac", audio},
	} {
		base := []string{"-nostdin", "-loglevel", "error", "-f", "lavfi", "-i"}
		if err := tool("ffmpeg", append(base, args...)...).Run(); err != nil {
			t.Fatal("generating local track", err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != biliHome {
			t.Error("missing playback referer")
		}
		switch r.URL.Path {
		case "/video.m4s":
			http.ServeFile(w, r, video)
		case "/audio.m4s":
			http.ServeFile(w, r, audio)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p, _ := parallelFixture(t)
	p.bin = bin
	batch := newTask([]string{ep34489})
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.out(batch), 0755); err != nil {
		t.Fatal(err)
	}
	ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult {
		answer := biliResult{Access: "login", Title: "合并测试"}
		answer.Info.Duration = 1000
		answer.Info.Dash.Video = []biliTrack{{ID: 16, Codecid: 7, Codecs: "avc1.4d", Width: 320, Height: 180, URL: origin + "/video.m4s"}}
		answer.Info.Dash.Audio = []biliTrack{{ID: 30280, Codecs: "mp4a.40.2", URL: origin + "/audio.m4s"}}
		return answer
	})
	args, data, reason := biliDownload(ctx, p, batch, 0)
	var rejected biliFormat
	rejected.setURLs(server.URL, nil)
	if reason != "" || bytes.Count(data, []byte(origin)) != 2 || rejected.URL != "" {
		t.Fatal("unexpected media description or unsafe URL check", reason)
	}
	cmd := downloader(p, args)
	cmd.Stdin = bytes.NewReader(bytes.ReplaceAll(data, []byte(origin), []byte(server.URL)))
	output, stop, err := p.startDownloader(ctx, cmd, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if _, err := io.Copy(io.Discard, output); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal("local track transfer failed", err)
	}
	files, err := filepath.Glob(filepath.Join(p.out(batch), "*.mp4"))
	if err != nil || len(files) != 1 || p.count() != 1 {
		t.Fatal("expected one merged video and one archive entry")
	}
	var probe struct {
		Streams []struct {
			Type          string `json:"codec_type"`
			Width, Height int
		}
	}
	meta, err := tool("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,width,height", "-of", "json", files[0]).Output()
	if err != nil || json.Unmarshal(meta, &probe) != nil {
		t.Fatal("could not probe local output", err)
	}
	var hasVideo, hasAudio bool
	for _, stream := range probe.Streams {
		switch stream.Type {
		case "video":
			hasVideo = stream.Width == 320 && stream.Height == 180
		case "audio":
			hasAudio = true
		}
	}
	if len(probe.Streams) != 2 || !hasVideo || !hasAudio {
		t.Fatal("expected the synthetic 320x180 video and audio in the same MP4")
	}
}
