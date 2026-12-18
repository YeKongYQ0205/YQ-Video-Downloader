package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dyHTTPBody(status int, b []byte) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}
}

func TestDouyinPieceIdentity(t *testing.T) {
	dir := t.TempDir()
	part := dyPiece{size: 42, fileID: "track", urls: []string{dyFile}}
	path := part.path(dir, dyOne, "dy_720x1280-h264-0")
	part.urls = []string{dyFile + "-new"}
	if part.path(dir, dyOne, "dy_720x1280-h264-0") != path {
		t.Fatal("renewed URL lost a matching part")
	}
	alternatives := []string{
		part.path(dir, dyTwo, "dy_720x1280-h264-0"),
		part.path(dir, dyOne, "dy_1080x1920-h264-0"),
		part.path(dir, dyOne, "dy_720x1280-h265-0"),
		part.path(dir, dyOne, "dy_720x1280-h264-1"),
	}
	part.fileID = "replacement"
	alternatives = append(alternatives, part.path(dir, dyOne, "dy_720x1280-h264-0"))
	part.fileID, part.size = "track", 43
	alternatives = append(alternatives, part.path(dir, dyOne, "dy_720x1280-h264-0"))
	for _, other := range alternatives {
		if path == other {
			t.Fatal("reused bytes across works, formats or file identities")
		}
	}
	part.fileID, part.size = "", 42
	a := part.path(dir, dyOne, "dy_720x1280-h264-0")
	part.urls = []string{dyFile}
	b := part.path(dir, dyOne, "dy_720x1280-h264-0")
	if a == b || strings.Contains(a+b, "ephemeral") {
		t.Fatal("unknown identities were guessed or an address leaked")
	}
}

// 第一路只收到一部分，换备用地址时必须按原始字节偏移继续，不能重复拼接。
func TestDouyinTransferResume(t *testing.T) {
	src := append([]byte("\x00\x00\x00\x18ftypisom"), bytes.Repeat([]byte("A"), 256)...)
	for _, ignoreRange := range []bool{false, true} {
		dir := t.TempDir()
		piece := dyPiece{size: int64(len(src)), urls: []string{dyFile, dyFile + "-backup"}}
		path := filepath.Join(dir, "sample.part")
		calls := 0
		rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "https://www.douyin.com/" {
				t.Fatal("unexpected headers")
			}
			calls++
			if calls == 1 {
				res := dyHTTPBody(200, src[:80])
				res.ContentLength = int64(len(src))
				return res, nil
			}
			if req.URL.String() != piece.urls[1] || req.Header.Get("Range") != "bytes=80-" {
				t.Fatal("bad resume offset or mirror")
			}
			if ignoreRange {
				return dyHTTPBody(200, src), nil
			}
			res := dyHTTPBody(206, src[80:])
			res.Header.Set("Content-Range", fmt.Sprintf("bytes 80-%d/%d", len(src)-1, len(src)))
			return res, nil
		})
		if err := dyFetch(t.Context(), rt, piece, path, func(int64) {}); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		if calls != 2 || !bytes.Equal(src, got) {
			t.Fatal("wrong file after resume")
		}
		if err := dyFetch(t.Context(), rt, piece, path, func(int64) {}); err != nil || calls != 2 {
			t.Fatal("complete file was requested twice")
		}
	}
}

// 页面没给出文件大小，且上次已经写完最后一字节。只有服务端明确确认长度才移交媒体校验。
func TestDouyinResumeAtEnd(t *testing.T) {
	src := append([]byte("\x00\x00\x00\x18ftypisom"), bytes.Repeat([]byte("A"), 20)...)
	for _, total := range []string{"32", "33", "032", "bad"} {
		path := filepath.Join(t.TempDir(), "sample.part")
		if err := os.WriteFile(path, src, 0600); err != nil {
			t.Fatal(err)
		}
		rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Range") != "bytes=32-" {
				t.Fatal("incorrect position")
			}
			r := dyHTTPBody(416, nil)
			r.Header.Set("Content-Range", "bytes */"+total)
			return r, nil
		})
		var size int64
		err := dyFetch(t.Context(), rt, dyPiece{urls: []string{dyFile}}, path, func(n int64) { size = n })
		if (err == nil) != (total == "32") || err == nil && size != 32 {
			t.Error("incorrect range handling", total, err)
		}
	}
}

// 即使初始地址受信，也不能跟随到其他站点。拒绝 HTML 错误页和错误区间，不写入任意内容。
func TestDouyinTransferBoundaries(t *testing.T) {
	for _, status := range []int{302, 403, 200, 206} {
		calls := 0
		path := filepath.Join(t.TempDir(), "sample.part")
		rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls != 1 {
				t.Fatal("followed external redirect")
			}
			r := dyHTTPBody(status, []byte("<html>fake video</html>"))
			r.Header.Set("Location", "https://invalid.example/private")
			r.Header.Set("Content-Range", "bytes 1-23/24")
			return r, nil
		})
		err := dyFetch(t.Context(), rt, dyPiece{urls: []string{dyFile}}, path, func(int64) {})
		if err == nil || strings.Contains(err.Error(), "ephemeral") || calls != 1 {
			t.Error("untrusted reply accepted or URL leaked", status)
		}
		if b, _ := os.ReadFile(path); len(b) != 0 {
			t.Fatal("wrote invalid content")
		}
	}
}

func TestDouyinTransferMedia(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN for FFmpeg transfer test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	generate := func(name string, args ...string) []byte {
		path := filepath.Join(dir, name)
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "ffmpeg.exe"), append(append([]string{"-nostdin", "-v", "error"}, args...), path)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg test media: %s, %v", out, err)
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) < 100 {
			t.Fatal("test video missing")
		}
		return data
	}
	src := generate("src.mp4", "-f", "lavfi", "-i", "testsrc2=size=360x640:rate=12:duration=2", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:v", "mpeg4", "-q:v", "9", "-c:a", "aac", "-threads", "2", "-shortest")
	vid := generate("v.mp4", "-i", filepath.Join(dir, "src.mp4"), "-an", "-c", "copy")
	aud := generate("a.m4a", "-i", filepath.Join(dir, "src.mp4"), "-vn", "-c", "copy")
	for _, mode := range []string{"mp4", "split", "truncated", "missing-audio", "silent", "no-audio", "wrong-resolution", "cancel", "audio-only", "extract", "audio-silent", "wrong-codec"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := parallelFixture(t)
			p.bin = bin
			task := newTask([]string{dyPage})
			if p.prepareParts() != nil || os.MkdirAll(p.out(task), 0700) != nil {
				t.Fatal("prepare")
			}
			if mode == "extract" || mode == "audio-only" || mode == "audio-silent" {
				task.Mode = "audio"
				task.Selection = []int{0}
				task.Expanded = true
			}
			split := mode == "split" || mode == "no-audio" || mode == "audio-only"
			video, audio := src, aud
			if split || mode == "missing-audio" || mode == "silent" || mode == "audio-silent" {
				video = vid
			}
			if mode == "no-audio" {
				audio = vid
			}
			track := douyinTrack{Width: 360, Height: 640, Codec: "unknown", FileID: "video", URLs: []string{dyFile}, Size: int64(len(video)), Split: split}
			track.NeedAudio = mode != "silent"
			if mode == "wrong-codec" {
				track.Codec = "h264"
				task.Codec = "H.264"
			}
			if split {
				track.Audio = &douyinAudio{FileID: "audio", URLs: []string{dyFile + "-audio"}, Size: int64(len(audio))}
			}
			duration := int64(2000)
			if mode == "truncated" {
				duration = 120000
			}
			if mode == "wrong-resolution" {
				track.Width = 1080
			}
			play := dySession(ctx, func(_ context.Context, q douyinQuery) douyinResult {
				return douyinResult{ID: q.ID, State: "ok", Duration: duration, Title: " ..\\..\\danger<>/:*? 测试 ", Tracks: []douyinTrack{track}}
			})
			run, stop := context.WithCancel(play)
			defer stop()
			rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() == dyFile {
					if mode == "audio-only" {
						t.Fatal("requested video when paired audio exists")
					}
					return dyHTTPBody(200, video), nil
				}
				return dyHTTPBody(200, audio), nil
			})
			v := view{Link: 1, Links: 1}
			fn := func(s view) {
				if mode == "cancel" && s.Status == "downloading" {
					stop()
				}
			}
			err := douyinAttempt(run, p, task, 0, &v, fn, rt)
			if mode == "audio-only" || mode == "extract" {
				files, _ := filepath.Glob(filepath.Join(p.out(task), "*.m4a"))
				if err != nil || len(files) != 1 || !validAudio(ctx, p, files[0], duration) || p.verifiedCount(task, 0) != 1 {
					t.Fatalf("audio %s: %v", mode, err)
				}
				return
			}
			ok := mode == "split" || mode == "mp4" || mode == "silent"
			if (err == nil) != ok || strings.Contains(v.Message, "ephemeral") {
				t.Fatalf("unexpected result %v %q", err, v.Message)
			}
			if (mediaCount(p.out(task)) == 1) != ok || (archiveCount(p.archive(0)) == 1) != ok {
				t.Fatal("invalid completion status")
			}
			if !ok {
				return
			}
			files, _ := filepath.Glob(filepath.Join(p.out(task), "*.mp4"))
			if len(files) != 1 || !strings.Contains(filepath.Base(files[0]), dyOne) {
				t.Fatal("output name lost ID")
			}
			got, _ := os.ReadFile(files[0])
			if !split && !bytes.Equal(video, got) {
				t.Fatal("full MP4 was modified")
			}
			if err := douyinAttempt(run, p, task, 0, &v, fn, rt); err != nil || archiveCount(p.archive(0)) != 1 || mediaCount(p.out(task)) != 1 {
				t.Fatal("duplicate after retry")
			}
		})
	}
}

// 移动成品和保存归档之间断电，重试时只认可字节相同的成品，绝不覆盖同名的其他文件。
func TestDouyinPublishResume(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "file.part"), filepath.Join(dir, "same.mp4")
	if os.WriteFile(src, []byte("same"), 0600) != nil || os.WriteFile(dst, []byte("mine"), 0600) != nil {
		t.Fatal("setup")
	}
	if dyPublish(t.Context(), src, dst) == nil {
		t.Fatal("replaced existing file")
	}
	data, _ := os.ReadFile(dst)
	if string(data) != "mine" {
		t.Fatal("overwritten")
	}
	if os.WriteFile(src, data, 0600) != nil || dyPublish(t.Context(), src, dst) != nil {
		t.Fatal("could not confirm previously saved file")
	}
}
