package main

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

type episodeState struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}
type coverState struct {
	Count   int    `json:"count"`
	Total   int    `json:"total,omitempty"`
	Active  string `json:"active,omitempty"`
	Pending int    `json:"pending,omitempty"`
}

type activeIndex map[string]string

func (a activeIndex) put(key, state string) {
	if key == "" {
		return
	}
	if a[key] == "" || state == "downloading" || state == "queued" && a[key] == "paused" {
		a[key] = state
	}
}

// Snapshot the whole queue, including rows outside the visible page.
// Read immutable identities from the task and current states from the
// scheduler snapshot; never race the worker's pause/finish slices.
func (m *batchManager) activeMedia(mode string) activeIndex {
	out := activeIndex{}
	for _, job := range m.jobs {
		t, v := job.task, job.state
		if t.Mode != mode || len(t.Selection) == 0 || v.Status == "done" || job.stop == "cancel" || job.cleanupTo != "" {
			continue
		}
		include := func(link int, state string) {
			i := link - 1
			if i < 0 || i >= len(t.URLs) || state == "failed" || state == "pausing" {
				return
			}
			if state != "queued" && state != "paused" {
				state = "downloading"
			}
			out.put(t.historyKey(i), state)
			out.put(submissionKey(t.URLs[i]), state)
			details := t.details(i)
			for _, id := range []string{details.Season, details.Alias} {
				if id != "" {
					out.put(workDigest(id), state)
				}
			}
		}
		if v.queue != nil {
			for _, row := range v.queue.active {
				include(row.Link, row.Status)
			}
			for _, row := range v.queue.waiting {
				state := "queued"
				if row.row != nil {
					state = row.row.Status
				}
				include(row.link, state)
			}
		} else if job.cancel != nil {
			for i := range t.URLs {
				if !t.unfinished(i) || slices.Contains(v.Finished, i+1) {
					continue
				}
				state := "queued"
				if i < len(t.Paused) && t.Paused[i] {
					state = "paused"
				}
				include(i+1, state)
			}
		}
	}
	return out
}

func (h downloadHistory) episodeView(c videoCatalog, req request, active activeIndex) view {
	result := view{Status: "episodeStatus", ID: c.id, Ticket: req.Ticket, Episodes: make([]episodeState, len(c.rows))}
	byKey, err := h.byKey(req.Mode)
	// All visible choices, including unselected rows, refer to this snapshot.
	// A protected row never becomes selectable because it has a local file.
	req.Selected = nil
	for i, row := range c.rows {
		if row.item.Status != "protected" && row.item.Status != "preview" && row.item.Status != "live" && !(req.Mode == "audio" && row.item.ImageCount > 0) {
			req.Selected = append(req.Selected, i+1)
		}
	}
	chosen := c.selectedFormats(req)
	for i, row := range c.rows {
		v := row.target
		key := historyKey(v.url, v.index, v.cid)
		f := chosen[i+1]
		status := episodeState{State: "new"}
		switch {
		case active[key] != "":
			status.State = active[key]
		case err != nil || chosen == nil && len(req.Selected) > 0:
			status = episodeState{"unverified", historyWarning}
		case len(byKey[key]) != 0:
			status = matchEpisode(byKey[key], req, f, row.item.albumDigest)
		}
		result.Episodes[i] = status
	}
	return result
}

func matchEpisode(entries []*historyEntry, req request, f formatOption, albumDigest string) episodeState {
	best := episodeState{State: "missing"}
	rank := map[string]int{"missing": 1, "unverified": 2, "different": 3, "saved": 4}
	spec := f.trackSpec()
	codec := cmp.Or(codecLabel(f.Codec), req.Codec)
	audio := audioSelector(f.selector, req.Mode)
	for _, e := range entries {
		if (albumDigest != "") != (e.Mode == "note") {
			continue
		}
		state, why := e.fileState()
		if state == "saved" {
			switch {
			case e.Mode == "note":
				if e.Details.AlbumDigest != albumDigest {
					state, why = "different", "当前图片数量或顺序与已保存的图文不同。"
				}
			case spec.Height > 0 && e.File.Height > 0 && spec.Height != e.File.Height,
				codec != "" && e.File.Codec != "" && codec != e.File.Codec,
				audio != "" && e.AudioID != "" && audio != e.AudioID,
				spec.Digest != "" && e.Track != "" && spec.Digest != e.Track:
				state, why = "different", "已有成品的画质、编码或音轨与当前选择不同。"
			case f.selector == "" && req.Mode == "" && (req.Quality == "720" && e.File.Height > 720 || req.Quality == "1080" && e.File.Height > 1080):
				state, why = "different", "已有成品的画质高于当前选择的上限。"
			case codec != "" && e.File.Codec == "" || spec.Height > 0 && e.File.Height == 0 ||
				spec.Digest != "" && e.Track == "" || audio != "" && e.AudioID == "":
				state, why = "unverified", "本地文件存在，记录中缺少所选规格，无法确认是否相同。"
			case f.selector == "":
				why = "本地文件已核对。解析画质后可进一步核对编码和音轨。"
			}
		}
		if best.Reason == "" || rank[state] > rank[best.State] {
			best = episodeState{state, why}
		}
		if best.State == "saved" {
			break
		}
	}
	if best.Reason == "" {
		return episodeState{State: "new"}
	}
	return best
}

func workDigest(id string) string {
	if id == "" {
		return ""
	}
	if strings.HasPrefix(id, "ss") || strings.HasPrefix(id, "ep") {
		return historyKey(biliHome+"bangumi/play/"+id, 0, 0)
	}
	return historyKey(biliHome+"video/"+id, 0, 0)
}

type workIndex struct {
	editions map[string]*workEdition
	legacy   map[string]string
	size     int
}

func newWorkIndex() workIndex {
	return workIndex{editions: make(map[string]*workEdition), legacy: make(map[string]string)}
}

func (db *workIndex) observe(rows []candidate) {
	indexSpaceVideos(db.legacy, rows)
	seen := map[*workEdition]bool{}
	for _, row := range rows {
		work := row.item.work
		if work == nil || seen[work] || work.total == 0 {
			continue
		}
		seen[work] = true
		if db.size+work.total > maxHistory {
			*db = newWorkIndex()
		}
		db.size += work.total
		id := workDigest(work.id)
		db.editions[id] = work
		if work.alias != "" {
			db.editions[workDigest(work.alias)] = work
		}
		for key := range work.members {
			db.legacy[key] = id
		}
	}
}

func (h downloadHistory) coverView(req request, db workIndex, active activeIndex) <-chan view {
	done := make(chan view, 1)
	reply := view{Status: "spaceSaved", Ticket: req.Ticket}
	if len(req.URLs) > 50 || !validSpaceLinks(req.URLs) {
		done <- reply
		return done
	}
	// Maps are owned by the command loop. Editions are immutable after
	// catalog resolution, so only the two indexes require a snapshot.
	db.editions = maps.Clone(db.editions)
	db.legacy = maps.Clone(db.legacy)
	go func() {
		entries, err := h.read()
		byWork := make(map[string][]*historyEntry, len(entries))
		for i := range entries {
			e := &entries[i]
			if e.Mode != "" {
				continue
			}
			key := cmp.Or(e.Work, db.legacy[e.Key], e.Key)
			byWork[key] = append(byWork[key], e)
			if e.Key != key {
				byWork[e.Key] = append(byWork[e.Key], e)
			}
			if e.Details.Alias != "" {
				other := workDigest(e.Details.Alias)
				byWork[other] = append(byWork[other], e)
			}
		}
		for i, raw := range req.URLs {
			id := biliTarget(raw)
			work := workDigest(id)
			edition := db.editions[work]
			badge := coverState{Active: active[work]}
			if edition != nil {
				work = workDigest(edition.id)
				badge.Total = edition.total
				badge.Active = cmp.Or(active[work], badge.Active)
			}
			if strings.HasPrefix(id, "ep") {
				badge.Total = 1
			}
			if i < len(req.Totals) && req.Totals[i] > 0 && req.Totals[i] <= 1000000 {
				badge.Total = req.Totals[i]
			}
			seen, unknown := map[string]bool{}, map[string]bool{}
			for _, e := range byWork[work] {
				if seen[e.Key] || edition != nil && !edition.members[e.Key] {
					continue
				}
				if badge.Total == 0 && e.Details.Total > 0 {
					badge.Total = e.Details.Total
				}
				switch state, _ := e.fileState(); state {
				case "saved":
					seen[e.Key] = true
					delete(unknown, e.Key)
				case "unverified":
					unknown[e.Key] = true
				}
			}
			badge.Count, badge.Pending = len(seen), len(unknown)
			if badge.Count > badge.Total {
				badge.Total = 0
			}
			if err != nil {
				badge.Pending = 1
			}
			if badge.Count > 0 {
				reply.Finished = append(reply.Finished, i+1)
			}
			reply.Covers = append(reply.Covers, badge)
		}
		done <- reply
	}()
	return done
}
