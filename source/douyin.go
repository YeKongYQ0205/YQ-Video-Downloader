package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// 抖音的作品号超过 JavaScript 安全整数范围。分享、检索、下载和续传始终使用十进制字符串。
const douyinBase = "https://www.douyin.com/video/"
const dyPermission = "请在「设置 → 抖音视频」开启网页读取后重试。"
const dyMissing = "没有读到可用的视频。请打开「抖音网页」播放这条作品，再点「选中当前作品」。"
const dyChanged = "抖音作品或画质已变化，请重新检索。"

var dyIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
var dyCodePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var dyNonVideoPattern = regexp.MustCompile(`^/(?:share/)?(?:note|live)(?:/|$)`)
var dyVideoPattern = regexp.MustCompile(`^/(?:share/)?video/([1-9][0-9]{0,19})/?$`)

// douyinTarget 区分普通网址、抖音单条作品和短链。对已知的非视频页给出明确提示，
// 防止把推荐页、图文或直播间当作通用静态视频列表。
func douyinTarget(raw string) (kind, id string) {
	u := webURL(raw)
	if u == nil {
		return "", ""
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "www.douyin.com", "douyin.com", "www.iesdouyin.com", "iesdouyin.com", "m.douyin.com", "v.douyin.com":
	case "live.douyin.com":
		return "unsupported", ""
	default:
		return "", ""
	}
	if u.Port() != "" && u.Port() != "443" || u.RawPath != "" {
		return "unsupported", ""
	}
	if host == "v.douyin.com" {
		code := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
		if dyCodePattern.MatchString(code) {
			return "short", code
		}
		return "unsupported", ""
	}
	query := u.Query()
	modal := query.Get("modal_id")
	if dyNonVideoPattern.MatchString(u.Path) || slices.ContainsFunc(query["modal_id"], func(value string) bool { return value != modal }) {
		return "unsupported", ""
	}
	if m := dyVideoPattern.FindStringSubmatch(u.Path); m != nil {
		if modal != "" && modal != m[1] {
			return "unsupported", ""
		}
		return "video", m[1]
	}
	if dyIDPattern.MatchString(modal) {
		return "video", modal
	}
	return "unsupported", ""
}

// 只跟随已验证的短码。首个带作品号的 Location 即为终点，不访问重定向中的其他站点，
// 不把分享文案附带的追踪参数、账号信息或原始跳转地址交给网页会话。
func douyinExpand(ctx context.Context, code string, transport http.RoundTripper) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	seen := make(map[string]bool)
	for len(seen) < 4 && dyCodePattern.MatchString(code) && !seen[code] && ctx.Err() == nil {
		seen[code] = true
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://v.douyin.com/"+code+"/", nil)
		if err != nil {
			return ""
		}
		resp, err := transport.RoundTrip(req)
		if err != nil {
			return ""
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
		default:
			return ""
		}
		next, err := req.URL.Parse(resp.Header.Get("Location"))
		if err != nil || next.Scheme != "https" || next.User != nil || next.Port() != "" {
			return ""
		}
		kind, value := douyinTarget(next.String())
		if kind == "video" {
			return value
		}
		if kind != "short" {
			return ""
		}
		code = value
	}
	return ""
}

// 仅向桌面网页会话查询指定作品。检索与解析阶段只返回摘要和可用的画质，下载阶段才需要临时地址。
type douyinSessionKey struct{}
type douyinPlay func(context.Context, douyinQuery) douyinResult
type douyinQuery struct {
	ID       string `json:"id"`
	Download bool   `json:"download,omitempty"`
}
type douyinResult struct {
	ID, State, Title, Cover string
	Author                  string
	Published               publicationTime
	Duration                int64 // 毫秒
	Tracks                  []douyinTrack
}
type douyinAudio struct {
	Size   int64
	FileID string
	URLs   []string
}
type douyinTrack struct {
	Width, Height int
	Size, Bitrate int64
	Codec, FileID string
	Split         bool
	NeedAudio     bool // 播放清单明确提供声音时，完整 MP4 也必须带有可用音轨。
	URLs          []string
	Audio         *douyinAudio
}
type douyinPlan struct {
	id       string
	item     itemView
	track    douyinTrack
	duration int64
}

// 两端都限定地址。即便网页中的数据被改写，也不能指示本地组件访问任意主机或本地文件。
func dyTrustedURL(raw string, domains ...string) bool {
	u := webURL(raw)
	if u == nil || u.Scheme != "https" || u.Port() != "" || u.Fragment != "" || u.Path == "" || u.Hostname() != u.Host {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range domains {
		if strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}
func dyMedia(raw string) bool { return dyTrustedURL(raw, "douyinvod.com", "douyinvod.cn") }
func dySources(urls []string) []string {
	var safe []string
	for _, raw := range urls {
		if dyMedia(raw) && !slices.Contains(safe, raw) {
			safe = append(safe, raw)
		}
		if len(safe) == 3 {
			break
		}
	}
	return safe
}

func (f douyinTrack) edge() int { return min(f.Width, f.Height) }
func (f douyinTrack) bytes() int64 {
	if !f.Split {
		return f.Size
	}
	if f.Size == 0 || f.Audio == nil || f.Audio.Size == 0 {
		return 0
	}
	return f.Size + f.Audio.Size
}

// 旧任务仅按画面尺寸匹配，新任务同时约束编码，分片继续按实际文件身份隔离。
func (f douyinTrack) selector() string      { return fmt.Sprintf("dy_%dx%d", f.Width, f.Height) }
func (f douyinTrack) exactSelector() string { return f.selector() + "_" + f.Codec }

// 仅音频模式可选择同一作品明确配对的音轨。任务中只保留可用于重新匹配的摘要。
func (f douyinTrack) audioSelector() string {
	if !f.Split || f.Audio == nil || f.Audio.FileID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(f.Audio.FileID))
	return fmt.Sprintf("dya_%x", sum[:12])
}

func (a douyinAudio) rate(duration int64) int {
	if duration <= 0 {
		return 0
	}
	return int(a.Size * 8 / duration)
}

func (f douyinTrack) rank() int {
	// 同一尺寸优先保留成品 MP4，再考虑编码兼容性与码率，避免分轨时错误配音。
	n := 0
	if !f.Split {
		n += 2
	}
	if f.Codec == "h264" {
		n++
	}
	return n
}

const dyMaxBytes int64 = 32 << 30

func dyTracks(raw []douyinTrack, download bool) []douyinTrack {
	return dyTracksMode(raw, download, false)
}
func dyTracksMode(raw []douyinTrack, download, audio bool) []douyinTrack {
	if len(raw) > 48 {
		return nil
	}
	var tracks []douyinTrack
	for _, f := range raw {
		if f.Width <= 0 || f.Height <= 0 || max(f.Width, f.Height) > 16384 || f.Size < 0 || f.Size > dyMaxBytes || len(f.FileID) > 256 ||
			f.Bitrate < 0 || f.Bitrate > 1_000_000_000 || (f.Codec != "h264" && f.Codec != "h265" && f.Codec != "av1" && f.Codec != "unknown") {
			continue
		}
		if f.Split && (f.Audio == nil || f.Audio.Size < 0 || f.Audio.Size > dyMaxBytes || len(f.Audio.FileID) > 256) {
			continue
		}
		if !f.Split {
			f.Audio = nil
		}
		if download {
			f.URLs = dySources(f.URLs)
			if len(f.URLs) == 0 {
				continue
			}
			if f.Split {
				a := *f.Audio
				a.URLs = dySources(a.URLs)
				if len(a.URLs) == 0 {
					continue
				}
				f.Audio = &a
			}
		} else {
			f.URLs = nil
			if f.Audio != nil {
				f.Audio = &douyinAudio{Size: f.Audio.Size, FileID: f.Audio.FileID}
			}
		}
		tracks = append(tracks, f)
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		a, b := tracks[i], tracks[j]
		if audio {
			// 同一作品时长相同，音轨大小可用于比较平均码率。
			if a.Split != b.Split {
				return a.Split
			}
			if a.Split && a.Audio.Size != b.Audio.Size {
				return a.Audio.Size > b.Audio.Size
			}
		}
		return cmp.Or(a.edge()-b.edge(), a.Width-b.Width, a.Height-b.Height, a.rank()-b.rank(), cmp.Compare(a.Bitrate, b.Bitrate), cmp.Compare(a.Size, b.Size)) > 0
	})
	if audio {
		return tracks
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(tracks, func(f douyinTrack) bool {
		key := f.exactSelector()
		if seen[key] {
			return true
		}
		seen[key] = true
		return false
	})
}

// 查找作品和选择画质共用相同流程。不会退回通用网页提取器，也不使用其他作品的预加载数据。
func douyinResolve(ctx context.Context, id, quality, choice string, download bool) (douyinPlan, string) {
	return dyResolveOutput(ctx, id, quality, choice, download, "", "")
}
func dyResolveOutput(ctx context.Context, id, quality, choice string, download bool, mode, codec string) (douyinPlan, string) {
	var p douyinPlan
	if !dyIDPattern.MatchString(id) {
		return p, dyMissing
	}
	play, ok := ctx.Value(douyinSessionKey{}).(douyinPlay)
	if !ok {
		return p, "请重新打开桌面版后再试。"
	}
	r := play(ctx, douyinQuery{ID: id, Download: download})
	switch r.State {
	case "network":
		return p, "抖音网页加载失败，请检查网络后重试。"
	case "permission":
		return p, dyPermission
	case "verify":
		return p, "请打开「抖音网页」完成登录或验证，然后重试。"
	case "protected":
		return p, "这条抖音视频受到保护，无法保存。"
	case "preview":
		return p, "这条抖音视频仅提供试看，无法保存完整视频。"
	case "unavailable":
		return p, "该作品暂不可用，或不是可播放的抖音视频。"
	case "changed":
		return p, dyChanged
	case "ok":
	default:
		return p, dyMissing
	}
	if r.ID != id {
		return p, dyChanged
	}
	if r.Duration < 0 || r.Duration > 3600000000 {
		return p, dyMissing
	}
	tracks := dyTracksMode(r.Tracks, download, mode == "audio")
	if mode == "audio" && choice != "" {
		n := slices.IndexFunc(tracks, func(f douyinTrack) bool { return f.audioSelector() == choice })
		if n < 0 {
			return p, "所选音轨已不可用，请重新解析。"
		}
		tracks, choice = tracks[n:n+1], ""
	}
	if codec != "" {
		tracks = slices.DeleteFunc(tracks, func(f douyinTrack) bool { return codecLabel(f.Codec) != codec })
		if len(tracks) == 0 {
			return p, errCodecChanged.Error()
		}
	}
	if len(tracks) == 0 {
		return p, dyMissing
	}
	index := 0
	if choice != "" {
		index = slices.IndexFunc(tracks, func(f douyinTrack) bool { return f.exactSelector() == choice || f.selector() == choice })
		if index < 0 {
			return p, dyChanged
		}
	} else if (quality == "720" || quality == "1080") && !(mode == "audio" && tracks[0].Split) {
		limit := 1080
		if quality == "720" {
			limit = 720
		}
		for index < len(tracks)-1 && tracks[index].edge() > limit {
			index++
		}
	}
	row := itemView{Title: cmp.Or(cleanTitle(r.Title), "抖音视频 "+id), Source: "抖音", Format: "MP4", Status: "resolved", Preferred: index + 1}
	row.Author, row.Published = cleanTitle(r.Author), r.Published.date()
	if validThumbnail(r.Cover) && dyTrustedURL(r.Cover, "douyinpic.com", "douyinpic.cn", "byteimg.com") {
		row.Thumbnail = r.Cover
	}
	if r.Duration > 0 {
		row.Duration = durationLabel(int((r.Duration + 500) / 1000))
	}
	if !download {
		// 视频模式仍使用原有配对。仅音频模式同时保留被同尺寸完整视频覆盖的配对音轨。
		for _, f := range dyTracksMode(r.Tracks, false, true) {
			if id := f.audioSelector(); id != "" {
				row.AudioTracks = append(row.AudioTracks, audioOption{selector: id, AudioSize: f.Audio.Size, AudioRate: f.Audio.rate(r.Duration)})
			}
		}
		row.AudioTracks = rankedAudio(row.AudioTracks, "")
	}
	for _, f := range tracks {
		opt := formatOption{selector: f.exactSelector(), Ext: "MP4", Width: f.Width, Height: f.Height, Edge: f.edge(), Size: f.bytes(), Bitrate: int(f.Bitrate / 1000)}
		opt.split = f.Split
		if f.Split && f.Audio != nil {
			opt.AudioSize = f.Audio.Size
			opt.AudioRate = f.Audio.rate(r.Duration)
		}
		opt.Codec = codecLabel(f.Codec)
		if opt.Size == 0 && r.Duration > 0 && f.Bitrate > 0 {
			opt.Size = f.Bitrate * r.Duration / 8000
			opt.Estimated = true
		}
		row.Options = append(row.Options, opt)
	}
	chosen := row.Options[index]
	row.Height, row.Size, row.Estimated, row.Codec = chosen.Height, chosen.Size, chosen.Estimated, chosen.Codec
	if mode == "audio" {
		row.Format = "M4A"
		if tracks[index].Split {
			row.Size = chosen.AudioSize
		}
	}
	return douyinPlan{id: id, item: row, track: tracks[index], duration: r.Duration}, ""
}

func douyinInspect(ctx context.Context, kind, id, quality string) inspection {
	if kind == "short" {
		id = douyinExpand(ctx, id, http.DefaultTransport)
		if id == "" {
			return inspection{warning: "抖音短链接未能定位到视频，请改用抖音作品详情页链接。"}
		}
	} else if kind != "video" {
		return inspection{warning: "请提供抖音单条视频的分享链接，或在「抖音网页」中点「选中当前作品」。"}
	}
	p, msg := douyinResolve(ctx, id, quality, "", false)
	if msg != "" {
		return inspection{warning: msg}
	}
	return inspection{rows: []candidate{{target: videoTarget{url: douyinBase + id}, item: p.item}}}
}

func douyinPrepare(ctx context.Context, t task, i int) (douyinPlan, string) {
	kind, id := douyinTarget(t.URLs[i])
	if kind != "video" || i < len(t.Selection) && t.Selection[i] != 0 {
		return douyinPlan{}, dyChanged
	}
	choice := ""
	if i < len(t.FormatIDs) {
		choice = t.FormatIDs[i]
	}
	return dyResolveOutput(ctx, id, t.Quality, choice, true, t.Mode, t.expectedCodec(i))
}
