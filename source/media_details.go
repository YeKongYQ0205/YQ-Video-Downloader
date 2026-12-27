package main

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// The sort position is part of a link, not part of the identity of a BV
// video. Keep the original target intact for display and play permission checks.
func (v videoTarget) identity() videoTarget {
	u := webURL(v.url)
	if kind, id := douyinURLTarget(u); kind == "note" || kind == "video" {
		return videoTarget{url: douyinBase + id}
	}
	if id := biliURLTarget(u); v.cid > 0 && biliBV.MatchString(id) {
		return videoTarget{url: biliHome + "video/" + id, cid: v.cid}
	} else if strings.HasPrefix(id, "ep") {
		return videoTarget{url: biliHome + "bangumi/play/" + id}
	}
	return v
}

type workEdition struct {
	id, alias string
	total     int
	members   map[string]bool // distinct part keys from the same directory read
}

// Only public, reusable metadata is carried from a catalog to its task.
// The URLs used to fetch streams never cross this boundary.
type mediaDetails struct {
	Origin      searchIdentity `json:"origin,omitzero"`
	ImageCount  int            `json:"imageCount,omitempty"`
	AlbumDigest string         `json:"albumDigest,omitempty"`
	Title       string         `json:"title,omitempty"`
	Author      string         `json:"author,omitempty"`
	Platform    string         `json:"platform,omitempty"`
	Page        string         `json:"page,omitempty"`
	Alias       string         `json:"alias,omitempty"`
	Season      string         `json:"season,omitempty"`
	Total       int            `json:"total,omitempty"`
	Index       int            `json:"index,omitempty"`
	CID         int64          `json:"cid,omitempty"`
	Audio       string         `json:"audio,omitempty"`
}

var avNumber = regexp.MustCompile(`^av[1-9][0-9]{0,15}$`)
var seasonNumber = regexp.MustCompile(`^ss[1-9][0-9]{0,14}$`)
var ytPageQuery = regexp.MustCompile(`^v=[0-9A-Za-z_-]{11}$`)

// Search and download history must both check the decoded path. Some
// providers put temporary credentials in path components instead of a query.
const mediaCredential = `(?:cookie|auth|authorization|(?:access[_-]?)?token|signature|sign|session(?:id)?|sessdata|password|(?:api|access)[_-]?key)`

var mediaTextPattern = regexp.MustCompile(`(?i)https?://|\bbearer\s+|` + mediaCredential + `\s*[:=]|\?\S+=`)
var credentialSegment = regexp.MustCompile(`(?i)/` + mediaCredential + `/`)

func sensitiveMediaText(s string) bool {
	// Every branch of mediaTextPattern requires ':', '=' or \s. Skip the
	// full expression for plain labels in large saved search results.
	return strings.ContainsAny(s, ":= \t\n\f\r") && mediaTextPattern.MatchString(s)
}

// History labels may legitimately contain public links and words such as
// "Design:". Only hide credential fields, signed links and embedded user info.
var privateHistoryLabel = regexp.MustCompile(`(?i)\bbearer\s+|(?:^|[^a-z0-9])` + mediaCredential + `\s*[:=]|\?\S+=|https?://[^/\s]+@|/` + mediaCredential + `/`)

func sensitiveMediaPath(path string) bool {
	return credentialSegment.MatchString(path) || sensitiveMediaText(path)
}

func (d mediaDetails) forHistory(raw string) mediaDetails {
	// A fallback title can be the last path segment, even if pageDetails
	// already discarded the URL because of a query. Keep the identity digest.
	if u := webURL(raw); u != nil && sensitiveMediaPath(u.Path) {
		d.Page, d.Title, d.Author = "", "临时链接", ""
		return d
	}
	if privateHistoryLabel.MatchString(d.Title) {
		d.Title = "未命名作品"
	}
	if privateHistoryLabel.MatchString(d.Author) {
		d.Author = ""
	}
	return d
}

// Identify the platform even if the original query cannot be saved.
func pageDetails(raw string, u *url.URL) (string, string) {
	if u == nil {
		return "", ""
	}
	if id := biliURLTarget(u); id != "" {
		if strings.HasPrefix(id, "ep") {
			return biliHome + "bangumi/play/" + id, "bilibili"
		}
		if !biliBV.MatchString(id) {
			return "", "bilibili"
		}
		page := biliHome + "video/" + id
		if n := biliURLPart(u); n > 0 {
			page += "?p=" + strconv.Itoa(n)
		}
		return page, "bilibili"
	}
	platform := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	if id := biliURLLiveID(u); id != "" {
		return biliLiveBase + id, platform
	}
	if kind, id := douyinURLTarget(u); kind != "" {
		platform = "抖音"
		if kind == "video" || kind == "note" || kind == "live" {
			return dyPageURL(kind, id), platform
		}
	}
	// An arbitrary query or fragment may contain temporary credentials.
	if u.Fragment != "" || u.ForceQuery || len(raw) > 2048 || u.RawQuery != "" &&
		!((u.Hostname() == "www.youtube.com" || u.Hostname() == "youtube.com") && u.Path == "/watch" && ytPageQuery.MatchString(u.RawQuery)) {
		return "", platform
	}
	return raw, platform
}

func audioDescription(f formatOption) string {
	var words []string
	if f.Language != "" && trackLanguage.MatchString(f.Language) {
		words = append(words, f.Language)
	}
	if label := audioLabel(f.AudioCodec); label != "" {
		words = append(words, label)
	}
	if f.AudioRate > 0 && f.AudioRate < 100000 {
		words = append(words, fmt.Sprintf("%d kbps", f.AudioRate))
	}
	return strings.Join(words, " ")
}

func (c candidate) details(choice formatOption) mediaDetails {
	target, row := c.target, c.item
	d := mediaDetails{Title: cleanTitle(row.Title), Author: cleanTitle(row.Author),
		ImageCount: row.ImageCount, AlbumDigest: row.albumDigest,
		Index: target.index, CID: target.cid, Audio: audioDescription(choice)}
	d.Page, d.Platform = pageDetails(target.url, webURL(target.url))
	if work := row.work; work != nil {
		d.Alias, d.Total = work.alias, work.total
		if seasonNumber.MatchString(work.id) {
			d.Season = work.id
		}
	}
	return d
}

func (d mediaDetails) target() videoTarget {
	return videoTarget{url: d.Page, index: d.Index, cid: d.CID}
}

// Receipts have an independent key. A search card only has its own metadata.
func (d mediaDetails) valid(key string) bool {
	_, ok := d.checkedPage()
	return ok && (d.Page == "" || d.target().historyKey() == key)
}

// A valid legacy receipt may have no reusable page. Return the URL we actually
// checked so restored cards never need to parse or trust a second target.
func (d mediaDetails) checkedPage() (*url.URL, bool) {
	if !d.Origin.valid() || d.Total < 0 || d.Total > 1000000 || d.CID < 0 || d.CID > maxBiliCID || d.Index < 0 || d.Index > maxExpandedLinks ||
		len(d.Title) > 2048 || len(d.Author) > 2048 || len(d.Platform) > 512 || len(d.Audio) > 128 ||
		d.Alias != "" && !avNumber.MatchString(d.Alias) || d.Season != "" && !seasonNumber.MatchString(d.Season) {
		return nil, false
	}
	if d.Page == "" {
		return nil, d.ImageCount == 0 && d.AlbumDigest == ""
	}
	u := webURL(d.Page)
	if d.ImageCount != 0 || d.AlbumDigest != "" {
		kind, _ := douyinURLTarget(u)
		if kind != "note" || d.ImageCount < 1 || d.ImageCount > dyMaxImages || !validTrackDigest(d.AlbumDigest) {
			return nil, false
		}
	}
	page, _ := pageDetails(d.Page, u)
	return u, page == d.Page
}

func (d mediaDetails) workID() string {
	u := webURL(d.Page)
	if id := cmp.Or(biliURLLiveID(u), d.Season); id != "" {
		return id
	}
	if id := biliURLTarget(u); id != "" {
		return id
	}
	if kind, id := douyinURLTarget(u); kind == "video" || kind == "note" || kind == "live" {
		return id
	}
	if u != nil && ytPageQuery.MatchString(u.RawQuery) {
		return u.Query().Get("v")
	}
	return ""
}

func (d mediaDetails) identifiers() string {
	id := d.workID()
	if d.Alias != "" && d.Alias != id {
		id = strings.TrimSpace(id + " " + d.Alias)
	}
	if d.Season != "" {
		if ep := biliTarget(d.Page); ep != "" {
			id += " " + ep
		}
	}
	return id
}

func (t task) details(i int) mediaDetails {
	if i >= 0 && i < len(t.Details) {
		return t.Details[i]
	}
	return mediaDetails{}
}
