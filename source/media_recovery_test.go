package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestExportDouyin(t *testing.T) {
	for _, format := range []string{"mkv", "mp4", "mp3", "flac", "wav", "original"} {
		t.Run(format, func(t *testing.T) {
			p, b, f := newAttachmentFixture(t, false)
			b.URLs[0] = dyPage
			b.OutputVersion = 1
			if format == "mkv" || format == "mp4" {
				b.VideoFormat, b.SaveMode, b.Caption, b.Chapters = format, "embed", true, true
				b.Danmaku = []string{"ass"}
				if !slices.Equal(b.extras(0), []string{"caption", "cover"}) {
					t.Fatal("不适用的附件", b.extras(0))
				}
			} else {
				b.Mode, b.AudioFormat, b.Cover, b.Subtitles = "audio", format, false, nil
			}
			if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil {
				t.Fatal("测试准备失败")
			}
			track := douyinTrack{Width: 160, Height: 96, Codec: "unknown", FileID: "video", URLs: []string{dyFile}, Size: int64(len(f.media)), NeedAudio: true}
			ctx := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult {
				return douyinResult{ID: q.ID, State: "ok", Duration: 2000, Title: "示例", Caption: dyCaptionSample, Cover: dyPicRoot + "cover.png", Tracks: []douyinTrack{track}}
			})
			rt := dyTestHTTP(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == dyFile {
					return dyHTTPBody(200, f.media), nil
				}
				if r.URL.Path == "/cover.png" {
					return dyHTTPBody(200, f.poster), nil
				}
				return dyHTTPBody(404, nil), nil
			})
			ctx = context.WithValue(ctx, attachmentTransportKey{}, rt)
			v := view{Link: 1, Links: 1}
			fn := func(view) {}
			if err := douyinAttempt(ctx, p, b, 0, &v, fn, rt); err != nil {
				t.Fatal(err, v.Message)
			}
			if !p.finalizeOutput(ctx, b, 0, &v, fn) {
				t.Fatal("成品核验失败", v.Message)
			}
			media := p.verifiedMedia(b, 0)
			ext := format
			if format == "original" {
				ext = "m4a"
			}
			if len(media) != 1 || media[0].Staged || filepath.Ext(media[0].Name) != "."+ext {
				t.Fatal("输出格式", media)
			}
			if b.Mode != "" {
				return
			}
			files, err := p.readSidecars(0)
			if err != nil || len(files) != 2 || !files["cover"].Staged || files["caption"].Staged {
				t.Fatal("附件", files, err)
			}
			text, err := os.ReadFile(filepath.Join(p.out(b), files["caption"].Name))
			if err != nil || string(text) != dyCaptionSample {
				t.Fatal("文案", err)
			}
			r, err := readExportReport(ctx, p, filepath.Join(p.out(b), media[0].Name))
			if err != nil || len(r.Streams) != 3 {
				t.Fatal("封面", r.Streams, err)
			}
		})
	}
}

// 仅让探测器可用，模拟封装工具退出。补齐时严禁重新访问来源。
func TestExportMuxFailureAndRepair(t *testing.T) {
	p, b, f := newAttachmentFixture(t, false)
	b.OutputVersion, b.VideoFormat, b.SaveMode = 1, "mp4", "embed"
	b.Subtitles = nil
	if p.prepareParts() != nil || os.MkdirAll(p.out(b), 0700) != nil {
		t.Fatal("准备失败")
	}
	src := filepath.Join(t.TempDir(), "source.mp4")
	if os.WriteFile(src, f.media, 0600) != nil || p.saveInput(t.Context(), b, 0, src, "原件.mp4", 96, "", "") != nil {
		t.Fatal("原视频")
	}
	d, err := p.makeMaterials(b, 0)
	if err != nil {
		t.Fatal(err)
	}
	name := "原件.cover.png"
	if os.WriteFile(filepath.Join(d, name), f.poster, 0600) != nil {
		t.Fatal("封面写入失败")
	}
	cover, err := sidecarInfo(d, "cover", name)
	cover.Staged = true
	if err != nil || saveBoundedJSON(p.sidecarPath(0), sidecarFiles{"cover": cover}, sidecarBytes) != nil {
		t.Fatal("封面回执")
	}
	broken := p
	broken.bin = t.TempDir()
	data, err := os.ReadFile(filepath.Join(p.bin, "ffprobe.exe"))
	if err != nil || os.WriteFile(filepath.Join(broken.bin, "ffprobe.exe"), data, 0600) != nil {
		t.Fatal("探测器")
	}
	v := view{}
	if broken.finalizeOutput(t.Context(), b, 0, &v, func(view) {}) || !v.Partial || !strings.Contains(v.Message, "封装") {
		t.Fatal("缺少部分完成提示", v.Message)
	}
	if !p.finalizeOutput(t.Context(), b, 0, &v, func(view) {}) {
		t.Fatal("本地重试", v.Message)
	}
	media := p.verifiedMedia(b, 0)
	if len(media) != 1 || media[0].Name != "原件 (已补齐).mp4" || !media[0].Processed || f.video.Load() != 0 || f.cover.Load() != 0 {
		t.Fatal("重新下载或改写原件", media)
	}
	if got, err := os.ReadFile(filepath.Join(p.out(b), "原件.mp4")); err != nil || !bytes.Equal(got, f.media) {
		t.Fatal("原视频被替换", err)
	}
}
