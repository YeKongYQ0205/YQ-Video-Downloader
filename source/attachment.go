package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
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
	"syscall"
	"time"
)

const (
	attachmentImageLimit = 16 << 20
	attachmentTextLimit  = 4 << 20
	attachmentMetaLimit  = 8 << 20
)

type attachmentSource struct {
	site   string
	page   *url.URL
	cover  string
	tracks []attachmentTrack
}

// 只向检索组件请求附件信息，限定原视频的条目。媒体地址不写入命令行或任务记录。
func (s *attachmentSource) generic(ctx context.Context, p locations, target videoTarget, wantSubs bool) string {
	const failure = "未能读取此视频的附件信息。"
	fields := "%(.{playlist_index,thumbnail})j"
	if wantSubs {
		fields = "%(.{playlist_index,thumbnail,subtitles,automatic_captions})j"
	}
	args := append(probeArgs(fields, false), "--color", "never", "--no-warnings")
	cmd := downloader(p, append(args, entryArgs(target.index)...))
	cmd.Stdin = strings.NewReader(target.url + "\n")
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	out, stop, err := p.startDownloader(ctx, cmd, false)
	if err != nil {
		return failure
	}
	defer stop()
	data, err := io.ReadAll(io.LimitReader(out, attachmentMetaLimit+1))
	if err != nil || len(data) > attachmentMetaLimit {
		stop()
	}
	if cmd.Wait() != nil || err != nil || len(data) > attachmentMetaLimit || ctx.Err() != nil {
		return failure
	}
	var meta struct {
		Index     int `json:"playlist_index"`
		Thumbnail string
		Subtitles map[string][]attachmentTrack
		Automatic map[string][]attachmentTrack `json:"automatic_captions"`
	}
	if json.Unmarshal(data, &meta) != nil || (target.index > 0 && meta.Index != target.index) {
		return failure
	}
	s.cover = meta.Thumbnail
	s.addTracks(meta.Subtitles, false)
	s.addTracks(meta.Automatic, true)
	return ""
}

func (s *attachmentSource) inspect(ctx context.Context, p locations, target videoTarget, wanted []string) string {
	s.page = webURL(target.url)
	if s.page == nil {
		return "视频链接无效，无法读取附件。"
	}
	wantSubs := slices.ContainsFunc(wanted, func(k string) bool { return k != "cover" })
	var msg string
	if biliTarget(target.url) != "" {
		s.site = "bili"
		var subs map[string]string
		s.cover, subs, msg = biliAttachmentInfo(ctx, target, wantSubs)
		for lang, address := range subs {
			s.tracks = append(s.tracks, attachmentTrack{lang: lang, URL: address, Ext: "bcc", auto: strings.HasPrefix(lang, "ai-")})
		}
	} else if kind, _ := douyinTarget(target.url); kind != "" {
		s.site = "douyin"
		if slices.Contains(wanted, "cover") {
			s.cover, msg = douyinCover(ctx, target)
		}
	} else {
		msg = s.generic(ctx, p, target, wantSubs)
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
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > limit || strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html") {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

// 不依赖网址后缀或服务端 Content-Type，不重新编码封面。
func attachmentImageExt(data []byte) string {
	if len(data) < 12 {
		return ""
	}
	if len(data) >= 25 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" &&
		int64(binary.LittleEndian.Uint32(data[4:8]))+8 == int64(len(data)) &&
		binary.LittleEndian.Uint32(data[16:20]) > 0 && int64(binary.LittleEndian.Uint32(data[16:20])) <= int64(len(data)-20) &&
		slices.Contains([]string{"VP8 ", "VP8L", "VP8X"}, string(data[12:16])) {
		return "webp"
	}
	if len(data) >= 24 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis") &&
		binary.BigEndian.Uint32(data[:4]) >= 16 && int(binary.BigEndian.Uint32(data[:4])) <= len(data) && bytes.Contains(data, []byte("mdat")) {
		return "avif"
	}
	if config, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && config.Width > 0 && config.Height > 0 {
		switch format {
		case "jpeg":
			return "jpg"
		case "png", "gif":
			return format
		}
	}
	return ""
}

func saveAttachment(ctx context.Context, p locations, t task, name string, data []byte) string {
	const failure = "写入失败，请检查保存位置和磁盘空间。"
	dir := p.out(t)
	if !p.owns(t.ID) || !filepath.IsLocal(name) || filepath.Base(name) != name ||
		strings.ContainsAny(name, invalidFilename+"\x00") || p.prepareRoot(dir) != nil || storagePath(dir) != nil ||
		len(data) == 0 || ctx.Err() != nil {
		return failure
	}
	f, err := os.CreateTemp(dir, ".yq-attachment-*.tmp")
	if err != nil {
		return failure
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || ctx.Err() != nil || storagePath(dir) != nil {
		return failure
	}
	dst := filepath.Join(dir, name)
	// 同盘发布不覆盖。若上次在发布后、写入回执前中断，只接受逐字节完全相同的成品。
	if err := dyPublish(ctx, f.Name(), dst); err != nil {
		if _, e := os.Lstat(dst); e == nil {
			return "同名文件已存在，请移走或改名后重试。"
		}
		return failure
	}
	return ""
}

func fetchAttachments(ctx context.Context, p locations, t task, i int, stem string, needed []string, record func(kind, name string) error) string {
	if len(needed) == 0 {
		return ""
	}
	if i < 0 || i >= len(t.URLs) || stem == "" || stem == "." || stem == ".." || strings.ContainsAny(stem, invalidFilename+"\x00") ||
		!filepath.IsLocal(stem+".srt") || record == nil || len(needed) > 6 ||
		slices.ContainsFunc(needed, func(k string) bool { return attachmentLabel(k) == "" }) {
		return "附件请求或文件名无效。"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if ctx.Err() != nil {
		return "附件下载已停止。"
	}
	var source attachmentSource
	if msg := source.inspect(ctx, p, t.target(i), needed); msg != "" {
		return msg
	}
	return source.save(ctx, p, t, stem, needed, record, source.client())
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
		label := attachmentLabel(kind)
		if kind == "cover" {
			if s.cover == "" {
				msg = "未提供。"
			} else {
				data = s.read(ctx, client, s.cover, attachmentImageLimit)
				if ext := attachmentImageExt(data); ext != "" {
					name = stem + ".cover." + ext
				} else {
					msg = "获取失败或图片格式不受支持。"
				}
			}
		} else {
			data, msg = s.subtitle(ctx, p, client, kind)
			name = stem + "." + kind + ".srt"
		}
		if ctx.Err() != nil {
			return "附件下载已停止或超时。"
		}
		if msg == "" && !validSidecar(kind, name) {
			msg = "文件名无效。"
		}
		if msg == "" {
			msg = saveAttachment(ctx, p, t, name, data)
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
