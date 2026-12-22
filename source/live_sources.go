package main

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	liveBili     = "bilibili"
	liveDouyin   = "抖音"
	biliLiveBase = "https://live.bilibili.com/"
	liveAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"
)

var biliRoomPath = regexp.MustCompile(`^/(?:h5/|blanc/)?([1-9][0-9]{0,18})/?$`)

func biliLiveID(raw string) string { return biliURLLiveID(webURL(raw)) }

func biliURLLiveID(u *url.URL) string {
	if u == nil || !strings.EqualFold(u.Host, "live.bilibili.com") || u.RawPath != "" {
		return ""
	}
	if m := biliRoomPath.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	return ""
}

// Follow a public B23 share only as far as a recognized Bilibili destination.
// No share query, cookies or redirect token is carried into the catalog.
func biliShare(ctx context.Context, raw string) string {
	u := webURL(raw)
	if u == nil || !strings.EqualFold(u.Host, "b23.tv") || u.RawPath != "" {
		return ""
	}
	code := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
	if !dyCodePattern.MatchString(code) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://b23.tv/"+code, nil)
	req.Header.Set("User-Agent", liveAgent)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return ""
	}
	res.Body.Close()
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return ""
	}
	next, err := req.URL.Parse(res.Header.Get("Location"))
	if err != nil || next.User != nil || next.Port() != "" {
		return ""
	}
	page := next.String()
	if id := biliLiveID(page); id != "" {
		return biliLiveBase + id
	}
	if biliTarget(page) != "" {
		dst := biliHome + strings.TrimPrefix(next.Path, "/")
		if part := biliPart(page); part > 0 {
			dst += "?p=" + next.Query().Get("p")
		}
		return dst
	}
	return ""
}

type liveRoom struct{ platform, id string }

func (r liveRoom) page() string {
	if r.platform == liveBili {
		return biliLiveBase + r.id
	}
	return dyLiveBase + r.id
}

type liveQuality struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type liveVariant struct {
	liveQuality
	urls []string
}
type liveInfo struct {
	liveRoom
	mid, avatar                            string
	session, title, author, cover, problem string
	variants                               []liveVariant
	otherQualities                         []liveQuality // Bilibili hints, never offered until confirmed
}

func (l *liveInfo) add(key, label string, urls ...string) {
	var valid []string
	for _, raw := range urls {
		if strings.HasPrefix(raw, "http://") {
			raw = "https://" + raw[len("http://"):]
		}
		if liveMediaURL(l.platform, raw) && !slices.Contains(valid, raw) {
			valid = append(valid, raw)
		}
		if len(valid) == 4 {
			break
		}
	}
	if len(valid) == 0 || len(l.variants) >= 12 {
		return
	}
	for i := range l.variants {
		if l.variants[i].ID == key {
			for _, v := range valid {
				if !slices.Contains(l.variants[i].urls, v) && len(l.variants[i].urls) < 4 {
					l.variants[i].urls = append(l.variants[i].urls, v)
				}
			}
			return
		}
	}
	l.variants = append(l.variants, liveVariant{liveQuality{key, cleanTitle(label)}, valid})
}
func liveMediaURL(platform, raw string) bool {
	switch platform {
	case liveBili:
		return dyTrustedURL(raw, "bilivideo.com", "bilivideo.cn", "bilibili.com", "biliapi.net")
	case liveDouyin:
		return dyTrustedURL(raw, "douyincdn.com", "douyincdn.cn", "douyin.com", "douyinpic.com", "douyinvod.com", "bytefcdn.com", "bytecdn.cn", "volccdn.com", "volces.com", "douyinlive.com")
	}
	return false
}
func (r liveRoom) lookup(ctx context.Context, key string) liveInfo {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	var l liveInfo
	if r.platform == liveBili {
		l = biliLiveInfo(ctx, r, key)
	} else {
		l = douyinLiveInfo(ctx, r)
	}
	if l.problem == "" && (l.session == "" || len(l.variants) == 0) {
		l.problem = "unavailable"
	}
	if l.problem != "" {
		l.variants = nil
	}
	return l
}
func (l liveInfo) inspection() inspection {
	v := itemView{Status: "live", LiveID: l.id, Source: l.platform, Format: "直播", liveSession: l.session, LiveState: cmp.Or(l.problem, "online"),
		Title: cmp.Or(cleanTitle(l.title), l.platform+"直播间 "+l.id), Author: cleanTitle(l.author)}
	if validThumbnail(l.cover) {
		v.Thumbnail = l.cover
	}
	if validThumbnail(l.avatar) {
		v.liveAvatar = l.avatar
	}
	for _, q := range l.variants {
		v.LiveQualities = append(v.LiveQualities, q.liveQuality)
	}
	if l.problem != "" {
		v.Message = liveSourceMessage(l.problem)
	}
	return inspection{rows: []candidate{{item: v, target: videoTarget{url: l.page()}}}}
}

var liveSourceMessages = map[string]string{
	"offline":     "未开播，开播后请重新检索。",
	"verify":      "平台要求登录或验证，暂时无法获取直播流。",
	"denied":      "直播间限制观看或内容受保护。",
	"changed":     "直播场次已变化，请重新检索。",
	"quality":     "所选画质已不可用，请重新检索或选择最高可用。",
	"delivery":    "当前画质的直播线路暂不支持，请切换画质或重新检索。",
	"network":     "无法连接直播间，请检查网络后重试。",
	"unsupported": "直播流格式暂不支持，未启动网页播放。",
	"missing":     "未找到直播间，请核对房间链接。",
}

func liveSourceMessage(state string) string {
	return cmp.Or(liveSourceMessages[state], "平台暂未提供可直接录制的直播流，请稍后重新检索。")
}

// The public room response and expiring media links stay inside the engine.
// A bounded response prevents a busy live room from filling the JSON pipe.
func liveMetadata(ctx context.Context, raw, ref string, limit int64) ([]byte, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "unavailable"
	}
	req.Header.Set("User-Agent", liveAgent)
	req.Header.Set("Referer", ref)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, "network"
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 401, 403, 412, 429:
		return nil, "verify"
	case 404:
		return nil, "missing"
	default:
		return nil, "network"
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, "network"
	}
	return data, ""
}
