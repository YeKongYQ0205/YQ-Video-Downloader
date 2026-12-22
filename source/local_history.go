package main

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Only the current page crosses the private pipe or probes removable disks.
const historyPageSize = 25

type historyFilter struct {
	Query    string `json:"query,omitempty"`
	Platform string `json:"platform,omitempty"`
	Type     string `json:"type,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
}

type historyPage struct {
	Total     int          `json:"total"`
	Count     int          `json:"count"`
	Page      int          `json:"page"`
	Pages     int          `json:"pages"`
	Platforms []string     `json:"platforms"`
	Rows      []historyRow `json:"rows"`
}

type historyRow struct {
	ImageCount int `json:"imageCount,omitempty"`
	episodeState
	Record    string   `json:"record"`
	Title     string   `json:"title"`
	Author    string   `json:"author"`
	Platform  string   `json:"platform"`
	Number    string   `json:"number"`
	Date      int64    `json:"date"`
	Path      string   `json:"path"`
	Size      int64    `json:"size"`
	Type      string   `json:"type"`
	Height    int      `json:"height"`
	Codec     string   `json:"codec"`
	Audio     string   `json:"audio"`
	CanSearch bool     `json:"canSearch"`
	CanRelink bool     `json:"canRelink"`
	Extras    []string `json:"extras,omitempty"`
}

var errRecordGone = errors.New("记录已变化，请刷新历史记录后重试。")
var errNoPage = errors.New("这条记录未保存可复用的原作品链接。请从首页输入作品编号或链接。")
var errHistoryRead = errors.New("无法读取本地下载历史。原记录仍然保留，请检查数据目录。")

func (e historyEntry) row() historyRow {
	d := e.Details
	state, reason := e.fileState()
	r := historyRow{Record: e.recordID(), Title: d.Title, Author: d.Author, Platform: d.Platform, Number: d.identifiers(), Date: e.CompletedAt,
		Path: filepath.Join(e.dir(), e.File.Name), Size: e.File.Size, Type: cmp.Or(e.Mode, "video"),
		Height: e.File.Height, Codec: e.File.Codec, Audio: d.Audio, CanSearch: d.Page != "",
		CanRelink: e.File.Hash != "" && e.Mode != "extras" && e.Mode != "note", episodeState: episodeState{state, reason}}
	if e.Mode == "note" {
		r.ImageCount = len(e.Pictures)
		r.Path, r.Size, r.CanRelink = e.dir(), 0, false
		for _, image := range e.Pictures {
			r.Size += image.Size
		}
	}
	for kind, f := range e.Extras {
		if e.Mode == "extras" {
			r.Size += f.Size
			// Keep original choices available for a retry even when an
			// attachment-only receipt points at a missing file.
			r.Extras = append(r.Extras, kind)
			continue
		}
		if state == "saved" {
			if got, err := sidecarInfo(e.dir(), kind, f.Name); err == nil && f.matches(got) {
				r.Extras = append(r.Extras, kind)
			}
		}
	}
	slices.Sort(r.Extras)
	// Old receipts may identify the audio track without its display name.
	if r.Audio == "" && e.AudioID != "" {
		r.Audio = "音轨 " + e.AudioID
	}
	if r.Codec == "" && e.Mode == "" {
		r.Codec = e.Codec
	}
	return r
}

func (f historyFilter) predicate() (func(historyEntry) bool, error) {
	bad := errors.New("请检查筛选条件和完成日期的起止顺序。")
	query := strings.ToLower(strings.TrimSpace(f.Query))
	if len(query) > 1024 || len(f.Platform) > 512 || !slices.Contains([]string{"", "video", "audio", "extras", "live", "note"}, f.Type) {
		return nil, bad
	}
	var start, end int64
	for _, s := range []struct {
		date string
		to   bool
	}{{f.From, false}, {f.To, true}} {
		if s.date == "" {
			continue
		}
		day, err := time.ParseInLocation(time.DateOnly, s.date, time.Local)
		if err != nil {
			return nil, bad
		}
		if s.to {
			end = day.AddDate(0, 0, 1).UnixMilli()
		} else {
			start = day.UnixMilli()
		}
	}
	if f.From != "" && f.To != "" && start >= end {
		return nil, bad
	}
	return func(e historyEntry) bool {
		d := e.Details
		if f.Type != "" && cmp.Or(e.Mode, "video") != f.Type || f.Platform != "" && f.Platform != cmp.Or(d.Platform, "未知") {
			return false
		}
		if f.From != "" || f.To != "" {
			if e.CompletedAt == 0 || f.From != "" && e.CompletedAt < start || f.To != "" && e.CompletedAt >= end {
				return false
			}
		}
		if query == "" {
			return true
		}
		// A legacy filename is useful for finding a receipt, but is never
		// shown as a guessed title, author or work ID.
		return strings.Contains(strings.ToLower(strings.Join([]string{d.Title, d.Author, d.identifiers(), e.File.Name}, "\n")), query)
	}, nil
}

func (h downloadHistory) list(filter historyFilter, number int) (*historyPage, error) {
	matches, err := filter.predicate()
	if err != nil {
		return nil, err
	}
	entries, err := h.read()
	if err != nil {
		return nil, errHistoryRead
	}
	page := &historyPage{Total: len(entries), Rows: []historyRow{}, Platforms: []string{}}
	platforms := map[string]bool{}
	filtered := entries[:0]
	for _, e := range entries {
		platform := cmp.Or(e.Details.Platform, "未知")
		if !platforms[platform] {
			platforms[platform] = true
			page.Platforms = append(page.Platforms, platform)
		}
		if matches(e) {
			filtered = append(filtered, e)
		}
	}
	slices.Sort(page.Platforms)
	slices.SortStableFunc(filtered, func(a, b historyEntry) int { return cmp.Compare(b.CompletedAt, a.CompletedAt) })
	page.Count = len(filtered)
	page.Pages = max(1, (page.Count+historyPageSize-1)/historyPageSize)
	page.Page = min(max(1, number), page.Pages)
	start := (page.Page - 1) * historyPageSize
	for _, entry := range filtered[start:min(start+historyPageSize, page.Count)] {
		page.Rows = append(page.Rows, entry.row())
	}
	return page, nil
}

func (h downloadHistory) find(record string) (historyEntry, error) {
	if !validTrackDigest(record) {
		return historyEntry{}, errRecordGone
	}
	entries, err := h.read()
	if err != nil {
		return historyEntry{}, errHistoryRead
	}
	for _, e := range entries {
		if e.recordID() == record {
			return e, nil
		}
	}
	return historyEntry{}, errRecordGone
}

// Only IDs present in the confirmation may be removed. A new completion
// arriving while the dialog is open is kept, even for "select all".
func (h downloadHistory) forget(req request) error {
	if !req.Confirmed || len(req.Records) == 0 || len(req.Records) > maxHistory {
		return errors.New("请先确认要移除的历史记录。")
	}
	ids := map[string]bool{}
	for _, id := range req.Records {
		if !validTrackDigest(id) || ids[id] {
			return errRecordGone
		}
		ids[id] = true
	}
	return h.update(func(rows []historyEntry) ([]historyEntry, error) {
		keep := rows[:0]
		for _, e := range rows {
			id := e.recordID()
			if _, ok := ids[id]; ok {
				ids[id] = false
				continue
			}
			keep = append(keep, e)
		}
		for _, missing := range ids {
			if missing {
				return nil, errRecordGone
			}
		}
		return keep, nil
	})
}

func (h downloadHistory) revise(before historyEntry, change func(*historyEntry)) error {
	id := before.recordID()
	return h.update(func(entries []historyEntry) ([]historyEntry, error) {
		for i := range entries {
			e := &entries[i]
			if e.recordID() != id {
				continue
			}
			if e.dir() != before.dir() || e.File != before.File || e.Key != before.Key {
				return nil, errRecordGone
			}
			e.Receipt = id
			change(e)
			return entries, nil
		}
		return nil, errRecordGone
	})
}

func (h downloadHistory) relink(ctx context.Context, id, path string) error {
	e, err := h.find(id)
	if err != nil {
		return err
	}
	if e.Mode == "extras" || e.Mode == "note" || e.File.Hash == "" {
		return errors.New("旧记录没有文件内容校验值，无法确认身份，已保留原记录。")
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	if !h.safeRoot(dir) || filepath.Join(dir, name) != path || !validOutputName(name) ||
		!strings.EqualFold(filepath.Ext(name), filepath.Ext(e.File.Name)) || storagePath(dir) != nil {
		return errors.New("请选择与原成品格式一致的本地媒体文件。")
	}
	file, err := outputInfo(dir, name)
	if err != nil || file.Size != e.File.Size {
		return errors.New("文件无法读取或大小与原成品不符，已保留原记录。")
	}
	digest, err := mediaDigest(ctx, dir, file)
	if err != nil || digest != e.File.Hash {
		return errors.New("文件内容与原成品不符或无法核实，已保留原记录。")
	}
	number, err := diskNumber(dir)
	if err != nil {
		return errors.New("磁盘暂时不可用，已保留原记录。")
	}
	return h.revise(e, func(row *historyEntry) {
		row.Directory, row.Volume = dir, number
		row.File.Name, row.File.Modified = file.Name, file.Modified
	})
}
