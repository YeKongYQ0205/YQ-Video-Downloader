package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const (
	defaultSearchLimit = 20
	maxSearchLimit     = 200
	searchPageSize     = 20
	maxSearchBytes     = 12 << 20
	searchBufferBytes  = 1 << 20
)

var (
	errSearchSave    = errors.New("未能保存检索结果，请检查磁盘空间和数据目录权限后重试。")
	errSearchRead    = errors.New("无法读取检索记录，请刷新列表或检查数据目录。")
	errSearchRemove  = errors.New("无法删除这批检索结果，请刷新列表后重试。")
	errSearchSkipped = errors.New("个别检索记录无法读取，已保留对应文件。")
	errSearchCleanup = errors.New("已保存，但部分旧检索记录未能清理。请检查数据目录权限。")
)

type searchSummary struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	Count     int    `json:"count"`
	Total     int    `json:"total"`
	Completed int    `json:"completed"`
	Created   int64  `json:"created"`
}

type searchSnapshot struct {
	stopped    *searchRecordFile
	revision   string
	stored     bool
	picks      *searchPicks
	Summary    searchSummary
	Rows       []candidate
	Collection *collectionView
	Warning    string
	NeedDouyin bool
}

// Each immutable file is both the batch and its index entry. Readers can
// verify the envelope without decoding thousands of cards or fetching media.
type searchRecordFile struct {
	Version int             `json:"version"`
	Order   int64           `json:"order"`
	Summary searchSummary   `json:"summary"`
	Data    json.RawMessage `json:"data"`
	Digest  string          `json:"digest"`
}

func (f searchRecordFile) digest() string {
	h := sha256.New()
	fmt.Fprintf(h, "%d/%d/", f.Version, f.Order)
	_ = json.NewEncoder(h).Encode(f.Summary)
	h.Write(f.Data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (s searchSummary) valid() bool {
	return idPattern.MatchString(s.ID) && s.Title != "" && s.Title == searchText(s.Title) &&
		(s.Source == "home" || s.Source == "history" || s.Source == "basket" || s.Source == "space") &&
		(s.Status == "complete" || s.Status == "stopped" || s.Status == "partial") &&
		s.Created > 0 && s.Created < 253402300800 && s.Count > 0 && s.Count <= maxExpandedLinks &&
		s.Total > 0 && s.Total <= maxExpandedLinks && s.Completed >= 0 && s.Completed <= s.Total
}

type searchEntry struct {
	summary searchSummary
	order   int64
	digest  string
}

// Serialize scans, commits and deletions, never user dialogs or network I/O.
// Index by content, even for same-size replacements with an unchanged time.
// Opening and deletion always bypass the summary index.
var searchAccess struct {
	sync.Mutex
	index   map[[sha256.Size]byte]searchEntry
	scratch [2][]byte
}

func (p locations) searchDirectory(create bool) (string, error) {
	dir := filepath.Join(p.stateRoot(), "search-results")
	if p.checkStateRoot() != nil || storagePath(dir) != nil {
		return "", errSearchRead
	}
	if create && (os.MkdirAll(dir, 0700) != nil || storagePath(dir) != nil) {
		return "", errSearchSave
	}
	return dir, nil
}

func readSearchFile(dir, id string) (searchRecordFile, error) {
	if !idPattern.MatchString(id) {
		return searchRecordFile{}, errSearchRead
	}
	b, err := readStateBytes(filepath.Join(dir, id+".json"), maxSearchBytes, nil)
	if err != nil {
		return searchRecordFile{}, errSearchRead
	}
	return decodeSearchFile(b, id)
}

func decodeSearchFile(b []byte, id string) (searchRecordFile, error) {
	var f searchRecordFile
	if json.Unmarshal(b, &f) != nil || f.Version != 1 || f.Order <= 0 ||
		f.Summary.ID != id || !f.Summary.valid() || f.Digest != f.digest() {
		return searchRecordFile{}, errSearchRead
	}
	return f, nil
}

type searchSettings struct {
	Limit int `json:"limit"`
}

func readSearchLimit(dir string) (int, error) {
	data, err := readStateBytes(filepath.Join(dir, "settings.json"), 256, nil)
	if os.IsNotExist(err) {
		return defaultSearchLimit, nil
	}
	var settings searchSettings
	if err != nil || json.Unmarshal(data, &settings) != nil || settings.Limit < 1 || settings.Limit > maxSearchLimit {
		// An unreadable setting must never trigger a reduction to the default.
		return defaultSearchLimit, errSearchRead
	}
	return settings.Limit, nil
}

func scanSearchRecords(dir string) ([]searchEntry, error) {
	files, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, errSearchRead
	}
	ids := make([]string, 0, min(len(files), maxSearchLimit))
	for _, file := range files {
		if id, ok := strings.CutSuffix(file.Name(), ".json"); ok && idPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		searchAccess.index = nil
		return nil, nil
	}

	records := make([]searchEntry, len(ids))
	keys := make([][sha256.Size]byte, len(ids))
	// Workers share a read-only index. Each owns one buffer and distinct slots.
	read := func(start, step int) {
		scratch := searchAccess.scratch[start]
		for i := start; i < len(ids); i += step {
			id := ids[i]
			data, err := readStateBytes(filepath.Join(dir, id+".json"), maxSearchBytes, scratch)
			if err != nil {
				continue
			}
			scratch = data
			keys[i] = sha256.Sum256(data)
			if entry, ok := searchAccess.index[keys[i]]; ok && entry.summary.ID == id {
				records[i] = entry
			} else if f, err := decodeSearchFile(data, id); err == nil {
				records[i] = searchEntry{f.Summary, f.Order, f.Digest}
			}
		}
		// The extra byte detects a growing file. Retain only cleared small buffers.
		if cap(scratch) > searchBufferBytes+1 {
			scratch = nil
		}
		clear(scratch[:cap(scratch)])
		searchAccess.scratch[start] = scratch
	}
	if len(ids) >= 8 {
		var wg sync.WaitGroup
		wg.Go(func() { read(1, 2) })
		read(0, 2)
		wg.Wait()
	} else {
		read(0, 1)
	}

	var warning error
	next := make(map[[sha256.Size]byte]searchEntry, min(len(records), maxSearchLimit))
	valid := records[:0]
	for i, entry := range records {
		if entry.summary.ID == "" {
			warning = errSearchSkipped
			continue
		}
		if len(next) < maxSearchLimit {
			next[keys[i]] = entry
		}
		valid = append(valid, entry)
	}
	searchAccess.index = next
	slices.SortFunc(valid, func(a, b searchEntry) int {
		return cmp.Or(cmp.Compare(b.order, a.order), strings.Compare(b.summary.ID, a.summary.ID))
	})
	return valid, warning
}

func (p locations) loadSearchRecord(id string) (searchSnapshot, error) {
	searchAccess.Lock()
	defer searchAccess.Unlock()
	dir, err := p.searchDirectory(false)
	if err != nil {
		return searchSnapshot{}, err
	}
	f, err := readSearchFile(dir, id)
	if err != nil {
		return searchSnapshot{}, err
	}
	s, err := f.restore()
	if err == nil {
		s.readPicks(dir, f)
	}
	return s, err
}

// Return the retention limit used by this commit. On incomplete cleanup the
// queue drops its older in-memory copies and checks disk before opening them.
func (p locations) commitSearchRecord(s *searchSnapshot) (int, error) {
	var f searchRecordFile
	if s.stopped != nil {
		// Keep the original safe cards, including read-only temporary links
		// which have no URL to serialize a second time.
		f = *s.stopped
	} else {
		var err error
		f, err = newSearchFile(*s)
		if err != nil {
			return 0, err
		}
	}
	searchAccess.Lock()
	defer searchAccess.Unlock()
	dir, err := p.searchDirectory(true)
	if err != nil {
		return 0, errSearchSave
	}
	name := filepath.Join(dir, f.Summary.ID+".json")
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		return 0, errSearchSave
	}
	old, err := scanSearchRecords(dir)
	if err != nil && !errors.Is(err, errSearchSkipped) {
		return 0, errSearchSave
	}
	// A monotonic order preserves the actual sequence even for several
	// completions within a second, or if the system clock moves backward.
	f.Order = 1
	if len(old) != 0 {
		f.Order = old[0].order + 1
	}
	f.Digest = f.digest()
	if f.Order <= 0 || saveBoundedJSON(name, f, maxSearchBytes) != nil {
		return 0, errSearchSave
	}
	s.revision = f.Digest
	limit, err := readSearchLimit(dir)
	if err != nil || trimSearchRecords(dir, old, limit-1) != nil {
		return 0, errSearchCleanup
	}
	return limit, nil
}

// The caller holds searchAccess and has checked the exact set of receipts.
func (p locations) saveSearchLimit(limit int, all []searchEntry) error {
	dir, err := p.searchDirectory(true)
	if err != nil {
		return err
	}
	if saveJSON(filepath.Join(dir, "settings.json"), searchSettings{limit}) != nil {
		return errors.New("未能保存检索记录保留数量，原记录已保留。")
	}
	return trimSearchRecords(dir, all, limit)
}

func trimSearchRecords(dir string, records []searchEntry, keep int) error {
	for i := len(records) - 1; i >= keep; i-- {
		// If the oldest batch cannot be removed, don't sacrifice a newer one.
		if removeSearchRecord(dir, records[i].summary.ID, records[i].digest) != nil {
			return errSearchCleanup
		}
	}
	return nil
}

func removeSearchRecord(dir, id, expected string) error {
	if storagePath(dir) != nil {
		return errSearchRemove
	}
	f, err := readSearchFile(dir, id)
	if err != nil || expected != "" && f.Digest != expected {
		return errSearchRemove
	}
	if retireCompletedInput(dir, id) != nil {
		return errSearchRemove
	}
	return removeSearchFiles(dir, id)
}

func (p locations) deleteSearchRecord(id string) error {
	searchAccess.Lock()
	defer searchAccess.Unlock()
	dir, err := p.searchDirectory(false)
	if err != nil {
		return err
	}
	return removeSearchRecord(dir, id, "")
}

// One confirmed operation, with exact IDs even if the list has since moved.
// Validate the whole request before touching any record. The existing remover
// also checks each file's identity, integrity and location before unlinking it.
func (p locations) forgetSearchRecords(req request, reply *view) error {
	if !req.Confirmed {
		return errors.New("请先确认删除检索记录。")
	}
	ids := req.Records
	if req.ID != "" && ids == nil {
		ids = []string{req.ID}
	} else if req.ID != "" || len(ids) == 0 || len(ids) > maxSearchLimit {
		return errSearchRemove
	}
	for i, id := range ids {
		if !idPattern.MatchString(id) || slices.Contains(ids[:i], id) {
			return errSearchRemove
		}
	}
	reply.SearchQueueView = &SearchQueueView{}
	for _, id := range ids {
		if err := p.deleteSearchRecord(id); err != nil {
			if req.ID != "" {
				return err
			}
			reply.SearchFailedIDs = append(reply.SearchFailedIDs, id)
			continue
		}
		reply.SearchRemoved = append(reply.SearchRemoved, id)
	}
	return nil
}
