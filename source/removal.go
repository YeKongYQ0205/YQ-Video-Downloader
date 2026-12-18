package main

import "slices"

func (t task) removed(i int) bool { return i >= 0 && i < len(t.Removed) && t.Removed[i] }
func (t task) unfinished(i int) bool {
	return i >= 0 && i < len(t.URLs) && i < len(t.Finished) && !t.Finished[i] && !t.removed(i)
}

func (t task) removedCount() int {
	n := 0
	for _, removed := range t.Removed {
		if removed {
			n++
		}
	}
	return n
}

// Keep the original slot, filename prefix, format choice and resume index
// for every other worker. Record removal before stopping or cleaning a slot.
func (t *task) remove(p locations, i int) bool {
	if !t.unfinished(i) {
		return false
	}
	next := *t
	next.Removed = make([]bool, len(t.URLs))
	copy(next.Removed, t.Removed)
	next.Removed[i] = true
	if t.failure(i) != "" {
		next.Failures = slices.Clone(t.Failures)
		next.Failures[i] = ""
	}
	if p.save(next) != nil {
		return false
	}
	*t = next
	return true
}

// Only touch this job's private temporary directory after its worker exits.
// Legacy serial jobs share a directory, so leave those for final cleanup.
func (p locations) clearInput(t task, i int) {
	if !t.removed(i) || t.Concurrency == 0 || len(t.URLs) < 2 {
		return
	}
	_ = p.clearParts(i + 1)
}

// showStopped 根据恢复记录重建暂停或失败的卡片，桌面端重启后仍可逐项恢复或移除。
// 优先沿用最近一帧的信息，未解析过的项目用原始链接生成可辨认的标题。
func (t task) showStopped(v *view, previous []itemView) {
	byLink := make(map[int]itemView)
	for _, items := range [][]itemView{previous, v.knownItems()} {
		for _, item := range items {
			byLink[item.Link] = item
		}
	}
	q := &queueSnapshot{waiting: make([]queueEntry, 0, len(t.URLs))}
	v.queue = q
	// 移除失败项后重新生成汇总提示，不要继续引用已移除的失败原因。
	if v.Failed > 0 {
		v.Status, v.Message = "paused", ""
	}
	v.Paused, v.Failed = 0, 0
	v.Removed = t.removedCount()
	v.Finished = t.finishedLinks()
	for i := range t.Finished {
		if !t.unfinished(i) {
			continue
		}
		row := byLink[i+1]
		row.Link, row.Status, row.Speed, row.ETA = i+1, "paused", 0, 0
		row.Message = t.failure(i)
		if row.Message != "" {
			row.Status, v.Status = "failed", "failed"
			if v.Failed == 0 && v.Message == "" {
				v.Message = row.Message
			}
			v.Failed++
		} else {
			v.Paused++
		}
		if row.Title == "" {
			target := videoTarget{url: t.URLs[i]}
			if i < len(t.Selection) {
				target.index = t.Selection[i]
			}
			row.Title = fallbackItem(target).Title
		}
		if len(q.waiting) == 0 {
			v.Link = i + 1
		}
		q.waiting = append(q.waiting, queueEntry{row.Link, &row})
	}
	*v = v.forPage(1)
}
