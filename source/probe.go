package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// videoTarget 只在本地保留可重新检索的页面和原始条目下标。
// 浏览器卡片使用从 1 开始的行号，不需要接收下载用的临时媒体地址。
type videoTarget struct {
	url   string
	index int
	cid   int64 // 普通 bilibili 投稿的内容编号，分 P 排序变化后仍指向原视频。
}

// candidate 把下载定位信息和展示信息放在一起，标题变化不会改变下载目标。
type candidate struct {
	target videoTarget
	item   itemView
}

// inspection 表示一个输入的结果。preselect 标记单集链接的原始目标，行号要等合并后才确定。
type inspection struct {
	issue       resolveIssue
	retryDouyin *douyinQuery
	partial     bool // 仅在主动停止普通列表检索时交还已校验的条目。
	rows        []candidate
	warning     string
	preselect   videoTarget // 输入明确指定的单集，整季或普通视频留空。
	collection  *collectionView
}

// probeMetadata 对应下载器按字段输出的 JSON。只接收构建卡片和可用格式所需的字段。
type probeMetadata struct {
	flatEntry
	Title         json.RawMessage
	ID            string
	FormatID      string `json:"format_id"`
	Height        int
	Size          float64 `json:"filesize"`
	Estimate      float64 `json:"filesize_approx"`
	Duration      float64
	Thumbnail     string
	VideoCodec    string `json:"vcodec"`
	Uploader      string
	Channel       string
	Released      string `json:"release_date"`
	Uploaded      string `json:"upload_date"`
	Series        string
	PlaylistTitle string          `json:"playlist_title"`
	EpisodeNumber json.RawMessage `json:"episode_number"`
	Ext           string
}

// entryArgs 限制一次解析或下载只处理选中的目标，正序号保留多视频页中的原始位置。
func entryArgs(index int) []string {
	if index > 0 {
		return []string{"--yes-playlist", "--playlist-items", strconv.Itoa(index)}
	}
	// 单个播放地址也可能带有列表参数，应明确禁止下载器再次展开整份播放列表。
	return []string{"--no-playlist", "--playlist-items", "1"}
}

// probeArgs 为检索和解析配置只读探测，网址从标准输入读取，两种模式均不保存媒体。
func probeArgs(ctx context.Context, fields string, flat bool) []string {
	// The catalog owns the retry budget for precise resolution. Do not
	// multiply its attempts with hidden retries inside each extractor run.
	retries := "1"
	if ctx.Value(resolutionPassKey{}) != nil {
		retries = "0"
	}
	args := []string{
		"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--simulate",
		"--encoding", "utf-8", "--socket-timeout", "12", "--extractor-retries", retries, "--retries", retries,
		"--add-header", "Accept-Language: zh-CN,zh;q=0.9", "--print", fields, "--batch-file", "-",
	}
	// 多读一条用于区分刚好达到结果上限和列表已被截断。
	if flat {
		return append(args, "--flat-playlist", "--playlist-items", "1:"+strconv.Itoa(maxExpandedLinks+1))
	}
	return args
}

// metadataArgs 浅层检索只需要列表信息，精确解析才要求下载器列出可选音视频格式。
func metadataArgs(ctx context.Context, target videoTarget, flat bool, quality string) []string {
	fields := "%(.{_type,id,url,webpage_url,playlist_index,playlist_count,n_entries,playlist_webpage_url,playlist_title,series,episode_number,title,uploader,channel,release_date,upload_date,thumbnail,duration_string,duration,ext,protocol,height,filesize,filesize_approx,vcodec,format_id})j\t%(thumbnails.-1.url)j"
	if flat {
		// 单页播放器仅在确认只有一个格式时核对媒体路径。浅检只取格式编号。
		fields += "\t%(formats.:.{format_id})j"
	} else {
		fields += "\t%(formats.:.{format_id,ext,width,height,fps,tbr,abr,vbr,vcodec,acodec,language,filesize,filesize_approx,has_drm})j"
	}
	args := append(probeArgs(ctx, fields, flat), "--color", "never", "--no-warnings")
	if flat {
		return args
	}
	args = append(args, entryArgs(target.index)...)
	// 站点可能只提供高于偏好上限的画质。探测时保留备用选择以便列出可用项，
	// 实际下载再使用用户确认的选择。
	if prefs := qualityArgs(quality); len(prefs) > 0 {
		return append(args, "-f", prefs[1]+"/bv*+ba/b")
	}
	return args
}

// fallbackItem 从网址生成待解析卡片，直链可以先显示文件类型，普通页面只提供基本标识。
func fallbackItem(target videoTarget) itemView {
	u, _ := url.Parse(target.url)
	label := u.Hostname()
	format := ""
	if mediaLink(u) {
		label = path.Base(u.Path)
		format = strings.ToUpper(strings.TrimPrefix(path.Ext(label), "."))
	} else if target.index > 0 {
		label += " · 视频 " + strconv.Itoa(target.index)
	} else if suffix := strings.Trim(path.Base(u.Path), "/."); suffix != "" {
		label += " / " + suffix
	}
	return itemView{Title: cleanTitle(label), Format: format, Source: u.Hostname(), Status: "pending"}
}

// needsTitle 判断当前标题是否只是占位值，避免网页补全覆盖已有的有效标题。
func (row candidate) needsTitle() bool {
	return row.item.Title == fallbackItem(row.target).Title || strings.HasPrefix(row.item.Title, "视频 ")
}

// metadataRow 分开读取条目、备用封面和格式列表。仅在直接输入音频文件时接受纯音频条目。
func metadataRow(line string, source videoTarget, flat bool) (candidate, bool) {
	raw, lastThumb, _ := strings.Cut(line, "\t")
	lastThumb, formats, _ := strings.Cut(lastThumb, "\t")
	var data probeMetadata
	if json.Unmarshal([]byte(raw), &data) != nil || data.Type == "playlist" || data.Type == "multi_video" || data.Index < 0 || data.Index > maxExpandedLinks {
		return candidate{}, false
	}
	if data.VideoCodec == "none" && audioFile("."+strings.ToLower(data.Ext)) {
		u := webURL(source.url)
		if source.index != 0 || u == nil || !audioFile(strings.ToLower(path.Ext(u.Path))) {
			return candidate{}, false
		}
	}
	target := source
	if flat && data.Index > 0 {
		if link := data.videoLink(pageKey(source.url)); link != "" {
			target = videoTarget{url: link}
		} else {
			// 同一页面内的多个播放器可能共享父页，只提供短时有效的流地址。
			// 保留父页和条目序号，解析及重试时重新定位。
			target.index = data.Index
		}
	} else if (flat && (data.Count > 1 || data.flatEntry.Size > 1)) ||
		(!flat && source.index > 0 && data.Index != source.index) {
		return candidate{}, false
	}
	// 优先使用可解码的标题。备用 ID 不得像网址或查询串，避免把请求参数当成标题。
	item := fallbackItem(target)
	item.sourceID = searchSourceID(data.ID, target, data.URL)
	if flat && target.index == 0 && item.sourceID.Player != "" {
		var choices []mediaFormat
		if data.Index > 0 || json.Unmarshal([]byte(formats), &choices) != nil || len(choices) != 1 || choices[0].ID == "" {
			item.sourceID.Player = ""
		}
	}
	item.Series = cleanTitle(cmp.Or(data.Series, data.PlaylistTitle))
	item.Author = cleanTitle(cmp.Or(data.Uploader, data.Channel))
	for _, rawDate := range []string{data.Released, data.Uploaded} {
		if d, err := time.Parse("20060102", rawDate); err == nil {
			item.Published = d.Format(time.DateOnly)
			break
		}
	}
	item.Codec = codecLabel(data.VideoCodec)
	if n, err := strconv.Atoi(strings.Trim(string(data.EpisodeNumber), `"`)); err == nil && n > 0 {
		item.Episode = strconv.Itoa(n)
	} else if data.Index > 0 {
		item.Episode = strconv.Itoa(data.Index)
	}
	if s := title(string(data.Title)); s != "" {
		item.Title = s
	} else if id := data.ID; id != "" && len(id) <= 80 && !strings.ContainsAny(id, "/?=&:") {
		item.Title = cleanTitle("视频 " + id)
	}
	var meta view
	setPreview(&meta, raw)
	if meta.Thumbnail == "" && lastThumb != "" {
		var thumb string
		if json.Unmarshal([]byte(lastThumb), &thumb) == nil && validThumbnail(thumb) {
			meta.Thumbnail = thumb
		}
	}
	item.Thumbnail, item.Duration = meta.Thumbnail, meta.Duration
	if item.Duration == "" && data.Duration > 0 && data.Duration < 3600000 {
		item.Duration = durationLabel(int(data.Duration))
	}
	item.Format = cmp.Or(meta.Format, item.Format)
	if data.Height > 0 && data.Height < 100000 {
		item.Height = data.Height
	}
	if data.Size > 0 && data.Size < 9e15 {
		item.Size = int64(data.Size)
	} else if data.Estimate > 0 && data.Estimate < 9e15 {
		item.Size = int64(data.Estimate)
		item.Estimated = true
	}
	// 精确解析才生成菜单。若首选项的大小只是估算，优先采用条目提供的确定字节数。
	if !flat {
		item.Status = "resolved"
		item.Options, item.Preferred, item.AudioTracks = formatChoices(formats, data.FormatID, data.Duration)
		item.estimateSizes()
		if item.Preferred > 0 {
			opt := &item.Options[item.Preferred-1]
			if opt.selector == data.FormatID && item.Size > 0 && (!item.Estimated || opt.Size == 0) {
				opt.Size, opt.Estimated = item.Size, item.Estimated
			}
			item.Size, item.Estimated = opt.Size, opt.Estimated
		}
	}
	return candidate{target: target, item: item}, true
}

// durationLabel 按时长决定是否显示小时，分和秒固定为两位。
func durationLabel(s int) string {
	pad := func(n int) string { return strconv.Itoa(100 + n)[1:] }
	clock := pad(s/60%60) + ":" + pad(s%60)
	if s >= 3600 {
		clock = strconv.Itoa(s/3600) + ":" + clock
	}
	return clock
}

const limitWarning = "结果超过 1000 个视频，请分批检索。"
const emptyWarning = "未检索到视频，请检查链接或换用视频详情页。"
const resolveWarning = "无法解析此视频，请检查链接或稍后重试。"

// mediaHeaders 在提取器未给出大小时探测普通视频文件。只请求响应头，不带登录信息，
// 不跟随重定向。分段播放清单的长度代表清单文件本身，不能当作整段视频的大小。
func mediaHeaders(ctx context.Context, raw, source string) (int64, bool, resolveIssue) {
	u := webURL(raw)
	if u == nil || raw == source {
		return 0, false, ""
	}
	// 直接输入的音频文件和视频一样可以按响应头预估。页面发现仍限定视频。
	ext := strings.ToLower(path.Ext(u.Path))
	audio := source == "" && audioFile(ext)
	if !audio && !videoFile(ext) {
		return 0, false, ""
	}
	// 由页面发现的媒体只探测同协议、同主机和端口的地址。直接输入的文件无需比较来源。
	if source != "" {
		page, err := url.Parse(source)
		if err != nil || page.Scheme != u.Scheme || !strings.EqualFold(page.Host, u.Host) {
			return 0, false, ""
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, raw, nil)
	if err != nil {
		return 0, false, ""
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return 0, false, ""
	}
	defer resp.Body.Close()
	// HEAD may be unsupported, so normally allow the extractor to try GET.
	// Respect explicit backpressure before launching a second request.
	if resp.StatusCode == http.StatusTooManyRequests {
		return 0, false, issueLimited
	}
	if resp.StatusCode >= 400 && resp.Header.Get("Retry-After") != "" {
		return 0, false, issueLater
	}
	kind := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !(strings.HasPrefix(kind, "video/") || audio && strings.HasPrefix(kind, "audio/") || strings.HasPrefix(kind, "application/octet-stream")) {
		return 0, false, ""
	}
	return max(0, resp.ContentLength), true, ""
}

// inspect 是检索与解析的共同入口。两者均不创建下载目录、恢复记录或下载归档。
// flat 为真时允许返回多行，精确解析一个目标时只能返回一行。
func inspect(ctx context.Context, p locations, target videoTarget, flat bool, quality string) inspection {
	if flat {
		if u := webURL(target.url); u != nil && strings.EqualFold(u.Host, "b23.tv") {
			if page := biliShare(ctx, target.url); page != "" {
				target.url = page
			}
		}
		if id := biliLiveID(target.url); id != "" {
			info := liveRoom{liveBili, id}.lookup(ctx, "")
			if info.problem == "" || info.problem == "offline" || info.problem == "unavailable" {
				info.biliSummary(ctx)
			}
			return info.inspection()
		}
	}
	if kind, id := douyinTarget(target.url); kind != "" {
		return douyinInspect(ctx, kind, id, quality)
	}
	// bilibili 使用专门的分集列表和播放权限核验，避免通用提取器按游客身份覆盖登录结果。
	if id := biliTarget(target.url); id != "" {
		if flat {
			return biliList(ctx, target.url, id)
		}
		plan := biliResolve(ctx, target, quality, false)
		if plan.item.Status == "error" {
			return inspection{warning: plan.item.Message, issue: plan.issue}
		}
		return inspection{rows: []candidate{{target: target, item: plan.item}}}
	}
	failure := resolveWarning
	if flat {
		failure = emptyWarning
		u, _ := url.Parse(target.url)
		if mediaLink(u) {
			return inspection{rows: []candidate{{target: target, item: fallbackItem(target)}}}
		}
	} else if target.index == 0 {
		// 普通文件能通过响应头确认时直接返回，减少启动外部程序的次数。
		if size, ok, issue := mediaHeaders(ctx, target.url, ""); issue != "" {
			return inspection{warning: issue.Error(), issue: issue}
		} else if ok {
			item := fallbackItem(target)
			item.Size, item.Status, item.direct = size, "resolved", true
			return inspection{rows: []candidate{{target: target, item: item}}}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := downloader(p, metadataArgs(ctx, target, flat, quality))
	cmd.Stdin = strings.NewReader(target.url + "\n")
	out, stop, err := p.startDownloader(ctx, cmd, true)
	if err != nil {
		if errors.Is(err, errDownloaderStart) {
			failure = "无法启动检索组件，请检查安装目录。"
		}
		return inspection{warning: failure}
	}
	defer stop()
	var result inspection
	var unsupported, missingTitles bool
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 8192), 512*1024)
	for sc.Scan() {
		line := sc.Text()
		// 输出中还夹有工具启动提示和错误行，只有符合预期结构的 JSON 才参加条目解析。
		if strings.HasPrefix(line, "ERROR:") {
			unsupported = unsupported || strings.Contains(strings.ToLower(line), "unsupported url")
			if flat {
				result.warning = reason(line, failure)
			} else if result.warning == "" || result.issue.temporary() {
				// An explicit rejection must survive a subsequent network error.
				result.warning, result.issue = websiteFailure(line, failure)
			}
			continue
		}
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if len(result.rows) >= maxExpandedLinks {
			result.warning = limitWarning
			stop()
			break
		}
		// 单项解析若意外返回多行，就不能确定哪一行才是用户选择的目标。
		if !flat && len(result.rows) > 0 {
			result = inspection{warning: resolveWarning}
			stop()
			break
		}
		row, ok := metadataRow(line, target, flat)
		if !ok {
			if result.warning == "" {
				result.warning = failure
			}
			continue
		}
		if flat && row.target.url != target.url && row.needsTitle() {
			missingTitles = true
		}
		if !flat && row.item.Size == 0 && row.item.Format != "M3U8" &&
			(row.item.Preferred == 0 || row.item.Options[row.item.Preferred-1].Video == nil) {
			var info struct{ URL string }
			raw, _, _ := strings.Cut(line, "\t")
			if json.Unmarshal([]byte(raw), &info) == nil {
				row.item.Size, _, _ = mediaHeaders(ctx, info.URL, target.url)
				if i := row.item.Preferred; i > 0 && row.item.Size > 0 {
					opt := &row.item.Options[i-1]
					opt.Size, opt.Estimated = row.item.Size, false
				}
			}
		}
		result.rows = append(result.rows, row)
	}
	if sc.Err() != nil {
		stop()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		// 保留用户主动停止前已逐行校验的条目。超时、断线和精确解析仍失败。
		if flat && context.Cause(ctx) == errSearchStopped && len(result.rows) > 0 {
			result.partial = true
			return result
		}
		if !flat {
			if result.warning != "" && !result.issue.temporary() {
				return inspection{warning: result.warning}
			}
			return inspection{warning: issueTimeout.Error(), issue: issueTimeout}
		}
		return inspection{warning: "检索或解析超时，请重试。"}
	}
	if err != nil || sc.Err() != nil || len(result.rows) == 0 {
		result.warning = cmp.Or(result.warning, failure)
	}
	// 仅在通用提取器明确不支持该页面，或列表缺少标题时，尝试读取页面上的静态链接。
	if flat && ((unsupported && len(result.rows) == 0) || missingTitles) {
		return pageLinks(ctx, target.url, result)
	}
	return result
}
