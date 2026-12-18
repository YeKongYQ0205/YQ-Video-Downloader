package main

import (
	"context"
	"slices"
	"strings"
)

func validOutputOptions(mode, codec string, cover bool, subs []string) bool {
	if mode != "audio" && mode != "extras" && mode != "" || mode == "extras" && !cover && len(subs) == 0 {
		return false
	}
	if codec != "" && (mode != "" || codec != "H.264" && codec != "H.265" && codec != "AV1") {
		return false
	}
	if len(subs) > 5 {
		return false
	}
	for i, lang := range subs {
		switch lang {
		case "auto":
			if len(subs) > 1 {
				return false
			}
		case "zh-Hans", "zh-Hant", "en", "ja", "ko":
		default:
			return false
		}
		if slices.Contains(subs[:i], lang) {
			return false
		}
	}
	return true
}

func (t task) validOutputOptions() bool {
	if !validOutputOptions(t.Mode, t.Codec, t.Cover, t.Subtitles) {
		return false
	}
	if (t.Mode != "" || t.Codec != "" || t.Cover || len(t.Subtitles) > 0) && len(t.Selection) != len(t.URLs) {
		return false
	}
	if t.Mode == "extras" && (len(t.FormatIDs) > 0 || t.Naming == "") {
		return false
	}
	if t.Mode == "audio" && (len(t.ChosenCodecs) > 0 || slices.ContainsFunc(t.FormatIDs, func(id string) bool {
		return id != "" && !formatToken.MatchString(id)
	})) {
		return false
	}
	if len(t.ChosenCodecs) > 0 {
		if len(t.ChosenCodecs) != len(t.URLs) || len(t.FormatIDs) != len(t.URLs) {
			return false
		}
		for i, code := range t.ChosenCodecs {
			if code != "" && (codecLabel(code) != code || t.FormatIDs[i] == "") {
				return false
			}
		}
	}
	return true
}

func (t task) target(i int) videoTarget {
	v := videoTarget{url: t.URLs[i]}
	if i < len(t.Selection) {
		v.index = t.Selection[i]
	}
	if i < len(t.CIDs) {
		v.cid = t.CIDs[i]
	}
	return v
}

func (t task) expectedCodec(i int) string {
	if i < len(t.FormatIDs) && t.FormatIDs[i] != "" {
		if i < len(t.ChosenCodecs) {
			return t.ChosenCodecs[i]
		}
		return ""
	}
	return t.Codec
}

// 旧任务只包含视频格式或合并编号，新任务的仅音频模式允许保存单个音频编号。
func (t task) audioID(i int) string {
	if i >= len(t.FormatIDs) {
		return ""
	}
	if t.Mode == "audio" {
		return t.FormatIDs[i]
	}
	_, id, _ := strings.Cut(t.FormatIDs[i], "+")
	return id
}

func codecPreference(options []formatOption, q, codec string) int {
	fallback := 0
	for i, o := range options {
		if o.Codec != codec {
			continue
		}
		fallback = i + 1
		h := o.Height
		if o.Edge > 0 {
			h = o.Edge
		}
		if q == "720" && h > 720 || q == "1080" && h > 1080 {
			continue
		}
		return i + 1
	}
	return fallback
}

func audioLabel(raw string) string {
	raw = strings.ToLower(raw)
	if strings.HasPrefix(raw, "mp4a") {
		return "AAC"
	}
	switch raw {
	case "ec-3":
		return "EAC3"
	case "ac-3":
		return "AC3"
	case "aac", "flac", "alac", "mp3", "opus", "vorbis", "ac3", "eac3":
		return strings.ToUpper(raw)
	}
	return ""
}

func outputEstimate(item itemView, choice int, mode string) sizeEstimate {
	if mode == "extras" {
		return sizeEstimate{}
	}
	e := estimateItem(item, choice)
	if mode != "audio" {
		return e
	}
	var best int64
	for _, f := range item.Options {
		best = max(best, f.AudioSize)
	}
	if best > 0 {
		return sizeEstimate{Bytes: best, Estimated: true, Merge: true}
	}
	// 混流源仍需先下载再提取，按完整源的空间做保守预算。
	e.Merge, e.Estimated = true, true
	return e
}

func douyinCover(ctx context.Context, target videoTarget) (string, string) {
	kind, id := douyinTarget(target.url)
	if kind != "video" {
		return "", dyChanged
	}
	plan, msg := douyinResolve(ctx, id, "best", "", false)
	return plan.item.Thumbnail, msg
}

// 混流提取及明确指定编码时先在本项临时目录内核验，避免将错误格式发布到成品目录。
func (t task) stageMedia(i int) bool {
	return t.Naming != "" || t.Mode == "audio" || t.expectedCodec(i) != ""
}
