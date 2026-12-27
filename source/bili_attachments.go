package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

type biliSubtitle struct {
	biliProtection
	Lan string `json:"lan"`
	URL string `json:"subtitle_url"`
}

var biliLanguage = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type biliAttachmentCacheKey struct{}

func withBiliAttachmentCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, biliAttachmentCacheKey{}, new(biliAttachmentCache))
}

// 同项的字幕、封面、章节与弹幕共用本轮核验，重试和其他作品不会复用旧地址。
type biliAttachmentCache struct {
	mu   sync.Mutex
	item *biliAttachment
}

type biliAttachment struct {
	target                 videoTarget
	check, lookup          sync.Once
	access, cover, problem string
	query                  biliQuery
	cid                    int64
	duration               int64
	response               biliResult
	lookupProblem          string
}

func biliAttachmentFor(ctx context.Context, target videoTarget) *biliAttachment {
	var item *biliAttachment
	if cache, ok := ctx.Value(biliAttachmentCacheKey{}).(*biliAttachmentCache); ok {
		cache.mu.Lock()
		if cache.item == nil || cache.item.target != target {
			cache.item = &biliAttachment{target: target}
		}
		item = cache.item
		cache.mu.Unlock()
	} else {
		item = &biliAttachment{target: target}
	}
	item.check.Do(func() { item.problem = item.resolve(ctx) })
	return item
}

func biliGuestSubtitles(ctx context.Context, q biliQuery) biliResult {
	if !biliBV.MatchString(q.BVID) || q.CID <= 0 || q.CID > maxBiliCID || q.Ep != 0 || q.Download {
		return biliResult{Access: "error"}
	}
	var response struct {
		Code int
		Data struct {
			biliProtection
			BVID       string
			CID        int64
			Preview    biliFlag `json:"is_preview"`
			IsPreview  biliFlag `json:"isPreview"`
			Subtitle   struct{ Subtitles []biliSubtitle }
			ViewPoints json.RawMessage `json:"view_points"`
		}
	}
	path := fmt.Sprintf("/x/player/wbi/v2?bvid=%s&cid=%d", q.BVID, q.CID)
	if err := biliPublic(ctx, path, &response); err != nil || response.Code != 0 {
		noteConnection(ctx, err)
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
	return biliResult{Access: "public", Subtitles: p.Subtitle.Subtitles, ViewPoints: p.ViewPoints}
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
	item := biliAttachmentFor(ctx, target)
	if item.problem != "" {
		return "", nil, item.problem
	}
	if !wantSubs || item.query.CID == 0 {
		return item.cover, nil, ""
	}
	reply, msg := item.metadata(ctx)
	if msg != "" {
		return "", nil, msg
	}
	return item.cover, biliSubtitleURLs(reply.Subtitles), ""
}

func (a *biliAttachment) resolve(ctx context.Context) string {
	// 不复用解析轮次的 BV 目录。
	ctx = context.WithValue(ctx, biliDetailsKey{}, biliDetails(nil))
	plan := biliResolve(ctx, a.target, "best", false)
	if plan.item.Status != "resolved" {
		noteConnection(ctx, plan.issue)
		return cmp.Or(plan.item.Message, biliFailure)
	}
	if ctx.Err() != nil || plan.item.BiliAccess == "unknown" {
		return biliFailure
	}
	q := plan.query
	a.cover, a.access, a.duration = plan.item.Thumbnail, plan.item.BiliAccess, plan.duration
	if q.Ep != 0 {
		var season biliSeason
		if err := biliPublic(ctx, fmt.Sprintf("/pgc/view/web/season?ep_id=%d", q.Ep), &season); err != nil || season.Code != 0 {
			noteConnection(ctx, err)
			return biliFailure
		}
		ep := season.linkedExtra(q.Ep)
		for _, entry := range season.Result.Episodes {
			if entry.ID == q.Ep {
				ep = entry
				break
			}
		}
		if ep.ID != q.Ep {
			return biliPartChanged
		}
		a.cover = cmp.Or(biliCover(ep.Cover), biliCover(season.Result.Cover))
		q.BVID, q.CID = ep.BVID, ep.CID
	}
	// 部分番剧仅返回内容编号，仍可按已核验的原集获取公开弹幕。
	if q.CID > 0 && q.CID <= maxBiliCID {
		a.cid = q.CID
		if biliBV.MatchString(q.BVID) {
			a.query = biliQuery{BVID: q.BVID, CID: q.CID, Subtitles: true}
		}
	}
	return ""
}

func (a *biliAttachment) metadata(ctx context.Context) (biliResult, string) {
	a.lookup.Do(func() { a.response, a.lookupProblem = a.fetchMetadata(ctx) })
	return a.response, a.lookupProblem
}

func (a *biliAttachment) fetchMetadata(ctx context.Context) (biliResult, string) {
	var reply biliResult
	if a.access == "public" {
		reply = biliGuestSubtitles(ctx, a.query)
	} else if play, ok := ctx.Value(biliSessionKey{}).(biliPlay); ok {
		// 核验登录权限后若会话失效，不得退回游客请求或换用其他账号的结果。
		reply = play(ctx, a.query)
	}
	if reply.Protected {
		return biliResult{}, biliProtected
	}
	if reply.Preview {
		return biliResult{}, biliPreview
	}
	if reply.Access != a.access || reply.Unavailable || ctx.Err() != nil {
		noteConnection(ctx, reply.Issue)
		return biliResult{}, biliFailure
	}
	return reply, ""
}
