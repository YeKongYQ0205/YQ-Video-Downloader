package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A row references the current catalog, never a media URL or an arbitrary
// filesystem path from the renderer. Each user action creates fresh jobs.
type liveOptions struct {
	// Native only. Foreground liveStart requests cannot set a follow owner or a priority list.
	owner, mid string
	priority   followPriority
	Link       int    `json:"link"`
	Quality    string `json:"quality"`
	Segment    int    `json:"segment"`
	StopAfter  int    `json:"stopAfter,omitempty"`
	StopAt     int64  `json:"stopAt,omitempty"`
	Ticket     int    `json:"ticket,omitempty"`
}

func (o liveOptions) valid(now time.Time) bool {
	return o.Link > 0 && o.Quality != "" && o.Segment >= 2 && o.Segment <= 3600 && o.StopAfter >= 0 && o.StopAfter <= 86400 &&
		(o.StopAt == 0 || o.StopAfter == 0 && o.StopAt > now.UnixMilli() && o.StopAt <= now.Add(25*time.Hour).UnixMilli())
}

type liveJob struct {
	settings            followOptions
	catalog             string
	owner, mid, session string
	room                liveRoom
	stop                context.CancelFunc
	done                chan struct{}
}
type liveChoice struct {
	catalog, folder string
	ticket          int
}

func (m *liveManager) startFollow(parent context.Context, p locations, owner string, user followPerson, s followRoom, settings followOptions, send func(view)) string {
	if !followID.MatchString(owner) || !followID.MatchString(user.Mid) || !followKey.MatchString(s.key()) || !settings.valid(true) || !settings.priority.valid() || !p.safeRoot(settings.Folder) {
		return "直播或设置已变化，请刷新重试。"
	}
	room := liveRoom{liveBili, s.Room}
	if m.occupied(room) {
		return "该房间已有录制任务。"
	}
	row := itemView{Author: user.Name, Title: s.Title, liveSession: strconv.FormatInt(s.Start, 10),
		Thumbnail: followImage(s.Cover), liveAvatar: followImage(user.Face)}
	if row.Title == "" {
		row.Title = user.Name + "的直播间"
	}
	opt := liveOptions{Quality: settings.Quality, Segment: settings.Segment, owner: owner, mid: user.Mid, priority: settings.priority}
	m.launch(parent, p, settings.Folder, room, row, opt, send)
	return ""
}

func (m *liveManager) occupied(room liveRoom) bool {
	for _, job := range m.jobs {
		if job.room == room {
			return true
		}
	}
	return false
}

type liveManager struct {
	catalog *videoCatalog
	updates chan view
	jobs    map[string]liveJob
	outputs map[string]string
	choices map[int]liveChoice
	ticket  int
}

func (m *liveManager) row(id string, link int) *itemView {
	if m.catalog == nil || id == "" || m.catalog.id != id || link <= 0 || link > len(m.catalog.rows) {
		return nil
	}
	row := &m.catalog.rows[link-1].item
	if row.Status != "live" || row.LiveState != "online" || !dyIDPattern.MatchString(row.LiveID) ||
		(row.Source != liveBili && row.Source != liveDouyin) || row.liveSession == "" {
		return nil
	}
	return row
}
func (m *liveManager) folder(id string, link, ticket int, root string) string {
	if ticket == 0 {
		return root
	}
	if picked := m.choices[link]; picked.catalog == id && picked.ticket == ticket {
		return picked.folder
	}
	return ""
}
func (m *liveManager) choose(id string, link int, dir string) view {
	v := view{Status: "liveFolder", ID: id, Link: link, Reply: "liveChoose"}
	if m.row(id, link) == nil {
		v.Message = "检索结果已变化，请重新选择保存位置。"
		return v
	}
	if dir != "" {
		if m.choices == nil {
			m.choices = make(map[int]liveChoice)
		}
		m.ticket++
		m.choices[link] = liveChoice{id, dir, m.ticket}
		v.Ticket, v.Folder = m.ticket, dir
	}
	return v
}
func (m *liveManager) start(ctx context.Context, p locations, root string, req request, send func(view)) {
	count := len(req.Rooms)
	result := view{Status: "liveBatch", ID: req.ID, Total: count, Reply: "liveStart"}
	if count == 0 || count > 50 || m.catalog == nil || (m.catalog.phase != "results" && m.catalog.phase != "resolved") || req.ID != m.catalog.id {
		result.Message = "请在当前检索结果中选择正在直播的房间。"
		result.Failed = count
	} else {
		var failures []string
		for _, opt := range req.Rooms {
			row := m.row(req.ID, opt.Link)
			dir := m.folder(req.ID, opt.Link, opt.Ticket, root)
			reason := ""
			switch {
			case row == nil:
				reason = "直播间不可用，请重新检索"
			case !opt.valid(time.Now()) || opt.Quality != "best" && !slices.ContainsFunc(row.LiveQualities, func(q liveQuality) bool { return opt.Quality == q.ID }):
				reason = "请检查画质、分段时长和停止时间"
			case dir == "" || !p.safeRoot(dir):
				reason = "请重新选择保存位置"
			default:
				room := liveRoom{row.Source, row.LiveID}
				if m.occupied(room) {
					reason = "该房间已有录制任务"
				}
				if reason == "" {
					m.launch(ctx, p, dir, room, *row, opt, send)
					result.Completed++
					continue
				}
			}
			result.Failed++
			if len(failures) < 3 {
				failures = append(failures, fmt.Sprintf("第 %d 项%s", opt.Link, reason))
			}
		}
		result.Message = strings.Join(failures, "。")
	}
	result.Running = len(m.jobs)
	send(result)
}
func (m *liveManager) launch(parent context.Context, p locations, dir string, room liveRoom, row itemView, opt liveOptions, send func(view)) {
	if m.updates == nil {
		m.updates = make(chan view, 128)
		m.jobs = make(map[string]liveJob)
		m.outputs = make(map[string]string)
	}
	task := newTask([]string{room.page()})
	task.Root = dir
	state := view{Status: "live", ID: task.ID, LiveID: room.id, LivePlatform: room.platform, Link: opt.Link,
		Thumbnail: row.Thumbnail, Avatar: row.liveAvatar,
		Phase: "starting", Title: row.Title, Author: row.Author, Segment: opt.Segment, StopAt: opt.StopAt, Running: len(m.jobs) + 1}
	input, stop := context.WithCancel(parent)
	job := liveJob{room: room, stop: stop, done: make(chan struct{}), session: row.liveSession, mid: opt.mid, owner: opt.owner}
	if opt.mid != "" {
		job.settings = followOptions{priority: opt.priority, Quality: opt.Quality, Segment: opt.Segment, Folder: dir}
	}
	if opt.mid == "" && m.catalog != nil {
		job.catalog = m.catalog.id
	}
	m.jobs[task.ID] = job
	send(state)
	run := liveCapture{paths: p, job: task, room: room, session: row.liveSession, opts: opt, state: state, updates: m.updates}
	go func() {
		defer close(job.done)
		defer stop()
		run.run(parent, input)
	}()
}
func (m *liveManager) receive(v view, send func(view)) {
	job, ok := m.jobs[v.ID]
	if !ok {
		return
	}
	if v.Folder != "" {
		m.outputs[v.ID] = v.Folder
	}
	if v.Phase == "done" || v.Phase == "failed" {
		job.stop()
		delete(m.jobs, v.ID)
		if v.LiveState != "" && job.mid == "" {
			// An older job must not invalidate a fresh search for the same room.
			if row := m.row(job.catalog, v.Link); row != nil && row.Source == job.room.platform && row.LiveID == job.room.id {
				row.LiveState, row.Message = v.LiveState, liveSourceMessage(v.LiveState)
				row.LiveQualities = nil
			} else {
				v.LiveState = ""
			}
		}
	}
	v.Running = len(m.jobs)
	send(v)
}
func (m *liveManager) requestStop(id string) {
	if job, ok := m.jobs[id]; ok {
		job.stop()
	}
}
func (m *liveManager) stopAll() {
	for _, job := range m.jobs {
		job.stop()
	}
}
func (m *liveManager) close() {
	m.stopAll()
	// Continue draining final notifications on pipe shutdown so no worker
	// can block another while both are flushing their last segments.
	for id, job := range m.jobs {
		waiting := true
		for waiting {
			select {
			case <-job.done:
				waiting = false
			case <-m.updates:
			}
		}
		delete(m.jobs, id)
	}
}
