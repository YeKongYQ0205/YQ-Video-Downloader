package main

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 统一脚本画布。下方约四分之一留给字幕，固定弹幕与滚动弹幕分区。
const danmakuHeader = `[Script Info]
ScriptType: v4.00+
PlayResX: 1920
PlayResY: 1080
ScaledBorderAndShadow: yes
WrapStyle: 2

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Danmaku,Microsoft YaHei,40,&H00FFFFFF,&H00FFFFFF,&H00000000,&H80000000,0,0,0,0,100,100,0,0,1,2,0,7,0,0,0,1
Style: Caption,Microsoft YaHei,52,&H00FFFFFF,&H00FFFFFF,&H00000000,&H80000000,0,0,0,0,100,100,0,0,1,3,1,2,76,76,42,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`

func assTime(ms int64) string {
	return fmt.Sprintf("%d:%02d:%02d.%02d", ms/3600000, ms/60000%60, ms/1000%60, ms/10%100)
}

// 不允许远端文本生成覆盖命令、强制换行或附加的事件行。
var assEscape = strings.NewReplacer(`\`, "＼", "{", "｛", "}", "｝")

func assLiteral(s string) string {
	return assEscape.Replace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || c == '\u2028' || c == '\u2029' {
			return ' '
		}
		return c
	}, s))
}

type scrollLane struct {
	next, end int64
	reverse   bool
}

// 同向弹幕保持相同速度，尾部进入屏幕后才复用该行；反向弹幕须等整行清空。
func scrollPosition(lanes []scrollLane, row danmakuLine, width int) (int64, string) {
	reverse := row.Mode == 6
	earliest, best := int64(1<<62), 0
	for i, lane := range lanes {
		free := lane.next
		if lane.reverse != reverse {
			free = lane.end
		}
		if free < earliest {
			earliest, best = free, i
		}
	}
	if earliest > row.TimeMS {
		return 0, ""
	}
	span := int64(1920+width) * 3
	lanes[best] = scrollLane{row.TimeMS + int64(width+42)*3, row.TimeMS + span, reverse}
	x1, x2 := 1920, -width
	if reverse {
		x1, x2 = x2, x1
	}
	y := 122 + best*52
	return span, fmt.Sprintf(`\move(%d,%d,%d,%d,0,%d)`, x1, y, x2, y, span)
}

func renderDanmakuASS(rows []danmakuLine, durationMS int64) []byte {
	var out bytes.Buffer
	out.WriteString(danmakuHeader)
	var lanes [11]scrollLane
	var top, bottom [2]int64
	for _, row := range rows {
		size := min(44, max(27, row.Size*8/5))
		// 只对 ASS 限制显示长度和同屏密度，避免遮挡。JSON、XML 保留展示原文。
		text := shorten(assLiteral(row.Text), 100)
		color := (row.Color&255)<<16 | (row.Color & 0xff00) | (row.Color >> 16)
		span := int64(4200)
		var pos string
		switch row.Mode {
		case 4, 5:
			group, y := &top, 14
			if row.Mode == 4 {
				group, y = &bottom, 694
			}
			slot := 0
			if group[1] < group[0] {
				slot = 1
			}
			if group[slot] > row.TimeMS {
				continue
			}
			group[slot] = row.TimeMS + span
			y += slot * 52
			pos = fmt.Sprintf(`\an8\pos(960,%d)`, y)
			text = shorten(text, 40)
		default:
			width := utf8.RuneCountInString(text)*size + 24
			span, pos = scrollPosition(lanes[:], row, width)
		}
		end := row.TimeMS + span
		if durationMS > 0 {
			end = min(end, durationMS)
		}
		if end/10 <= row.TimeMS/10 {
			continue
		}
		edge := ""
		if (row.Color>>16)*299+(row.Color>>8&255)*587+(row.Color&255)*114 < 93000 {
			edge = `\3c&HFFFFFF&`
		}
		fmt.Fprintf(&out, `Dialogue: 0,%s,%s,Danmaku,,0,0,0,,{%s\fs%d\1c&H%06X&%s}%s`+"\n",
			assTime(row.TimeMS), assTime(end), pos, size, color, edge, text)
		if out.Len() > danmakuFileLimit {
			return nil
		}
	}
	if out.Len() == len(danmakuHeader) {
		return nil
	}
	return out.Bytes()
}

var srtClock = regexp.MustCompile(`^([0-9]{1,3}):([0-5][0-9]):([0-5][0-9])[,.]([0-9]{3})$`)

// FFmpeg 生成的 SRT 可能含基础 HTML 样式。组合轨使用统一的字幕样式。
var srtStyle = regexp.MustCompile(`(?i)</?(?:b|i|u|s|font(?:\s+[^>]{1,256})?)>`)

func srtMillis(s string) (int64, bool) {
	m := srtClock.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	var value int64
	for i, n := range []int64{3600000, 60000, 1000, 1} {
		v, _ := strconv.ParseInt(m[i+1], 10, 64)
		value += v * n
	}
	return value, true
}

var errDanmakuSubtitle = errors.New("弹幕与字幕组合失败，请核对字幕文件。")

// 只组合本地生成的 UTF-8 ASS 和已转成 SRT 的一条字幕，不把字幕文本当作 ASS 脚本。
func combineDanmakuASS(ass, srt []byte, durationMS ...int64) ([]byte, error) {
	if len(ass) > danmakuFileLimit || len(ass) <= len(danmakuHeader) || !bytes.HasPrefix(ass, []byte(danmakuHeader)) ||
		len(srt) > attachmentTextLimit || !utf8.Valid(ass) || !utf8.Valid(srt) {
		return nil, errDanmakuSubtitle
	}
	var out bytes.Buffer
	out.Write(ass)
	if ass[len(ass)-1] != '\n' {
		out.WriteByte('\n')
	}
	subs := strings.ReplaceAll(strings.TrimPrefix(string(srt), "\ufeff"), "\r\n", "\n")
	count := 0
	for cue := range strings.SplitSeq(subs, "\n\n") {
		cue = strings.TrimSpace(cue)
		if cue == "" {
			continue
		}
		line, text, ok := strings.Cut(cue, "\n")
		if !strings.Contains(line, "-->") {
			if _, err := strconv.ParseUint(strings.TrimSpace(line), 10, 32); err != nil {
				return nil, errDanmakuSubtitle
			}
			line, text, ok = strings.Cut(text, "\n")
		}
		parts := strings.Fields(line)
		if !ok || len(parts) < 3 || parts[1] != "-->" || len(text) > 65536 {
			return nil, errDanmakuSubtitle
		}
		start, sok := srtMillis(parts[0])
		end, eok := srtMillis(parts[2])
		if !sok || !eok || end <= start {
			return nil, errDanmakuSubtitle
		}
		if len(durationMS) > 0 && durationMS[0] > 0 {
			end = min(durationMS[0], end)
		}
		if end/10 <= start/10 {
			continue
		}
		text = strings.TrimSpace(srtStyle.ReplaceAllString(text, ""))
		if text == "" {
			continue
		}
		lines := strings.Split(text, "\n")
		for i := range lines {
			lines[i] = assLiteral(strings.TrimSpace(lines[i]))
		}
		fmt.Fprintf(&out, `Dialogue: 1,%s,%s,Caption,,0,0,0,,{\q0}%s`+"\n", assTime(start), assTime(end), strings.Join(lines, `\N`))
		count++
		if count > 50000 || out.Len() > 24<<20 {
			return nil, errDanmakuSubtitle
		}
	}
	if count == 0 {
		return nil, errDanmakuSubtitle
	}
	return out.Bytes(), nil
}
