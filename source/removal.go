package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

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
func (t *task) remove(p locations, slots ...int) bool {
	if len(slots) == 0 {
		return false
	}
	next := *t
	next.Removed = make([]bool, len(t.URLs))
	copy(next.Removed, t.Removed)
	next.Failures = slices.Clone(t.Failures)
	for _, i := range slots {
		if !t.unfinished(i) {
			return false
		}
		next.Removed[i] = true
		if i < len(next.Failures) {
			next.Failures[i] = ""
		}
	}
	if p.save(next) != nil {
		return false
	}
	*t = next
	return true
}

var inputRecord = regexp.MustCompile(`^(?:ids(?:\.stale-\d+)?|files\.json(?:\.tmp|\.stale-\d+)?|(?:audio\.files|extras|pending)\.json(?:\.tmp)?)$`)

// link 为正时只处理刚退出的那一项。零表示整个队列已停止，可以重试所有已移除项。
func (p locations) clearRemoved(t task, link int) error {
	if err := p.ownedParts(t.ID); err != nil {
		return err
	}
	entries, err := os.ReadDir(p.parts())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(p.parts())
	if err != nil {
		return err
	}
	defer root.Close()
	slots := make(map[string]int)
	for i, removed := range t.Removed {
		if removed && (link == 0 || link == i+1) {
			slots[fmt.Sprintf("%02d", i+1)] = i + 1
		}
	}
	var result error
	for _, entry := range entries {
		prefix, suffix, record := strings.Cut(entry.Name(), ".")
		n := slots[prefix]
		if n == 0 {
			continue
		}
		// 旧串行任务共享分片目录，只清理有明确编号的索引。
		if !record && t.Concurrency != 0 && len(t.URLs) > 1 {
			result = errors.Join(result, p.clearParts(n))
		} else if record && inputRecord.MatchString(suffix) {
			if err := stateFile(filepath.Join(p.parts(), entry.Name())); err != nil {
				result = errors.Join(result, err)
			} else if err := root.Remove(entry.Name()); err != nil && !os.IsNotExist(err) {
				result = errors.Join(result, err)
			}
		}
	}
	return result
}

// showStopped 根据恢复记录重建暂停或失败的卡片，桌面端重启后仍可逐项恢复或移除。
// 优先沿用最近一帧的信息，未解析过的项目用原始链接生成可辨认的标题。
func (t task) showStopped(v *view, previous []itemView, paths ...locations) {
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
		row.Priority = 0
		row.Message = t.failure(i)
		row.Issue = failureCode(row.Message)
		if row.Message != "" {
			row.Status, v.Status = "failed", "failed"
			if v.Failed == 0 && v.Message == "" {
				v.Message, v.Issue = row.Message, row.Issue
			}
			v.Failed++
		} else {
			v.Paused++
		}
		if len(paths) > 0 {
			paths[0].albumState(t, i, &row)
		}
		if row.Title == "" {
			row.Title = fallbackItem(t.target(i)).Title
		}
		if len(q.waiting) == 0 {
			v.Link = i + 1
		}
		q.waiting = append(q.waiting, queueEntry{row.Link, &row})
	}
	*v = v.forPage(1)
}
