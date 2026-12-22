package main

import (
	"fmt"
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
	ImageCount  int    `json:"imageCount,omitempty"`
	AlbumDigest string `json:"albumDigest,omitempty"`
	Title       string `json:"title,omitempty"`
	Author      string `json:"author,omitempty"`
	Platform    string `json:"platform,omitempty"`
	Page        string `json:"page,omitempty"`
	Alias       string `json:"alias,omitempty"`
	Season      string `json:"season,omitempty"`
	Total       int    `json:"total,omitempty"`
	Index       int    `json:"index,omitempty"`
	CID         int64  `json:"cid,omitempty"`
	Audio       string `json:"audio,omitempty"`
}

var avNumber = regexp.MustCompile(`^av[1-9][0-9]{0,15}$`)
var seasonNumber = regexp.MustCompile(`^ss[1-9][0-9]{0,14}$`)
var ytPageQuery = regexp.MustCompile(`^v=[0-9A-Za-z_-]{11}$`)

func originalPage(raw string) string {
	page, _ := pageDetails(raw)
	return page
}

// Identify the platform even if the original query cannot be saved.
func pageDetails(raw string) (string, string) {
	u := webURL(raw)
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
	d.Page, d.Platform = pageDetails(target.url)
	if work := row.work; work != nil {
		d.Alias, d.Total = work.alias, work.total
		if seasonNumber.MatchString(work.id) {
			d.Season = work.id
		}
	}
	return d
}

func (d mediaDetails) valid(key string) bool {
	if d.ImageCount != 0 || d.AlbumDigest != "" {
		kind, _ := douyinTarget(d.Page)
		if kind != "note" || d.ImageCount < 1 || d.ImageCount > dyMaxImages || !validTrackDigest(d.AlbumDigest) {
			return false
		}
	}
	if d.Total < 0 || d.Total > 1000000 || d.CID < 0 || d.CID > maxBiliCID || d.Index < 0 || d.Index > maxExpandedLinks ||
		len(d.Title) > 2048 || len(d.Author) > 2048 || len(d.Platform) > 512 || len(d.Audio) > 128 ||
		d.Alias != "" && !avNumber.MatchString(d.Alias) || d.Season != "" && !seasonNumber.MatchString(d.Season) {
		return false
	}
	return d.Page == "" || originalPage(d.Page) == d.Page && historyKey(d.Page, d.Index, d.CID) == key
}

func (d mediaDetails) workID() string {
	u := webURL(d.Page)
	if id := biliURLLiveID(u); id != "" {
		return id
	}
	if d.Season != "" {
		return d.Season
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
