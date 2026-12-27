package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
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
	MediaOptions
	Cover      bool     `json:"cover,omitempty"`
	Subtitles  []string `json:"subtitles,omitempty"`
	ImageCount int      `json:"imageCount,omitempty"`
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

func (e *historyEntry) row(state, reason string) historyRow {
	d, dir := &e.Details, e.dir()
	r := historyRow{MediaOptions: e.MediaOptions, Cover: e.Cover, Subtitles: e.Subtitles, Record: e.recordID(), Title: d.Title, Author: d.Author, Platform: d.Platform, Number: d.identifiers(), Date: e.CompletedAt,
		Path: filepath.Join(dir, e.File.Name), Size: e.File.Size, Type: cmp.Or(e.Mode, "video"),
		Height: e.File.Height, Codec: e.File.Codec, Audio: d.Audio, CanSearch: d.Page != "",
		CanRelink: e.File.Hash != "" && e.Mode != "extras" && e.Mode != "note", episodeState: episodeState{state, reason}}
	if e.Mode == "note" {
		r.ImageCount = len(e.Pictures)
		r.Path, r.Size, r.CanRelink = dir, 0, false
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
		if state == "saved" && e.attachmentCurrent(kind, f.Name) {
			if got, err := sidecarInfo(dir, kind, f.Name); err == nil && f.matches(got) {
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

func (f historyFilter) predicate() (func(*historySnapshot, int) bool, error) {
	bad := errors.New("请检查筛选条件和完成日期的起止顺序。")
	query := strings.ToLower(strings.TrimSpace(f.Query))
	if len(query) > 1024 || len(f.Platform) > 512 || !slices.Contains([]string{"", "video", "audio", "extras", "live", "note"}, f.Type) {
		return nil, bad
	}
	// 日期按本地日历计算。结束边界是所选日期次日的零点。
	bound := func(date string, days int) (int64, error) {
		if date == "" {
			return 0, nil
		}
		day, err := time.ParseInLocation(time.DateOnly, date, time.Local)
		return day.AddDate(0, 0, days).UnixMilli(), err
	}
	start, fromErr := bound(f.From, 0)
	end, toErr := bound(f.To, 1)
	if fromErr != nil || toErr != nil || f.From != "" && f.To != "" && start >= end {
		return nil, bad
	}
	return func(s *historySnapshot, i int) bool {
		e := &s.rows[i]
		return (f.Type == "" || f.Type == cmp.Or(e.Mode, "video")) &&
			(f.Platform == "" || f.Platform == cmp.Or(e.Details.Platform, "未知")) &&
			(f.From == "" || e.CompletedAt != 0 && e.CompletedAt >= start) &&
			(f.To == "" || e.CompletedAt != 0 && e.CompletedAt < end) &&
			(query == "" || strings.Contains(s.searchText(i), query))
	}, nil
}

// Only index the sanitized display fields. File availability is checked afresh.
func (s *historySnapshot) searchText(i int) string {
	s.searchOnce.Do(func() {
		s.text = make([]string, len(s.rows))
		for j := range s.rows {
			e := &s.rows[j]
			d := &e.Details
			s.text[j] = strings.ToLower(strings.Join([]string{d.Title, d.Author, d.identifiers(), e.File.Name}, "\n"))
		}
	})
	return s.text[i]
}

// Only immutable metadata lives in a snapshot. A new history digest builds
// a new ordering. File state is probed again for every visible page.
func (s *historySnapshot) browse() {
	s.browseOnce.Do(func() {
		s.ordered = make([]*historyEntry, len(s.rows))
		s.platforms = []string{}
		seen := map[string]bool{}
		for i := range s.rows {
			e := &s.rows[i]
			s.ordered[i] = e
			key := cmp.Or(e.Details.Platform, "未知")
			if !seen[key] {
				seen[key] = true
				s.platforms = append(s.platforms, key)
			}
		}
		slices.Sort(s.platforms)
		slices.SortStableFunc(s.ordered, func(a, b *historyEntry) int { return cmp.Compare(b.CompletedAt, a.CompletedAt) })
	})
}

func (h downloadHistory) list(filter historyFilter, number int) (*historyPage, error) {
	return h.listContext(context.Background(), filter, number)
}
func (h downloadHistory) listContext(ctx context.Context, filter historyFilter, number int) (*historyPage, error) {
	if ctx.Err() != nil {
		return nil, errHistoryRead
	}
	matches, err := filter.predicate()
	if err != nil {
		return nil, err
	}
	s, err := h.snapshot()
	if err != nil {
		return nil, errHistoryRead
	}
	s.browse()
	page := &historyPage{Total: len(s.rows), Platforms: slices.Clone(s.platforms)}
	filtered := s.ordered
	if filter != (historyFilter{}) {
		filtered = make([]*historyEntry, 0, len(s.rows))
		for i := range s.rows {
			if matches(s, i) {
				filtered = append(filtered, &s.rows[i])
			}
		}
		slices.SortStableFunc(filtered, func(a, b *historyEntry) int { return cmp.Compare(b.CompletedAt, a.CompletedAt) })
	}
	page.Count = len(filtered)
	page.Pages = max(1, (page.Count+historyPageSize-1)/historyPageSize)
	page.Page = min(max(1, number), page.Pages)
	start := (page.Page - 1) * historyPageSize
	visible := filtered[start:min(start+historyPageSize, page.Count)]
	page.Rows = visibleHistory(ctx, visible)
	if ctx.Err() != nil {
		return nil, errHistoryRead
	}
	return page, nil
}

var historyProbes probeSet[[]historyRow]

// Group only the current page. An offline share has a single deadline
// for the entire page. Results never authorize open, relink or playback.
func visibleHistory(ctx context.Context, visible []*historyEntry) []historyRow {
	rows := make([]historyRow, len(visible))
	groups := map[string][]int{}
	var dirs []string
	for i, e := range visible {
		dir := e.dir()
		if _, ok := groups[dir]; !ok {
			dirs = append(dirs, dir)
		}
		groups[dir] = append(groups[dir], i)
	}
	deadline, cancel := context.WithTimeout(ctx, shareTimeout)
	defer cancel()
	runProbes(ctx, len(dirs), 2, func(j int) {
		dir := dirs[j]
		indices := groups[dir]
		group := make([]*historyEntry, len(indices))
		for k, i := range indices {
			group[k] = visible[i]
		}
		var checked []historyRow
		if networkFolder(dir) {
			// Include the exact entries in the key. Different pages in a
			// single folder must never exchange results on a slow call.
			raw, err := json.Marshal(group)
			if err == nil {
				key := sha256.Sum256(raw)
				checked, _ = historyProbes.get(deadline, string(key[:]), func() ([]historyRow, error) { return folderRows(dir, group), nil })
			}
		} else {
			checked = folderRows(dir, group)
		}
		for k, i := range indices {
			if len(checked) != len(group) {
				rows[i] = group[k].row("unverified", "暂时无法核对网络存储，请恢复连接后刷新。")
			} else {
				rows[i] = checked[k]
			}
		}
	})
	return rows
}
func folderRows(dir string, group []*historyEntry) []historyRow {
	rows := make([]historyRow, len(group))
	volume, err := diskNumber(dir)
	accessible := err == nil && storagePath(dir) == nil
	absent := false
	if accessible && len(group) > 1 {
		_, e := os.Stat(dir)
		absent = os.IsNotExist(e)
	}
	for i, e := range group {
		switch {
		case err != nil || e.Volume != 0 && e.Volume != volume:
			rows[i] = e.row("unverified", "原磁盘离线或盘符已变更。请连接原磁盘后刷新。")
		case !accessible:
			rows[i] = e.row("unverified", "无法安全访问保存目录，请检查权限和目录位置。")
		case absent:
			rows[i] = e.row("missing", "原保存目录已移动、改名或删除。请核对原位置。")
		default:
			rows[i] = e.row(e.fileStateIn(dir))
		}
	}
	if accessible {
		if now, e := diskNumber(dir); e != nil || now != volume {
			for i, entry := range group {
				rows[i] = entry.row("unverified", "保存磁盘不可用，请重新连接后刷新。")
			}
		}
	}
	return rows
}

func (h downloadHistory) find(record string) (historyEntry, error) {
	if !validTrackDigest(record) {
		return historyEntry{}, errRecordGone
	}
	s, err := h.snapshot()
	if err != nil {
		return historyEntry{}, errHistoryRead
	}
	for i := range s.rows {
		if s.rows[i].recordID() == record {
			return s.rows[i].clone(), nil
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
	ids := make(map[string]bool, len(req.Records))
	for _, id := range req.Records {
		if !validTrackDigest(id) || ids[id] {
			return errRecordGone
		}
		ids[id] = true
	}
	return h.update(func(rows []historyEntry) ([]historyEntry, error) {
		keep := make([]historyEntry, 0, len(rows))
		for i := range rows {
			id := rows[i].recordID()
			if _, ok := ids[id]; ok {
				ids[id] = false
				continue
			}
			keep = append(keep, rows[i])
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
			updated := e.clone()
			updated.Receipt = id
			change(&updated)
			next := slices.Clone(entries)
			next[i] = updated.clone()
			return next, h.validate(next[i : i+1])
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
