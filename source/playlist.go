package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

var listPath = regexp.MustCompile(`(?i)/(?:@[^/]+|channels?|users?|model|pornstar|playlists?|lists?|collections?|albums?|videos|feed|search|series|sets)(?:/|$)`)

// Only regular video files have a reliable Content-Length. Manifests,
// individual segments and audio are also recognized as direct media URLs.
func videoFile(ext string) bool {
	switch ext {
	case ".mp4", ".m4v", ".webm", ".mkv", ".mov", ".flv", ".avi", ".mpg", ".mpeg", ".wmv", ".3gp", ".ogv":
		return true
	}
	return false
}

func mediaLink(u *url.URL) bool {
	ext := strings.ToLower(path.Ext(u.Path))
	return videoFile(ext) || ext == ".ts" || ext == ".m3u8" || ext == ".mpd" || ext == ".mp3" || ext == ".m4a"
}

func mayBePlaylist(raw string, single bool) bool {
	u, err := url.Parse(raw)
	if err != nil || mediaLink(u) {
		return false
	}
	// Unknown pages are worth checking alone, but don't extract an entire
	// batch of individual video pages twice.
	q := u.Query()
	return single || q.Has("list") || q.Has("page") || q.Has("playlist") || listPath.MatchString(u.Path)
}

type flatEntry struct {
	Type   string `json:"_type"`
	URL    string `json:"url"`
	Page   string `json:"webpage_url"`
	Parent string `json:"playlist_webpage_url"`
	Index  int    `json:"playlist_index"`
	Count  int    `json:"playlist_count"`
	Size   int    `json:"n_entries"`
}

func pageKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.Fragment = ""
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.RawQuery = u.Query().Encode()
	return u.String()
}

func (e flatEntry) videoLink(source string) string {
	for _, candidate := range []string{e.Page, e.URL} {
		u := webURL(candidate)
		if u == nil {
			continue
		}
		key := pageKey(candidate)
		if key == source || key == pageKey(e.Parent) {
			continue
		}
		// A resolved video's "url" may be a temporary CDN stream. Only
		// trust flat references, distinct pages, or plain media files on
		// multi-video HTML pages with no individual webpage URLs.
		if candidate == e.Page || e.Type == "url" || e.Type == "url_transparent" ||
			(mediaLink(u) && u.RawQuery == "") {
			return candidate
		}
	}
	return ""
}

// Missing, truncated or nested entries must never silently shrink a playlist.
// A nil result asks the normal downloader to handle the original URL intact.
func readPlaylist(r io.Reader, raw string) []string {
	source := pageKey(raw)
	var links []string
	expected := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 8192), 128*1024)
	for sc.Scan() {
		var e flatEntry
		if len(links) >= maxExpandedLinks || json.Unmarshal(sc.Bytes(), &e) != nil || e.Index != len(links)+1 {
			return nil
		}
		for _, n := range []int{e.Count, e.Size} {
			if n != 0 {
				if n > maxExpandedLinks || (expected != 0 && n != expected) {
					return nil
				}
				expected = n
			}
		}
		link := e.videoLink(source)
		if link == "" {
			return nil
		}
		links = append(links, link)
	}
	if sc.Err() != nil || len(links) < 2 || (expected != 0 && len(links) != expected) {
		return nil
	}
	return links
}

func probePlaylist(ctx context.Context, p locations, raw string) []string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	const fields = "%(.{_type,url,webpage_url,playlist_index,playlist_count,n_entries,playlist_webpage_url})j"
	cmd := downloader(p, probeArgs(fields, true))
	cmd.Stdin = strings.NewReader(raw + "\n")
	out, stop, err := p.startDownloader(ctx, cmd, false)
	if err != nil {
		return nil
	}
	defer stop()
	links := readPlaylist(out, raw)
	if links == nil {
		stop()
	}
	if err := cmd.Wait(); err != nil || ctx.Err() != nil {
		return nil
	}
	return links
}

func expandLinks(ctx context.Context, p locations, urls []string, concurrency int) ([]string, error) {
	return expandPlaylists(ctx, urls, concurrency, func(raw string) []string { return probePlaylist(ctx, p, raw) })
}

// Both catalog inspection and legacy playlist expansion keep results
// indexed by their input position, regardless of completion order.
func runProbes(ctx context.Context, count, concurrency int, probe func(int)) {
	jobs := make(chan int, count)
	for i := range count {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(max(1, concurrency), maxConcurrency, count) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				probe(i)
			}
		})
	}
	wg.Wait()
}

func expandPlaylists(ctx context.Context, urls []string, concurrency int, probe func(string) []string) ([]string, error) {
	if concurrency <= 1 {
		return urls, ctx.Err()
	}
	groups := make([][]string, len(urls))
	runProbes(ctx, len(urls), concurrency, func(i int) {
		if mayBePlaylist(urls[i], len(urls) == 1) {
			groups[i] = probe(urls[i])
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var result []string
	for i, group := range groups {
		if len(group) == 0 {
			group = urls[i : i+1]
		}
		for _, link := range group {
			if seen[link] {
				continue
			}
			if len(result) == maxExpandedLinks {
				return urls, nil
			}
			seen[link] = true
			result = append(result, link)
		}
	}
	return result, nil
}
