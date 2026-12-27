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

var activityPriority = map[string]int{"paused": 1, "queued": 2, "reconnecting": 3, "downloading": 4}

func (a activeIndex) put(key, state string) {
	if key == "" {
		return
	}
	if activityPriority[state] > activityPriority[a[key]] {
		a[key] = state
	}
}

// Snapshot the whole queue, including rows outside the visible page.
// Read immutable identities from the task and current states from the
// scheduler snapshot; never race the worker's pause/finish slices.
func (m *batchManager) activeMedia(mode string) activeIndex {
	return m.activeEpisodes(request{Mode: mode})
}

func (m *batchManager) activeEpisodes(req request) activeIndex {
	out := activeIndex{}
	for _, job := range m.jobs {
		t, v := job.task, job.state
		if len(t.Selection) == 0 || v.Status == "done" || job.stop == "cancel" || job.cleanupTo != "" {
			continue
		}
		include := func(link int, state string) {
			i := link - 1
			if i < 0 || i >= len(t.URLs) || state == "failed" || state == "pausing" {
				return
			}
			item := t.forItem(i)
			if item.details(i).ImageCount > 0 {
				// An unchecked gallery can still have its own attachment job.
				gallery := item.album(i)
				if gallery != req.images(req.Mode) || !gallery && !req.Cover && !req.Caption {
					return
				}
			} else if item.Mode != req.Mode && !(item.ExtraAudio && req.Mode == "audio") && !(req.ExtraAudio && item.Mode == "audio") {
				return
			}
			if activityPriority[state] == 0 {
				state = "downloading"
			}
			out.put(t.historyKey(i), state)
			out.put(submissionKey(t.URLs[i]), state)
			details := t.details(i)
			out.put(workDigest(details.Season), state)
			out.put(workDigest(details.Alias), state)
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
	mode := req.Mode
	if req.ExtraAudio || req.SaveImages != nil {
		mode = "*"
	}
	byKey, err := h.byKey(mode)
	// All visible choices, including unselected rows, refer to this snapshot.
	// A protected row never becomes selectable because it has a local file.
	req.Selected = make([]int, 0, len(c.rows))
	for i := range c.rows {
		item := c.rows[i].item
		if item.selectable(req.Mode) || item.ImageCount > 0 && req.SaveImages != nil && item.selectable("") {
			req.Selected = append(req.Selected, i+1)
		}
	}
	chosen := c.selectedFormats(req)
	for i := range c.rows {
		row := &c.rows[i]
		key := row.target.historyKey()
		status := episodeState{State: "new"}
		switch {
		case active[key] != "":
			status.State = active[key]
		case err != nil || chosen == nil && len(req.Selected) > 0:
			status = episodeState{"unverified", historyWarning}
		case len(byKey[key]) != 0:
			status = matchEpisode(byKey[key], req, chosen[i+1], row)
		}
		result.Episodes[i] = status
	}
	return result
}

func matchEpisode(entries []*historyEntry, req request, f *formatOption, row *candidate) episodeState {
	if f == nil {
		f = &formatOption{}
	}
	// Use the same per-item output rules as the submission check. In a
	// mixed batch a gallery never inherits the adjacent audio format.
	t := task{Mode: req.Mode, MediaOptions: req.MediaOptions, Codec: req.Codec, Quality: req.Quality,
		URLs: []string{row.target.url}, Details: []mediaDetails{{ImageCount: row.item.ImageCount, AlbumDigest: row.item.albumDigest}},
		Cover: req.Cover, Caption: req.Caption, Subtitles: req.Subtitles}
	t = t.forItem(0)
	origin := row.origin()
	primary := matchEpisodeOutput(entries, t, *f, origin)
	if !t.ExtraAudio || primary.State != "saved" && primary.State != "new" {
		return primary
	}
	audio := formatOption{selector: audioSelector(f.selector, ""), AudioCodec: f.AudioCodec, AudioRate: f.AudioRate, Language: f.Language}
	second := matchEpisodeOutput(entries, t.audioOnly(0), audio, origin)
	if primary.State == "new" {
		if second.State == "saved" {
			return episodeState{"different", "独立音频已保存，尚未找到所选的视频。"}
		}
		return primary
	}
	if second.State == "new" {
		return episodeState{"different", "视频已保存，尚未找到所选的独立音频。"}
	}
	if second.State != "saved" {
		second.Reason = "独立音频：" + second.Reason
		return second
	}
	return primary
}

func matchEpisodeOutput(entries []*historyEntry, t task, f formatOption, origin searchIdentity) episodeState {
	extras := t.exportedExtras(0)
	if t.Mode == "extras" && len(extras) == 0 {
		return episodeState{State: "new"}
	}
	best := episodeState{State: "missing"}
	rank := map[string]int{"missing": 1, "unverified": 2, "different": 3, "saved": 4}
	spec := f.trackSpec()
	codec := cmp.Or(codecLabel(f.Codec), t.Codec)
	audio := audioSelector(f.selector, t.Mode)
	for _, e := range entries {
		if t.album(0) != (e.Mode == "note") || e.Mode != "note" && e.Mode != t.Mode {
			continue
		}
		state, why := e.fileState()
		if state == "saved" {
			switch {
			case conflictingSpec(origin.Work, e.Details.Origin.Work) || conflictingSpec(origin.Player, e.Details.Origin.Player):
				state, why = "different", "这个页面当前提供的作品与已保存的作品不同。"
			case origin != e.Details.Origin:
				state, why = "unverified", "缺少作品标识，无法确认页面内容是否相同。"
			case e.Mode == "note":
				if e.Details.AlbumDigest != t.Details[0].AlbumDigest {
					state, why = "different", "当前图片数量或顺序与已保存的图文不同。"
				}
			case !e.compatibleOutput(t, 0):
				state, why = "different", "已有成品的输出格式或内嵌内容与当前选择不同。"
			case e.differs(spec.Height, codec, audio, spec.Digest):
				state, why = "different", "已有成品的画质、编码或音轨与当前选择不同。"
			case f.selector == "" && t.Mode == "" && (t.Quality == "720" && e.File.Height > 720 || t.Quality == "1080" && e.File.Height > 1080):
				state, why = "different", "已有成品的画质高于当前选择的上限。"
			case codec != "" && e.File.Codec == "" || spec.Height > 0 && e.File.Height == 0 ||
				spec.Digest != "" && e.Track == "" || audio != "" && e.AudioID == "":
				state, why = "unverified", "本地文件存在，记录中缺少所选规格，无法确认是否相同。"
			case f.selector == "" && t.Mode != "extras":
				why = "本地文件已核对。解析画质后可进一步核对编码和音轨。"
			}
		}
		if state == "saved" && len(extras) != 0 {
			missing, err := e.missingExtras(extras)
			switch {
			case err != nil:
				state, why = "unverified", "附件已变化或暂时无法读取。"
			case len(missing) > 0:
				kind := missing[0]
				state, why = "different", "已有记录不含所选的"+attachmentLabel(kind)+"。"
				if e.Extras[kind].Name != "" {
					state, why = "missing", "在当前保存位置找不到对应的"+attachmentLabel(kind)+"。"
				}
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
		var entries []historyEntry
		s, err := h.snapshot()
		if err == nil {
			entries = s.rows
		}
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
