package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// 旧任务未指定选项时沿用原有行为，恢复时不再查当前偏好。
type MediaOptions struct {
	ExtraAudio      bool     `json:"extraAudio,omitempty"`
	SaveImages      *bool    `json:"saveImages,omitempty"`
	VideoFormat     string   `json:"videoFormat,omitempty"`
	AudioFormat     string   `json:"audioFormat,omitempty"`
	SaveMode        string   `json:"saveMode,omitempty"`
	Danmaku         []string `json:"danmaku,omitempty"`
	DanmakuExternal bool     `json:"danmakuExternal,omitempty"`
	Chapters        bool     `json:"chapters,omitempty"`
}

func (o MediaOptions) valid(mode string) bool {
	if !slices.Contains([]string{"", "auto", "mp4", "mkv"}, o.VideoFormat) || !slices.Contains([]string{"", "m4a", "mp3", "flac", "wav", "original"}, o.AudioFormat) || !slices.Contains([]string{"", "separate", "embed", "both"}, o.SaveMode) || len(o.Danmaku) > 3 ||
		o.ExtraAudio && (mode != "" || o.AudioFormat == "") || mode != "audio" && !o.ExtraAudio && o.AudioFormat != "" ||
		mode != "" && (o.Chapters || o.embed() || o.VideoFormat != "" && o.VideoFormat != "auto") {
		return false
	}
	for i, f := range o.Danmaku {
		if !isDanmaku("danmaku-"+f) || slices.Contains(o.Danmaku[:i], f) {
			return false
		}
	}
	conflict := o.VideoFormat == "mp4" && o.embed() && len(o.Danmaku) > 0
	return conflict == o.DanmakuExternal
}

// A missing flag denotes the pre-checkbox preference, where video included
// galleries and audio/attachments did not. Never consult current user settings
// when resuming an old task.
func (o MediaOptions) images(mode string) bool {
	if o.SaveImages != nil {
		return *o.SaveImages
	}
	return mode == ""
}

// Only the local copy is adjusted. A gallery and a video can now have
// different primary outputs in the same batch, including attachments alone.
func (t task) forItem(i int) task {
	if t.details(i).ImageCount > 0 {
		if t.images(t.Mode) {
			t.Mode = ""
		} else {
			t.Mode = "extras"
		}
		t.MediaOptions = MediaOptions{}
		t.Codec, t.Subtitles, t.FormatIDs, t.Specs, t.Direct = "", nil, nil, nil, nil
	} else if t.ExtraAudio && i < len(t.SkipParts) {
		switch t.SkipParts[i] {
		case "video":
			t.reuseVideoTrack = t.spec(i).Digest
			return t.audioOnly(i)
		case "audio":
			t.ExtraAudio, t.AudioFormat = false, ""
		}
	}
	return t
}

// A skip applies to the saved part only. Video-associated attachments
// were verified with the video, so the remaining audio needs no copy of them.
func (t task) audioOnly(i int) task {
	id := t.audioID(i)
	t.Mode, t.Codec, t.Cover, t.Caption = "audio", "", false, false
	t.ChosenCodecs, t.Direct, t.Subtitles, t.SkipParts = nil, nil, nil, nil
	t.MediaOptions = MediaOptions{AudioFormat: t.AudioFormat}
	t.Specs, t.FormatIDs = t.AudioSpecs, nil
	if id != "" {
		t.FormatIDs = make([]string, i+1)
		t.FormatIDs[i] = id
	}
	return t
}

func (o MediaOptions) embed() bool       { return o.SaveMode == "embed" || o.SaveMode == "both" }
func (o MediaOptions) customAudio() bool { return o.AudioFormat != "" && o.AudioFormat != "m4a" }
func isDanmaku(k string) bool            { return k == "danmaku-ass" || k == "danmaku-xml" || k == "danmaku-json" }
func (t task) hasComments(i int) bool    { return len(t.Danmaku) > 0 && biliTarget(t.URLs[i]) != "" }
func (t task) embedComments(i int) bool  { return t.embed() && !t.DanmakuExternal && t.hasComments(i) }
func (t task) chapterSource(i int) bool {
	kind, _ := douyinTarget(t.URLs[i])
	return t.Chapters && kind == ""
}
func (t task) videoOutput(i int) string {
	if t.embedComments(i) {
		return "mkv"
	}
	if t.VideoFormat == "auto" {
		return ""
	}
	return t.VideoFormat
}
func (t task) processVideo(i int) bool {
	if t.Mode != "" || t.album(i) {
		return false
	}
	kind, _ := douyinTarget(t.URLs[i])
	return t.videoOutput(i) != "" || t.chapterSource(i) || t.embed() && (t.Cover || len(t.Subtitles) > 0 && kind == "")
}
func (t task) internalAsset(k string) bool {
	if k == "chapters" {
		return true
	}
	if k == "caption" || t.Mode != "" {
		return false
	}
	if isDanmaku(k) {
		return t.embed() && !t.DanmakuExternal && (t.SaveMode == "embed" || k == "danmaku-ass" && !slices.Contains(t.Danmaku, "ass"))
	}
	return t.SaveMode == "embed"
}
func (t task) exportedExtras(i int) []string { return slices.DeleteFunc(t.extras(i), t.internalAsset) }
func (t task) updateEstimate(i int, duration string, sourceAudio int64) {
	e := &t.Estimates[i]
	if t.processVideo(i) {
		e.Merge = true
	}
	if !t.ExtraAudio && (t.Mode != "audio" || !t.customAudio()) {
		return
	}
	e.Merge, e.Estimated = true, true
	var sec int64
	for _, f := range strings.Split(duration, ":") {
		n, err := strconv.ParseInt(f, 10, 32)
		if err != nil || n < 0 || n >= 3600000 || sec >= 60000 {
			sec = 0
			break
		}
		sec = sec*60 + n
	}
	// 无损成品按立体声 48kHz/24bit 估算。
	var audioBytes int64
	switch t.AudioFormat {
	case "wav", "flac":
		audioBytes = sec * 288000
	case "mp3":
		audioBytes = sec * 40000
	case "original":
		audioBytes = sec * 288000
	default:
		audioBytes = sec * 32000
	}
	if t.ExtraAudio {
		if e.Bytes > 0 {
			if sourceAudio > 0 && (t.AudioFormat == "original" || audioBytes == 0) {
				audioBytes = sourceAudio
			}
			t.AudioBytes[i] = audioBytes
			e.Bytes += audioBytes
		}
	} else if t.AudioFormat != "original" {
		e.Bytes = max(e.Bytes, audioBytes)
	}
}

// A failed export may have published only the original film. This also
// reconciles old receipts in memory. Only separate sidecars survived.
func (e *historyEntry) checkExport() {
	if e.Mode != "" || e.File.Processed {
		return
	}
	e.VideoFormat = ""
	if !e.embed() && !e.Chapters {
		return
	}
	e.SaveMode, e.DanmakuExternal, e.Chapters = "separate", false, false
	e.Cover = e.Extras["cover"].Name != ""
	e.AutoLanguage = e.Extras["auto"].Language
	e.Subtitles = slices.DeleteFunc(e.Subtitles, func(k string) bool { return e.Extras[k].Name == "" })
	e.Danmaku = slices.DeleteFunc(e.Danmaku, func(k string) bool { return e.Extras["danmaku-"+k].Name == "" })
}

func (e *historyEntry) compatibleOutput(t task, i int) bool {
	if t.Mode == "audio" {
		return cmp.Or(t.AudioFormat, "m4a") == cmp.Or(e.AudioFormat, "m4a")
	}
	if t.Mode != "" || t.album(i) {
		return true
	}
	if target := t.videoOutput(i); target != "" && !strings.HasSuffix(strings.ToLower(e.File.Name), "."+target) {
		return false
	}
	if t.chapterSource(i) && !e.Chapters {
		return false
	}
	if t.embed() {
		kind, _ := douyinTarget(t.URLs[i])
		if t.Cover && !(e.embed() && e.Cover) {
			return false
		}
		if kind == "" {
			for _, lang := range t.Subtitles {
				if !e.embed() || !slices.Contains(e.Subtitles, lang) {
					return false
				}
			}
		}
		if t.embedComments(i) && !(e.embed() && !e.DanmakuExternal && len(e.Danmaku) > 0) {
			return false
		}
	}
	return true
}
