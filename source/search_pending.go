package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const maxPendingBytes = maxSearchBytes + (2 << 20)

var (
	errPendingRead  = errors.New("个别检索队列文件无法恢复，已保留原文件。")
	errPendingWrite = errors.New("无法保存检索队列，请检查磁盘空间和数据目录权限后重试。")
	errPendingStop  = errors.New("无法更新检索队列，请检查数据目录权限后重试。")
	pendingAccess   sync.Mutex
)

// Only queued work contains the original inputs. A separate immutable
// search-results file takes over once this batch finishes.
type pendingSearch struct {
	Version     int                     `json:"version"`
	ID          string                  `json:"id"`
	Serial      int                     `json:"serial"`
	Source      string                  `json:"source"`
	Inputs      batchList[string]       `json:"inputs"`
	Record      string                  `json:"record,omitempty"`
	Replay      *pendingReplay          `json:"replay,omitempty"`
	ReuseSpec   bool                    `json:"reuseSpec,omitempty"`
	Concurrency int                     `json:"concurrency"`
	Groups      batchList[pendingGroup] `json:"groups,omitempty"`
	Stopped     *searchRecordFile       `json:"stopped,omitempty"`
	sealed      *bool                   // shared with older progress writes under pendingAccess
}

// A queued history search owns its public target and optional track choice.
// Never copy the local path, output receipt or attachment list into the queue.
type pendingReplay struct {
	Page  string `json:"page"`
	Index int    `json:"index,omitempty"`
	CID   int64  `json:"cid,omitempty"`
	Key   string `json:"key"`
	Track string `json:"track,omitempty"`
	Audio bool   `json:"audio,omitempty"`
}

type pendingGroup struct {
	Number      int              `json:"number"`
	Data        searchRecordData `json:"data"`
	Key         string           `json:"key,omitempty"`
	Preselected int              `json:"preselected,omitempty"`
}

func (j *searchJob) checkpoint(groups []inspection) *pendingSearch {
	s := &pendingSearch{Version: 1, ID: j.ID, Serial: j.Serial, Source: j.Source, Inputs: j.input.urls,
		Concurrency: j.input.concurrency, ReuseSpec: j.input.reuseSpec, sealed: &j.sealed}
	if e := j.input.reopen; e != nil {
		s.Record = e.recordID()
		if e.Key != "" {
			s.Replay = &pendingReplay{Page: e.Details.Page, Index: e.Details.Index, CID: e.Details.CID, Key: e.Key}
			if s.ReuseSpec {
				s.Replay.Track, s.Replay.Audio = e.Track, e.Mode == "audio"
			}
		}
	}
	count := 0
	for i, g := range groups {
		if len(g.rows) == 0 || g.partial || g.warning != "" || count+len(g.rows) > maxExpandedLinks {
			continue
		}
		entry := pendingGroup{Number: i}
		if c := g.collection; c != nil {
			entry.Data.Kind, entry.Data.Title, entry.Key = c.Kind, searchText(c.Title), c.key
		}
		for _, row := range g.rows {
			u := webURL(row.target.url)
			if u == nil || row.item.LiveID != "" || row.item.Status == "error" {
				break
			}
			card := newSearchCard(row, u)
			if page, ok := card.checkedPage(); !ok || page == nil {
				break
			}
			entry.Data.Cards = append(entry.Data.Cards, card)
			if g.preselect.url != "" && row.target.identity() == g.preselect.identity() {
				entry.Preselected = len(entry.Data.Cards)
			}
		}
		// A partial group, room or temporary locator must be inspected again.
		if len(entry.Data.Cards) == len(g.rows) {
			s.Groups = append(s.Groups, entry)
			count += len(g.rows)
		}
	}
	return s
}

type pendingWrite int

const (
	enqueueSearch pendingWrite = iota
	checkpointSearch
	suspendSearch
)

func (p locations) writePending(s *pendingSearch, op pendingWrite) error {
	if !idPattern.MatchString(s.ID) {
		return errPendingWrite
	}
	raw, err := boundedJSON(s, maxPendingBytes-4096)
	if err != nil {
		return errPendingWrite
	}
	defer clear(raw)
	blob, err := protectQueue(raw, false)
	if err != nil {
		return errPendingWrite
	}
	pendingAccess.Lock()
	defer pendingAccess.Unlock()
	if op == checkpointSearch && s.sealed != nil && *s.sealed {
		return nil
	}
	dir, err := p.searchDirectory(true)
	if err != nil {
		return errPendingWrite
	}
	name := filepath.Join(dir, s.ID+".queue")
	_, err = os.Lstat(name)
	if os.IsNotExist(err) {
		// A progress write may race an explicit stop. A final exit snapshot
		// belongs to a frozen, still active job and must exist before "ready".
		if op == checkpointSearch {
			return nil
		}
	} else if op == enqueueSearch || err != nil {
		return errPendingWrite
	}
	if saveStateBytes(name, blob) != nil {
		return errPendingWrite
	}
	if s.Stopped != nil && s.sealed != nil {
		*s.sealed = true
	}
	return nil
}

func (p locations) retirePending(id string) error {
	if !idPattern.MatchString(id) {
		return errPendingStop
	}
	pendingAccess.Lock()
	defer pendingAccess.Unlock()
	dir, err := p.searchDirectory(false)
	if err != nil {
		return errPendingStop
	}
	name := filepath.Join(dir, id+".queue")
	if stateFile(name) != nil {
		return errPendingStop
	}
	if err = os.Remove(name); err != nil && !os.IsNotExist(err) {
		return errPendingStop
	}
	return nil
}

func (s *pendingSearch) historyInput(p locations) (searchInput, error) {
	if !validTrackDigest(s.Record) || len(s.Inputs) != 1 || !validOptions(s.Concurrency, "") {
		return searchInput{}, errPendingRead
	}
	var e historyEntry
	if r := s.Replay; r != nil {
		e = historyEntry{Receipt: s.Record, Key: r.Key, Track: r.Track, Details: mediaDetails{Page: r.Page, Index: r.Index, CID: r.CID}}
		if r.Audio {
			e.Mode = "audio"
		}
		if r.Page == "" || !validTrackDigest(r.Key) || !e.Details.valid(r.Key) || r.Track != "" && !validTrackDigest(r.Track) {
			return searchInput{}, errPendingRead
		}
	} else {
		// Old queues only have a record ID. If it was forgotten, inspect
		// the original public page but never guess a part or a track.
		var err error
		e, err = p.history().find(s.Record)
		if errors.Is(err, errRecordGone) {
			e = historyEntry{Receipt: s.Record, Details: mediaDetails{Page: s.Inputs[0]}}
			if _, valid := e.Details.checkedPage(); !valid {
				return searchInput{}, errPendingRead
			}
		} else if err != nil || e.Details.Page == "" {
			return searchInput{}, errPendingRead
		}
	}
	return replayInput(e, s.Concurrency, s.ReuseSpec && e.Key != ""), nil
}

func (s *pendingSearch) restore(p locations) (*searchJob, error) {
	if s.Version != 1 || s.Serial < 1 || s.Serial > 1<<30 {
		return nil, errPendingRead
	}
	if f := s.Stopped; f != nil {
		if f.Version != 1 || f.Summary.ID != s.ID || !f.Summary.valid() || f.Summary.Status != "stopped" ||
			f.Summary.Source != s.Source || len(s.Inputs) != 0 || len(s.Groups) != 0 {
			return nil, errPendingRead
		}
		result, err := f.restore()
		if err != nil {
			return nil, errPendingRead
		}
		j := newSearchJob(s.ID, s.Serial, searchInput{source: s.Source})
		j.Title, j.Total, j.Completed, j.Count = f.Summary.Title, f.Summary.Total, f.Summary.Completed, f.Summary.Count
		j.recovered, j.result = true, result
		j.result.stopped, j.result.stored = f, true
		return j, nil
	}
	if !validQueue(s.Inputs) || len(s.Groups) > len(s.Inputs) {
		return nil, errPendingRead
	}
	var input searchInput
	if s.Source == "history" {
		var err error
		input, err = s.historyInput(p)
		if err != nil {
			return nil, err
		}
	} else {
		req := request{URLs: s.Inputs, Concurrency: s.Concurrency, FromBasket: s.Source == "basket", FromSpace: s.Source == "space"}
		var msg string
		input, msg = prepareSearch(p, req)
		if s.Record != "" || s.Replay != nil || s.ReuseSpec || msg != "" {
			return nil, errPendingRead
		}
	}
	if input.source != s.Source || input.concurrency != s.Concurrency || !slices.Equal(input.urls, s.Inputs) {
		return nil, errPendingRead
	}
	j := newSearchJob(s.ID, s.Serial, input)
	count := 0
	for _, g := range s.Groups {
		n := len(g.Data.Cards)
		if g.Number < 0 || g.Number >= len(s.Inputs) || n < 1 || count+n > maxExpandedLinks || g.Preselected < 0 || g.Preselected > n {
			return nil, errPendingRead
		}
		if j.resume == nil {
			j.resume = make(map[int]inspection)
		}
		if _, ok := j.resume[g.Number]; ok {
			return nil, errPendingRead
		}
		data, err := boundedJSON(g.Data, maxSearchBytes)
		if err != nil {
			return nil, errPendingRead
		}
		partial, err := (searchRecordFile{Summary: searchSummary{Count: n}, Data: data}).restore()
		if err != nil || slices.ContainsFunc(partial.Rows, func(c candidate) bool { return c.item.ReadOnly }) {
			return nil, errPendingRead
		}
		group := inspection{rows: partial.Rows, collection: partial.Collection}
		if group.collection != nil {
			group.collection.key = g.Key
		}
		if g.Preselected > 0 {
			group.preselect = group.rows[g.Preselected-1].target
		}
		j.resume[g.Number] = group
		count += n
	}
	return j, nil
}

func newSearchJob(id string, serial int, input searchInput) *searchJob {
	title := map[string]string{"home": "链接检索", "space": "个人空间", "basket": "抖音暂存篮", "history": "历史作品"}[input.source]
	return &searchJob{input: input, searchJobView: searchJobView{ID: id, Serial: serial, Source: input.source, Phase: "queued",
		Title: fmt.Sprintf("%s · %d 个链接", title, len(input.urls)), Total: len(input.urls)}}
}

func readPendingFile(dir, id string) (*pendingSearch, error) {
	data, err := readStateBytes(filepath.Join(dir, id+".queue"), maxPendingBytes, nil)
	if err != nil {
		return nil, errPendingRead
	}
	raw, err := protectQueue(data, true)
	if err != nil {
		return nil, errPendingRead
	}
	defer clear(raw)
	var s pendingSearch
	if json.Unmarshal(raw, &s) != nil || s.ID != id || s.Version != 1 {
		return nil, errPendingRead
	}
	return &s, nil
}

func (p locations) readPending(dir, id string) (*searchJob, error) {
	s, err := readPendingFile(dir, id)
	if err != nil {
		return nil, err
	}
	return s.restore(p)
}

// The verified result is also the completion marker for a queue file
// Windows could not retire. Keep it until that exact input is gone. The
// same guard applies to automatic retention and explicit deletion.
func retireCompletedInput(dir, id string) error {
	pendingAccess.Lock()
	defer pendingAccess.Unlock()
	name := filepath.Join(dir, id+".queue")
	if _, err := os.Lstat(name); os.IsNotExist(err) {
		return nil
	}
	if _, err := readPendingFile(dir, id); err != nil || os.Remove(name) != nil {
		return errPendingStop
	}
	return nil
}

func (q *searchQueue) restore() {
	dir, err := q.paths.searchDirectory(false)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return
	}
	warning := ""
	if err != nil {
		warning = errPendingRead.Error()
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".queue")
		if !ok || !idPattern.MatchString(id) {
			continue
		}
		// A crash between result commit and queue retirement must not repeat
		// a finished search. Never overwrite a conflicting or corrupt file.
		if _, err := os.Lstat(filepath.Join(dir, id+".json")); !os.IsNotExist(err) {
			if _, err = readSearchFile(dir, id); err != nil || retireCompletedInput(dir, id) != nil {
				warning = errPendingRead.Error()
			}
			continue
		}
		if len(q.jobs) == maxSearchJobs {
			warning = errPendingRead.Error()
			break
		}
		j, err := q.paths.readPending(dir, id)
		if err != nil {
			warning = errPendingRead.Error()
			continue
		}
		q.jobs = append(q.jobs, j)
		q.serial = max(q.serial, j.Serial)
	}
	slices.SortFunc(q.jobs, func(a, b *searchJob) int { return cmp.Or(cmp.Compare(a.Serial, b.Serial), strings.Compare(a.ID, b.ID)) })
	if len(q.jobs) == 0 && warning == "" {
		return
	}
	q.startNext()
	q.emit(view{Phase: "restored", Message: warning})
}
