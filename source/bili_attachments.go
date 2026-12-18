package main

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"strings"
)

type biliSubtitle struct {
	biliProtection
	Lan string `json:"lan"`
	URL string `json:"subtitle_url"`
}

var biliLanguage = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func biliGuestSubtitles(ctx context.Context, q biliQuery) biliResult {
	if !biliBV.MatchString(q.BVID) || q.CID <= 0 || q.CID > maxBiliCID || q.Ep != 0 || q.Download {
		return biliResult{Access: "error"}
	}
	var response struct {
		Code int
		Data struct {
			biliProtection
			BVID      string
			CID       int64
			Preview   biliFlag `json:"is_preview"`
			IsPreview biliFlag `json:"isPreview"`
			Subtitle  struct{ Subtitles []biliSubtitle }
		}
	}
	path := fmt.Sprintf("/x/player/wbi/v2?bvid=%s&cid=%d", q.BVID, q.CID)
	if biliPublic(ctx, path, &response) != nil || response.Code != 0 {
		return biliResult{Access: "error"}
	}
	p := response.Data
	if (p.CID != 0 && p.CID != q.CID) || (p.BVID != "" && p.BVID != q.BVID) {
		return biliResult{Access: "error"}
	}
	if p.protected() {
		return biliResult{Access: "public", Protected: true}
	}
	if p.Preview || p.IsPreview {
		return biliResult{Access: "public", Preview: true}
	}
	return biliResult{Access: "public", Subtitles: p.Subtitle.Subtitles}
}

// 不接受任意来源、凭证、非默认端口或包含目录字符的语言名称。
// 有效期内的地址只经内存交给附件下载器，不能写入目录、任务或日志。
func biliSubtitleURLs(rows []biliSubtitle) map[string]string {
	var result map[string]string
	for _, s := range rows {
		lan := strings.ToLower(s.Lan)
		if s.protected() || !biliLanguage.MatchString(lan) || result[lan] != "" {
			continue
		}
		raw := s.URL
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
		u := webURL(raw)
		if u == nil || u.Scheme != "https" || u.Port() != "" || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".hdslb.com") {
			continue
		}
		if result == nil {
			result = make(map[string]string)
		}
		result[lan], _, _ = strings.Cut(raw, "#")
		if len(result) == 48 {
			break
		}
	}
	return result
}

// 附件下载或单独重试时都重新核对同一集的播放权限。只获取播放元数据，
// 不向下载进程提交音视频，也不把鉴权后的字幕地址传给列表界面。
func biliAttachmentInfo(ctx context.Context, target videoTarget, wantSubs bool) (cover string, subs map[string]string, message string) {
	// 不复用解析轮次的 BV 目录。
	ctx = context.WithValue(ctx, biliDetailsKey{}, biliDetails(nil))
	plan := biliResolve(ctx, target, "best", false)
	if plan.item.Status != "resolved" {
		return "", nil, cmp.Or(plan.item.Message, biliFailure)
	}
	if ctx.Err() != nil || plan.item.BiliAccess == "unknown" {
		return "", nil, biliFailure
	}
	q := plan.query
	cover = plan.item.Thumbnail
	if q.Ep != 0 {
		var season biliSeason
		if biliPublic(ctx, fmt.Sprintf("/pgc/view/web/season?ep_id=%d", q.Ep), &season) != nil || season.Code != 0 {
			return "", nil, biliFailure
		}
		ep := season.linkedExtra(q.Ep)
		for _, entry := range season.Result.Episodes {
			if entry.ID == q.Ep {
				ep = entry
				break
			}
		}
		if ep.ID != q.Ep {
			return "", nil, biliPartChanged
		}
		cover = cmp.Or(biliCover(ep.Cover), biliCover(season.Result.Cover))
		q.BVID, q.CID = ep.BVID, ep.CID
	}
	if !wantSubs || !biliBV.MatchString(q.BVID) || q.CID <= 0 || q.CID > maxBiliCID {
		return cover, nil, ""
	}
	subQuery := biliQuery{BVID: q.BVID, CID: q.CID, Subtitles: true}
	var reply biliResult
	if plan.item.BiliAccess == "public" {
		reply = biliGuestSubtitles(ctx, subQuery)
	} else if play, ok := ctx.Value(biliSessionKey{}).(biliPlay); ok {
		// 核验登录权限后若会话失效，不得退回游客请求或换用其他账号的结果。
		reply = play(ctx, subQuery)
	}
	if reply.Protected {
		return "", nil, biliProtected
	}
	if reply.Preview {
		return "", nil, biliPreview
	}
	if reply.Access != plan.item.BiliAccess || reply.Unavailable || ctx.Err() != nil {
		return "", nil, biliFailure
	}
	return cover, biliSubtitleURLs(reply.Subtitles), ""
}
