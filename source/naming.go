package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 使用字面量替换，不把用户模板交给命令解释器或下载器。空模板保留旧版命名。
var nameToken = regexp.MustCompile(`\{(?:剧名|集号|标题|画质|编码|序号|作者|发布日期|来源|音质)\}`)
var numberedPrefix = regexp.MustCompile(`^\{序号\}(?:$|[^0-9{])`)

const invalidFilename = `\/:*?"<>|`
const namingHelp = "请使用 80 字以内的命名模板，至少包含一个有效字段，勿输入路径或特殊符号。"
const maxStemRunes = 90

// 只在超长时分配新字符串，最后一个码点留给省略号。
func shorten(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	last := 0
	for i := range text {
		if limit == 0 {
			return text[:last] + "…"
		}
		last = i
		limit--
	}
	return text
}

func filenameRune(r rune) rune {
	if r < 32 || strings.ContainsRune(invalidFilename, r) {
		return '_'
	}
	return r
}

func validNaming(s string) bool {
	if s == "" {
		return true
	}
	if cleanTitle(s) != s || len([]rune(s)) > 80 || strings.ContainsAny(s, invalidFilename+"%") {
		return false
	}
	literal := nameToken.ReplaceAllString(s, "")
	return literal != s && !strings.ContainsAny(literal, "{}")
}

// 界面与断点中只保留规范化的编码标签，不保存原始媒体描述。
func codecLabel(codec string) string {
	c := strings.ToLower(codec)
	switch {
	case strings.HasPrefix(c, "avc"), c == "h.264", c == "h264":
		return "H.264"
	case strings.HasPrefix(c, "hev"), strings.HasPrefix(c, "hvc"), c == "h.265", c == "h265":
		return "H.265"
	case strings.HasPrefix(c, "av01"), c == "av1":
		return "AV1"
	case strings.HasPrefix(c, "vp09"), c == "vp9":
		return "VP9"
	case c == "vp8":
		return "VP8"
	case c == "mpeg4", c == "mpeg-4", strings.HasPrefix(c, "mp4v"):
		return "MPEG-4"
	case c == "mpeg2video", c == "mpeg-2":
		return "MPEG-2"
	case c == "theora":
		return "Theora"
	}
	return ""
}

// bilibili 和抖音使用北京时间。可选时间戳可能是秒、毫秒或未定，
// 不因缺少命名信息而丢弃整个投稿或番剧列表。
type publicationTime int64

func (stamp *publicationTime) UnmarshalJSON(raw []byte) error {
	*stamp = 0
	n, err := strconv.ParseInt(strings.Trim(string(raw), `"`), 10, 64)
	if err != nil || n <= 0 || n > 253402300799999 {
		return nil
	}
	if n >= 1_000_000_000_000 {
		n /= 1000
	}
	if n <= 253402300799 {
		*stamp = publicationTime(n)
	}
	return nil
}

func (stamp publicationTime) date() string {
	if stamp == 0 {
		return ""
	}
	return time.Unix(int64(stamp), 0).In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly)
}

type nameFields struct {
	Author    string `json:"author,omitempty"`
	Published string `json:"published,omitempty"`
	Source    string `json:"source,omitempty"`
	Audio     string `json:"audio,omitempty"`
	Series    string `json:"series,omitempty"`
	Episode   string `json:"episode"`
	Title     string `json:"title"`
	Height    int    `json:"height,omitempty"`
	Codec     string `json:"codec,omitempty"`
	Numbered  bool   `json:"numbered,omitempty"` // 旧任务沿用原先的两位批次序号
	Duplicate int    `json:"duplicate,omitempty"`
}

func (r candidate) nameFields(original, choice int, selected formatOption) nameFields {
	item := r.item
	if r.target.index > 0 {
		original = r.target.index
	}
	title := cleanTitle(item.Title)
	if ext := filepath.Ext(title); savedMedia(strings.ToLower(ext)) {
		title = cleanTitle(strings.TrimSuffix(title, ext))
	}
	f := nameFields{Series: cleanTitle(item.Series), Episode: cmp.Or(cleanTitle(item.Episode), strconv.Itoa(original)), Title: cmp.Or(title, "视频"), Height: item.Height, Codec: codecLabel(item.Codec)}
	f.Author, f.Published, f.Source = cleanTitle(item.Author), cleanTitle(item.Published), cleanTitle(item.Source)
	if strings.HasSuffix(f.Source, ".bilibili.com") {
		f.Source = "bilibili"
	}
	if choice == 0 {
		choice = item.Preferred
	}
	if choice > 0 && choice <= len(item.Options) {
		opt := item.Options[choice-1]
		f.Height, f.Codec = cmp.Or(opt.Edge, opt.Height), codecLabel(opt.Codec)
		if selected.selector == "" {
			selected = opt
		}
	}
	f.Audio = audioLabel(selected.AudioCodec)
	if selected.AudioRate > 0 {
		f.Audio = strings.TrimSpace(fmt.Sprintf("%s %d kbps", f.Audio, selected.AudioRate))
	}
	return f
}

func (t task) validNames() bool {
	if t.PrefixNumber && (len(t.URLs) < 2 || t.Naming == "" || strings.Contains(t.Naming, "{序号}")) {
		return false
	}
	if t.Naming == "" {
		return len(t.Names) == 0
	}
	if !validNaming(t.Naming) || len(t.Names) != len(t.URLs) || len(t.Selection) != len(t.URLs) {
		return false
	}
	for _, f := range t.Names {
		if f.Duplicate < 0 || f.Duplicate > len(t.URLs) || (f.Numbered && f.Duplicate != 0) {
			return false
		}
		if f.Title == "" || f.Episode == "" || f.Height < 0 || f.Height >= 100000 || codecLabel(f.Codec) != f.Codec {
			return false
		}
		for _, value := range []string{f.Series, f.Title, f.Episode, f.Author, f.Published, f.Source, f.Audio} {
			if cleanTitle(value) != value {
				return false
			}
		}
	}
	return true
}

// 先保留所有原名，再按检索顺序给每组重名单独编号，避免和原本就带 (1) 的标题冲突。
// 选择时固定后缀，下载先后顺序、移除其他项和断点续传都不会改变文件名。
func (t task) disambiguate() {
	// 独立的序号前缀已保证唯一。紧跟数字或占位符时，10 和 100 仍可能拼出同名。
	if len(t.Names) < 2 || t.PrefixNumber || numberedPrefix.MatchString(t.Naming) {
		return
	}
	keys := make([]string, len(t.Names))
	used := make(map[string]int, len(keys))
	// 使用每项已选规格。跳过已保存的视频时，剩余项使用音频命名。
	keyFor := func(i int) string { return strings.ToLower(t.forItem(i).stem(i, 0, "")) }
	for i := range t.Names {
		keys[i] = keyFor(i)
		used[keys[i]]++
	}
	next := map[string]int{}
	for i, key := range keys {
		if used[key] < 2 {
			continue
		}
		for {
			next[key]++
			t.Names[i].Duplicate = next[key]
			candidate := keyFor(i)
			if used[candidate] == 0 {
				used[candidate] = 1
				break
			}
		}
	}
}

func (t task) stem(i, height int, codec string) string {
	f := t.Names[i]
	// 自动前缀独立于用户模板，既不挤占 80 字的输入上限，也不会影响手动序号。
	prefix, suffix := "", ""
	if t.PrefixNumber {
		prefix = fmt.Sprintf("%02d - ", i+1)
	}
	if f.Duplicate > 0 {
		suffix = fmt.Sprintf(" (%d)", f.Duplicate)
	} else if f.Numbered {
		suffix = fmt.Sprintf(" (%02d)", i+1)
	}
	limit := maxStemRunes - len(prefix) - len(suffix)
	name := f.Title
	if t.Naming != "{标题}" {
		name = t.expandName(i, height, codec, limit)
	}
	name = strings.Map(filenameRune, name)
	name = strings.Trim(strings.TrimSpace(shorten(name, limit)), ". ")
	if name == "" {
		name = "视频"
	}
	if !filepath.IsLocal(name + ".mp4") {
		name = "_" + shorten(name, limit-1)
	}
	return prefix + name + suffix
}

// 预览采用输出设置和已选音轨，真正落盘时使用核验过的输出编码。
func audioNameCodec(format, codec, selected string) string {
	switch format {
	case "mp3", "flac":
		return strings.ToUpper(format)
	case "wav":
		return "PCM"
	case "original":
		if codec == "" {
			codec, _, _ = strings.Cut(selected, " ")
		}
		codec = strings.ToLower(codec)
		if strings.HasPrefix(codec, "pcm_") || codec == "pcm" {
			return "PCM"
		}
		switch codec {
		case "dts", "truehd", "mp2", "mp1":
			return strings.ToUpper(codec)
		}
		return cmp.Or(audioLabel(codec), "原音轨")
	}
	if strings.EqualFold(codec, "alac") {
		return "ALAC"
	}
	return "AAC"
}

// 过长的剧名和标题优先缩短，尽量为集号、画质及编码保留位置。
func (t task) expandName(i, height int, codec string, limit int) string {
	f := t.Names[i]
	quality := "画质未知"
	if h := cmp.Or(height, f.Height); h > 0 && h < 100000 {
		quality = strconv.Itoa(h) + "P"
	}
	code := cmp.Or(codecLabel(codec), f.Codec, "编码未知")
	audio := cmp.Or(f.Audio, "音质未知")
	switch t.Mode {
	case "audio":
		quality, code = "音频", audioNameCodec(t.AudioFormat, codec, f.Audio)
	case "extras":
		quality, code, audio = "附件", "附件", "附件"
	}
	// validNaming 已核验字段名和括号。只切分原模板，保留标题里的占位符原文。
	fixed := map[string]string{
		"集号": shorten(f.Episode, 24), "画质": quality, "编码": code, "音质": audio,
		"序号": fmt.Sprintf("%02d", i+1), "发布日期": cmp.Or(f.Published, "未知日期"),
	}
	flex := map[string]string{
		"剧名": cmp.Or(f.Series, f.Title), "标题": f.Title,
		"作者": cmp.Or(f.Author, "未知作者"), "来源": cmp.Or(f.Source, "未知来源"),
	}
	type part struct {
		text     string
		flexible bool
	}
	parts := make([]part, 0, 16)
	room := limit
	var counts [maxStemRunes + 1]int
	for rest := t.Naming; rest != ""; {
		literal, tail, ok := strings.Cut(rest, "{")
		parts = append(parts, part{literal, false})
		room -= len([]rune(literal))
		if !ok {
			break
		}
		key, next, _ := strings.Cut(tail, "}")
		rest = next
		if value, ok := fixed[key]; ok {
			room -= len([]rune(value))
			parts = append(parts, part{value, false})
		} else {
			value := flex[key]
			n := min(limit, len([]rune(value)))
			room -= n
			counts[n]++
			parts = append(parts, part{value, true})
		}
	}
	// 共同上限每缩短一字，每个达到上限的字段各腾出一字，重复字段逐次计入。
	width := limit
	for clipped := 0; room < 0 && width > 2; width-- {
		clipped += counts[width]
		room += clipped
	}
	var b strings.Builder
	b.Grow(limit)
	for _, p := range parts {
		if p.flexible {
			p.text = shorten(p.text, width)
		}
		b.WriteString(p.text)
	}
	return b.String()
}
