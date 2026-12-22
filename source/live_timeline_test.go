package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestLiveIdleRequiresVideo(t *testing.T) {
	for _, tc := range []struct {
		kind, flags, packet byte
		renew               bool
	}{
		{8, 0xaf, 1, false}, {18, 0x02, 0, false},
		{9, 0x17, 0, false}, {9, 0x17, 2, false}, {9, 0x17, 1, true},
		{9, 0x1c, 0, false}, {9, 0x2c, 1, true},
		{9, 0x90, 'h', false}, {9, 0x91, 'h', true}, {9, 0xa3, 'h', true},
	} {
		synctest.Test(t, func(t *testing.T) {
			c := &liveCounter{idle: time.NewTimer(25 * time.Second)}
			defer c.idle.Stop()
			time.Sleep(20 * time.Second)
			flv := []byte{'F', 'L', 'V', 1, 5, 0, 0, 0, 9, 0, 0, 0, 0,
				tc.kind, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0, tc.flags, tc.packet, 0, 0, 0, 1, 0, 0, 0, 17}
			if err := copyLiveTags(c, bytes.NewReader(flv)); err != io.EOF || c.total.Load() != int64(len(flv)) {
				t.Fatal("missing complete live data")
			}
			time.Sleep(6 * time.Second)
			select {
			case <-c.idle.C:
				if tc.renew {
					t.Error("timed out with active video")
				}
			default:
				if !tc.renew {
					t.Errorf("non-frame tag %+v concealed a video stall", tc)
				}
			}
		})
	}
}

func TestLiveEnhancedVideoTags(t *testing.T) {
	for _, tc := range []struct {
		payload string
		frame   bool
	}{
		{"\x96\x01hvc1\x00\x01", true}, // multitrack coded frame
		{"\x96\x00hvc1\x00\x01", false},
		{"\x97\x02\x00\x00\x05\x01hvc1\x01", true}, // timestamp modifier
		{"\x97\xff\x00\x00\x00\x03hvc1\x01", true},
		{"\x97\xff\x00", false}, {"\x97\x05\x00", false},
		{"\x96\x01hvc1\x00", false},
	} {
		tag := make([]byte, 15+len(tc.payload))
		tag[0], tag[3] = 9, byte(len(tc.payload))
		copy(tag[11:], tc.payload)
		if liveVideoPayload(tag) != tc.frame {
			t.Errorf("unexpected frame classification for %x", tc.payload)
		}
	}
}

func TestLiveCompleteTagsOnly(t *testing.T) {
	header := []byte{'F', 'L', 'V', 1, 5, 0, 0, 0, 9, 0, 0, 0, 0}
	tag := []byte{9, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0x17, 1, 2, 0, 0, 0, 14}
	want := append(header, tag...)
	for n := 0; n < len(tag); n++ {
		var out bytes.Buffer
		err := copyLiveTags(&out, io.MultiReader(bytes.NewReader(want), bytes.NewReader(tag[:n])))
		if err == nil || !bytes.Equal(out.Bytes(), want) {
			t.Errorf("truncated FLV input left an incomplete tag at %d", n)
		}
	}
}

// Drive one hour of media timestamps without waiting an hour of wall time.
// The two streams share only the synthetic test data, never the writers.
// Keep each connection open until stopped by its own job.
func TestLiveIndependentHourTimeline(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	if p.bin == "" || testing.Short() {
		t.Skip("requires bundled FFmpeg and FFprobe")
	}
	flv, err := dyTool(t.Context(), p, "ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=144x80:rate=1", "-f", "lavfi", "-i", "anullsrc=channel_layout=mono:sample_rate=8000", "-t", "3605", "-vcodec", "libopenh264", "-b:v", "24k", "-g", "10", "-acodec", "aac", "-b:a", "10k", "-f", "flv", "pipe:1").Output()
	if err != nil || !bytes.HasPrefix(flv, []byte("FLV")) {
		t.Fatal("hour fixture", err)
	}
	cut := int(binary.BigEndian.Uint32(flv[5:9])) + 4
	for cut+15 < len(flv) && (binary.BigEndian.Uint32(flv[cut+4:cut+8])>>8) < 2400000 {
		cut += 15 + int(binary.BigEndian.Uint32(flv[cut:cut+4])&0xffffff)
	}
	if cut >= len(flv) {
		t.Fatal("missing 40-minute mark")
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var ended atomic.Bool
	var opens atomic.Int32
	metadata := liveFixtureTransport(nil, &ended, &opens)
	atForty := make(chan string, 2)
	resume := make(chan struct{})
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		host := r.URL.Hostname()
		if host != "stream.bilivideo.com" && host != "pull.douyincdn.com" {
			return metadata.RoundTrip(r)
		}
		rd, wr := io.Pipe()
		go func() {
			defer wr.Close()
			if _, err := wr.Write(flv[:cut]); err != nil {
				return
			}
			select {
			case atForty <- host:
			case <-r.Context().Done():
				return
			}
			if host == "pull.douyincdn.com" {
				select {
				case <-resume:
				case <-r.Context().Done():
					return
				}
				if _, err := wr.Write(flv[cut:]); err != nil {
					return
				}
			}
			<-r.Context().Done()
		}()
		res := liveResponse("")
		res.Body = rd
		return res, nil
	})
	c := liveCatalogFixture()
	m := liveManager{catalog: &c}
	defer m.close()
	start := request{ID: c.id, Rooms: []liveOptions{{Link: 1, Quality: "best", Segment: 1800}, {Link: 2, Quality: "best", Segment: 3600}}}
	ids := map[string]string{}
	m.start(t.Context(), p, p.root, start, func(v view) {
		if v.Status == "live" {
			ids[v.LivePlatform] = v.ID
		}
	})
	if len(ids) != 2 {
		t.Fatal("not all jobs started")
	}
	timer := time.After(35 * time.Second)
	atBoundary := 0
	biliDone, dyStopped := false, false
	for len(m.jobs) > 0 {
		select {
		case <-timer:
			t.Fatal("timeline timeout")
		case <-atForty:
			atBoundary++
			if atBoundary == 2 {
				m.requestStop(ids[liveBili])
			}
		case v := <-m.updates:
			m.receive(v, func(view) {})
			if v.Phase == "failed" {
				t.Fatal(v.Message)
			}
			if v.LivePlatform == liveBili && v.Phase == "done" {
				if v.Completed != 2 || len(m.jobs) != 1 {
					t.Fatal("incorrect 40 minute stop")
				}
				biliDone = true
				close(resume)
			}
			if v.LivePlatform == liveDouyin && v.Completed == 1 && v.Phase == "recording" && !dyStopped {
				if !biliDone {
					t.Fatal("other stream stopped prematurely")
				}
				dyStopped = true
				m.requestStop(v.ID)
			}
		}
	}
	entries, err := p.history().read()
	if err != nil || len(entries) != 4 || !biliDone || !dyStopped {
		t.Fatal("unexpected history", len(entries), err)
	}
	want := map[string]float64{"bilibili直播 321 - 0001.mkv": 1800, "bilibili直播 321 - 0002.mkv": 600, "抖音直播 321 - 0001.mkv": 3600, "抖音直播 321 - 0002.mkv": 5}
	for _, e := range entries {
		file := filepath.Join(e.Root, e.ID, e.File.Name)
		dur, err := dyTool(t.Context(), p, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", file).Output()
		seconds, parseErr := strconv.ParseFloat(strings.TrimSpace(string(dur)), 64)
		expected, ok := want[e.File.Name]
		if !ok || err != nil || parseErr != nil || math.Abs(seconds-expected) > 1.5 || e.File.Audio == "" || e.File.Hash == "" {
			t.Fatal("invalid segment", e.File.Name, seconds, err)
		}
		if err := dyTool(t.Context(), p, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-i", file, "-map", "0:v:0", "-map", "0:a:0", "-f", "null", "-").Run(); err != nil {
			t.Fatal("segment decode", err)
		}
		t.Logf("%s %.3fs audio + video decoded", e.File.Name, seconds)
		delete(want, e.File.Name)
	}
}
