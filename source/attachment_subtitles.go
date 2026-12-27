package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type attachmentTrack struct {
	URL, Data, Ext string
	lang           string
	auto           bool
}

// 下载选项、历史回执和附件文件名共用同一份字幕语言表。
var subtitleLabels = map[string]string{
	"auto": "字幕", "zh-Hans": "简体中文字幕", "zh-Hant": "繁体中文字幕",
	"en": "英语字幕", "ja": "日语字幕", "ko": "韩语字幕",
}

func attachmentLabel(kind string) string {
	switch kind {
	case "chapters":
		return "章节"
	case "danmaku-ass", "danmaku-xml", "danmaku-json":
		return strings.ToUpper(strings.TrimPrefix(kind, "danmaku-")) + " 弹幕"
	case "cover":
		return "封面"
	case "caption":
		return "文案"
	}
	return subtitleLabels[kind]
}

func (s *attachmentSource) addTracks(groups map[string][]attachmentTrack, auto bool) {
	for lang, formats := range groups {
		if lang == "" || len(lang) > 48 || lang == "live_chat" {
			continue
		}
		for _, track := range formats[:min(24, len(formats))] {
			track.lang, track.auto = lang, auto
			if track.Ext == "" {
				if u := webURL(track.URL); u != nil {
					track.Ext = strings.TrimPrefix(path.Ext(u.Path), ".")
				}
			}
			track.Ext = strings.ToLower(track.Ext)
			// 只从专门的 bilibili 接口接受 BCC。
			if track.Ext == "bcc" {
				continue
			}
			if len(s.tracks) >= 8192 {
				return
			}
			s.tracks = append(s.tracks, track)
		}
	}
}

// 中文繁简独立匹配。没有地区或文字标记的中文轨道只参加自动选择。
func attachmentLanguage(raw string) string {
	tag := strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(raw), "_", "-"), "ai-")
	lang, _, _ := strings.Cut(tag, "-")
	switch lang {
	case "zh", "cmn":
		for _, part := range strings.Split(tag, "-") {
			switch part {
			case "hant", "tw", "hk", "mo":
				return "zh-Hant"
			case "hans", "cn", "sg", "my":
				return "zh-Hans"
			}
		}
		return "zh"
	case "eng":
		return "en"
	case "jpn", "jp":
		return "ja"
	case "kor", "kr":
		return "ko"
	}
	return lang
}

func (s attachmentSource) subtitle(ctx context.Context, p locations, client *http.Client, kind string, langOut ...*string) ([]byte, string) {
	if subtitleLabels[kind] == "" {
		return nil, "语言选项无效。"
	}
	type choice struct {
		track attachmentTrack
		rank  int
	}
	var options []choice
	present := false
	for _, track := range s.tracks {
		language := attachmentLanguage(track.lang)
		if kind != "auto" && kind != language {
			continue
		}
		present = true
		format := slices.Index([]string{"bcc", "srt", "vtt", "webvtt", "ass", "ssa"}, track.Ext)
		if format < 0 || (track.Data == "" && !s.allowed(track.URL)) {
			continue
		}
		rank := format
		if track.auto {
			rank += 10
		}
		if kind == "auto" && language != "zh-Hans" && language != "zh-Hant" && language != "zh" {
			rank += 20
		}
		options = append(options, choice{track, rank})
	}
	if !present {
		return nil, "未提供。"
	}
	if len(options) == 0 {
		return nil, "没有可用的格式或地址。"
	}
	slices.SortStableFunc(options, func(a, b choice) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.track.lang, b.track.lang))
	})
	for _, c := range options[:min(4, len(options))] {
		if ctx.Err() != nil {
			break
		}
		t := c.track
		var data []byte
		if t.Data != "" && len(t.Data) <= attachmentTextLimit {
			data = []byte(t.Data)
		} else {
			data = s.read(ctx, client, t.URL, attachmentTextLimit)
		}
		if result := convertAttachmentSRT(ctx, p, t.Ext, data); len(result) > 0 {
			if kind == "auto" && len(langOut) > 0 && langOut[0] != nil {
				*langOut[0] = attachmentLanguage(t.lang)
			}
			return result, ""
		}
	}
	return nil, "获取或转换失败。"
}

func attachmentTime(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func biliAttachmentSRT(data []byte) []byte {
	var bcc struct {
		Body []struct {
			From, To *float64
			Content  string
		}
	}
	if json.Unmarshal(data, &bcc) != nil || len(bcc.Body) > 50000 {
		return nil
	}
	var out bytes.Buffer
	n := 0
	for _, cue := range bcc.Body {
		if cue.From == nil || cue.To == nil || *cue.From < 0 || *cue.To <= *cue.From || *cue.To > 3600000 {
			continue
		}
		start, end := int64(math.Round(*cue.From*1000)), int64(math.Round(*cue.To*1000))
		text := strings.TrimSpace(strings.ReplaceAll(cue.Content, "\x00", ""))
		if end <= start || text == "" {
			continue
		}
		n++
		fmt.Fprintf(&out, "%d\r\n%s --> %s\r\n", n, attachmentTime(start), attachmentTime(end))
		for _, line := range strings.FieldsFunc(text, func(c rune) bool { return c == '\n' || c == '\r' }) {
			if strings.TrimSpace(line) != "" {
				out.WriteString(line)
				out.WriteString("\r\n")
			}
		}
		out.WriteString("\r\n")
		if out.Len() > attachmentTextLimit {
			return nil
		}
	}
	return out.Bytes()
}

func convertAttachmentSRT(ctx context.Context, p locations, ext string, data []byte) []byte {
	if ctx.Err() != nil || len(data) == 0 || len(data) > attachmentTextLimit {
		return nil
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if ext == "bcc" {
		return biliAttachmentSRT(data)
	}
	demux := map[string]string{"vtt": "webvtt", "webvtt": "webvtt", "srt": "srt", "ass": "ass", "ssa": "ass"}[ext]
	if demux == "" {
		return nil
	}
	// 只允许从标准输入读取给定文本格式。远端文件名、地址和协议不交给 FFmpeg。
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := dyTool(ctx, p, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "pipe", "-f", demux,
		"-i", "pipe:0", "-map", "0:s:0", "-c:s", "srt", "-f", "srt", "pipe:1")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	result, err := io.ReadAll(io.LimitReader(out, attachmentTextLimit+1))
	if err != nil || len(result) > attachmentTextLimit {
		cancel()
	}
	if cmd.Wait() != nil || ctx.Err() != nil || !utf8.Valid(result) || !bytes.Contains(result, []byte(" --> ")) {
		return nil
	}
	return result
}
