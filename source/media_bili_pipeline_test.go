package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 本机生成两秒素材，模拟已核验分 P 的元数据和附件；不访问真实站点。
// 四或五种语言分别生成 9 / 11 条字幕轨、8 / 9 个独立附件，并内嵌章节和封面。
func TestExportPipelineBiliBoth(t *testing.T) {
	for _, count := range []int{4, 5} {
		t.Run(fmt.Sprintf("%d tracks", 2*count+1), func(t *testing.T) {
			checkBiliExport(t, count)
		})
	}
}

func checkBiliExport(t *testing.T, count int) {
	p, b, f := newAttachmentFixture(t, false)
	b.URLs[0] = biliHome + "video/BV1GJ411x7h7"
	b.CIDs = batchList[int64]{22}
	b.OutputVersion, b.SaveMode, b.VideoFormat = 1, "both", "auto"
	b.Cover, b.Chapters = true, true
	b.Subtitles = []string{"zh-Hans", "zh-Hant", "en", "ja", "ko"}[:count]
	b.Danmaku = []string{"ass", "xml", "json"}
	const stem = "第 01 集 - 组合轨"
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.out(b), 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "sample.mp4")
	if err := os.WriteFile(src, f.media, 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.saveInput(t.Context(), b, 0, src, stem+".mp4", 96, "", ""); err != nil {
		t.Fatal("保存原视频", err)
	}
	calls := make(map[string]int)
	transport := dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("不应附加凭据")
		}
		var data []byte
		key := r.URL.Host + r.URL.Path
		calls[key]++
		switch {
		case key == "api.bilibili.com/x/web-interface/view":
			data = []byte(`{"data":{"bvid":"BV1GJ411x7h7","pic":"https://i0.hdslb.com/cover.png","pages":[{"page":1,"cid":22}]}}`)
		case key == "i0.hdslb.com/cover.png":
			data = f.poster
		case strings.HasPrefix(key, "aisubtitle.hdslb.com/"):
			data = []byte(fmt.Sprintf(`{"body":[{"from":0.04,"to":1.9,"content":"字幕 %s"}]}`, r.URL.Path[1:]))
		case key == "comment.bilibili.com/22.xml":
			data = []byte(sampleDanmakuXML)
		default:
			t.Fatal("请求了意外资源")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	prev := http.DefaultTransport
	defer func() { http.DefaultTransport = prev }()
	http.DefaultTransport = transport
	ctx := context.WithValue(t.Context(), attachmentTransportKey{}, transport)
	ctx = usingBili(ctx, func(_ context.Context, q biliQuery) biliResult {
		if q.BVID != "BV1GJ411x7h7" || q.CID != 22 || q.Download {
			t.Fatal("错误的分集或重复视频请求")
		}
		if !q.Subtitles {
			calls["play"]++
			return sampleBili(t)
		}
		calls["subtitles"]++
		reply := biliResult{Access: "login", ViewPoints: json.RawMessage(`[{"from":0,"to":1,"content":"序章"},{"from":1,"to":2,"content":"正片"}]`)}
		for _, lang := range b.Subtitles {
			reply.Subtitles = append(reply.Subtitles, biliSubtitle{Lan: lang, URL: "https://aisubtitle.hdslb.com/" + lang})
		}
		return reply
	})
	var v view
	if !p.finalizeOutput(ctx, b, 0, &v, func(view) {}) || v.Completed != 1 || v.Warning != "" {
		t.Fatal("导出失败", v.Message, v.Warning, calls)
	}
	if len(calls) != count+5 {
		t.Fatal("缺失来源元数据或附件", calls)
	}
	for key, n := range calls {
		if n != 1 {
			t.Fatalf("重复请求 %s %d 次", key, n)
		}
	}
	h := p.history()
	entry, ok := h.capture(b, 0)
	if !ok || h.validate([]historyEntry{entry}) != nil || !entry.compatibleOutput(b, 0) || entry.File.Name != stem+".mkv" ||
		!entry.File.Processed || !entry.Chapters || !entry.Cover || entry.SaveMode != "both" || !slices.Equal(entry.Subtitles, b.Subtitles) ||
		!slices.Equal(entry.Danmaku, b.Danmaku) || len(entry.Extras) != count+4 || entry.dir() != p.out(b) || filepath.Base(entry.dir()) != b.ID {
		t.Fatal("历史记录丢失附件或目标目录", ok, entry)
	}
	out, err := os.ReadDir(entry.dir())
	if err != nil || len(out) != count+5 {
		t.Fatal("导出目录应只有成品与独立文件", err, out)
	}
	want := map[string]string{"cover": ".cover.png", "danmaku-ass": ".danmaku.ass", "danmaku-xml": ".danmaku.xml", "danmaku-json": ".danmaku.json"}
	for _, lang := range b.Subtitles {
		want[lang] = "." + lang + ".srt"
	}
	for key, suffix := range want {
		sidecar := entry.Extras[key]
		path := filepath.Join(entry.dir(), stem+suffix)
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 || sidecar.Name != stem+suffix || sidecar.Staged ||
			(key == "cover" && !bytes.Equal(data, f.poster)) ||
			(strings.HasSuffix(suffix, ".srt") && !bytes.Contains(data, []byte("字幕 "+key))) ||
			(isDanmaku(key) && !bytes.Contains(data, []byte("反向"))) {
			t.Fatal("附件内容或名称不符", key, err)
		}
	}
	file := filepath.Join(entry.dir(), entry.File.Name)
	// 原始测试片长两秒，每秒 8 帧。检查成品可全部解码，不能只检查容器头。
	decode := dyTool(ctx, p, "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-protocol_whitelist", "file",
		"-i", file, "-map", "0:V:0", "-fps_mode", "passthrough", "-f", "framehash", "pipe:1")
	frames, err := decode.Output()
	if err != nil || bytes.Count(frames, []byte("\n0,")) != 16 {
		t.Fatal("视频逐帧解码失败", err)
	}
	report, err := readExportReport(ctx, p, file)
	if err != nil || len(report.Chapters) != 2 || report.Chapters[0].Tags.Title != "序章" ||
		report.Chapters[1].Tags.Title != "正片" || exportMS(report.Chapters[1].Start) != 1000 {
		t.Fatal("章节读取", err, report.Chapters)
	}
	tracks := map[string]string{"弹幕": "ass"}
	languages := map[string]string{}
	for _, lang := range b.Subtitles {
		tracks[subtitleLabels[lang]] = "subrip"
		tracks[subtitleLabels[lang]+"＋弹幕"] = "ass"
		languages[subtitleLabels[lang]] = lang
	}
	for index, stream := range report.Streams {
		if stream.Type == "subtitle" {
			title := stream.Tags.Title
			if tracks[title] != stream.Codec || stream.Codec == "" {
				t.Fatal("字幕轨名称或类型", stream)
			}
			// 逐轨读回实际文本，确认组合轨没有串用其他语言或丢失滚动弹幕。
			lang := languages[strings.TrimSuffix(title, "＋弹幕")]
			format := stream.Codec
			if format == "subrip" {
				format = "srt"
			}
			cmd := dyTool(ctx, p, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "file",
				"-i", file, "-map", fmt.Sprintf("0:%d", index), "-c:s", "copy", "-f", format, "pipe:1")
			data, err := cmd.Output()
			if err != nil || bytes.Contains(data, []byte(`\move(`)) != (format == "ass") ||
				bytes.Contains(data, []byte("字幕 ")) != (lang != "") ||
				lang != "" && (!bytes.Contains(data, []byte("字幕 "+lang)) || stream.Tags.Language != exportLanguage(lang)) {
				t.Fatal("轨道内容错误", title, err)
			}
			delete(tracks, title)
		}
	}
	if len(tracks) != 0 {
		t.Fatal("缺少字幕轨", tracks)
	}
	pictures := 0
	for _, stream := range sampleMedia(ctx, p, file, mediaDemuxer(file)).Streams {
		if stream.Type == "video" && stream.Disposition.Picture != 0 {
			pictures++
		}
	}
	if pictures != 1 {
		t.Fatal("内嵌封面丢失")
	}
}
