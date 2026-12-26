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
	"sync/atomic"
	"testing"
	"time"
)

func validAudio(ctx context.Context, p locations, path string, duration int64) bool {
	return sampleMedia(ctx, p, path, "mov").audioOnly(duration)
}

func TestMovieAndAVIFBoxBoundaries(t *testing.T) {
	const movie = "\x00\x00\x00\x09moovX"
	const still = "\x00\x00\x00\x0dmeta\x00\x00\x00\x00X"
	const toEnd = "\x00\x00\x00\x00mdatX"
	const extended = "\x00\x00\x00\x01mdat\x00\x00\x00\x00\x00\x00\x00\x11X"
	name := filepath.Join(t.TempDir(), "media")
	for _, tc := range []struct {
		data        string
		movie, avif bool
	}{
		{movie + toEnd, true, true},
		{still + toEnd, false, true},
		{movie + extended, true, true},
		{still + extended[:16], false, false},
		{movie + extended[:12], false, false},
		{movie + "\x00\x00\x00\x08mdat", false, false},
		{"\x00\x00\x00\x0cmeta\x00\x00\x00\x00" + toEnd, false, false},
	} {
		if err := os.WriteFile(name, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		avif := dyPictureComplete(t.Context(), f, "avif", int64(len(tc.data)))
		f.Close()
		if video := completeMovie(t.Context(), name); video != tc.movie || avif != tc.avif {
			t.Errorf("boxes %x: video=%t, AVIF=%t", tc.data, video, avif)
		}
	}
}

func TestProbeReportLimits(t *testing.T) {
	const report = `{"streams":[{"codec_type":"audio","codec_name":"aac","channels":2,"nb_read_frames":"4"}]}`
	const limit = 4 << 20
	if mode := os.Getenv("YQ_TEST_PROBE_REPORT"); mode != "" {
		// Both reports have a valid JSON prefix. Discarding bytes above the
		// limit and decoding the prefix is not sufficient.
		_, _ = os.Stdout.WriteString(report + strings.Repeat(" ", limit-len(report)))
		if mode == "oversize" {
			_, _ = os.Stdout.WriteString(" ")
		}
		os.Stdout = os.Stderr
		return
	}
	for _, mode := range []string{"boundary", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProbeReportLimits$")
			cmd.Env = append(os.Environ(), "YQ_TEST_PROBE_REPORT="+mode)
			got := readMediaSample(cmd)
			if ctx.Err() != nil || (len(got.Streams) == 1 && got.Streams[0].decoded()) != (mode == "boundary") {
				t.Fatalf("report classified incorrectly: tracks=%d, context=%v", len(got.Streams), ctx.Err())
			}
		})
	}
}

func dyProbe(ctx context.Context, p locations, plan douyinPlan, path string) (string, bool) {
	return sampleMedia(ctx, p, path, "mov").douyinTracks(plan)
}

// A fast-start MP4 still advertises its full duration after the tail is lost.
// Generate pictures locally and keep the audio track silent.
func fastStartFixture(t *testing.T, size string) []byte {
	t.Helper()
	p := locations{bin: os.Getenv("VB_BIN")}
	if p.bin == "" {
		t.Skip("VB_BIN is required for local integrity checks")
	}
	path := filepath.Join(t.TempDir(), "sample.mp4")
	cmd := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size="+size+":rate=12:duration=2",
		"-f", "lavfi", "-i", "anullsrc=sample_rate=44100:channel_layout=stereo:duration=2", "-c:v", "mpeg4", "-q:v", "3", "-threads", "2", "-c:a", "aac", "-movflags", "+faststart", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate MP4: %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 4096 || bytes.Index(data, []byte("moov")) > bytes.Index(data, []byte("mdat")) {
		t.Fatal("missing fast-start MP4", err)
	}
	return data
}

// A pause after publication must not discard track information already
// available from the integrity check, even if probing later is impossible.
func TestPublishedAudioSurvivesInterruptedSealing(t *testing.T) {
	if os.Getenv("VB_BIN") == "" {
		t.Skip("requires bundled FFmpeg and FFprobe")
	}
	for _, mode := range []string{"", "audio"} {
		p, _ := parallelFixture(t)
		p.bin = os.Getenv("VB_BIN")
		job := newTask([]string{"https://example.org/clip"})
		job.Mode, job.Selection, job.Details = mode, []int{0}, make([]mediaDetails, 1)
		dir := p.readyDir(job, 0)
		if err := p.prepareParts(); err != nil || os.MkdirAll(dir, 0700) != nil || os.MkdirAll(p.out(job), 0700) != nil {
			t.Fatal("prepare output", err)
		}
		path := filepath.Join(dir, "clip.m4a")
		args := []string{"-nostdin", "-v", "error"}
		if mode == "" {
			path = filepath.Join(dir, "clip.mp4")
			args = append(args, "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=12:duration=2")
		}
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "aac", "-metadata:s:a:0", "language=eng")
		if mode == "" {
			args = append(args, "-c:v", "mpeg4", "-threads", "2")
		}
		if out, err := dyTool(t.Context(), p, "ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		if err := p.finishNamed(t.Context(), job, 0, path, true, 2000); err != nil {
			t.Fatal(err)
		}
		resume := p
		resume.bin = t.TempDir()
		resume.sealMedia(t.Context(), job, 0, formatOption{})
		files, err := p.readOutputs(job, 0)
		if err != nil || len(files) != 1 || files[0].Hash == "" || !strings.HasPrefix(files[0].Audio, "eng AAC ") || !strings.HasSuffix(files[0].Audio, " kbps") {
			t.Fatalf("mode %q lost verified audio metadata: %+v, %v", mode, files, err)
		}
		verified := files[0]
		// Older receipts may lack both track descriptions and the digest.
		files[0].Audio, files[0].Hash, files[0].Codec, files[0].Height = "", "", "", 0
		if err := saveJSON(p.receipt(0), files); err != nil {
			t.Fatal(err)
		}
		p.sealMedia(t.Context(), job, 0, formatOption{})
		restored, err := p.readOutputs(job, 0)
		if err != nil || len(restored) != 1 || restored[0] != verified {
			t.Fatalf("mode %q restored a different legacy receipt: %+v, %v", mode, restored, err)
		}
		// Video records keep the selected source description. For M4A the
		// actual exported audio takes precedence over the input codec.
		choice := formatOption{selector: "v1+a1", AudioCodec: "opus", AudioRate: 128, Language: "jpn"}
		want := audioDescription(choice)
		if mode == "audio" {
			choice.selector, want = "a1", verified.Audio
		}
		verified.Hash = ""
		if err := saveJSON(p.receipt(0), []savedOutput{verified}); err != nil {
			t.Fatal(err)
		}
		resume.sealMedia(t.Context(), job, 0, choice)
		got, err := p.readOutputs(job, 0)
		if err != nil || len(got) != 1 || got[0].AudioID != "a1" || got[0].Audio != want || got[0].Hash == "" {
			t.Fatalf("mode %q incorrect audio precedence: %+v, %v", mode, got, err)
		}
	}
}

func TestPlaybackChecksIndividualTrackDuration(t *testing.T) {
	s := mediaSample{Streams: []sampledTrack{
		{Type: "video", Duration: "60.010"},
		{Type: "audio", Duration: "2.000"},
		{Type: "video", Duration: "0.040"},
	}}
	s.Streams[2].Disposition.Picture = 1
	s.Format.Duration = "60.010"
	if s.matchesPlayback(60000, true) || !s.matchesPlayback(60000, false) {
		t.Error("short audio was ignored or cover art counted as a movie")
	}
	s.Streams[1].Duration = "59.990"
	if !s.matchesPlayback(60000, true) {
		t.Error("normal rounding difference rejected")
	}
	s.Streams[0].Duration = "2.000"
	if s.matchesPlayback(60000, true) {
		t.Error("container duration hid a short video track")
	}
}

func TestDouyinFastStartTruncation(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := fastStartFixture(t, "320x180")
	plan := douyinPlan{track: douyinTrack{Width: 320, Height: 180, NeedAudio: true}, duration: 2000}
	for _, n := range []int{len(full), len(full) - 1, len(full) / 2} {
		path := filepath.Join(t.TempDir(), "clip.part")
		if err := os.WriteFile(path, full[:n], 0600); err != nil {
			t.Fatal(err)
		}
		if _, valid := dyProbe(t.Context(), p, plan, path); valid != (n == len(full)) {
			t.Errorf("incorrect media check for %d/%d bytes", n, len(full))
		}
	}
}

func TestUnreadablePacketsDoNotCountAsPlayableFrames(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Skip("VB_BIN is required for local integrity checks")
	}
	path := filepath.Join(t.TempDir(), "unreadable.mp4")
	if out, err := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=12:duration=2",
		"-f", "lavfi", "-i", "anullsrc=duration=2", "-c:v", "libopenh264", "-b:v", "300k", "-threads", "2", "-c:a", "aac", "-movflags", "+faststart", path).CombinedOutput(); err != nil {
		t.Fatalf("generate H.264 sample: %v %s", err, out)
	}
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plan := douyinPlan{track: douyinTrack{Width: 320, Height: 180, NeedAudio: true}, duration: 2000}
	if _, valid := dyProbe(t.Context(), p, plan, path); !valid {
		t.Fatal("valid H.264 sample rejected")
	}
	start := bytes.Index(full, []byte("mdat"))
	if start < 8 {
		t.Fatal("missing media data")
	}
	clear(full[start+4:]) // Keep every box, offset and advertised duration intact.
	if err := os.WriteFile(path, full, 0600); err != nil {
		t.Fatal(err)
	}
	if _, valid := dyProbe(t.Context(), p, plan, path); valid {
		t.Error("Douyin accepted a file with no decodable frames")
	}
	if height, _, _ := sampleMedia(t.Context(), p, path, mediaDemuxer(path)).tracks(); height != 0 {
		t.Error("generic download accepted a file with no decodable frames")
	}
}

func TestAudioNeedsDecodableFrames(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Skip("VB_BIN is required for local integrity checks")
	}
	path := filepath.Join(t.TempDir(), "silent.m4a")
	if out, err := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "anullsrc=duration=2",
		"-c:a", "aac", "-movflags", "+faststart", path).CombinedOutput(); err != nil {
		t.Fatalf("generate audio sample: %v %s", err, out)
	}
	full, err := os.ReadFile(path)
	start := bytes.Index(full, []byte("mdat"))
	if err != nil || start < 8 || !validAudio(t.Context(), p, path, 2000) {
		t.Fatal("valid silent track rejected", err)
	}
	clear(full[start+4:])
	if err := os.WriteFile(path, full, 0600); err != nil {
		t.Fatal(err)
	}
	if validAudio(t.Context(), p, path, 2000) {
		t.Fatal("damaged audio reported as playable")
	}
}

func TestMediaWithDelayedTrackStillPlays(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Skip("VB_BIN is required for local integrity checks")
	}
	for _, delayed := range []string{"video", "audio"} {
		t.Run(delayed, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "delayed.mp4")
			video := []string{"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30:duration=6"}
			audio := []string{"-f", "lavfi", "-i", "anullsrc=duration=6"}
			offset := []string{"-itsoffset", "4"}
			if delayed == "video" {
				video = append(offset, video...)
			} else {
				audio = append(offset, audio...)
			}
			args := append([]string{"-nostdin", "-v", "error"}, video...)
			args = append(args, audio...)
			args = append(args, "-c:v", "libopenh264", "-b:v", "300k", "-fps_mode", "passthrough", "-threads", "2", "-c:a", "aac", "-movflags", "+faststart", path)
			if out, err := dyTool(t.Context(), p, "ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("generate delayed sample: %v %s", err, out)
			}
			height, codec, sound := sampleMedia(t.Context(), p, path, mediaDemuxer(path)).tracks()
			if height != 180 || codec != "H.264" || !sound {
				t.Fatalf("late track lost: height=%d codec=%s hasAudio=%v", height, codec, sound)
			}
		})
	}
}

func TestDouyinInvalidCompletedPartCanBeFetchedAgain(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	full := fastStartFixture(t, "320x180")
	damaged := bytes.Clone(full)
	// A stale local copy can still have both the expected size and ftyp.
	moov := bytes.Index(damaged, []byte("moov"))
	copy(damaged[moov:], "free")
	task := newTask([]string{dyPage})
	task.Selection, task.Expanded = []int{0}, true
	if p.prepareParts() != nil || os.MkdirAll(p.out(task), 0700) != nil {
		t.Fatal("prepare")
	}
	ctx := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult {
		track := douyinTrack{Width: 320, Height: 180, Size: int64(len(full)), FileID: "fixed", URLs: []string{dyFile}, Codec: "unknown"}
		return douyinResult{ID: q.ID, Title: "测试", State: "ok", Duration: 2000, Tracks: []douyinTrack{track}}
	})
	requests := 0
	rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return dyHTTPBody(200, damaged), nil
		}
		return dyHTTPBody(200, full), nil
	})
	download := func() error { return douyinAttempt(ctx, p, task, 0, &view{Link: 1}, func(view) {}, rt) }
	if download() == nil || p.verifiedCount(task, 0) != 0 || mediaCount(p.out(task)) != 0 {
		t.Fatal("damaged MP4 published")
	}
	if err := download(); err != nil || p.verifiedCount(task, 0) != 1 || requests != 2 {
		t.Fatalf("retry reused invalid part, requests=%d err=%v", requests, err)
	}
}

func TestUnusableMediaNeverPublishedAndCanRetry(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	full := fastStartFixture(t, "320x180")
	for _, test := range []struct {
		name  string
		body  []byte
		named bool
	}{
		{"wrong content", bytes.Repeat([]byte("not a movie"), 2048), false},
		{"truncated fast start", full[:len(full)/2], true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var repaired atomic.Bool
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := test.body
				if repaired.Load() {
					body = full
				}
				w.Header().Set("Content-Type", "video/mp4")
				http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(body))
			}))
			defer s.Close()
			p, _ := parallelFixture(t)
			p.bin = os.Getenv("VB_BIN")
			b := newTask([]string{s.URL + "/clip.mp4"})
			b.Selection, b.Expanded, b.Concurrency = []int{0}, true, 1
			if test.named {
				b.Naming, b.Names = "{标题}", []nameFields{{Title: "测试画面", Episode: "01"}}
			}
			first := runBatchTest(t, p, b, attempt)
			if first.ok || first.end.Finished[0] || p.verifiedCount(b, 0) != 0 || mediaCount(p.out(b)) != 0 {
				t.Fatal("invalid media was published or marked complete")
			}
			repaired.Store(true)
			saved, err := p.load()
			if err != nil {
				t.Fatal(err)
			}
			saved.resumeOnly(0)
			retry := runBatchTest(t, p, saved, attempt)
			files, err := p.readOutputs(saved, 0)
			if !retry.ok || err != nil || len(files) != 1 {
				t.Fatalf("valid retry failed: %s, %v", retry.state.Message, err)
			}
			got, err := os.ReadFile(filepath.Join(p.out(saved), files[0].Name))
			if err != nil || !bytes.Equal(full, got) {
				t.Fatal("retry published stale or incomplete data", err)
			}
		})
	}
}
