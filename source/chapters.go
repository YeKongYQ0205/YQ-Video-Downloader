package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"math"
	"slices"
)

const chapterFailure = "章节信息读取失败，请重试。"
const chapterLimit = 1024

type mediaChapter struct {
	StartMS, EndMS int64
	Title          string
}

// 只接受当前作品提供的时间点。既不把分 P 边界当作章节，也不推测缺失的标题。
func fetchChapters(ctx context.Context, p locations, target videoTarget, durationMS int64) ([]mediaChapter, string) {
	if ctx.Err() != nil || webURL(target.url) == nil {
		return nil, chapterFailure
	}
	if biliTarget(target.url) != "" {
		item := biliAttachmentFor(ctx, target)
		if item.problem != "" {
			return nil, item.problem
		}
		if item.query.CID == 0 {
			return nil, "未提供。"
		}
		reply, problem := item.metadata(ctx)
		if problem != "" {
			return nil, problem
		}
		if durationMS <= 0 {
			durationMS = item.duration
		}
		return decodeChapters(reply.ViewPoints, true, durationMS)
	}
	if kind, _ := douyinTarget(target.url); kind != "" {
		return nil, "未提供。"
	}
	meta := genericAttachmentInfo(ctx, p, target, false, false, true)
	if meta == nil {
		return nil, chapterFailure
	}
	return decodeChapters(meta.Chapters, false, durationMS)
}

func decodeChapters(raw []byte, bili bool, durationMS int64) ([]mediaChapter, string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, "未提供。"
	}
	if len(raw) > attachmentMetaLimit {
		return nil, chapterFailure
	}
	type chapterRow struct {
		From, To       *float64
		Start          *float64 `json:"start_time"`
		End            *float64 `json:"end_time"`
		Title, Content string
	}
	// 先限制条数再展开各条记录，避免密集小对象在反序列化时占用过多内存。
	reader := json.NewDecoder(bytes.NewReader(raw))
	if start, err := reader.Token(); err != nil || start != json.Delim('[') {
		return nil, chapterFailure
	}
	var result []mediaChapter
	for count := 0; reader.More(); count++ {
		var row chapterRow
		if count >= chapterLimit || reader.Decode(&row) != nil {
			return nil, chapterFailure
		}
		start, end, title := row.Start, row.End, row.Title
		if bili {
			start, end, title = row.From, row.To, row.Content
		}
		title = cleanTitle(title)
		if start == nil || *start < 0 || *start >= 3600000 || title == "" || privateHistoryLabel.MatchString(title) {
			continue
		}
		ch := mediaChapter{StartMS: int64(math.Round(*start * 1000)), Title: title}
		if durationMS > 0 && ch.StartMS >= durationMS {
			continue
		}
		if end != nil {
			if *end <= *start || *end > 3600000 {
				continue
			}
			ch.EndMS = int64(math.Round(*end * 1000))
			if ch.EndMS <= ch.StartMS {
				continue
			}
		}
		result = append(result, ch)
	}
	if end, err := reader.Token(); err != nil || end != json.Delim(']') || reader.Decode(new(json.RawMessage)) != io.EOF {
		return nil, chapterFailure
	}
	// 相同起点保留第一条；前一章过长或缺少结束时间时截到下一章。
	slices.SortStableFunc(result, func(a, b mediaChapter) int { return cmp.Compare(a.StartMS, b.StartMS) })
	result = slices.CompactFunc(result, func(a, b mediaChapter) bool { return a.StartMS == b.StartMS })
	for i := range result {
		limit := durationMS
		if i+1 < len(result) {
			limit = result[i+1].StartMS
		}
		if limit > 0 && (result[i].EndMS == 0 || result[i].EndMS > limit) {
			result[i].EndMS = limit
		}
	}
	if n := len(result); n > 0 && result[n-1].EndMS == 0 {
		result = result[:n-1]
	}
	if len(result) == 0 {
		return nil, "未提供。"
	}
	return result, ""
}
