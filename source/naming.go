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

const invalidFilename = `\/:*?"<>|`
const namingHelp = "请使用 80 字以内的命名模板，至少包含一个有效字段，勿输入路径或特殊符号。"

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
	Numbered  bool   `json:"numbered,omitempty"`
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
	if t.Naming == "" {
		return len(t.Names) == 0
	}
	if !validNaming(t.Naming) || len(t.Names) != len(t.URLs) || len(t.Selection) != len(t.URLs) {
		return false
	}
	for _, f := range t.Names {
		if f.Title == "" || f.Episode == "" || f.Height < 0 || f.Height >= 100000 || codecLabel(f.Codec) != f.Codec || cleanTitle(f.Series) != f.Series ||
			cleanTitle(f.Title) != f.Title || cleanTitle(f.Episode) != f.Episode || cleanTitle(f.Author) != f.Author ||
			cleanTitle(f.Published) != f.Published || cleanTitle(f.Source) != f.Source || cleanTitle(f.Audio) != f.Audio {
			return false
		}
	}
	return true
}

// 同批次的标题或模板可能重复。用同一组技术参数先比较，命名冲突时在末尾附批次序号。
func (t task) disambiguate() {
	seen := map[string]int{}
	for i := range t.Names {
		key := strings.ToLower(t.stem(i, 1080, "h264"))
		if j, ok := seen[key]; ok {
			t.Names[i].Numbered = true
			t.Names[j].Numbered = true
		} else {
			seen[key] = i
		}
	}
}

// 过长的剧名和标题优先缩短，尽量为集号、画质及编码保留位置。扩展名始终取实际输出。
func (t task) stem(i, height int, codec string) string {
	f := t.Names[i]
	quality := "画质未知"
	if h := cmp.Or(height, f.Height); h > 0 && h < 100000 {
		quality = strconv.Itoa(h) + "P"
	}
	code := cmp.Or(codecLabel(codec), f.Codec, "编码未知")
	audio := cmp.Or(f.Audio, "音质未知")
	switch t.Mode {
	case "audio":
		quality, code = "音频", "AAC"
	case "extras":
		quality, code, audio = "附件", "附件", "附件"
	}
	suffix := ""
	if f.Numbered {
		suffix = fmt.Sprintf(" (%02d)", i+1)
	}
	limit := 90 - len([]rune(suffix))
	shorten := func(text string, maxLen int) string {
		v := []rune(text)
		if len(v) > maxLen {
			return string(v[:maxLen-1]) + "…"
		}
		return text
	}
	// 先按字段出现次数计算文字预算。长列表中每项只构造一次替换器。
	series, episode, number := cmp.Or(f.Series, f.Title), shorten(f.Episode, 24), fmt.Sprintf("%02d", i+1)
	expandable := [][2]string{{"{剧名}", series}, {"{标题}", f.Title}, {"{作者}", cmp.Or(f.Author, "未知作者")}, {"{来源}", cmp.Or(f.Source, "未知来源")}}
	compact := [][2]string{{"{集号}", episode}, {"{画质}", quality}, {"{编码}", code}, {"{序号}", number}, {"{音质}", audio}, {"{发布日期}", cmp.Or(f.Published, "未知日期")}}
	fixed := len([]rune(t.Naming))
	var pairs []string
	for _, field := range compact {
		if count := strings.Count(t.Naming, field[0]); count > 0 {
			fixed += (len([]rune(field[1])) - len([]rune(field[0]))) * count
			pairs = append(pairs, field[0], field[1])
		}
	}
	var lengths, counts [4]int
	for j, field := range expandable {
		counts[j] = strings.Count(t.Naming, field[0])
		lengths[j] = len([]rune(field[1]))
		fixed -= counts[j] * len([]rune(field[0]))
	}
	width := limit
	for ; width > 2; width-- {
		length := fixed
		for j, n := range counts {
			length += n * min(lengths[j], width)
		}
		if length <= limit {
			break
		}
	}
	for j, field := range expandable {
		if counts[j] > 0 {
			pairs = append(pairs, field[0], shorten(field[1], width))
		}
	}
	name := strings.NewReplacer(pairs...).Replace(t.Naming)
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(invalidFilename, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(strings.TrimSpace(shorten(name, limit)), ". ")
	if name == "" {
		name = "视频"
	}
	if !filepath.IsLocal(name + ".mp4") {
		name = "_" + shorten(name, limit-1)
	}
	return name + suffix
}
