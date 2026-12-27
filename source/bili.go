package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

const biliPreview = "仅可试看，未下载。请在桌面版设置中登录有正片观看权限的 bilibili 账号，重新检索后勾选该视频。"
const biliProtected = "此视频受保护，无法下载。"
const biliChanged = "当前账号无法获取所选画质或音轨，请检查 bilibili 登录状态并重新解析。"
const biliCodecChanged = "当前分集没有可用的所选视频编码，请更改编码或重新解析。"
const biliMismatch = "播放请求未识别到 bilibili 登录状态，请在桌面版设置中重新登录后再解析。"
const biliPartChanged = "原分 P 已变化或已被移除，请重新检索并确认视频。"
const maxBiliCID = 1<<53 - 1 // WebView2 可精确表示的最大整数。

func biliIssue(err error, code int) resolveIssue {
	if issue, ok := err.(resolveIssue); ok {
		return issue
	}
	switch code {
	case -352, -412, -429, -509, -799:
		return issueLimited
	case -101:
		return issueLogin
	case -403:
		return issueDenied
	case -404:
		return issueMissing
	}
	return ""
}

// When signed-in playback is disabled, only public playback is available.
// A failed authenticated request never enters this branch.
func biliGuest(ctx context.Context, q biliQuery) biliResult {
	if q.Subtitles {
		return biliGuestSubtitles(ctx, q)
	}
	r := biliResult{Access: "public"}
	if q.Ep > 0 {
		var res struct {
			Code   int
			Result struct {
				biliProtection
				Preview biliFlag `json:"is_preview"`
				Check   struct {
					Detail string `json:"play_detail"`
				} `json:"play_check"`
				Type     string   `json:"play_video_type"`
				Info     biliInfo `json:"video_info"`
				Business struct {
					Preview biliFlag `json:"is_preview"`
					Episode struct {
						Title     string
						LongTitle string `json:"long_title"`
					} `json:"episode_info"`
				} `json:"play_view_business_info"`
			}
		}
		if err := biliPublic(ctx, fmt.Sprintf("/pgc/player/web/v2/playurl?fnval=12240&ep_id=%d", q.Ep), &res); err != nil || res.Code != 0 {
			return biliResult{Access: "error", Issue: biliIssue(err, res.Code), Unavailable: res.Code != 0}
		}
		p := res.Result
		r.Info = p.Info
		r.Title = p.Business.Episode.Title + " " + p.Business.Episode.LongTitle
		r.Preview = p.Check.Detail == "PLAY_PREVIEW" || p.Type == "preview" || bool(p.Preview || p.Business.Preview)
		r.Protected = p.protected()
		r.Unavailable = p.Check.Detail == "PLAY_NONE" || p.Type == "none"
	} else {
		var res struct {
			Code int
			Data biliInfo
		}
		if err := biliPublic(ctx, fmt.Sprintf("/x/player/wbi/playurl?bvid=%s&cid=%d&fnval=4048&fourk=1", q.BVID, q.CID), &res); err != nil || res.Code != 0 {
			return biliResult{Access: "error", Issue: biliIssue(err, res.Code), Unavailable: res.Code != 0}
		}
		r.Info = res.Data
	}
	return r
}

func biliRequest(ctx context.Context, q biliQuery) biliResult {
	if play, ok := ctx.Value(biliSessionKey{}).(biliPlay); ok {
		r := play(ctx, q)
		if r.Access != "public" {
			return r
		}
	}
	return biliGuest(ctx, q)
}

// Resolve a canonical episode or video part again on each download attempt.
// 下载任务只记录页面、分 P 的 CID 和画质等稳定信息，临时媒体地址仅在本轮使用。
func biliResolve(ctx context.Context, target videoTarget, quality string, download bool) biliPlan {
	return biliResolveMode(ctx, target, quality, download, false, "")
}

func biliResolveMode(ctx context.Context, target videoTarget, quality string, download, audioOnly bool, audioID string) biliPlan {
	id := biliTarget(target.url)
	fail := func(msg string) biliPlan { return biliPlan{item: itemView{Status: "error", Message: msg}} }
	failedRequest := func(issue resolveIssue) biliPlan {
		if issue == "" {
			return fail(biliFailure)
		}
		plan := fail(issue.Error())
		plan.issue = issue
		return plan
	}
	if id == "" {
		return fail(biliFailure)
	}
	if strings.HasPrefix(id, "ss") {
		if target.index < 1 {
			return fail("请重新检索番剧并选择具体集数。")
		}
		list := biliList(ctx, target.url, id)
		if list.issue != "" {
			return failedRequest(list.issue)
		}
		if target.index > len(list.rows) {
			return fail(biliMissing)
		}
		target = list.rows[target.index-1].target
		id = biliTarget(target.url)
	}
	q := biliQuery{Download: download, AudioOnly: audioOnly}
	row := fallbackItem(target)
	if strings.HasPrefix(id, "ep") {
		q.Ep, _ = strconv.ParseInt(id[2:], 10, 64)
	} else {
		details, _ := ctx.Value(biliDetailsKey{}).(biliDetails)
		lookup := details[id]
		if download || lookup == nil {
			lookup = func() (biliVideo, error) { return biliVideoPage(ctx, id) }
		}
		v, err := lookup()
		if err != nil {
			return failedRequest(biliIssue(err, 0))
		}
		if target.cid > 0 && (v.Data.BVID != id || v.Data.Redirect != "") {
			return fail(biliPartChanged)
		}
		if strings.HasPrefix(biliTarget(v.Data.Redirect), "ep") {
			return biliResolveMode(ctx, videoTarget{url: v.Data.Redirect}, quality, download, audioOnly, audioID)
		}
		part := biliPart(target.url)
		if part == 0 {
			part = max(target.index, 1)
		}
		// 作者可能调换了分 P 的顺序。仅缺少 CID 的旧任务仍按原页码定位。
		for _, page := range v.Data.Pages {
			if (target.cid > 0 && page.CID == target.cid) || (target.cid == 0 && page.Page == part) {
				part, q.CID = page.Page, page.CID
				break
			}
		}
		if target.cid > 0 && (q.CID != target.cid || part < 1) {
			return fail(biliPartChanged)
		}
		l := v.list(part)
		if q.CID <= 0 || len(l.rows) != 1 || l.rows[0].target.cid != q.CID {
			return fail(biliMissing)
		}
		q.BVID = v.Data.BVID
		id = fmt.Sprintf("%s-p%d", q.BVID, part)
		if target.cid > 0 {
			id = fmt.Sprintf("%s-cid%d", q.BVID, q.CID)
		}
		row = l.rows[0].item
	}
	r := biliRequest(ctx, q)
	if r.Access == "error" {
		if r.Unavailable && r.Issue == "" {
			return fail(biliMissing)
		}
		return failedRequest(r.Issue)
	}
	if r.Access == "mismatch" && !r.Preview {
		return fail(biliMismatch)
	}
	if r.Access != "public" && r.Access != "guest" && r.Access != "login" && r.Access != "unknown" && r.Access != "mismatch" {
		return fail(biliFailure)
	}
	row.BiliAccess = r.Access
	row.Title = cmp.Or(cleanTitle(r.Title), row.Title)
	v := r.Info
	if r.Preview || bool(v.Preview || v.IsPreview) || (len(v.Durl) == 1 && v.Durl[0].Length > 0 && v.Durl[0].Length < v.Duration-2000) {
		row.Status, row.Message, row.Duration = "preview", biliPreview, ""
		if r.Access == "mismatch" {
			row.Message = "仅可试看。" + biliMismatch
		}
		return biliPlan{item: row}
	}
	if r.Protected || v.protected() || (len(v.Durl) == 1 && v.Durl[0].protected()) {
		row.Status, row.Message = "protected", biliProtected
		return biliPlan{item: row}
	}
	if r.Unavailable {
		return fail(biliMissing)
	}
	plan := biliPlan{id: id, query: q}
	if v.Duration > 0 && v.Duration < 3600000000 {
		row.Duration = durationLabel(int(v.Duration / 1000))
		plan.duration = v.Duration
	}
	plan.item = row
	plan.choose(v, quality, download, audioID)
	if len(plan.item.Options) == 0 {
		protected := func(track biliTrack) bool { return track.protected() }
		if slices.ContainsFunc(v.Dash.Video, protected) || slices.ContainsFunc(v.audioTracks(), protected) ||
			v.Dash.Dolby.protected() || v.Dash.Flac.protected() {
			row.Status, row.Message = "protected", biliProtected
			return biliPlan{item: row}
		}
		if audioID != "" {
			return fail(biliChanged)
		}
		return fail(biliMissing)
	}
	return plan
}

type biliPlan struct {
	issue    resolveIssue
	id       string
	duration int64 // Exact playback milliseconds, independent of the display label.
	item     itemView
	query    biliQuery
	formats  map[string]biliVariant
}

// 即使同尺寸的其他编码成为默认项，也保留原选项的轨道和大小，供恢复下载时核对。
type biliVariant struct {
	opt   formatOption
	tier  int
	parts []biliFormat
}

// Only these allowlisted fields can reach yt-dlp's info-json input. Never
// forward arbitrary extractor options, filenames, headers or a webpage_url:
// the latter would allow an automatic, unauthenticated re-extraction.
type biliFormat struct {
	ID      string   `json:"format_id"`
	URL     string   `json:"url"`
	Ext     string   `json:"ext"`
	Width   int      `json:"width,omitempty"`
	Height  int      `json:"height,omitempty"`
	Vcodec  string   `json:"vcodec,omitempty"`
	Acodec  string   `json:"acodec,omitempty"`
	Size    int64    `json:"filesize,omitempty"`
	backups []string // 仅在本轮使用，向下载进程一次只传一个地址。
}

// 登录与游客模式都在引擎内复核主、备用地址，最多保留三个不同节点。
func (f *biliFormat) setURLs(primary string, backup []string) {
	for _, raw := range append([]string{primary}, backup...) {
		u := webURL(raw)
		if u == nil || u.Scheme != "https" || u.Port() != "" && u.Port() != "443" {
			continue
		}
		host := strings.ToLower(u.Hostname())
		if !strings.HasSuffix(host, ".bilivideo.com") && !strings.HasSuffix(host, ".bilivideo.cn") {
			continue
		}
		raw, _, _ = strings.Cut(raw, "#")
		if f.URL == "" {
			f.URL = raw
		} else if raw != f.URL && !slices.Contains(f.backups, raw) {
			f.backups = append(f.backups, raw)
			if len(f.backups) == 2 {
				break
			}
		}
	}
}

func (f biliTrack) format(audio bool) (biliFormat, mediaFormat) {
	id := fmt.Sprintf("b%d-%d", f.ID, f.Codecid)
	v, a, ext := f.Codecs, "none", "mp4"
	if audio {
		id = "a" + strconv.Itoa(f.ID)
		v, a, ext = "none", f.Codecs, "m4a"
	}
	out := biliFormat{ID: id, Ext: ext, Width: f.Width, Height: f.Height, Vcodec: v, Acodec: a, Size: f.Size}
	out.setURLs(f.URL, slices.Concat([]string{f.URLAlt}, f.Backup, f.BackupAlt))
	return out, mediaFormat{ID: id, Ext: ext, Width: f.Width, Height: f.Height, Video: v, Audio: a, FPS: float64(cmp.Or(f.FrameRate, f.FrameRateAlt)), Size: float64(f.Size), TBR: float64(f.Bandwidth) / 1000}
}

// 登录桥接层已把可用音轨合在一起，游客响应还可能单独给出两组独立音轨。
func (v biliInfo) audioTracks() []biliTrack {
	tracks := slices.Clip(v.Dash.Audio)
	if !v.Dash.Dolby.protected() {
		tracks = append(tracks, v.Dash.Dolby.Audio...)
	}
	if a := v.Dash.Flac.Audio; a != nil && !v.Dash.Flac.protected() {
		tracks = append(tracks, *a)
	}
	return tracks
}

func (p *biliPlan) choose(v biliInfo, quality string, download bool, audioID string) {
	seconds := float64(v.Duration) / 1000
	available := make(map[string]biliFormat)
	var tracks []audioOption
	for _, a := range v.audioTracks() {
		f, media := a.format(true)
		if a.ID <= 0 || a.protected() || a.Codecs == "" || (download && f.URL == "") {
			continue
		}
		if _, exists := available[f.ID]; exists {
			continue
		}
		available[f.ID] = f
		tracks = append(tracks, media.audioOption(seconds))
	}
	tracks = rankedAudio(tracks, "")
	var track audioOption
	if audioID != "" {
		// 每次刷新地址后按稳定编号重新查找，不能按原下标匹配或回退到其他音轨。
		i := slices.IndexFunc(tracks, func(a audioOption) bool { return a.selector == audioID })
		if i < 0 {
			return
		}
		track = tracks[i]
	} else if len(tracks) > 0 {
		track = tracks[0]
	}
	audio := available[track.selector]
	p.formats = make(map[string]biliVariant)
	if p.query.AudioOnly && audio.ID != "" {
		// 视频全部受保护时不能借独立音轨绕开权限检查。
		if len(v.Dash.Video) > 0 && !slices.ContainsFunc(v.Dash.Video, func(f biliTrack) bool { return !f.protected() }) {
			return
		}
		opt := track.standalone()
		p.formats[track.selector] = biliVariant{opt: opt, parts: []biliFormat{audio}}
		p.item.Options, p.item.Preferred = []formatOption{opt}, 1
		p.item.Format, p.item.Status, p.item.Size, p.item.Estimated = "M4A", "resolved", opt.Size, opt.Estimated
		return
	}
	// At one resolution prefer the highest quality tier (e.g. 1080P+),
	// then bitrate. Retain a stable choice if the server reorders codecs.
	var variants []biliVariant
	for _, video := range v.Dash.Video {
		f, media := video.format(false)
		if video.ID <= 0 || video.protected() || video.Codecs == "" || video.Width <= 0 || video.Height <= 0 || !media.usable() ||
			audio.ID == "" || (download && f.URL == "") {
			continue
		}
		opt := combineAudio(media.measure(seconds), track)
		variants = append(variants, biliVariant{opt, video.ID, []biliFormat{f, audio}})
	}
	if len(variants) > 0 {
		p.item.AudioTracks = tracks
	}
	if len(variants) == 0 && len(v.Durl) == 1 && audioID == "" {
		d := v.Durl[0]
		var f biliFormat
		f.setURLs(d.URL, slices.Concat(d.Backup, d.BackupAlt))
		if download && f.URL == "" {
			return
		}
		height := map[int]int{6: 240, 16: 360, 32: 480, 64: 720, 74: 720, 80: 1080, 112: 1080, 116: 1080, 120: 2160, 127: 4320}[v.Quality]
		if height == 0 {
			return
		}
		id := "d" + strconv.Itoa(v.Quality)
		m := mediaFormat{ID: id, Ext: "mp4", Height: height, Size: float64(d.Size)}
		f.ID, f.Ext, f.Height, f.Size = id, "mp4", height, d.Size
		variants = append(variants, biliVariant{m.measure(seconds), v.Quality, []biliFormat{f}})
	}
	slices.SortStableFunc(variants, func(a, b biliVariant) int {
		return cmp.Or(cmp.Compare(b.opt.Height, a.opt.Height), cmp.Compare(b.opt.Width, a.opt.Width), cmp.Compare(b.tier, a.tier),
			cmp.Compare(b.opt.Bitrate, a.opt.Bitrate), cmp.Compare(a.opt.selector, b.opt.selector))
	})
	limit, _ := strconv.Atoi(quality)
	type menuKey struct {
		width, height int
		codec         string
		fps           float64
	}
	seen := make(map[menuKey]bool)
	numbers := make(map[string]int)
	for _, v := range variants {
		numbers[v.opt.selector]++
	}
	for _, v := range variants {
		opt := v.opt
		key := menuKey{opt.Width, opt.Height, opt.Codec, opt.FPS}
		// 兼容旧任务的档位和编码编号。若接口重复使用编号，新的手选项
		// 再锁定实际编码与帧率，不能因响应重排或某帧率消失而下载另一轨。
		original := opt.selector
		if _, ok := p.formats[original]; !ok {
			p.formats[original] = v
		}
		if len(v.parts) == 2 {
			exact := fmt.Sprintf("%s-%s-%.2f+%s", v.parts[0].ID, opt.Codec, opt.FPS, audio.ID)
			if _, ok := p.formats[exact]; ok {
				continue
			}
			p.formats[exact] = v
			if numbers[original] > 1 {
				opt.selector = exact
			}
		}
		if seen[key] || len(p.item.Options) >= 48 {
			continue
		}
		seen[key] = true
		p.item.Options = append(p.item.Options, opt)
		if p.item.Preferred == 0 && (limit == 0 || opt.Height <= limit) {
			p.item.Preferred = len(p.item.Options)
		}
	}
	if len(p.item.Options) == 0 {
		return
	}
	if p.item.Preferred == 0 {
		p.item.Preferred = len(p.item.Options)
	}
	opt := p.item.Options[p.item.Preferred-1]
	p.item.Format, p.item.Status = "MP4", "resolved"
	p.item.Height, p.item.Size, p.item.Estimated, p.item.Codec = opt.Height, opt.Size, opt.Estimated, opt.Codec
}

// 每轮先重新核验身份、权限和画质，换线仅使用本轮同轨道的已验证地址。
func biliDownloads(ctx context.Context, p locations, t task, i int) ([]downloadCommand, string) {
	plan := biliResolveMode(ctx, t.target(i), t.Quality, true, t.Mode == "audio", t.audioID(i))
	row := plan.item
	if row.Status != "resolved" {
		noteConnection(ctx, plan.issue)
		return nil, row.Message
	}
	choice := row.Options[row.Preferred-1].selector
	if t.Mode == "" && i < len(t.FormatIDs) && t.FormatIDs[i] != "" {
		choice = t.FormatIDs[i]
	} else if t.Mode == "" && t.Codec != "" {
		selected := codecPreference(row.Options, t.Quality, t.Codec)
		if selected == 0 {
			return nil, biliCodecChanged
		}
		choice = row.Options[selected-1].selector
	}
	variant := plan.formats[choice]
	parts := variant.parts
	if len(parts) == 0 || !validFormat(choice) {
		return nil, biliChanged
	}
	if expected := t.expectedCodec(i); t.Mode == "" && expected != "" && expected != variant.opt.Codec {
		return nil, biliCodecChanged
	}
	estimate := sizeEstimate{Bytes: variant.opt.Size, Estimated: variant.opt.Estimated, Merge: len(parts) > 1 || t.Mode == "audio"}
	// 先尝试主线及同序号备线，再交叉组合，最多 3×3 条线路。
	nv, na := len(parts[0].backups)+1, 1
	var video *biliRouteVideo
	if len(parts) == 2 {
		na += len(parts[1].backups)
		if nv*na > 1 {
			video = &biliRouteVideo{suffix: ".f" + parts[0].ID + "." + parts[0].Ext, size: parts[0].Size}
		}
	}
	commands := make([]downloadCommand, 0, nv*na)
	for shift := 0; shift < min(nv, na); shift++ {
		for index := 0; index < max(nv, na); index++ {
			vi, ai := index%nv, index%na
			if nv >= na {
				ai = (ai + shift) % na
			} else {
				vi = (vi + shift) % nv
			}
			selected := slices.Clone(parts)
			if vi > 0 {
				selected[0].URL = parts[0].backups[vi-1]
			}
			if ai > 0 {
				selected[1].URL = parts[1].backups[ai-1]
			}
			data, err := json.Marshal(map[string]any{
				"id": plan.id, "title": row.Title, "extractor": "BiliBili", "extractor_key": "BiliBili",
				"formats": selected, "http_headers": map[string]string{"Referer": biliHome},
				"duration_string": row.Duration,
			})
			if err != nil {
				return nil, biliFailure
			}
			args := append(downloadBase(p, t, i), "--load-info-json", "-", "-f", variant.opt.selector, "--http-chunk-size", "10M")
			if nv*na > 1 || len(t.Estimates) > 0 {
				key := biliRouteKey(plan.id, selected)
				for j, arg := range args {
					if tmp, ok := strings.CutPrefix(arg, "temp:"); ok {
						args[j] = "temp:" + filepath.Join(tmp, key)
					}
				}
			}
			if nv*na > 1 {
				// 有备用地址时由引擎安排重试，避免每个节点长时间重复尝试。
				args[slices.Index(args, "--retries")+1] = "0"
				args[slices.Index(args, "--socket-timeout")+1] = "10"
			}
			commands = append(commands, downloadCommand{args: args, payload: biliJSON(data), estimate: estimate, video: video, choice: variant.opt, duration: plan.duration})
		}
	}
	return commands, ""
}

// Windows 下工具可能按系统代码页读取标准输入。只转义已序列化 JSON 中的
// 非 ASCII 字符，避免中文标题变成乱码，导致 ffprobe 找不到临时文件。
func biliJSON(data []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(data))
	for _, r := range string(data) {
		switch {
		case r < 128:
			out.WriteByte(byte(r))
		case r <= 0xffff:
			fmt.Fprintf(&out, "\\u%04x", r)
		default:
			a, b := utf16.EncodeRune(r)
			fmt.Fprintf(&out, "\\u%04x\\u%04x", a, b)
		}
	}
	return out.Bytes()
}

// 不同轨道或节点各用一个断点目录。资源大小已知时忽略签名变化，
// 大小未知时采用完整查询串计算摘要，路径中不含播放地址。
func biliRouteKey(id string, selected []biliFormat) string {
	h := sha256.New()
	for _, f := range selected {
		u := webURL(f.URL)
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00", id, f.ID, f.Size, u.Hostname(), u.EscapedPath(), f.Vcodec, f.Acodec)
		if f.Size <= 0 {
			fmt.Fprint(h, u.RawQuery)
		}
	}
	return fmt.Sprintf("b-%x", h.Sum(nil)[:8])
}
