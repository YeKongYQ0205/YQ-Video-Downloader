package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const biliHome = "https://www.bilibili.com/"
const biliAPI = "https://api.bilibili.com"
const biliFailure = "bilibili 请求失败，请检查网络和桌面版的 bilibili 登录状态后重试。"
const biliMissing = "bilibili 未提供可播放的正片，请检查地区和账号权限。"

var biliPath = regexp.MustCompile(`^/(?:bangumi/play/((?:ss|ep)[1-9][0-9]{0,14})|video/(BV[0-9A-Za-z]{10}|av[1-9][0-9]{0,15}))/?$`)

func biliTarget(raw string) string {
	u := webURL(raw)
	if u == nil || u.Port() != "" {
		return ""
	}
	switch strings.ToLower(u.Hostname()) {
	case "www.bilibili.com", "bilibili.com", "m.bilibili.com":
		if m := biliPath.FindStringSubmatch(u.Path); m != nil {
			return cmp.Or(m[1], m[2])
		}
	}
	return ""
}

// Public metadata is sufficient to list the titles. It never authorizes a
// download. A play check with the current session is required for each item.
func biliPublic(ctx context.Context, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, biliAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Referer", biliHome)
	req.Header.Set("User-Agent", "YQVideoDownloader (Windows)")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bilibili request failed (HTTP %d)", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

type biliEpisode struct {
	ID, Duration int64
	Published    publicationTime `json:"pub_time"`
	BVID         string
	CID          int64
	Title, Cover string
	LongTitle    string `json:"long_title"`
}

type biliSeason struct {
	Code   int
	Result struct {
		Title       string
		Cover       string
		Evaluate    json.RawMessage
		SeasonTitle string `json:"season_title"`
		Episodes    []biliEpisode
		Section     []struct {
			Episodes []biliEpisode
		}
	}
}

func biliCover(raw string) string {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	raw = strings.Replace(raw, "http://", "https://", 1)
	if u := webURL(raw); validThumbnail(raw) && u != nil && u.Port() == "" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".hdslb.com") {
		u.RawQuery, u.Fragment = "", ""
		return u.String()
	}
	return ""
}
func biliRow(raw, title, cover string, seconds int64) candidate {
	target := videoTarget{url: raw}
	item := fallbackItem(target)
	item.Title = cmp.Or(cleanTitle(title), item.Title)
	item.Thumbnail = biliCover(cover)
	if seconds > 0 && seconds < 3600000 {
		item.Duration = durationLabel(int(seconds))
	}
	return candidate{target, item}
}

func (s biliSeason) linkedExtra(id int64) biliEpisode {
	for _, section := range s.Result.Section {
		for _, e := range section.Episodes {
			if e.ID == id {
				return e
			}
		}
	}
	return biliEpisode{}
}

func (s biliSeason) list(current int64) inspection {
	var result inspection
	add := func(e biliEpisode) {
		if len(result.rows) == maxExpandedLinks {
			result.warning = limitWarning
			if e.ID != current || result.preselect.url != "" {
				return
			}
			// Keep the explicitly linked episode even in a truncated season.
			result.rows = result.rows[:maxExpandedLinks-1]
		}
		raw := fmt.Sprintf("%sbangumi/play/ep%d", biliHome, e.ID)
		row := biliRow(raw, e.Title+" "+e.LongTitle, e.Cover, e.Duration/1000)
		row.item.Series = cmp.Or(cleanTitle(s.Result.Title), cleanTitle(s.Result.SeasonTitle))
		row.item.Episode = cleanTitle(e.Title)
		row.item.Published = e.Published.date()
		if e.ID == current {
			result.preselect = row.target
		}
		result.rows = append(result.rows, row)
	}
	for _, e := range s.Result.Episodes {
		if e.ID > 0 {
			add(e)
		}
	}
	// A special episode can be absent from the main season. Never substitute
	// another episode or lose the regular season in that case.
	if current > 0 && result.preselect.url == "" {
		if len(result.rows) == 0 {
			result.warning = "未能获取整季列表，暂时只显示链接中的单集。请稍后重新检索。"
		}
		extra := s.linkedExtra(current)
		extra.ID = current // 目录缺失时仍保留用户明确粘贴的 ep。
		add(extra)
	}
	if len(result.rows) == 0 {
		result.warning = biliMissing
	} else {
		first := result.rows[0]
		result.collection = &collectionView{key: first.target.url, Kind: "season", Title: first.item.Series,
			Thumbnail: biliCover(s.Result.Cover), Intro: title(string(s.Result.Evaluate))}
	}
	return result
}

type biliVideo struct {
	Code int
	Data struct {
		Title, BVID, Pic string
		Owner            struct{ Name string }
		Pubdate          publicationTime
		Desc             json.RawMessage
		Redirect         string `json:"redirect_url"`
		Pages            []struct {
			Page          int
			CID, Duration int64
			Part          string
		}
	}
}

var biliBV = regexp.MustCompile(`^BV[0-9A-Za-z]{10}$`)

// 每轮解析只对同一 BV 读取一次投稿目录。播放权限按分 P 独立核验，
// 下载、恢复和下一轮解析都重新获取目录，避免误用旧的 CID 对应关系。
type biliDetailsKey struct{}
type biliDetails map[string]func() (biliVideo, error)

func withBiliDetails(ctx context.Context, targets []videoTarget) context.Context {
	details := make(biliDetails)
	for _, target := range targets {
		id := biliTarget(target.url)
		if !biliBV.MatchString(id) || details[id] != nil {
			continue
		}
		details[id] = sync.OnceValues(func() (biliVideo, error) { return biliVideoPage(ctx, id) })
	}
	return context.WithValue(ctx, biliDetailsKey{}, details)
}

func biliVideoPage(ctx context.Context, id string) (biliVideo, error) {
	key := "bvid=" + id
	if strings.HasPrefix(id, "av") {
		key = "aid=" + id[2:]
	}
	var video biliVideo
	err := biliPublic(ctx, "/x/web-interface/view?"+key, &video)
	if err != nil || video.Code != 0 || !biliBV.MatchString(video.Data.BVID) {
		return video, errors.New(biliFailure)
	}
	return video, nil
}
func biliPart(raw string) int {
	p := webURL(raw).Query().Get("p")
	if p == "" {
		return 0
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 {
		return -1
	}
	return n
}
func (v biliVideo) list(part int) inspection {
	var result inspection
	for _, e := range v.Data.Pages {
		if e.CID <= 0 || e.CID > maxBiliCID || e.Page < 1 || part != 0 && part != e.Page {
			continue
		}
		if len(result.rows) == maxExpandedLinks {
			result.warning = limitWarning
			break
		}
		raw, title := biliHome+"video/"+v.Data.BVID, v.Data.Title
		if len(v.Data.Pages) > 1 {
			raw += fmt.Sprintf("?p=%d", e.Page)
			title += fmt.Sprintf(" P%d %s", e.Page, e.Part)
		}
		row := biliRow(raw, title, v.Data.Pic, e.Duration)
		row.item.Series, row.item.Episode = cleanTitle(v.Data.Title), strconv.Itoa(e.Page)
		row.item.Author, row.item.Published = cleanTitle(v.Data.Owner.Name), v.Data.Pubdate.date()
		row.target.cid = e.CID
		result.rows = append(result.rows, row)
	}
	if len(result.rows) == 0 {
		result.warning = biliMissing
	} else if len(v.Data.Pages) > 1 {
		result.collection = &collectionView{key: v.Data.BVID, Kind: "parts", Title: result.rows[0].item.Series,
			Thumbnail: biliCover(v.Data.Pic), Intro: title(string(v.Data.Desc))}
	}
	return result
}
func biliList(ctx context.Context, raw, id string) inspection {
	if strings.HasPrefix(id, "ep") || strings.HasPrefix(id, "ss") {
		key := "season_id="
		var ep int64
		if id[:2] == "ep" {
			key = "ep_id="
			ep, _ = strconv.ParseInt(id[2:], 10, 64)
		}
		var s biliSeason
		if err := biliPublic(ctx, "/pgc/view/web/season?"+key+id[2:], &s); err != nil || s.Code != 0 {
			if ep == 0 {
				return inspection{warning: biliFailure}
			}
			return biliSeason{}.list(ep)
		}
		return s.list(ep)
	}
	video, err := biliVideoPage(ctx, id)
	if err != nil {
		return inspection{warning: biliFailure}
	}
	if dest := biliTarget(video.Data.Redirect); strings.HasPrefix(dest, "ep") {
		return biliList(ctx, video.Data.Redirect, dest)
	}
	return video.list(biliPart(raw))
}
