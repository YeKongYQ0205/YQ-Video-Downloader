package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBiliVariantSelection(t *testing.T) {
	r := sampleBili(t)
	video := r.Info.Dash.Video[1]
	video.FrameRate = 30
	hevc, av1, high := video, video, video
	hevc.Codecid, hevc.Codecs, hevc.Bandwidth, hevc.URL = 12, "hev1.6", 1100000, "https://v.bilivideo.cn/hevc"
	av1.Codecid, av1.Codecs, av1.Bandwidth, av1.URL = 13, "av01.0", 900000, "https://v.bilivideo.cn/av1"
	high.ID, high.FrameRate, high.URL = 116, 60, "https://v.bilivideo.cn/high"
	r.Info.Dash.Video = []biliTrack{hevc, av1, video, high, r.Info.Dash.Video[3]}
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return r })
	target := videoTarget{url: ep34489}
	plan := biliResolve(ctx, target, "best", false)
	opts := plan.item.Options
	if len(opts) != 5 || plan.item.Preferred != 1 || opts[0].Codec != "H.264" || opts[0].FPS != 60 || opts[1].FPS != 30 ||
		opts[2].Codec != "H.265" || opts[3].Codec != "AV1" || opts[4].Height != 720 {
		t.Fatal("missing encoding or frame-rate variants", opts)
	}
	for _, o := range opts {
		if o.AudioCodec != "AAC" || o.AudioRate != 192 || o.AudioSize != 18000000 {
			t.Fatal("wrong paired audio", o)
		}
	}
	c := videoCatalog{id: "test", rows: []candidate{{target: target, item: plan.item}}}
	b, ok := c.selection(request{ID: c.id, Selected: []int{1}, Codec: "H.265", Formats: map[int]int{1: 4}})
	if !ok || !slices.Equal(b.ChosenCodecs, []string{"AV1"}) {
		t.Fatal("manual choice lost")
	}
	slices.Reverse(r.Info.Dash.Video)
	if _, data, msg := biliDownload(ctx, locations{}, b, 0); msg != "" || !bytes.Contains(data, []byte("/av1")) {
		t.Fatal("manual format must outrank preference", msg)
	}
	// 同一格式号被服务端误用于另一编码时，不能冒充原轨继续传输。
	r.Info.Dash.Video[3].Codecs = "avc1"
	if _, data, msg := biliDownload(ctx, locations{}, b, 0); len(data) != 0 || msg != biliCodecChanged {
		t.Fatal("silently switched codecs", msg)
	}
	r.Info.Dash.Video = r.Info.Dash.Video[:3]
	if _, data, msg := biliDownload(ctx, locations{}, b, 0); len(data) != 0 || msg != biliChanged {
		t.Fatal("silently replaced missing selection", msg)
	}
	b.FormatIDs, b.ChosenCodecs = nil, nil
	b.Quality = "720"
	if _, data, msg := biliDownload(ctx, locations{}, b, 0); msg != "" || !bytes.Contains(data, []byte("/720.m4s")) {
		t.Fatal("preferred codec/quality ignored", msg)
	}
	b.Codec = "AV1"
	if _, data, msg := biliDownload(ctx, locations{}, b, 0); len(data) != 0 || msg != biliCodecChanged {
		t.Fatal("missing preferred codec was replaced", msg)
	}
}

func TestBiliSharedTrackNumbers(t *testing.T) {
	r := sampleBili(t)
	low, high := r.Info.Dash.Video[0], r.Info.Dash.Video[0]
	low.FrameRate, high.FrameRate = 30, 60
	high.URL = "https://a.bilivideo.com/high"
	r.Info.Dash.Video = []biliTrack{low, high}
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return r })
	opts := biliResolve(ctx, videoTarget{url: ep34489}, "best", false).item.Options
	if len(opts) != 2 || opts[0].selector == opts[1].selector {
		t.Fatal("frame rates collapsed")
	}
	b := newTask([]string{ep34489})
	b.FormatIDs = []string{opts[1].selector}
	r.Info.Dash.Video = []biliTrack{high}
	args, body, msg := biliDownload(ctx, locations{}, b, 0)
	if msg != "" || !slices.Contains(args, "b80-7+a30280") || !bytes.Contains(body, []byte("/high")) {
		t.Fatal("unchanged track lost", msg)
	}
	r.Info.Dash.Video = []biliTrack{low}
	if routes, msg := biliDownloads(ctx, locations{}, b, 0); len(routes) != 0 || msg != biliChanged {
		t.Fatal("frame rate silently changed")
	}
}

func TestBiliFrameRates(t *testing.T) {
	var tracks []biliTrack
	data := `[{"frameRate":"24000/1001"},{"frame_rate":59.94},{"frameRate":"60"},{"frame_rate":"0/0"},{"frame_rate":"NaN"},{"frameRate":999999},{"frame_rate":"1/0"}]`
	if err := json.Unmarshal([]byte(data), &tracks); err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{23.98, 59.94, 60, 0, 0, 0, 0} {
		_, format := tracks[i].format(false)
		if got := format.measure(100).FPS; got != want {
			t.Errorf("%d: got %f want %f", i, got, want)
		}
	}
}

func TestBiliAudioOnly(t *testing.T) {
	r := sampleBili(t)
	r.Info.Dash.Audio[0].Backup = []string{"https://backup.bilivideo.com/a.m4s"}
	ctx := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
		if !q.Download || !q.AudioOnly {
			t.Fatal("wrong playback mode")
		}
		return r
	})
	b := newTask([]string{ep34489})
	b.Mode = "audio"
	commands, msg := biliDownloads(ctx, locations{}, b, 0)
	if msg != "" || len(commands) != 2 {
		t.Fatal("missing audio backups", msg)
	}
	for _, cmd := range commands {
		var payload struct{ Formats []biliFormat }
		if json.Unmarshal(cmd.payload, &payload) != nil || len(payload.Formats) != 1 || payload.Formats[0].Vcodec != "none" ||
			payload.Formats[0].ID != "a30280" || cmd.estimate.Bytes != 18000000 || cmd.video != nil || !slices.Contains(cmd.args, "a30280") {
			t.Fatal("video in audio-only command")
		}
	}
	for i := range r.Info.Dash.Video {
		r.Info.Dash.Video[i].DRM = true
	}
	if routes, msg := biliDownloads(ctx, locations{}, b, 0); len(routes) != 0 || msg != biliProtected {
		t.Fatal("protected video leaked its audio")
	}
	r.Info.Dash.Video = nil
	if routes, msg := biliDownloads(ctx, locations{}, b, 0); len(routes) != 2 || msg != "" {
		t.Fatal("missing standalone audio", msg)
	}
	r.Preview = true
	if routes, msg := biliDownloads(ctx, locations{}, b, 0); len(routes) != 0 || msg != biliPreview {
		t.Fatal("preview audio was allowed")
	}
}

func TestBiliAudioOnlyTransfer(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" {
		t.Skip("set VB_BIN for local audio test")
	}
	t.Setenv("NO_PROXY", "*")
	dir := t.TempDir()
	audio, mux := filepath.Join(dir, "source.m4a"), filepath.Join(dir, "mux.mp4")
	if err := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "aac", audio).Run(); err != nil {
		t.Fatal(err)
	}
	if err := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x90:duration=1", "-i", audio, "-c:v", "mpeg4", "-c:a", "copy", mux).Run(); err != nil {
		t.Fatal(err)
	}
	for _, split := range []bool{true, false} {
		t.Run(map[bool]string{true: "dash", false: "muxed"}[split], func(t *testing.T) {
			p2, _ := parallelFixture(t)
			p2.bin = p.bin
			path := mux
			if split {
				path = audio
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests.Add(1)
				if req.URL.Path != "/wanted" {
					t.Error("unexpected video request")
					http.NotFound(w, req)
					return
				}
				http.ServeContent(w, req, filepath.Base(path), time.Time{}, bytes.NewReader(body))
			}))
			defer server.Close()
			const origin = "https://fixture.bilivideo.com"
			info := biliInfo{Duration: 1000, Quality: 80}
			if split {
				info.Dash.Video = []biliTrack{{ID: 80, Codecs: "avc1", Codecid: 7, Width: 160, Height: 90, URL: origin + "/unwanted"}}
				info.Dash.Audio = []biliTrack{{ID: 30280, Codecs: "mp4a.40.2", Size: int64(len(body)), URL: origin + "/wanted"}}
			} else {
				info.Durl = []biliDirect{{URL: origin + "/wanted", Size: int64(len(body)), Length: 1000}}
			}
			b := newTask([]string{ep34489})
			b.Expanded, b.Mode, b.Selection, b.Concurrency = true, "audio", []int{0}, 1
			ev := runBatchTest(t, p2, b, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
				ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult {
					return biliResult{Access: "login", Title: "音频", Info: info}
				})
				cmds, msg := biliDownloads(ctx, p, b, i)
				if msg != "" || len(cmds) != 1 {
					t.Error("audio command", msg)
					return context.Canceled
				}
				cmd := cmds[0]
				cmd.payload = bytes.ReplaceAll(cmd.payload, []byte(origin), []byte(server.URL))
				return runDownloadCommand(ctx, p, b, i, v, report, cmd)
			})
			files, _ := filepath.Glob(filepath.Join(p2.out(b), "*"))
			if !ev.ok || requests.Load() != 1 || len(files) != 1 || filepath.Base(files[0]) != "音频.m4a" {
				t.Fatal("audio result", ev.ok, requests.Load(), len(files), ev.state.Message)
			}
			probe, err := dyTool(t.Context(), p2, "ffprobe", "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", files[0]).Output()
			if err != nil || strings.TrimSpace(string(probe)) != "audio" {
				t.Fatal("unexpected streams", err)
			}
		})
	}
}
