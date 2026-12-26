package main

import (
	"cmp"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// formatOption 是提供给浏览器的画质摘要。界面只提交行号和选项号，
// 内部 selector 由本地目录解析，恢复任务时重新校验。
type formatOption struct {
	Video      *videoMetrics `json:"video,omitempty"` // 可切换音轨时保留视频轨的大小和码率。
	FPS        float64       `json:"fps,omitempty"`
	AudioRate  int           `json:"audioRate,omitempty"`
	AudioSize  int64         `json:"audioSize,omitempty"`
	AudioCodec string        `json:"audioCodec,omitempty"`
	Language   string        `json:"language,omitempty"`
	Ext        string        `json:"ext"`
	Codec      string        `json:"codec,omitempty"`
	Width      int           `json:"width,omitempty"`
	Height     int           `json:"height,omitempty"`
	Edge       int           `json:"edge,omitempty"` // 竖屏视频按短边标注画质，保留原始宽高。
	Size       int64         `json:"size,omitempty"`
	Estimated  bool          `json:"estimated,omitempty"`
	Bitrate    int           `json:"bitrate,omitempty"` // 单位为千比特每秒。
	selector   string
	split      bool
}

// 独立音轨由同一条目的视频共用。界面只见摘要，不接收原始编号或播放地址。
type audioOption struct {
	AudioCodec string `json:"audioCodec,omitempty"`
	AudioRate  int    `json:"audioRate,omitempty"`
	AudioSize  int64  `json:"audioSize,omitempty"`
	Language   string `json:"language,omitempty"`
	Estimated  bool   `json:"estimated,omitempty"`
	selector   string
}

type videoMetrics struct {
	Size      int64 `json:"size,omitempty"`
	Bitrate   int   `json:"bitrate,omitempty"`
	Estimated bool  `json:"estimated,omitempty"`
}

// mediaFormat 只接收计算画质所需的元数据。文件大小以字节计，码率以千比特每秒计。
type mediaFormat struct {
	FPS      float64
	ID       string `json:"format_id"`
	Ext      string
	Width    int
	Height   int
	Video    string `json:"vcodec"`
	Audio    string `json:"acodec"`
	Language string
	TBR      float64
	VBR      float64
	ABR      float64
	Size     float64 `json:"filesize"`
	Approx   float64 `json:"filesize_approx"`
	DRM      any     `json:"has_drm"`
}

// 格式标记和扩展名分别限制字符集合，防止将整段下载器筛选表达式当作普通编号。
var formatToken = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,95}$`)
var extensionToken = regexp.MustCompile(`^[a-zA-Z0-9]{1,8}$`)
var trackLanguage = regexp.MustCompile(`^[a-zA-Z]{2,3}([-_][a-zA-Z0-9]{1,8}){0,3}$`)

// validFormat 只允许一个格式编号，或用一个加号连接的视频、音频编号。
func validFormat(s string) bool {
	a, b, split := strings.Cut(s, "+")
	return formatToken.MatchString(a) && (!split || formatToken.MatchString(b))
}

// usable 排除标记为受保护的流、无效尺寸和非媒体资源。尺寸未知时暂时保留零值。
func (f mediaFormat) usable() bool {
	return (f.DRM == nil || f.DRM == false) && formatToken.MatchString(f.ID) &&
		extensionToken.MatchString(f.Ext) && f.Ext != "mhtml" && f.Ext != "none" &&
		f.Height >= 0 && f.Height < 100000 && f.Width >= 0 && f.Width < 100000
}

// measure 优先使用精确字节数，其次是来源给出的近似值，最后根据时长和码率估算。
// 千比特每秒乘以秒数再乘 125 得到字节数，任何推算值都要保留估算标记。
func (f mediaFormat) measure(seconds float64) formatOption {
	out := formatOption{selector: f.ID, Ext: strings.ToUpper(f.Ext), Width: f.Width, Height: f.Height}
	out.Codec = codecLabel(f.Video)
	if f.FPS > 0 && f.FPS <= 1000 {
		out.FPS = math.Round(f.FPS*100) / 100
	}
	out.AudioCodec = audioLabel(f.Audio)
	if f.ABR > 0 && f.ABR < 100000 {
		out.AudioRate = int(math.Round(f.ABR))
	}
	rate := f.TBR
	if rate <= 0 {
		rate = f.VBR + f.ABR
	}
	switch {
	case f.Size > 0 && f.Size < 9e15:
		out.Size = int64(f.Size)
	case f.Approx > 0 && f.Approx < 9e15:
		out.Size = int64(f.Approx)
		out.Estimated = true
	case rate > 0 && seconds > 0 && seconds*rate*125 < 9e15:
		out.Size = int64(math.Round(seconds * rate * 125))
		out.Estimated = true
	}
	// 反推的码率只用于展示和排序，不能把近似文件大小变成精确值。
	if rate <= 0 && out.Size > 0 && seconds > 0 {
		rate = float64(out.Size) * 8 / seconds / 1000
	}
	if rate > 0 && rate < 1e9 {
		out.Bitrate = int(math.Round(rate))
	}
	return out
}

// estimateSizes 用检索列表中的时长补齐缺失的大小。仅在格式有可用码率时计算，
// 已有的精确值或近似值都要保留。
func (v *itemView) estimateSizes() {
	if (len(v.Options) == 0 && len(v.AudioTracks) == 0) || v.Duration == "" {
		return
	}
	parts := strings.Split(v.Duration, ":")
	if len(parts) > 3 {
		return
	}
	// 逐段按六十进制累加，首段以外的分、秒必须小于 60。
	seconds := 0
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n >= 3600000 || (i > 0 && n >= 60) {
			return
		}
		seconds = 60*seconds + n
		if seconds >= 3600000 {
			return
		}
	}
	estimate := func(rate int) (int64, bool) {
		m := (mediaFormat{TBR: float64(rate)}).measure(float64(seconds))
		return m.Size, m.Estimated
	}
	for i := range v.AudioTracks {
		a := &v.AudioTracks[i]
		if a.AudioSize == 0 && a.AudioRate > 0 {
			a.AudioSize, a.Estimated = estimate(a.AudioRate)
		}
	}
	for i := range v.Options {
		f := &v.Options[i]
		if video := f.Video; video != nil && len(v.AudioTracks) > 0 {
			if video.Size == 0 && video.Bitrate > 0 {
				video.Size, video.Estimated = estimate(video.Bitrate)
			}
			f.AudioSize = v.AudioTracks[0].AudioSize
			if f.Size == 0 {
				*f = combineAudio(*f, v.AudioTracks[0])
			}
			continue
		}
		if f.Size == 0 && f.Bitrate > 0 && seconds > 0 {
			f.Size, f.Estimated = estimate(f.Bitrate)
		}
	}
}

func (f mediaFormat) audioOption(seconds float64) audioOption {
	m := f.measure(seconds)
	a := audioOption{selector: f.ID, AudioCodec: m.AudioCodec, AudioSize: m.Size, AudioRate: cmp.Or(m.AudioRate, m.Bitrate), Estimated: m.Estimated}
	if trackLanguage.MatchString(f.Language) && f.Language != "und" {
		a.Language = f.Language
	}
	return a
}

func (a audioOption) standalone() formatOption {
	return formatOption{selector: a.selector, Ext: "M4A", AudioCodec: a.AudioCodec, AudioRate: a.AudioRate,
		AudioSize: a.AudioSize, Language: a.Language, Size: a.AudioSize, Bitrate: a.AudioRate, Estimated: a.Estimated}
}

// 用于稳定排序。两项同为首选或同为普通项时，继续比较下一字段。
func preferredFirst(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return -1
	}
	return 1
}

const maxFormatChoices = 48

// 有无损轨时优先无损，其次按音频码率降序。同档优先来源本来的选择，
// 最后按稳定编号排序，避免重试时因响应顺序变化切换音轨。
func rankedAudio(tracks []audioOption, preferred string) []audioOption {
	lossless := func(codec string) bool { return codec == "FLAC" || codec == "ALAC" }
	slices.SortStableFunc(tracks, func(a, b audioOption) int {
		var bySize int
		if a.AudioRate == 0 && b.AudioRate == 0 {
			bySize = cmp.Compare(b.AudioSize, a.AudioSize)
		}
		return cmp.Or(preferredFirst(lossless(a.AudioCodec), lossless(b.AudioCodec)),
			cmp.Compare(b.AudioRate, a.AudioRate), bySize,
			preferredFirst(a.selector == preferred, b.selector == preferred), cmp.Compare(a.selector, b.selector))
	})
	seen := make(map[string]bool, min(len(tracks), maxFormatChoices))
	unique := tracks[:0]
	for _, a := range tracks {
		if !seen[a.selector] {
			seen[a.selector] = true
			unique = append(unique, a)
			if len(unique) == maxFormatChoices {
				break
			}
		}
	}
	return unique
}

// 始终从原视频轨重新计算。任一轨缺少大小或码率时不显示合计。
func combineAudio(video formatOption, audio audioOption) formatOption {
	if video.Video == nil {
		video.Video = &videoMetrics{video.Size, video.Bitrate, video.Estimated}
	}
	base := video.Video
	id, _, _ := strings.Cut(video.selector, "+")
	video.selector = id + "+" + audio.selector
	video.AudioCodec, video.AudioSize, video.AudioRate, video.Language = audio.AudioCodec, audio.AudioSize, audio.AudioRate, audio.Language
	video.split = true
	video.Size, video.Estimated, video.Bitrate = 0, false, 0
	if base.Size > 0 && audio.AudioSize > 0 {
		video.Size = base.Size + audio.AudioSize
		video.Estimated = base.Estimated || audio.Estimated
	}
	if base.Bitrate > 0 && audio.AudioRate > 0 {
		video.Bitrate = base.Bitrate + audio.AudioRate
	}
	// 界面容器名称与下载阶段指定的合并格式保持一致。
	video.Ext = "MP4"
	return video
}

// 独立轨道与画质分开列出，避免同一视频因配音不同而重复出现、挤掉其他画质。
func formatChoices(raw string, selected string, seconds float64) ([]formatOption, int, []audioOption) {
	var formats []mediaFormat
	if json.Unmarshal([]byte(raw), &formats) != nil {
		return nil, 0, nil
	}
	videoID, preferredAudio, _ := strings.Cut(selected, "+")
	var tracks []audioOption
	for _, f := range formats {
		if f.Video != "none" || f.Audio == "none" || f.Audio == "" || !f.usable() {
			continue
		}
		tracks = append(tracks, f.audioOption(seconds))
	}
	tracks = rankedAudio(tracks, preferredAudio)
	if preferredAudio != "" && len(tracks) > 0 {
		selected = videoID + "+" + tracks[0].selector
	}
	var choices []formatOption
	type key struct {
		ext           string
		width, height int
		codec         string
		fps           float64
		split         bool
	}
	index := make(map[key]int)
	for _, f := range formats {
		if f.Video == "none" || (f.Height == 0 && f.Width == 0 && f.ID != videoID) || !f.usable() {
			continue
		}
		opt := f.measure(seconds)
		if f.Audio == "none" && len(tracks) > 0 {
			opt = combineAudio(opt, tracks[0])
		}
		// 保留同一尺寸下不同编码、帧率的选项，已选中的精确格式不能被后续重复项覆盖。
		k := key{opt.Ext, opt.Width, opt.Height, opt.Codec, opt.FPS, opt.split}
		if i, ok := index[k]; ok {
			if choices[i].selector != selected {
				choices[i] = opt
			}
		} else {
			index[k] = len(choices)
			choices = append(choices, opt)
		}
	}
	// 先按高度和宽度降序排列。相同分辨率优先展示 MP4，再按其他扩展名和码率排序。
	slices.SortStableFunc(choices, func(a, b formatOption) int {
		return cmp.Or(b.Height-a.Height, b.Width-a.Width,
			preferredFirst(a.Ext == "MP4", b.Ext == "MP4"), cmp.Compare(a.Ext, b.Ext), cmp.Compare(b.Bitrate, a.Bitrate))
	})
	// 限制单条消息携带的选项数。若默认格式落在截取范围外，保留它并修正从 1 开始的序号。
	preferred := slices.IndexFunc(choices, func(f formatOption) bool { return f.selector == selected })
	if preferred >= maxFormatChoices {
		choices[maxFormatChoices-1] = choices[preferred]
		preferred = maxFormatChoices - 1
	}
	return choices[:min(len(choices), maxFormatChoices)], preferred + 1, tracks
}
