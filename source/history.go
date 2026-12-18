package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 桌面历史与浏览器扩展、未完成任务分开存放。只保存成品属性及来源摘要。
const maxHistory = 5000
const historyWarning = "无法核对本地下载记录，本次重复提醒可能不完整。"

type downloadHistory struct {
	locations
	path string
}

type historyEntry struct {
	Track   string       `json:"track,omitempty"`
	Codec   string       `json:"codec,omitempty"`
	AudioID string       `json:"audioID,omitempty"`
	Extras  sidecarFiles `json:"extras,omitempty"`
	Mode    string       `json:"mode,omitempty"`
	Key     string       `json:"key"`
	Root    string       `json:"root"`
	ID      string       `json:"id"`
	File    savedOutput  `json:"file"`
}

func (p locations) history() downloadHistory {
	return downloadHistory{locations: p, path: filepath.Join(p.stateRoot(), "history.json")}
}

func historyKey(raw string, index int, cid int64) string {
	// 同一作品换画质仍提醒，BV 调序以 CID 为准。通用链接保留查询串，防止多个视频页面被误合并。
	key := fmt.Sprintf("url:%d:%s", index, raw)
	if id := biliTarget(raw); id != "" {
		switch {
		case strings.HasPrefix(id, "ep"):
			key = "bili:" + id
		case biliBV.MatchString(id) && cid > 0:
			key = fmt.Sprintf("bili:%s:%d", id, cid)
		}
	} else if kind, id := douyinTarget(raw); kind == "video" {
		key = "douyin:" + id
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (t task) historyKey(i int) string {
	var cid int64
	if i < len(t.CIDs) {
		cid = t.CIDs[i]
	}
	return historyKey(t.URLs[i], t.Selection[i], cid)
}

func (h downloadHistory) read() ([]historyEntry, error) {
	if h.path == "" {
		return nil, nil
	}
	if err := h.checkStateRoot(); err != nil {
		return nil, err
	}
	if err := stateFile(h.path); err != nil {
		return nil, err
	}
	info, err := os.Stat(h.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Size() > 16<<20 {
		return nil, errors.New(historyWarning)
	}
	raw, err := os.ReadFile(h.path)
	if err != nil {
		return nil, err
	}
	var entries []historyEntry
	if json.Unmarshal(raw, &entries) != nil || entries == nil || len(entries) > maxHistory {
		return nil, errors.New(historyWarning)
	}
	for _, e := range entries {
		if _, err := hex.DecodeString(e.Key); err != nil || len(e.Key) != 64 || !idPattern.MatchString(e.ID) || !h.safeRoot(e.Root) || (e.Mode != "" && e.Mode != "audio" && e.Mode != "extras") || codecLabel(e.Codec) != e.Codec || len(e.Extras) > 6 ||
			!e.File.validSpec() || e.Track != "" && !validTrackDigest(e.Track) ||
			e.AudioID != "" && !formatToken.MatchString(e.AudioID) ||
			e.Mode != "extras" && (e.File.Size <= 0 || !validOutputName(e.File.Name)) || e.Mode == "extras" && len(e.Extras) == 0 {
			return nil, errors.New(historyWarning)
		}
	}
	return entries, nil
}

type duplicateMatch struct {
	Link        int    `json:"link"`
	Status      string `json:"status"`
	Height      int    `json:"height,omitempty"`
	SavedHeight int    `json:"savedHeight,omitempty"`
	Codec       string `json:"codec,omitempty"`
	SavedCodec  string `json:"savedCodec,omitempty"`
}

type duplicateReport struct {
	Duplicates []int            `json:"duplicates,omitempty"`
	Matches    []duplicateMatch `json:"matches,omitempty"`
	Revision   string           `json:"revision,omitempty"`
}

// 轨道编号可能复用。保存选中规格的摘要，以便重启后仍按同一套标准查重。
// 不使用下载链接、文件名或随网络变化的大小估算。
type trackSpec struct {
	Height int    `json:"height,omitempty"`
	Digest string `json:"digest,omitempty"`
}

func validTrackDigest(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (s trackSpec) valid(id string) bool {
	if id == "" {
		return s == (trackSpec{})
	}
	return s.Height >= 0 && s.Height < 100000 && validTrackDigest(s.Digest)
}

func (f formatOption) trackSpec() trackSpec {
	if f.selector == "" {
		return trackSpec{}
	}
	h := f.Height
	if f.Edge > 0 {
		h = f.Edge
	}
	raw, err := json.Marshal([]any{f.selector, f.Width, f.Height, f.Edge, f.Codec, f.FPS, f.AudioCodec, f.AudioRate, f.Language})
	if err != nil {
		return trackSpec{}
	}
	digest := sha256.Sum256(raw)
	return trackSpec{Height: h, Digest: hex.EncodeToString(digest[:])}
}

func (t task) spec(i int) trackSpec {
	if i < len(t.Specs) {
		return t.Specs[i]
	}
	return trackSpec{}
}

func (e historyEntry) compare(t task, i, n, height int, track string) duplicateMatch {
	m := duplicateMatch{Link: n, Status: "unknown", Height: height, SavedHeight: e.File.Height, Codec: t.expectedCodec(i), SavedCodec: e.File.Codec}
	switch {
	case t.Mode == "extras":
		// 已在磁盘上逐一核对本次所需的附件。
		m.Status = "same"
	case t.Mode == "audio":
		if track != "" && track == e.Track {
			m.Status = "same"
		} else if track != "" && e.Track != "" {
			m.Status = "different"
		}
	case height > 0 && e.File.Height > 0 && height != e.File.Height,
		m.Codec != "" && m.SavedCodec != "" && m.Codec != m.SavedCodec,
		e.Track != "" && track != "" && track != e.Track:
		m.Status = "different"
	case height > 0 && height == e.File.Height && m.Codec != "" && m.Codec == m.SavedCodec && track != "" && track == e.Track:
		m.Status = "same"
	}
	return m
}

// 成品已移走、被修改或经过重解析点时不再提示，也不自动跳过。
func (h downloadHistory) checkDuplicates(t task, selected []int) (duplicateReport, error) {
	var report duplicateReport
	if h.path == "" || len(t.Selection) == 0 || len(selected) != len(t.URLs) {
		return report, nil
	}
	entries, err := h.read()
	if err != nil {
		return report, err
	}
	byKey := make(map[string][]historyEntry)
	for _, e := range entries {
		byKey[e.Key] = append(byKey[e.Key], e)
	}
	order := slices.Clone(selected)
	slices.Sort(order)
	revision := sha256.New()
	encoder := json.NewEncoder(revision)
	for i, n := range order {
		var best duplicateMatch
		var saved historyEntry
		spec := t.spec(i)
		for _, e := range byKey[t.historyKey(i)] {
			// 明确选用不同的编码或独立音轨时沿用独立下载行为，旧记录缺字段时交给用户确认。
			if e.Mode != t.Mode || e.Codec != "" && t.expectedCodec(i) != "" && e.Codec != t.expectedCodec(i) ||
				e.AudioID != "" && t.audioID(i) != "" && e.AudioID != t.audioID(i) {
				continue
			}
			match := e.compare(t, i, n, spec.Height, spec.Digest)
			if best.Link != 0 && match.Status != "same" {
				continue
			}
			dir := filepath.Join(e.Root, e.ID)
			if storagePath(dir) != nil {
				continue
			}
			if missing, err := e.Extras.missing(dir, t.extras()); err != nil || len(missing) > 0 {
				continue
			}
			if t.Mode != "extras" {
				if actual, err := outputInfo(dir, e.File.Name); err != nil || !e.File.matches(actual) {
					continue
				}
			}
			best, saved = match, e
			if match.Status == "same" {
				break
			}
		}
		if best.Link != 0 {
			report.Duplicates = append(report.Duplicates, n)
			report.Matches = append(report.Matches, best)
			// 只向界面返回摘要。即使序号不变，文件、音轨或规格变化也会使旧选择失效。
			_ = encoder.Encode(saved)
			_ = encoder.Encode(best)
			_ = encoder.Encode(spec)
		}
	}
	if len(report.Duplicates) > 0 {
		report.Revision = hex.EncodeToString(revision.Sum(nil))
	}
	return report, nil
}

// 普通完成和取消后保留的成品都沿用下载回执验证。历史写入失败不改变下载结果。
func (h downloadHistory) remember(t task) error {
	if h.path == "" || len(t.Selection) == 0 || h.ownedParts(t.ID) != nil || storagePath(h.out(t)) != nil {
		return nil
	}
	var fresh []historyEntry
	for i := range t.URLs {
		if t.removed(i) {
			continue
		}
		e := historyEntry{Codec: t.expectedCodec(i), AudioID: t.audioID(i), Key: t.historyKey(i), Root: h.taskRoot(t), ID: t.ID, Mode: t.Mode}
		if t.Mode != "extras" {
			if h.verifiedCount(t, i) != 1 {
				continue
			}
			files, err := h.readOutputs(t, i)
			if err != nil || len(files) != 1 {
				continue
			}
			e.File = files[0]
			e.Track = t.spec(i).Digest
		}
		if t.wantsExtras() {
			e.Extras, _ = h.readSidecars(i)
		}
		if t.Mode != "extras" || len(e.Extras) > 0 {
			fresh = append(fresh, e)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	old, err := h.read()
	if err != nil {
		return err
	}
	for _, e := range old {
		if len(fresh) >= maxHistory {
			break
		}
		if e.ID != t.ID {
			fresh = append(fresh, e)
		}
	}
	return saveJSON(h.path, fresh)
}
