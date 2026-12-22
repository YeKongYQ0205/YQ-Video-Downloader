package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Use the same public message as the desktop. The indices must never contain
// the extractor's selector strings, local paths or short-lived playback URLs.
func audioRequest(t *testing.T, raw string) request {
	t.Helper()
	var req request
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestAudioChoiceGeneric(t *testing.T) {
	const raw = `{"title":"选择音轨","height":1080,"duration":10,"format_id":"v+low","filesize":1080000}` + "\tnull\t" + `[
		{"format_id":"low","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2","abr":64,"filesize":80000},
		{"format_id":"hi","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2","tbr":192,"filesize":240000},
		{"format_id":"hi","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2","tbr":192,"filesize":240000},
		{"format_id":"drm","ext":"m4a","vcodec":"none","acodec":"aac","tbr":512,"has_drm":true},
		{"format_id":"a/b","ext":"m4a","vcodec":"none","acodec":"aac","tbr":384},
		{"format_id":"v","ext":"mp4","height":1080,"vcodec":"avc1","acodec":"none","filesize":1000000},
		{"format_id":"mux","ext":"mp4","height":720,"vcodec":"avc1","acodec":"aac","abr":96,"filesize":500000}
	]`
	row, ok := metadataRow(raw, videoTarget{url: "https://example.test/track"}, false)
	if !ok || len(row.item.Options) != 2 || row.item.Preferred != 1 || row.item.Options[0].selector != "v+hi" || row.item.Size != 1240000 {
		t.Fatalf("expected the highest audio and corresponding combined size, got %+v", row.item)
	}
	encoded, _ := json.Marshal(row.item)
	var menu struct{ AudioTracks []struct{ AudioRate int } }
	if json.Unmarshal(encoded, &menu) != nil || len(menu.AudioTracks) != 2 || menu.AudioTracks[0].AudioRate != 192 ||
		menu.AudioTracks[1].AudioRate != 64 || bytes.Contains(encoded, []byte(`"low"`)) || bytes.Contains(encoded, []byte("v+")) {
		t.Fatalf("unexpected public tracks %s", encoded)
	}
	c := videoCatalog{id: "demo", rows: []candidate{row, row}}
	req := audioRequest(t, `{"id":"demo","selected":[2,1],"formats":{"1":1,"2":2},"audioTracks":{"1":2}}`)
	b, ok := c.selection(req)
	if !ok || !slices.Equal(b.FormatIDs, []string{"v+low", "mux"}) || b.Estimates[0].Bytes != 1080000 || b.Estimates[1].Bytes != 500000 {
		t.Fatal("wrong audio or estimates", b.FormatIDs, b.Estimates)
	}
	for _, bad := range []string{
		`{"id":"demo","selected":[1],"formats":{"1":1},"audioTracks":{"1":0}}`,
		`{"id":"demo","selected":[1],"formats":{"1":1},"audioTracks":{"1":3}}`,
		`{"id":"demo","selected":[1],"formats":{"1":2},"audioTracks":{"1":1}}`,
		`{"id":"demo","selected":[1],"formats":{"1":1},"audioTracks":{"2":1}}`,
		`{"id":"demo","selected":[1],"audioTracks":{"1":1}}`,
		`{"id":"demo","selected":[1],"mode":"extras","cover":true,"audioTracks":{"1":1}}`,
	} {
		if _, ok := c.selection(audioRequest(t, bad)); ok {
			t.Fatal("unavailable audio accepted", bad)
		}
	}
	req = audioRequest(t, `{"id":"demo","selected":[1,2],"mode":"audio","audioTracks":{"1":1,"2":2}}`)
	b, ok = c.selection(req.without([]int{1}))
	if !ok || !slices.Equal(b.FormatIDs, []string{"low"}) || b.Estimates[0].Bytes != 80000 || !b.Estimates[0].Merge {
		t.Fatal("audio-only plan did not keep the remaining audio", ok, b.FormatIDs, b.Estimates)
	}
	args := downloadArgs(locations{}, b, 0)
	if n := slices.Index(args, "-f"); n < 0 || args[n+1] != "low" || !slices.Contains(args, "--extract-audio") {
		t.Fatal("audio-only download did not use the requested track")
	}
	b.FormatIDs[0] = "v+low"
	if b.validSelection() {
		t.Fatal("audio-only checkpoint accepted a video and audio pair")
	}
}

func TestAudioChoiceAutomatic(t *testing.T) {
	b := newTask([]string{"https://example.test/track"})
	b.Mode = "audio"
	args := downloadArgs(locations{}, b, 0)
	if n := slices.Index(args, "-f"); n < 0 || args[n+1] != "ba/b" {
		t.Fatal("automatic selection must not prefer a lower quality container")
	}
}

func TestAudioChoiceLaterDuration(t *testing.T) {
	const raw = `[
		{"format_id":"video","height":720,"ext":"mp4","vcodec":"avc1","acodec":"none","tbr":800},
		{"format_id":"mixed","height":720,"ext":"mp4","vcodec":"avc1","acodec":"aac","tbr":992},
		{"format_id":"high","ext":"m4a","vcodec":"none","acodec":"aac","abr":192},
		{"format_id":"low","ext":"m4a","vcodec":"none","acodec":"aac","abr":64}
	]`
	var item itemView
	item.Options, item.Preferred, item.AudioTracks = formatChoices(raw, "video+high", 0)
	if len(item.Options) != 2 || item.Preferred != 1 || item.Options[1].Video != nil {
		t.Fatal("fixed and switchable variants at one resolution were conflated", item.Options)
	}
	item.Duration = "00:10"
	item.estimateSizes()
	f := item.Options[0]
	if f.Size != 1240000 || f.AudioSize != 240000 || !f.Estimated || f.Video.Size != 1000000 ||
		item.AudioTracks[1].AudioSize != 80000 || !item.AudioTracks[1].Estimated {
		t.Fatal("missing estimates after retrieving the duration", f, item.AudioTracks)
	}
	if other := combineAudio(f, item.AudioTracks[1]); other.Size != 1080000 || !other.Estimated {
		t.Fatal("incorrect estimate after changing audio", other)
	}
}

func TestAudioChoiceDouyin(t *testing.T) {
	r := dySample()
	r.Duration = 10000
	low, high := r.Tracks[1], r.Tracks[0]
	low.Split, high.Split = true, true
	low.Audio = &douyinAudio{FileID: "quiet-pair", Size: 80000, URLs: []string{dyFile + "-low"}}
	high.Audio = &douyinAudio{FileID: "best-pair", Size: 240000, URLs: []string{dyFile + "-high"}}
	r.Tracks = []douyinTrack{low, high, high, r.Tracks[2]}
	ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return r })
	p, msg := dyResolveOutput(ctx, dyOne, "best", "", false, "", "")
	if msg != "" || len(p.item.AudioTracks) != 2 || p.item.AudioTracks[0].AudioRate != 192 || p.item.AudioTracks[1].AudioRate != 64 {
		t.Fatal("missing paired audio choices", msg, p.item.AudioTracks)
	}
	c := videoCatalog{id: "test", rows: []candidate{{target: videoTarget{url: dyPage}, item: p.item}}}
	if _, ok := c.selection(request{ID: c.id, Selected: []int{1}, Formats: map[int]int{1: 2}, AudioTracks: map[int]int{1: 1}}); ok {
		t.Fatal("video cannot use a different pair")
	}
	b, ok := c.selection(request{ID: c.id, Selected: []int{1}, Mode: "audio", AudioTracks: map[int]int{1: 2}})
	if !ok || b.Estimates[0].Bytes != 80000 {
		t.Fatal("wrong audio choice")
	}
	data, _ := json.Marshal([]any{p.item, b})
	if bytes.Contains(data, []byte("-pair")) || bytes.Contains(data, []byte("douyinvod")) {
		t.Fatal("private identifier or URL persisted")
	}
	slices.Reverse(r.Tracks)
	plan, msg := douyinPrepare(ctx, b, 0)
	if msg != "" || plan.track.Audio == nil || plan.track.Audio.FileID != "quiet-pair" {
		t.Fatal("lost selection during refresh", msg)
	}
	def, msg := dyResolveOutput(ctx, dyOne, "best", "", true, "audio", "")
	if msg != "" || def.track.Audio == nil || def.track.Audio.FileID != "best-pair" {
		t.Fatal("audio default followed video resolution instead of audio quality", msg)
	}
	r.Tracks = []douyinTrack{high}
	if _, msg := douyinPrepare(ctx, b, 0); !strings.Contains(msg, "音轨") {
		t.Fatal("missing pair silently changed", msg)
	}
}

func TestAudioChoiceBiliResume(t *testing.T) {
	r := sampleBili(t)
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return r })
	target := videoTarget{url: ep34489}
	item := biliResolve(ctx, target, "best", false).item
	c := videoCatalog{id: "demo", rows: []candidate{{target: target, item: item}}}
	for _, tc := range []struct {
		mode     string
		req      string
		selector string
		size     int64
	}{
		{"video", `{"id":"demo","selected":[1],"formats":{"1":2},"audioTracks":{"1":2}}`, "b64-12+a30216", 65000000},
		{"audio", `{"id":"demo","mode":"audio","selected":[1],"audioTracks":{"1":2}}`, "a30216", 9000000},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			r = sampleBili(t)
			b, ok := c.selection(audioRequest(t, tc.req))
			if !ok || !slices.Equal(b.FormatIDs, []string{tc.selector}) || b.Estimates[0].Bytes != tc.size {
				t.Fatal("wrong Bilibili plan", ok, b.FormatIDs, b.Estimates)
			}
			p, _ := parallelFixture(t)
			if os.MkdirAll(p.work, 0700) != nil || p.save(b) != nil {
				t.Fatal("save")
			}
			restored, err := p.load()
			if err != nil {
				t.Fatal(err)
			}
			slices.Reverse(r.Info.Dash.Audio)
			r.Info.Dash.Audio[0].URL = "https://a.bilivideo.com/chosen.m4s"
			commands, msg := biliDownloads(ctx, p, restored, 0)
			if msg != "" || len(commands) != 1 || commands[0].estimate.Bytes != tc.size ||
				!slices.Contains(commands[0].args, tc.selector) || !bytes.Contains(commands[0].payload, []byte("chosen.m4s")) ||
				bytes.Contains(commands[0].payload, []byte("/a.m4s")) || (bytes.Contains(commands[0].payload, []byte("720.m4s")) != (tc.mode == "video")) {
				t.Fatal("incorrect audio after reordered refresh", msg)
			}
			r.Info.Dash.Audio = r.Info.Dash.Audio[1:]
			if commands, msg = biliDownloads(ctx, p, restored, 0); len(commands) != 0 || !strings.Contains(msg, "音轨") {
				t.Fatal("missing audio silently replaced or misreported", msg)
			}
		})
	}
}

func TestAudioChoiceHistory(t *testing.T) {
	for _, mode := range []string{"", "audio"} {
		p, _ := parallelFixture(t)
		b := newTask([]string{"https://example.test/clip"})
		b.Mode, b.Expanded, b.Selection = mode, true, []int{0}
		prefix, ext := "v+", ".mp4"
		if mode == "audio" {
			prefix, ext = "", ".m4a"
		}
		b.FormatIDs = []string{prefix + "high"}
		file := filepath.Join(p.out(b), "sample"+ext)
		if os.MkdirAll(p.out(b), 0700) != nil || p.prepareParts() != nil || os.WriteFile(file, []byte("sample"), 0600) != nil ||
			p.recordOutput(b, 0, file) != nil || p.history().remember(b) != nil {
			t.Fatal("prepare")
		}
		for _, want := range []string{"low", "high"} {
			b.FormatIDs[0] = prefix + want
			links, err := p.history().duplicates(b, []int{1})
			if err != nil || (len(links) > 0) != (want == "high") {
				t.Errorf("mode %q track %q: %v, %v", mode, want, links, err)
			}
		}
	}
}

func TestAudioChoiceBiliAdditionalTracks(t *testing.T) {
	const body = `{"access":"guest","info":{"timelength":12000,"dash":{
		"video":[{"id":80,"codecid":7,"codecs":"avc1","height":1080,"width":1920,"bandwidth":1600000,"base_url":"https://a.bilivideo.com/v.m4s"}],
		"audio":[{"id":30280,"codecs":"mp4a.40.2","bandwidth":192000,"base_url":"https://a.bilivideo.com/a.m4s"}],
		"dolby":{"audio":[{"id":30250,"codecs":"ec-3","bandwidth":384000,"base_url":"https://a.bilivideo.com/d.m4s"}]},
		"flac":{"audio":{"id":30251,"codecs":"fLaC","base_url":"https://a.bilivideo.com/f.m4s"}}
	}}}`
	var r biliResult
	load := func(raw string) {
		r = biliResult{}
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
	}
	load(body)
	ctx := usingBili(t.Context(), func(context.Context, biliQuery) biliResult { return r })
	target := videoTarget{url: ep34489}
	item := biliResolve(ctx, target, "best", false).item
	if len(item.AudioTracks) != 3 || item.AudioTracks[0].AudioCodec != "FLAC" || item.AudioTracks[1].AudioCodec != "EAC3" ||
		item.AudioTracks[2].AudioCodec != "AAC" || item.Options[0].selector != "b80-7+a30251" {
		t.Fatal("missing eligible source track", item.AudioTracks)
	}
	c := videoCatalog{id: "t", rows: []candidate{{target: target, item: item}}}
	b, ok := c.selection(request{ID: "t", Selected: []int{1}, Formats: map[int]int{1: 1}, AudioTracks: map[int]int{1: 2}})
	if !ok || b.Estimates[0].Bytes != 2976000 || !b.Estimates[0].Estimated {
		t.Fatal("did not recover the combined estimate", b.Estimates)
	}
	args, data, msg := biliDownload(ctx, locations{}, b, 0)
	if msg != "" || !slices.Contains(args, "b80-7+a30250") || !bytes.Contains(data, []byte("/d.m4s")) {
		t.Fatal("wrong audio chosen", msg)
	}
	load(strings.NewReplacer(`"dolby":{`, `"dolby":{"is_drm":1,`, `"id":30251`, `"id":30251,"is_drm":true`).Replace(body))
	item = biliResolve(ctx, target, "best", false).item
	if len(item.AudioTracks) != 1 || item.AudioTracks[0].AudioCodec != "AAC" {
		t.Fatal("protected tracks exposed")
	}
	if cmds, msg := biliDownloads(ctx, locations{}, b, 0); len(cmds) != 0 || msg == "" {
		t.Fatal("protected selection was substituted")
	}
}
