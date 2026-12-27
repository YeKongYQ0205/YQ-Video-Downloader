package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// Keep reusable identities and display text only. Never marshal a candidate,
// a request, or a transport view: all can contain expiring signed URLs.
type searchCard struct {
	mediaDetails
	Source    string         `json:"source,omitempty"`
	Series    string         `json:"series,omitempty"`
	Episode   string         `json:"episode,omitempty"`
	Published string         `json:"published,omitempty"`
	Duration  string         `json:"duration,omitempty"`
	Format    string         `json:"format,omitempty"`
	SourceID  searchIdentity `json:"sourceID,omitzero"`
	Caption   bool           `json:"caption,omitempty"`
}

type searchRecordData struct {
	Cards      batchList[searchCard] `json:"cards"`
	Kind       string                `json:"kind,omitempty"`
	Title      string                `json:"title,omitempty"`
	NeedDouyin bool                  `json:"needDouyin,omitempty"`
}

func searchText(s string) string {
	if sensitiveMediaText(s) {
		return ""
	}
	return cleanTitle(s)
}

type searchIdentity struct {
	Work   string `json:"work,omitempty"`
	Player string `json:"player,omitempty"`
}

func (s searchIdentity) valid() bool {
	return (s.Work == "" || validTrackDigest(s.Work)) && (s.Player == "" || validTrackDigest(s.Player))
}

// Preserve the extractor's fingerprints only for pages which can change
// the featured work. A direct file or a site-specific ID is its own key.
func (c candidate) origin() searchIdentity {
	id := c.item.sourceID
	if id == (searchIdentity{}) || !id.valid() {
		return searchIdentity{}
	}
	u := webURL(c.target.url)
	if kind, _ := douyinURLTarget(u); u == nil || kind != "" || biliURLTarget(u) != "" || c.target.index == 0 && mediaLink(u) {
		return searchIdentity{}
	}
	return id
}

func searchSourceID(id string, target videoTarget, media string) searchIdentity {
	if id == "" || len(id) > 1024 || strings.ContainsAny(id, "/?#=&") || sensitiveMediaText(id) {
		return searchIdentity{}
	}
	key := searchIdentity{Work: fmt.Sprintf("%x", sha256.Sum256([]byte(id)))}
	// Generic extractors can synthesize IDs from the page name or the
	// player's position. Keep only a digest of the host and media path.
	u := webURL(media)
	if u == nil || !mediaLink(u) || sensitiveMediaPath(u.Path) {
		return key
	}
	if target.index == 0 {
		page := webURL(target.url)
		if page == nil || mediaLink(page) || page.Scheme != u.Scheme || !strings.EqualFold(page.Host, u.Host) ||
			!videoFile(strings.ToLower(path.Ext(u.Path))) {
			return key
		}
	}
	key.Player = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(u.Host)+u.EscapedPath())))
	return key
}

func (c searchCard) reusable(u *url.URL) bool {
	if u == nil || sensitiveMediaPath(u.Path) {
		return false
	}
	// A public room page is useful for display, but an old playback
	// manifest or CDN link must not survive an application restart.
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".m3u8", ".mpd":
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, cdn := range []string{"bilivideo.com", "bilivideo.cn", "douyinvod.com", "douyinpic.com", "googlevideo.com"} {
		if host == cdn || strings.HasSuffix(host, "."+cdn) {
			return false
		}
	}
	if id := biliURLTarget(u); id != "" {
		return c.Index == 0 && (biliBV.MatchString(id) && c.CID > 0 || strings.HasPrefix(id, "ep") && c.CID == 0)
	}
	if c.CID != 0 {
		return false
	}
	if kind, _ := douyinURLTarget(u); kind != "" {
		return c.Index == 0 && (kind == "video" || kind == "live" || kind == "note" && c.ImageCount > 0)
	}
	return c.Index == 0 || c.SourceID.Work != "" && c.SourceID.Player != ""
}

func newSearchCard(row candidate, u *url.URL) searchCard {
	item := row.item
	// A direct URL can put a credential in its path. Even the fallback
	// title or extractor-provided ID may then be the credential itself.
	if sensitiveMediaPath(u.Path) {
		return searchCard{mediaDetails: mediaDetails{Title: "临时链接"}, Source: searchText(item.Source)}
	}
	d := row.details(formatOption{})
	d.Title = cmp.Or(searchText(item.Title), "未命名作品")
	d.Author = searchText(item.Author)
	card := searchCard{mediaDetails: d, Source: searchText(item.Source), Series: searchText(item.Series),
		Episode: searchText(item.Episode), Published: searchText(item.Published), Duration: searchText(item.Duration),
		Format: searchText(item.Format), Caption: item.HasCaption}
	// A generic page may replace its featured video without changing the
	// URL. Compare the extractor's work ID for that case as well as lists.
	if d.Page != row.target.url {
		u = webURL(d.Page)
	}
	if u != nil && (row.target.index > 0 || !mediaLink(u)) {
		card.SourceID = item.sourceID
	}
	if !card.reusable(u) || item.Status == "protected" || item.Status == "preview" {
		// A signed link can still have a meaningful title. Save the card
		// without any actionable target, including the original list index.
		card.clearTarget()
	}
	return card
}

func (c *searchCard) clearTarget() {
	c.mediaDetails = mediaDetails{Title: c.Title, Author: c.Author}
	c.SourceID = searchIdentity{}
}

func storedSearchRow(row candidate) bool {
	return row.item.Status != "error" && webURL(row.target.url) != nil
}

func newSearchFile(s searchSnapshot) (searchRecordFile, error) {
	if len(s.Rows) == 0 || len(s.Rows) > maxExpandedLinks {
		return searchRecordFile{}, errSearchSave
	}
	body := searchRecordData{NeedDouyin: s.NeedDouyin, Cards: make([]searchCard, 0, len(s.Rows))}
	if v := s.Collection; v != nil && (v.Kind == "parts" || v.Kind == "season" || v.Kind == "playlist") {
		body.Title = searchText(v.Title)
		if body.Title != "" {
			body.Kind = v.Kind
		}
	}
	players := make(map[[2]string]int)
	for _, row := range s.Rows {
		if !storedSearchRow(row) {
			continue
		}
		card := newSearchCard(row, webURL(row.target.url))
		if card.Index > 0 {
			key := [2]string{card.Page, card.SourceID.Player}
			if first, ok := players[key]; ok {
				// Same sanitized path, different query strings. Neither
				// position is a reliable locator after a reorder.
				body.Cards[first].clearTarget()
				card.clearTarget()
			} else {
				players[key] = len(body.Cards)
			}
		}
		if _, ok := card.checkedPage(); !ok {
			return searchRecordFile{}, errSearchSave
		}
		body.Cards = append(body.Cards, card)
	}
	if len(body.Cards) == 0 {
		return searchRecordFile{}, errSearchSave
	}
	summary := s.Summary
	summary.Count = len(body.Cards)
	summary.Title = cmp.Or(body.Title, body.Cards[0].Title)
	if !summary.valid() {
		return searchRecordFile{}, errSearchSave
	}
	raw, err := boundedJSON(body, maxSearchBytes)
	if err != nil {
		return searchRecordFile{}, errSearchSave
	}
	return searchRecordFile{Version: 1, Summary: summary, Data: raw}, nil
}

func (c searchCard) checkedPage() (*url.URL, bool) {
	for _, text := range []string{c.Title, c.Author, c.Series, c.Episode, c.Source, c.Published, c.Duration, c.Format} {
		if text != searchText(text) {
			return nil, false
		}
	}
	u, ok := c.mediaDetails.checkedPage()
	if !ok || c.Title == "" || c.Audio != "" {
		return nil, false
	}
	if u == nil {
		return nil, c.SourceID == (searchIdentity{}) && c.CID == 0 && c.Index == 0
	}
	return u, c.reusable(u) && c.SourceID.valid()
}

func (f searchRecordFile) restore() (searchSnapshot, error) {
	var body searchRecordData
	if json.Unmarshal(f.Data, &body) != nil || len(body.Cards) != f.Summary.Count ||
		body.Title != searchText(body.Title) || body.Kind != "" && body.Kind != "parts" && body.Kind != "season" && body.Kind != "playlist" {
		return searchSnapshot{}, errSearchRead
	}
	s := searchSnapshot{Summary: f.Summary, NeedDouyin: body.NeedDouyin, Rows: make([]candidate, len(body.Cards))}
	if body.Kind != "" {
		s.Collection = &collectionView{Kind: body.Kind, Title: body.Title}
	}
	switch s.Summary.Status {
	case "stopped":
		s.Warning = "已停止 · 部分结果"
	case "partial":
		s.Warning = "部分链接未检索完成，已保留取得的结果。"
	}
	editions := make(map[string]*workEdition)
	for i, card := range body.Cards {
		u, ok := card.checkedPage()
		if !ok {
			return searchSnapshot{}, errSearchRead
		}
		target := card.target()
		item := itemView{Link: i + 1, Status: "pending", Title: card.Title, Author: card.Author, Source: card.Source,
			Series: card.Series, Episode: card.Episode, Published: card.Published, Format: card.Format,
			Duration: card.Duration, ImageCount: card.ImageCount, albumDigest: card.AlbumDigest,
			HasCaption: card.Caption, sourceID: card.SourceID}
		kind, id := douyinURLTarget(u)
		room := biliURLLiveID(u)
		switch {
		case card.Page == "":
			item.ReadOnly = true
			item.Status, item.Message = "protected", "原链接无法安全复用，请粘贴新链接重新检索。"
		case kind == "live" || room != "":
			item.ReadOnly = true
			item.Status, item.LiveState = "live", "changed"
			item.LiveID, item.Source = id, liveDouyin
			if kind != "live" {
				item.LiveID, item.Source = room, liveBili
			}
			item.Message = "历史直播场次已失效，请重新检索直播间。"
		case card.CID > 0 || card.Season != "":
			work := cmp.Or(card.Season, biliURLTarget(u))
			edition := editions[work]
			if edition == nil {
				edition = &workEdition{id: work, alias: card.Alias, total: card.Total, members: make(map[string]bool)}
				editions[work] = edition
			}
			edition.members[target.historyKey()] = true
			item.work = edition
		}
		s.Rows[i] = candidate{target: target, item: item}
	}
	// A snapshot of selected parts is not proof of complete season coverage.
	for _, edition := range editions {
		if len(edition.members) != edition.total {
			edition.total = 0
		}
	}
	return s, nil
}

// Only a fresh probe of the very same work may turn a restored card into a
// downloadable selection. Preserve platform permission and preview failures.
func verifySearchResolution(row candidate, result inspection) inspection {
	if result.warning != "" || len(result.rows) != 1 {
		return result
	}
	// A flat entry or multi-format page without an original path must not
	// become tied to whichever quality happened to be resolved first.
	if row.item.sourceID.Player == "" {
		result.rows[0].item.sourceID.Player = ""
	}
	next := result.rows[0]
	if row.target.url == "" || row.target.identity() != next.target.identity() ||
		row.item.sourceID != (searchIdentity{}) && row.item.sourceID != next.item.sourceID ||
		row.item.ImageCount != next.item.ImageCount || row.item.albumDigest != next.item.albumDigest {
		return inspection{warning: "原作品、分集或图集已变化，请重新检索后选择。"}
	}
	return result
}
