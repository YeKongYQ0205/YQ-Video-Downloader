package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	attachmentImageLimit = 16 << 20
	attachmentTextLimit  = 4 << 20
	attachmentMetaLimit  = 8 << 20
)

type attachmentSource struct {
	slot    int
	caption string
	site    string
	page    *url.URL
	cover   string
	tracks  []attachmentTrack
}

type genericAttachmentMeta struct {
	Index     int `json:"playlist_index"`
	Thumbnail string
	Subtitles map[string][]attachmentTrack
	Automatic map[string][]attachmentTrack `json:"automatic_captions"`
	Chapters  json.RawMessage
}

type attachmentCacheKey struct{}

type genericAttachmentCache struct {
	once                  sync.Once
	target                videoTarget
	cover, subs, chapters bool
	meta                  *genericAttachmentMeta
}

// 缓存仅在当前作品的本轮附件处理中有效，独立文件和封装素材共享同一次探测。
func withAttachmentCache(ctx context.Context, needed []string) context.Context {
	cache := &genericAttachmentCache{
		cover:    slices.Contains(needed, "cover"),
		subs:     slices.ContainsFunc(needed, func(k string) bool { return subtitleLabels[k] != "" }),
		chapters: slices.Contains(needed, "chapters"),
	}
	return context.WithValue(withBiliAttachmentCache(ctx), attachmentCacheKey{}, cache)
}

func genericAttachmentInfo(ctx context.Context, p locations, target videoTarget, cover, subs, chapters bool) *genericAttachmentMeta {
	if ctx.Err() != nil {
		return nil
	}
	cache, ok := ctx.Value(attachmentCacheKey{}).(*genericAttachmentCache)
	if ok && (!cover || cache.cover) && (!subs || cache.subs) && (!chapters || cache.chapters) {
		cache.once.Do(func() {
			cache.target = target
			cache.meta = probeGenericAttachments(ctx, p, target, cache.cover, cache.subs, cache.chapters)
		})
		if cache.target == target {
			return cache.meta
		}
	}
	return probeGenericAttachments(ctx, p, target, cover, subs, chapters)
}

// 只向检索组件请求附件信息，限定原视频的条目。媒体地址不写入命令行或任务记录。
func probeGenericAttachments(ctx context.Context, p locations, target videoTarget, cover, subs, chapters bool) *genericAttachmentMeta {
	fields := "%(.{playlist_index"
	if cover {
		fields += ",thumbnail"
	}
	if subs {
		fields += ",subtitles,automatic_captions"
	}
	if chapters {
		fields += ",chapters"
	}
	fields += "})j"
	args := append(probeArgs(ctx, fields, false), "--color", "never", "--no-warnings")
	cmd := downloader(p, append(args, entryArgs(target.index)...))
	cmd.Stdin = strings.NewReader(target.url + "\n")
	var failureLine extractorFailure
	cmd.Stderr = &failureLine
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	out, stop, err := p.startDownloader(ctx, cmd, false)
	if err != nil {
		return nil
	}
	defer stop()
	data, err := io.ReadAll(io.LimitReader(out, attachmentMetaLimit+1))
	if err != nil || len(data) > attachmentMetaLimit {
		stop()
	}
	if cmd.Wait() != nil || err != nil || len(data) > attachmentMetaLimit || ctx.Err() != nil {
		failureLine.observe(ctx)
		return nil
	}
	var meta genericAttachmentMeta
	if json.Unmarshal(data, &meta) != nil || (target.index > 0 && meta.Index != target.index) {
		return nil
	}
	return &meta
}

func (s *attachmentSource) generic(ctx context.Context, p locations, target videoTarget, cover, subs bool) string {
	meta := genericAttachmentInfo(ctx, p, target, cover, subs, false)
	if meta == nil {
		return "未能读取此视频的附件信息。"
	}
	s.cover = meta.Thumbnail
	if subs {
		s.addTracks(meta.Subtitles, false)
		s.addTracks(meta.Automatic, true)
	}
	return ""
}

func (s *attachmentSource) inspect(ctx context.Context, p locations, target videoTarget, wanted []string) string {
	s.page = webURL(target.url)
	if s.page == nil {
		return "视频链接无效，无法读取附件。"
	}
	wantSubs := slices.ContainsFunc(wanted, func(k string) bool { return k != "cover" && k != "caption" })
	var msg string
	if biliTarget(target.url) != "" {
		s.site = "bili"
		var subs map[string]string
		s.cover, subs, msg = biliAttachmentInfo(ctx, target, wantSubs)
		for lang, address := range subs {
			s.tracks = append(s.tracks, attachmentTrack{lang: lang, URL: address, Ext: "bcc", auto: strings.HasPrefix(lang, "ai-")})
		}
	} else if kind, id := douyinTarget(target.url); kind != "" {
		s.site = "douyin"
		if kind != "note" && kind != "video" {
			return dyChanged
		}
		if slices.Contains(wanted, "cover") || slices.Contains(wanted, "caption") {
			var plan douyinPlan
			plan, msg = dyResolveWork(ctx, kind, id, "best", "", false, "", "")
			if msg != "" {
				noteConnection(ctx, plan.issue)
			}
			s.cover, s.caption = plan.cover, plan.caption
		}
	} else {
		msg = s.generic(ctx, p, target, slices.Contains(wanted, "cover"), wantSubs)
	}
	return msg
}

func (s attachmentSource) allowed(raw string) bool {
	switch s.site {
	case "bili":
		return dyTrustedURL(raw, "hdslb.com")
	case "douyin":
		return dyTrustedURL(raw, "douyinpic.com", "douyinpic.cn", "byteimg.com")
	}
	u := webURL(raw)
	if u == nil || u.Fragment != "" || u.Path == "" {
		return false
	}
	// 网页自身可使用普通 HTTP，跨站 CDN 只接收标准 HTTPS 地址。
	if s.page != nil && s.page.Scheme == u.Scheme && strings.EqualFold(s.page.Host, u.Host) {
		return true
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !attachmentPublicIP(ip) {
		return false
	}
	return u.Scheme == "https" && (u.Port() == "" || u.Port() == "443")
}

func attachmentPublicIP(ip net.IP) bool {
	v4 := ip.To4()
	// 100.64.0.0/10 是运营商共享地址，不能当作公开 CDN。
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !(v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64)
}

// 在域名解析之后检查实际拨号地址，防止页面提供的附件或重定向指向本机、内网等。
// 仅当输入本身是明确的本地 IP 时，允许从同一个端点取得资源。
func (s attachmentSource) client() *http.Client {
	dial := &net.Dialer{Timeout: 8 * time.Second}
	dial.Control = func(_, addr string, _ syscall.RawConn) error {
		host, port, err := net.SplitHostPort(addr)
		ip := net.ParseIP(host)
		if err == nil && ip != nil {
			if s.page != nil && ip.Equal(net.ParseIP(s.page.Hostname())) && port == s.page.Port() {
				return nil
			}
			if attachmentPublicIP(ip) {
				return nil
			}
		}
		return errors.New("附件地址不可用")
	}
	tr := &http.Transport{
		DialContext: dial.DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 128 << 10,
		TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 12 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !s.allowed(req.URL.String()) {
			return http.ErrUseLastResponse
		}
		s.headers(req)
		return nil
	}}
}

// Test fixtures can supply an offline transport without weakening the
// production URL, redirect, timeout and public address checks.
type attachmentTransportKey struct{}

func (s attachmentSource) clientFor(ctx context.Context) *http.Client {
	c := s.client()
	if s.site == "douyin" {
		// Pictures use a per-request idle timer, so a large file that keeps
		// making progress is not stopped by the small-attachment deadline.
		c.Timeout = 0
	}
	if rt, ok := ctx.Value(attachmentTransportKey{}).(http.RoundTripper); ok {
		c.Transport = rt
	}
	return c
}

func (s attachmentSource) headers(req *http.Request) {
	req.Header.Del("Referer")
	switch s.site {
	case "bili":
		req.Header.Set("Referer", biliHome)
	case "douyin":
		req.Header.Set("Referer", "https://www.douyin.com/")
	}
	req.Header.Set("User-Agent", "YQVideoDownloader (Windows)")
}

func (s attachmentSource) read(ctx context.Context, client *http.Client, raw string, limit int64) []byte {
	if !s.allowed(raw) || ctx.Err() != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil
	}
	s.headers(req)
	res, err := client.Do(req)
	if err != nil {
		noteConnection(ctx, err)
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		noteConnection(ctx, httpIssue(res.StatusCode))
		return nil
	}
	if res.ContentLength > limit || strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html") {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	noteConnection(ctx, err)
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

// 不依赖网址后缀或服务端 Content-Type，不重新编码封面。
func attachmentImageExt(data []byte) string {
	return dyPictureFormat(bufio.NewReader(bytes.NewReader(data)))
}

const attachmentWriteFailure = "写入失败，请检查保存位置和磁盘空间。"

func attachmentDestination(ctx context.Context, p locations, t task, dir, name string) (string, string) {
	if e := t.attachmentFor; e != nil {
		if state, _ := e.fileState(); state != "saved" || e.ID != t.ID || e.Mode == "extras" {
			return "", "原成品发生变化，请重新核对文件。"
		}
		dir = e.dir()
	}
	if t.materialDir != "" && dir == t.materialDir && t.attachmentFor == nil {
		rel, err := filepath.Rel(p.parts(), dir)
		if err != nil || !filepath.IsLocal(rel) || filepath.Base(dir) != "materials" || p.ownedParts(t.ID) != nil || storagePath(dir) != nil || !singleFileName(name) || strings.ContainsAny(name, invalidFilename+"\x00") || ctx.Err() != nil {
			return "", attachmentWriteFailure
		}
		return dir, ""
	}
	if t.attachmentFor == nil && t.Destination != "" && p.checkDestination(t) != nil {
		return "", attachmentWriteFailure
	}
	if !p.owns(t.ID) || !filepath.IsLocal(name) || filepath.Base(name) != name ||
		strings.ContainsAny(name, invalidFilename+"\x00") || p.prepareRoot(dir) != nil || storagePath(dir) != nil ||
		ctx.Err() != nil {
		return "", attachmentWriteFailure
	}
	return dir, ""
}

func saveAttachmentIn(ctx context.Context, p locations, t task, dir, name string, data []byte) string {
	dir, msg := attachmentDestination(ctx, p, t, dir, name)
	if msg != "" {
		return msg
	}
	if len(data) == 0 {
		return attachmentWriteFailure
	}
	f, err := os.CreateTemp(dir, ".yq-attachment-*.tmp")
	if err != nil {
		return attachmentWriteFailure
	}
	defer os.Remove(f.Name())
	defer f.Close()
	_, err = f.Write(data)
	if err == nil && validSidecar("cover", name) && !dyPictureComplete(ctx, f, strings.TrimPrefix(filepath.Ext(name), "."), int64(len(data))) {
		return "图片不完整或格式不受支持，请重试。"
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || ctx.Err() != nil || storagePath(dir) != nil {
		return attachmentWriteFailure
	}
	if t.Destination != "" && dir == p.out(t) && p.checkDestination(t) != nil {
		return attachmentWriteFailure
	}
	return publishAttachment(ctx, f.Name(), filepath.Join(dir, name))
}

func publishAttachment(ctx context.Context, temp, dst string) string {
	// 同盘发布不覆盖。若上次在发布后、写入回执前中断，只接受逐字节完全相同的成品。
	if err := dyPublish(ctx, temp, dst); err != nil {
		if _, e := os.Lstat(dst); e == nil {
			return "同名文件已存在，请移走或改名后重试。"
		}
		return attachmentWriteFailure
	}
	return ""
}

func fetchAttachments(ctx context.Context, p locations, t task, i int, stem string, needed []string, record func(kind, name string) error) string {
	if len(needed) == 0 {
		return ""
	}
	if i < 0 || i >= len(t.URLs) || stem == "" || stem == "." || stem == ".." || strings.ContainsAny(stem, invalidFilename+"\x00") ||
		!filepath.IsLocal(stem+".srt") || record == nil || len(needed) > maxAssets ||
		slices.ContainsFunc(needed, func(k string) bool { return attachmentLabel(k) == "" }) {
		return "附件请求或文件名无效。"
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if ctx.Err() != nil {
		return "附件下载已停止。"
	}
	var source attachmentSource
	source.slot = i
	if msg := source.inspect(lookup, p, t.target(i), needed); msg != "" {
		return msg
	}
	// The page lookup is bounded. A streaming Douyin cover uses its own
	// inactivity timer and still follows the caller's cancellation.
	transfer := lookup
	if source.site == "douyin" {
		transfer = ctx
	}
	return source.save(transfer, p, t, stem, needed, record, source.clientFor(transfer))
}

func (s attachmentSource) save(ctx context.Context, p locations, t task, stem string, needed []string, record func(string, string) error, client *http.Client) string {
	var problems []string
	seen := map[string]bool{}
	for _, kind := range needed {
		if seen[kind] {
			continue
		}
		seen[kind] = true
		if ctx.Err() != nil {
			return "附件下载已停止或超时。"
		}
		var data []byte
		var name, msg string
		streamed := false
		label := attachmentLabel(kind)
		dir := p.itemDir(t, s.slot)
		if t.materialDir != "" {
			dir = t.materialDir
		}
		if kind == "caption" {
			if s.site != "douyin" || strings.TrimSpace(s.caption) == "" {
				msg = "未提供。"
			} else if len(s.caption) > attachmentTextLimit {
				msg = "内容过长，无法保存。"
			} else {
				name = stem + ".txt"
				data = []byte(s.caption)
			}
		} else if kind == "cover" {
			if s.cover == "" {
				msg = "未提供。"
			} else if s.site == "douyin" {
				name, msg = s.saveDouyinPicture(ctx, p, t, dir, client, stem+".cover", []string{s.cover})
				streamed = msg == ""
			} else {
				data = s.read(ctx, client, s.cover, attachmentImageLimit)
				if ext := attachmentImageExt(data); ext != "" {
					name = stem + ".cover." + ext
				} else {
					msg = "获取失败或图片格式不受支持。"
				}
			}
		} else {
			lang := kind
			var pinned string
			if e := t.attachmentFor; e != nil {
				pinned = e.AutoLanguage
			} else if t.autoLang != nil {
				pinned = *t.autoLang
			}
			if kind == "auto" && pinned != "" {
				if subtitleLabels[pinned] != "" {
					lang = pinned
				} else {
					matched := s
					matched.tracks = nil
					for _, tr := range s.tracks {
						if attachmentLanguage(tr.lang) == pinned {
							matched.tracks = append(matched.tracks, tr)
						}
					}
					s = matched
				}
			}
			data, msg = s.subtitle(ctx, p, client, lang, t.autoLang)
			if pinned != "" && kind == "auto" && msg == "未提供。" {
				msg = "未找到原先选中的字幕语言，请检查来源。"
			}
			name = stem + "." + kind + ".srt"
		}
		if msg == "未提供。" && t.OutputVersion > 0 && record != nil && record(kind, "") == nil {
			continue
		}
		if !streamed && ctx.Err() != nil {
			return "附件下载已停止或超时。"
		}
		if msg == "" && !validSidecar(kind, name) {
			msg = "文件名无效。"
		}
		if msg == "" && !streamed {
			msg = saveAttachmentIn(ctx, p, t, dir, name, data)
		}
		if msg == "" && record(kind, name) != nil {
			msg = "已保存，但无法写入进度。"
		}
		if msg != "" {
			problems = append(problems, label+msg)
		}
	}
	return strings.Join(problems, "")
}
