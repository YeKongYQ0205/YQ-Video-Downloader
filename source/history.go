package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// 桌面历史与账号的观看历史、未完成任务分开存放。
const maxHistory = 5000
const historyBytes = 64 << 20
const historyWarning = "无法核对本地下载记录，本次重复提醒可能不完整。"

type downloadHistory struct {
	locations
	path string
}

type historyEntry struct {
	Pictures    []savedOutput `json:"pictures,omitempty"`
	Details     mediaDetails  `json:"details,omitzero"`
	CompletedAt int64         `json:"completedAt,omitempty"`
	Directory   string        `json:"directory,omitempty"`
	Volume      uint32        `json:"volume,omitempty"`
	Receipt     string        `json:"receipt,omitempty"`
	Track       string        `json:"track,omitempty"`
	Codec       string        `json:"codec,omitempty"`
	AudioID     string        `json:"audioID,omitempty"`
	Extras      sidecarFiles  `json:"extras,omitempty"`
	Mode        string        `json:"mode,omitempty"`
	Key         string        `json:"key"`
	Work        string        `json:"work,omitempty"`
	Root        string        `json:"root"`
	ID          string        `json:"id"`
	File        savedOutput   `json:"file"`
}

func (p locations) history() downloadHistory {
	return downloadHistory{locations: p, path: filepath.Join(p.stateRoot(), "history.json")}
}

func historyKey(raw string, index int, cid int64) string {
	// 同一作品换画质仍提醒，BV 调序以 CID 为准。通用链接保留查询串，防止多个视频页面被误合并。
	u := webURL(raw)
	var key string
	if id := biliURLTarget(u); id != "" {
		switch {
		case strings.HasPrefix(id, "ep"):
			key = "bili:" + id
		case cid > 0 && biliBV.MatchString(id):
			key = fmt.Sprintf("bili:%s:%d", id, cid)
		}
	} else if kind, id := douyinURLTarget(u); kind == "video" || kind == "note" {
		key = "douyin:" + id
	}
	if key == "" {
		key = fmt.Sprintf("url:%d:%s", index, raw)
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (t task) historyKey(i int) string {
	v := t.target(i)
	return historyKey(v.url, v.index, v.cid)
}

// A submission can have multiple CIDs. Keep only a second digest for the
// cover badge. Duplicate detection still uses the individual part key.
func submissionKey(raw string) string {
	if id := biliTarget(raw); biliBV.MatchString(id) {
		return historyKey(biliHome+"video/"+id, 0, 0)
	}
	return ""
}

// Older receipts contain only the part key. Reuse the user's own catalogue
// reads to recognise these without querying the site once for every cover.
func indexSpaceVideos(known map[string]string, rows []candidate) {
	for _, row := range rows {
		v := row.target
		if v.cid <= 0 {
			continue
		}
		if key := submissionKey(v.url); key != "" {
			if len(known) >= maxHistory {
				clear(known)
			}
			known[historyKey(v.url, v.index, v.cid)] = key
		}
	}
}

// On Windows an open reader can prevent the temporary file from replacing
// history.json. All workers and catalog snapshots share one profile. Hold
// this lock only for receipt access, never while inspecting the media itself.
var historyAccess sync.Mutex

// 只复用一份已验证的历史。每次仍读取文件并比对内容，移动盘和成品状态另行实时检查。
// 大图集的历史可达 64 MiB，不让它们常驻内存。
const historyCacheBytes = 8 << 20

type historySnapshot struct {
	path   string
	digest [sha256.Size]byte
	rows   []historyEntry
}

var lastHistory historySnapshot // guarded by historyAccess

func (h downloadHistory) read() ([]historyEntry, error) {
	historyAccess.Lock()
	defer historyAccess.Unlock()
	rows, err := h.readLocked()
	if err != nil || lastHistory.path != h.path {
		return rows, err
	}
	return cloneHistory(rows), nil
}

// 读者可在锁外排序，写入方也可能保留传入的附件表。两者都不能修改已缓存的内容。
func cloneHistory(rows []historyEntry) []historyEntry {
	rows = slices.Clone(rows)
	for i := range rows {
		rows[i].Extras = maps.Clone(rows[i].Extras)
		rows[i].Pictures = slices.Clone(rows[i].Pictures)
	}
	return rows
}

func (h downloadHistory) readLocked() ([]historyEntry, error) {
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
	if info.Size() > historyBytes {
		return nil, errors.New(historyWarning)
	}
	raw, err := os.ReadFile(h.path)
	if err != nil {
		return nil, err
	}
	var digest [sha256.Size]byte
	if len(raw) <= historyCacheBytes {
		digest = sha256.Sum256(raw)
		if h.path == lastHistory.path && digest == lastHistory.digest {
			return lastHistory.rows, nil
		}
	}
	lastHistory = historySnapshot{}
	var entries []historyEntry
	if len(raw) > historyBytes || json.Unmarshal(raw, &entries) != nil || entries == nil {
		return nil, errors.New(historyWarning)
	}
	if err := h.validate(entries); err != nil {
		return nil, err
	}
	if len(raw) <= historyCacheBytes {
		lastHistory = historySnapshot{h.path, digest, entries}
	}
	return entries, nil
}

func (h downloadHistory) validate(entries []historyEntry) error {
	if len(entries) > maxHistory {
		return errors.New(historyWarning)
	}
	// safeRoot 只检查路径文本。同一批次的多条记录通常使用相同的根目录。
	for i := range entries {
		e := &entries[i]
		if e.Mode == "note" {
			if e.Directory == "" || len(e.Pictures) < 1 || len(e.Pictures) != e.Details.ImageCount || e.File != e.Pictures[0] {
				return errors.New(historyWarning)
			}
			for i, f := range e.Pictures {
				if !validPicture(f, i+1) {
					return errors.New(historyWarning)
				}
			}
		} else if len(e.Pictures) != 0 {
			return errors.New(historyWarning)
		}
		if !e.Details.valid(e.Key) || e.CompletedAt < 0 || e.CompletedAt > 253402300799000 ||
			e.Directory != "" && !h.safeRoot(e.Directory) || e.Receipt != "" && !validTrackDigest(e.Receipt) {
			return errors.New(historyWarning)
		}
		// Across multiple visits a receipt may include automatic subtitles,
		// all five explicit languages, and one cover.
		for kind, side := range e.Extras {
			if !validSidecar(kind, side.Name) || side.Size <= 0 {
				return errors.New(historyWarning)
			}
		}
		if e.Work != "" && !validTrackDigest(e.Work) || !validTrackDigest(e.Key) || !idPattern.MatchString(e.ID) ||
			(i == 0 || e.Root != entries[i-1].Root) && !h.safeRoot(e.Root) {
			return errors.New(historyWarning)
		}
		if (e.Mode != "" && e.Mode != "audio" && e.Mode != "extras" && e.Mode != "live" && e.Mode != "note") || codecLabel(e.Codec) != e.Codec || len(e.Extras) > 8 ||
			!e.File.validSpec() || e.Track != "" && !validTrackDigest(e.Track) ||
			e.AudioID != "" && !formatToken.MatchString(e.AudioID) ||
			e.Mode != "extras" && e.Mode != "note" && (e.File.Size <= 0 || !validOutputName(e.File.Name)) || e.Mode == "extras" && len(e.Extras) == 0 {
			return errors.New(historyWarning)
		}
	}
	return nil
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
	var digest [sha256.Size]byte
	_, err := hex.Decode(digest[:], []byte(s))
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
	case t.album(i):
		m.Status = "different"
		if t.details(i).AlbumDigest == e.Details.AlbumDigest {
			m.Status = "same"
		}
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
		e.AudioID != "" && t.audioID(i) != "" && t.audioID(i) != e.AudioID,
		e.Track != "" && track != "" && track != e.Track:
		m.Status = "different"
	case height > 0 && height == e.File.Height && m.Codec != "" && m.Codec == m.SavedCodec && track != "" && track == e.Track:
		m.Status = "same"
	}
	return m
}

func (h downloadHistory) byKey(mode string) (map[string][]*historyEntry, error) {
	entries, err := h.read()
	index := make(map[string][]*historyEntry, len(entries))
	for i := range entries {
		e := &entries[i]
		if e.Mode == mode || mode == "" && e.Mode == "note" {
			index[e.Key] = append(index[e.Key], e)
		}
	}
	return index, err
}

// 成品已移走、被修改或经过重解析点时不再提示，也不自动跳过。
func (h downloadHistory) checkDuplicates(t task, selected []int) (duplicateReport, error) {
	var report duplicateReport
	if h.path == "" || len(t.Selection) == 0 || len(selected) != len(t.URLs) {
		return report, nil
	}
	byKey, err := h.byKey(t.Mode)
	if err != nil {
		return report, err
	}
	order := slices.Clone(selected)
	slices.Sort(order)
	revision := sha256.New()
	encoder := json.NewEncoder(revision)
	for i, n := range order {
		var best duplicateMatch
		var saved *historyEntry
		spec := t.spec(i)
		for _, e := range byKey[t.historyKey(i)] {
			// 明确选用不同的编码或独立音轨时沿用独立下载行为，旧记录缺字段时交给用户确认。
			if t.album(i) != (e.Mode == "note") || e.Codec != "" && t.expectedCodec(i) != "" && e.Codec != t.expectedCodec(i) ||
				e.AudioID != "" && t.audioID(i) != "" && e.AudioID != t.audioID(i) {
				continue
			}
			match := e.compare(t, i, n, spec.Height, spec.Digest)
			if best.Link != 0 && match.Status != "same" {
				continue
			}
			dir := e.dir()
			if state, _ := e.fileState(); state != "saved" {
				continue
			}
			if missing, err := e.Extras.missing(dir, t.extras(i)); err != nil || len(missing) > 0 {
				continue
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

func (h downloadHistory) update(change func([]historyEntry) ([]historyEntry, error)) error {
	historyAccess.Lock()
	defer historyAccess.Unlock()
	old, err := h.readLocked()
	if err != nil {
		return err
	}
	// 仅写入者持有原始数据。先移出缓存，即使变更或保存失败也不会污染后续读取。
	lastHistory = historySnapshot{}
	next, err := change(old)
	if err != nil {
		return err
	}
	if next == nil {
		next = []historyEntry{}
	}
	if err := h.validate(next); err != nil {
		return err
	}
	raw, err := boundedJSON(next, historyBytes)
	if err != nil {
		return err
	}
	if err := saveStateBytes(h.path, raw); err != nil {
		return err
	}
	if len(raw) <= historyCacheBytes {
		lastHistory = historySnapshot{h.path, sha256.Sum256(raw), cloneHistory(next)}
	}
	return nil
}

func (e historyEntry) recordID() string {
	if e.Receipt != "" {
		return e.Receipt
	}
	// 1.2.2 receipts have no ID. Keep this value when relinking them.
	sum := sha256.Sum256([]byte(strings.Join([]string{e.ID, e.Key, e.Mode, e.Root, e.File.Name}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (h downloadHistory) capture(t task, i int) (historyEntry, bool) {
	if t.removed(i) || i < len(t.Recorded) && t.Recorded[i] {
		return historyEntry{}, false
	}
	e := historyEntry{Codec: t.expectedCodec(i), AudioID: t.audioID(i), Key: t.historyKey(i), Root: h.taskRoot(t), ID: t.ID, Mode: t.Mode, Details: t.details(i)}
	if t.album(i) {
		pictures, missing, err := h.albumFiles(t, i)
		if err != nil || len(missing) > 0 || len(pictures) == 0 {
			return historyEntry{}, false
		}
		e.Mode, e.Codec, e.Directory, e.Pictures, e.File = "note", "", h.itemDir(t, i), pictures, pictures[0]
	} else if t.Mode != "extras" {
		media := h.verifiedMedia(t, i)
		if len(media) != 1 {
			return historyEntry{}, false
		}
		e.File = media[0]
		if t.Mode == "" {
			e.Work = submissionKey(t.URLs[i])
			if e.Details.Season != "" {
				e.Work = workDigest(e.Details.Season)
			}
		}
		e.Track = t.spec(i).Digest
		if e.File.Stream != "" {
			e.Track = e.File.Stream
		}
		if e.File.AudioID != "" {
			e.AudioID = e.File.AudioID
		}
		if e.File.Audio != "" {
			e.Details.Audio = e.File.Audio
		}
	}
	if t.wantsExtras() {
		e.Extras, _ = h.readSidecars(i)
	}
	if t.Mode == "extras" && len(e.Extras) == 0 {
		return historyEntry{}, false
	}
	e.CompletedAt = time.Now().UnixMilli()
	e.Volume, _ = diskNumber(e.dir())
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s", t.ID, i, e.Key)))
	e.Receipt = hex.EncodeToString(sum[:])
	return e, true
}

func (h downloadHistory) add(fresh []historyEntry) error {
	if len(fresh) == 0 {
		return nil
	}
	return h.update(func(old []historyEntry) ([]historyEntry, error) {
		fresh = slices.Grow(fresh, len(old))
		ids := make(map[string]bool, len(fresh))
		for _, e := range fresh {
			ids[e.recordID()] = true
		}
		for _, e := range old {
			if len(fresh) >= maxHistory {
				break
			}
			if !ids[e.recordID()] {
				fresh = append(fresh, e)
			}
		}
		return fresh, nil
	})
}

// 完成一项就写入，不等其余项目。任务检查点也记住已处理的项，
// 避免用户在本批结束前移除了历史，恢复或结算时却又把它写回。
func (h downloadHistory) recordFinished(t *task, i int) error {
	if h.path == "" || len(t.Selection) == 0 || !t.Finished[i] || i < len(t.Recorded) && t.Recorded[i] {
		return nil
	}
	if h.ownedParts(t.ID) != nil || storagePath(h.out(*t)) != nil {
		return errors.New(historyWarning)
	}
	e, ok := h.capture(*t, i)
	if !ok {
		return errors.New(historyWarning)
	}
	if err := h.add([]historyEntry{e}); err != nil {
		return err
	}
	if len(t.Recorded) == 0 {
		t.Recorded = make([]bool, len(t.URLs))
	}
	t.Recorded[i] = true
	return nil
}

// Also salvage verified main files when an attachment failed or a batch
// was cancelled. Old checkpoints may have no per-item history marker.
func (h downloadHistory) remember(t task) error {
	if h.path == "" || len(t.Selection) == 0 || h.ownedParts(t.ID) != nil || storagePath(h.out(t)) != nil {
		return nil
	}
	var fresh []historyEntry
	for i := range t.URLs {
		if e, ok := h.capture(t, i); ok {
			fresh = append(fresh, e)
		}
	}
	return h.add(fresh)
}
