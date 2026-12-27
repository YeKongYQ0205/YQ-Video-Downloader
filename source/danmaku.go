package main

import (
	"bytes"
	"cmp"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	danmakuFileLimit  = 16 << 20
	danmakuCountLimit = 50000
	danmakuFailure    = "弹幕读取失败，请重试。"
)

// 只保留播放器所需的展示信息；弹幕发送者标识、服务器地址等不会进入文件。
type danmakuLine struct {
	TimeMS int64  `json:"time_ms"`
	Mode   int    `json:"mode"`
	Size   int    `json:"size"`
	Color  int    `json:"color"`
	Text   string `json:"text"`
}

func fetchDanmaku(ctx context.Context, _ locations, target videoTarget, formats []string, durationMS int64) (map[string][]byte, string) {
	if ctx.Err() != nil {
		return nil, danmakuFailure
	}
	if biliTarget(target.url) == "" {
		return nil, "未提供。"
	}
	if len(formats) == 0 || len(formats) > 3 {
		return nil, danmakuFailure
	}
	for _, kind := range formats {
		if kind != "ass" && kind != "xml" && kind != "json" {
			return nil, danmakuFailure
		}
	}
	item := biliAttachmentFor(ctx, target)
	if item.problem != "" {
		return nil, item.problem
	}
	if item.cid == 0 {
		return nil, "未提供。"
	}
	if durationMS <= 0 {
		durationMS = item.duration
	}
	data, msg := downloadDanmaku(ctx, item.cid)
	if msg != "" {
		return nil, msg
	}
	rows, err := parseDanmakuXML(ctx, data, item.cid, durationMS)
	if err != nil {
		return nil, danmakuFailure
	}
	if len(rows) == 0 {
		return nil, "未提供。"
	}
	files := make(map[string][]byte, len(formats))
	for _, kind := range formats {
		if ctx.Err() != nil {
			return nil, danmakuFailure
		}
		if _, ok := files[kind]; ok {
			continue
		}
		var data []byte
		switch kind {
		case "ass":
			data = renderDanmakuASS(rows, durationMS)
		case "xml":
			data = renderDanmakuXML(rows, item.cid)
		case "json":
			data, err = json.Marshal(rows)
		}
		if err != nil || len(data) == 0 || len(data) > danmakuFileLimit {
			return nil, "弹幕内容过长或无法转换。"
		}
		files[kind] = data
	}
	return files, ""
}

// 固定公开弹幕地址，不发送账号凭证，不跟随重定向。这里只取当前可用列表。
func downloadDanmaku(ctx context.Context, cid int64) ([]byte, string) {
	if cid <= 0 || cid > maxBiliCID {
		return nil, danmakuFailure
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://comment.bilibili.com/%d.xml", cid), nil)
	if err != nil {
		return nil, danmakuFailure
	}
	req.Header.Set("Referer", biliHome)
	req.Header.Set("User-Agent", "YQVideoDownloader (Windows)")
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		noteConnection(ctx, err)
		return nil, danmakuFailure
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			return nil, "未提供。"
		}
		issue := httpIssue(resp.StatusCode)
		if resp.StatusCode == 412 {
			issue = issueLimited
		}
		if issue != "" {
			noteConnection(ctx, issue)
			return nil, issue.Error()
		}
		return nil, danmakuFailure
	}
	wire, err := io.ReadAll(io.LimitReader(resp.Body, danmakuFileLimit+1))
	if err != nil {
		noteConnection(ctx, err)
		return nil, danmakuFailure
	}
	decoded, err := decodeDanmakuResponse(wire, resp.Header.Get("Content-Encoding"))
	if err != nil {
		return nil, danmakuFailure
	}
	return decoded, ""
}

// 兼容 RFC 1950 zlib 封装和早期接口的原始 DEFLATE。压缩与解压均有上限。
func decodeDanmakuResponse(data []byte, encoding string) ([]byte, error) {
	if len(data) == 0 || len(data) > danmakuFileLimit {
		return nil, errors.New(danmakuFailure)
	}
	var stream io.ReadCloser
	var err error
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "identity":
		return data, nil
	case "gzip":
		stream, err = gzip.NewReader(bytes.NewReader(data))
	case "deflate":
		stream, err = zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			stream, err = flate.NewReader(bytes.NewReader(data)), nil
		}
	default:
		return nil, errors.New(danmakuFailure)
	}
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	decoded, err := io.ReadAll(io.LimitReader(stream, danmakuFileLimit+1))
	if err != nil || len(decoded) > danmakuFileLimit {
		return nil, errors.New(danmakuFailure)
	}
	return decoded, nil
}

func parseDanmakuXML(ctx context.Context, data []byte, cid, durationMS int64) ([]danmakuLine, error) {
	bad := errors.New(danmakuFailure)
	if len(data) > danmakuFileLimit || !utf8.Valid(data) {
		return nil, bad
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	decoder := xml.NewDecoder(bytes.NewReader(data))
	root, done := false, false
	var rows []danmakuLine
	for {
		token, err := decoder.Token()
		if err == io.EOF && done {
			break
		}
		if err != nil || ctx.Err() != nil {
			return nil, bad
		}
		switch v := token.(type) {
		case xml.StartElement:
			if done {
				return nil, bad
			}
			if !root {
				if v.Name.Local != "i" {
					return nil, bad
				}
				root = true
				continue
			}
			switch v.Name.Local {
			case "chatid":
				var id int64
				if decoder.DecodeElement(&id, &v) != nil || id != cid {
					return nil, bad
				}
			case "d":
				var text string
				if decoder.DecodeElement(&text, &v) != nil {
					return nil, bad
				}
				for _, attr := range v.Attr {
					if attr.Name.Local != "p" {
						continue
					}
					if row, ok := parseDanmakuLine(attr.Value, text, durationMS); ok {
						if len(rows) >= danmakuCountLimit {
							return nil, bad
						}
						rows = append(rows, row)
					}
					break
				}
			default:
				if decoder.Skip() != nil {
					return nil, bad
				}
			}
		case xml.EndElement:
			if v.Name.Local != "i" || !root || done {
				return nil, bad
			}
			done = true
		case xml.CharData:
			if len(bytes.TrimSpace(v)) != 0 {
				return nil, bad
			}
		case xml.Directive:
			return nil, bad
		}
	}
	slices.SortStableFunc(rows, func(a, b danmakuLine) int { return cmp.Compare(a.TimeMS, b.TimeMS) })
	return rows, nil
}

func parseDanmakuLine(props, text string, durationMS int64) (danmakuLine, bool) {
	var row danmakuLine
	if len(props) > 1024 || len(text) > 4096 {
		return row, false
	}
	p := strings.SplitN(props, ",", 5)
	if len(p) < 4 {
		return row, false
	}
	sec, err := strconv.ParseFloat(p[0], 64)
	if err != nil || math.IsNaN(sec) || sec < 0 || sec >= 3600000 {
		return row, false
	}
	row.TimeMS = int64(math.Round(sec * 1000))
	if durationMS > 0 && row.TimeMS >= durationMS {
		return row, false
	}
	// 只处理普通滚动、固定及反向弹幕，不执行或导出脚本型弹幕。
	if row.Mode, err = strconv.Atoi(p[1]); err != nil || row.Mode < 1 || row.Mode > 6 {
		return row, false
	}
	if row.Size, err = strconv.Atoi(p[2]); err != nil || row.Size < 1 || row.Size > 128 {
		return row, false
	}
	if row.Color, err = strconv.Atoi(p[3]); err != nil || row.Color < 0 || row.Color > 0xffffff {
		return row, false
	}
	row.Text = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, text))
	return row, row.Text != "" && !privateHistoryLabel.MatchString(row.Text)
}

func renderDanmakuXML(rows []danmakuLine, cid int64) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "%s<i><chatid>%d</chatid>", xml.Header, cid)
	for _, row := range rows {
		fmt.Fprintf(&out, `<d p="%d.%03d,%d,%d,%d,0,0,0,0">`, row.TimeMS/1000, row.TimeMS%1000, row.Mode, row.Size, row.Color)
		if xml.EscapeText(&out, []byte(row.Text)) != nil {
			return nil
		}
		out.WriteString("</d>\n")
		if out.Len() > danmakuFileLimit {
			return nil
		}
	}
	out.WriteString("</i>\n")
	return out.Bytes()
}
