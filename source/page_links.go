package main

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Some indexes are plain HTML links rather than playlists. Only consider
// direct video files and recognizable watch links from this one document.
// Never follow navigation, load scripts or fetch linked pages here.
func linkedVideo(page *url.URL, href string) string {
	if href == "" || len(href) > 8192 {
		return ""
	}
	u, err := page.Parse(href)
	if err != nil || page.Scheme != u.Scheme || !strings.EqualFold(page.Host, u.Host) || u.User != nil {
		return ""
	}
	u.Fragment = ""
	raw := u.String()
	if pageKey(raw) == pageKey(page.String()) || webURL(raw) == nil {
		return ""
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if videoFile(ext) || ext == ".m3u8" || ext == ".mpd" {
		return raw
	}
	base := strings.ToLower(path.Base(u.Path))
	if (base == "watch" && u.Query().Get("v") != "") ||
		(base == "view_video.php" && u.Query().Get("viewkey") != "") {
		return raw
	}
	return ""
}

func attribute(token html.Token, keys ...string) string {
	for _, key := range keys {
		for _, a := range token.Attr {
			if a.Key == key && a.Val != "" {
				return strings.TrimSpace(a.Val)
			}
		}
	}
	return ""
}

func readPageLinks(r io.Reader, page *url.URL) inspection {
	var result inspection
	seen := make(map[string]int)
	var raw, label, poster, caption string
	finish := func() {
		if raw == "" {
			return
		}
		key := pageKey(raw)
		item := fallbackItem(videoTarget{url: raw})
		label = cmp.Or(label, caption)
		if s := strings.Join(strings.Fields(label), " "); s != "" {
			item.Title = cleanTitle(s)
		}
		if poster != "" {
			if u, err := page.Parse(poster); err == nil && validThumbnail(u.String()) {
				item.Thumbnail = u.String()
			}
		}
		if i, ok := seen[key]; ok {
			// A poster link and the following text link often share a URL.
			old := &result.rows[i].item
			old.Thumbnail = cmp.Or(old.Thumbnail, item.Thumbnail)
			if label != "" {
				old.Title = item.Title
			}
		} else {
			seen[key] = len(result.rows)
			result.rows = append(result.rows, candidate{target: videoTarget{url: raw}, item: item})
		}
		raw, label, poster, caption = "", "", "", ""
	}
	const maxPageBytes = 4 << 20
	input := io.LimitedReader{R: r, N: maxPageBytes}
	tok := html.NewTokenizer(&input)
	tok.SetMaxBuf(1024 * 1024)
	for len(result.rows) <= maxExpandedLinks {
		kind := tok.Next()
		if kind == html.ErrorToken {
			finish()
			if input.N == 0 || tok.Err() != io.EOF {
				result.warning = "此页内容较多，可能只列出部分视频。"
			}
			break
		}
		t := tok.Token()
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			if t.Data == "a" {
				finish()
				raw = linkedVideo(page, attribute(t, "href"))
				label = attribute(t, "title", "aria-label")
			} else if t.Data == "img" && raw != "" {
				poster = attribute(t, "data-src", "data-original", "src")
				if label == "" {
					label = attribute(t, "alt", "title")
				}
			}
		case html.TextToken:
			if raw != "" && label == "" && len(caption) < 600 {
				caption += " " + t.Data
			}
		case html.EndTagToken:
			if t.Data == "a" {
				finish()
			}
		}
	}
	if len(result.rows) > maxExpandedLinks {
		result.rows = result.rows[:maxExpandedLinks]
		result.warning = limitWarning
	}
	return result
}

// Do not append unrelated recommendations to lists found by the extractor.
// When a flat listing lacks titles, only enrich exact URL matches.
func pageLinks(ctx context.Context, raw string, original inspection) (result inspection) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// Stopping an optional title lookup must not discard rows the extractor
	// already validated. The normal timeout and shutdown paths are unchanged.
	defer func() {
		if context.Cause(ctx) == errSearchStopped && len(result.rows) > 0 {
			result.partial = true
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return original
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return original
	}
	defer resp.Body.Close()
	mime := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !(strings.HasPrefix(mime, "text/html") || strings.HasPrefix(mime, "application/xhtml+xml")) {
		return original
	}
	found := readPageLinks(resp.Body, req.URL)
	if len(found.rows) == 0 {
		return original
	}
	if len(original.rows) == 0 {
		return found
	}
	extra := make(map[string]itemView)
	for _, row := range found.rows {
		extra[pageKey(row.target.url)] = row.item
	}
	for i, row := range original.rows {
		if m, ok := extra[pageKey(row.target.url)]; ok {
			original.rows[i].item.Thumbnail = cmp.Or(row.item.Thumbnail, m.Thumbnail)
			if row.needsTitle() {
				original.rows[i].item.Title = m.Title
			}
		}
	}
	return original
}
