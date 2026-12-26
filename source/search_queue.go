package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Only the engine command loop changes queue state. A queued job owns an input
// snapshot, not a worker, browser, download directory or disk reservation.
const (
	maxSearchJobs = 50
	maxFreshJobs  = 3
)

var errSearchStopped = errors.New("已停止检索")

type searchJobView struct {
	ID        string `json:"id"`
	Serial    int    `json:"serial"`
	Source    string `json:"source"`
	Phase     string `json:"phase"`
	Title     string `json:"title"`
	Total     int    `json:"total"`
	Completed int    `json:"completed"`
	Count     int    `json:"count"`
	Message   string `json:"message,omitempty"`
}

// Embedded only in searchQueue frames. The host also consumes these counts
// when the main page is hidden or a different catalog is being edited.
type SearchQueueView struct {
	Action        string           `json:"action,omitempty"`
	Serial        int              `json:"serial,omitempty"`
	SearchJobs    []searchJobView  `json:"searchJobs"`
	SearchCount   int              `json:"searchCount"`
	SearchRunning int              `json:"searchRunning"`
	SearchQueued  int              `json:"searchQueued"`
	SearchSaving  int              `json:"searchSaving"`
	SearchBusy    bool             `json:"searchBusy"`
	SearchFailed  bool             `json:"searchFailed"`
	SearchFrozen  bool             `json:"searchFrozen"`
	SearchStatus  string           `json:"searchStatus,omitempty"`
	Count         int              `json:"count"`
	SearchRows    *[]searchSummary `json:"searchRows,omitempty"`
	SearchTotal   int              `json:"searchTotal"`
	SearchLimit   int              `json:"searchLimit,omitempty"`
	SearchPage    int              `json:"searchPage,omitempty"`
	SearchRemove  int              `json:"searchRemove,omitempty"`
	Revision      string           `json:"revision,omitempty"`
}

type searchJob struct {
	searchJobView
	retryDouyin *douyinQuery
	input       searchInput
	result      searchSnapshot
}

type searchQueue struct {
	ctx      context.Context
	paths    locations
	front    *videoCatalog
	known    *workIndex
	send     func(view)
	stopLive func() int

	jobs    []*searchJob
	scan    videoCatalog
	updates <-chan inspectionUpdate
	stop    context.CancelCauseFunc
	fresh   []*searchJob
	serial  int

	seen            map[videoTarget]bool
	lastProgress    time.Time
	progressPending bool

	ioDone  <-chan searchIOResult
	pending []searchIO
	writes  int
	frozen  bool
	exit    request
	ready   bool
}

func newSearchQueue(ctx context.Context, p locations, front *videoCatalog, known *workIndex, send func(view), stopLive func() int) *searchQueue {
	return &searchQueue{ctx: ctx, paths: p, front: front, known: known, send: send, stopLive: stopLive}
}

func (q *searchQueue) emit(v view) {
	v.Status = "searchQueue"
	if v.SearchQueueView == nil {
		v.SearchQueueView = &SearchQueueView{}
	}
	v.SearchJobs = make([]searchJobView, len(q.jobs))
	v.SearchCount = len(q.jobs)
	v.SearchFrozen = q.frozen
	v.SearchBusy = len(q.jobs) > 0 || q.writes > 0
	for i, j := range q.jobs {
		v.SearchJobs[i] = j.searchJobView
		switch j.Phase {
		case "queued":
			v.SearchQueued++
		case "stopping", "searching":
			v.SearchRunning++
		case "failed", "saving":
			v.SearchSaving++
			v.SearchFailed = j.Phase == "failed"
		}
	}
	q.send(v)
}

func searchReply(req request, phase string) view {
	v := view{Reply: req.Action, ID: req.ID, Ticket: req.Ticket, Phase: phase}
	if req.Action == "searchExit" {
		v.Mode = req.Mode
		v.SearchQueueView = &SearchQueueView{Action: req.Action}
	}
	return v
}

func (q *searchQueue) reject(req request, msg string) {
	v := searchReply(req, "error")
	v.Message = msg
	q.emit(v)
}

func (q *searchQueue) handle(req request, recent []string) bool {
	if req.invalidCommand && req.Action != "search" && strings.HasPrefix(req.Action, "search") {
		q.reject(req, "检索请求格式不正确，请检查输入后重试。")
		return true
	}
	switch req.Action {
	case "searchExit":
		q.exitCommand(req)
		return true
	case "searchQueue":
		q.emit(searchReply(req, "ok"))
		return true
	case "searchAdd", "searchOpen", "searchList", "searchStop", "searchRetry", "searchLimit", "searchForget":
	default:
		return false
	}
	if q.frozen && (req.Action != "searchList" || q.exit.Action != "") {
		q.reject(req, "请先完成退出确认。")
		return true
	}
	switch req.Action {
	case "searchAdd":
		if len(q.jobs) >= maxSearchJobs {
			q.reject(req, "检索队列已满，请等待或移除排队中的检索。")
			break
		}
		s, msg := prepareSearch(q.paths, req)
		if msg != "" {
			q.reject(req, msg)
			break
		}
		title := map[string]string{"home": "链接检索", "space": "个人空间", "basket": "抖音暂存篮", "history": "历史作品"}[s.source]
		req.ID = newTask(nil).ID
		q.serial++
		j := &searchJob{input: s, searchJobView: searchJobView{ID: req.ID, Serial: q.serial, Source: s.source,
			Phase: "queued", Title: fmt.Sprintf("%s · %d 个链接", title, len(s.urls)), Total: len(s.urls)}}
		q.jobs = append(q.jobs, j)
		q.startNext()
		q.emit(searchReply(req, "accepted"))
	case "searchStop":
		i := slices.IndexFunc(q.jobs, func(j *searchJob) bool { return j.ID == req.ID })
		if i < 0 {
			q.reject(req, "该批检索已结束。")
			break
		}
		j := q.jobs[i]
		if req.Mode != "" && !(req.Mode == "cancel" && j.Phase == "queued" ||
			req.Mode == "stop" && (j.Phase == "searching" || j.Phase == "stopping")) {
			q.reject(req, "检索状态已变化，请重新确认。")
			break
		}
		switch j.Phase {
		case "queued":
			q.jobs = slices.Delete(q.jobs, i, i+1)
			q.emit(searchReply(req, "ok"))
			q.terminal(j, "cancelled", "")
		case "searching", "stopping":
			q.stopCurrent()
			q.emit(searchReply(req, "ok"))
		default:
			q.reject(req, "该批检索已结束，请等待保存。")
		}
	case "searchRetry":
		if len(q.jobs) == 0 || q.jobs[0].ID != req.ID || q.jobs[0].Phase != "failed" {
			q.reject(req, "该批检索无需重试。")
			break
		}
		j := q.jobs[0]
		switch {
		case req.Mode == "discard" && req.Confirmed:
			q.emit(searchReply(req, "ok"))
			q.complete(j, "cancelled", "")
		case req.Mode == "" || req.Mode == "retry":
			q.save(j)
			q.emit(searchReply(req, "ok"))
		default:
			q.reject(req, "请先确认放弃未保存的检索结果。")
		}
	case "searchOpen":
		if i := slices.IndexFunc(q.fresh, func(j *searchJob) bool { return req.ID == j.ID }); req.Fresh && i >= 0 {
			q.open(req, q.fresh[i].result, q.fresh[i], recent)
		} else if req.Fresh && len(q.jobs) > 0 && q.jobs[0].Phase == "failed" && q.jobs[0].ID == req.ID {
			q.open(req, q.jobs[0].result, q.jobs[0], recent)
		} else {
			q.submitIO(searchIO{req: req, frontID: q.front.id})
		}
	default:
		q.submitIO(searchIO{req: req})
	}
	return true
}

func (q *searchQueue) startNext() {
	if q.frozen || len(q.jobs) == 0 || q.jobs[0].Phase != "queued" || q.ctx.Err() != nil {
		return
	}
	j := q.jobs[0]
	j.Phase = "searching"
	targets := q.scan.beginSearch(j.ID, j.input)
	ctx, stop := context.WithCancelCause(q.ctx)
	q.stop = stop
	updates := make(chan inspectionUpdate, maxConcurrency)
	q.updates = updates
	// A user stop cancels producers but must not abandon accepted outputs.
	// Drain through close even if fewer targets ran than were submitted.
	go func() {
		defer close(updates)
		inspectTargets(ctx, q.paths, j.ID, targets, j.input.concurrency, true, "", func(u inspectionUpdate) {
			select {
			case updates <- u:
			case <-q.ctx.Done():
			}
		})
	}()
}

func (q *searchQueue) stopCurrent() {
	if q.stop != nil && q.jobs[0].Phase == "searching" {
		q.jobs[0].Phase = "stopping"
		q.stop(errSearchStopped)
	}
}

// Send the first and last target immediately. For a burst, ship only the
// newest snapshot. The session pulse flushes it even if the next URL stalls.
func (q *searchQueue) flushProgress() {
	if !q.progressPending || len(q.jobs) == 0 || q.jobs[0].Phase != "searching" {
		return
	}
	q.progressPending = false
	q.lastProgress = time.Now()
	q.emit(view{ID: q.jobs[0].ID, Phase: "progress"})
}

func (q *searchQueue) receive(u inspectionUpdate, ok bool) {
	j := q.jobs[0]
	if ok {
		q.scan.collect(u)
		if !u.result.partial {
			j.Completed++
		}
		if q.seen == nil {
			q.seen = make(map[videoTarget]bool)
		}
		for _, row := range u.result.rows {
			if len(q.seen) == maxExpandedLinks {
				break
			}
			q.seen[row.target.identity()] = true
		}
		j.Count = len(q.seen)
		if j.Phase == "searching" {
			q.progressPending = true
			if j.Completed == j.Total || time.Since(q.lastProgress) >= 100*time.Millisecond {
				q.flushProgress()
			}
		}
		return
	}
	q.stop(nil)
	q.stop, q.updates = nil, nil
	q.seen, q.lastProgress, q.progressPending = nil, time.Time{}, false
	collection, need := q.scan.finishSearch()
	j.retryDouyin = q.scan.retryDouyin
	j.Count = len(q.scan.rows)
	status := "complete"
	if j.Phase == "stopping" && j.Completed < j.Total {
		status = "stopped"
	} else if q.scan.warning != "" {
		status = "partial"
	}
	j.result = searchSnapshot{Summary: searchSummary{ID: j.ID, Source: j.Source, Title: j.Title,
		Count: j.Count, Total: j.Total, Completed: j.Completed, Status: status, Created: time.Now().Unix()},
		Rows: q.scan.rows, Collection: collection, Warning: q.scan.warning, NeedDouyin: need}
	q.scan = videoCatalog{}
	j.input.urls = nil
	if j.Count == 0 {
		phase := "empty"
		if status == "stopped" {
			phase = "cancelled"
		}
		q.complete(j, phase, "")
		return
	}
	q.known.observe(j.result.Rows)
	q.save(j)
	q.emit(view{ID: j.ID, Phase: "saving"})
}

func (q *searchQueue) save(j *searchJob) {
	j.Phase, j.Message = "saving", ""
	q.submitIO(searchIO{save: &j.result})
}

func (q *searchQueue) terminal(j *searchJob, phase, message string) {
	q.emit(view{ID: j.ID, Phase: phase, Message: message, Warning: j.result.Warning,
		NeedDouyin: j.result.NeedDouyin, Completed: j.Completed, Total: j.Total, SearchSource: j.Source,
		SearchQueueView: &SearchQueueView{SearchStatus: j.result.Summary.Status, Count: j.Count, Serial: j.Serial}})
}

// Bound short-lived handoffs when several jobs finish before the UI receives
// the first terminal event. An explicit history open always reads from disk.
func (q *searchQueue) pruneFresh(keep int) {
	for i := len(q.fresh) - 1; i >= 0; i-- {
		if q.fresh[i].Count != 0 {
			keep--
			if keep < 0 {
				q.fresh = slices.Delete(q.fresh, i, i+1)
			}
		}
	}
}

func (q *searchQueue) complete(j *searchJob, phase, message string) {
	if phase == "saved" || phase == "empty" {
		if len(q.fresh) == maxFreshJobs {
			q.fresh = slices.Delete(q.fresh, 0, 1)
		}
		q.fresh = append(q.fresh, j)
	}
	q.jobs = slices.Delete(q.jobs, 0, 1)
	q.startNext()
	q.terminal(j, phase, message)
	q.finishExit()
}

// A freshly opened catalog is a separate editing session. An older plan,
// picker, cancellation or live-room ticket must never apply after reopening.
func (q *searchQueue) open(req request, s searchSnapshot, fresh *searchJob, recent []string) {
	// A disk read may have overlapped a newly started foreground resolution.
	// A previous confirmation to replace the list does not cancel that work.
	if q.front.cancel != nil {
		q.reject(req, "当前列表仍在检索或解析，请稍后再打开。")
		return
	}
	if q.front.id != "" && !req.Confirmed {
		q.reject(req, "请先确认切换当前检索结果。")
		return
	}
	q.front.close()
	c := q.front
	*c = videoCatalog{id: newTask(nil).ID, searchID: req.ID, searchSource: s.Summary.Source,
		restored: fresh == nil, phase: "searching", rows: slices.Clone(s.Rows), warning: s.Warning,
		total: s.Summary.Total, completed: s.Summary.Completed, recentFolders: slices.Clone(recent)}
	if fresh != nil {
		c.reopen, c.reuseSpec = fresh.input.reopen, fresh.input.reuseSpec
		c.retryDouyin = fresh.retryDouyin
	}
	q.emit(searchReply(req, "ok"))
	c.publishResults(s.Collection, s.NeedDouyin, q.send)
}

func (q *searchQueue) close() {
	if q.stop != nil {
		q.stop(context.Canceled)
		for range q.updates {
		}
	}
	if q.ioDone != nil {
		<-q.ioDone
	}
	// EOF can arrive during maintenance before the host sees our busy frame.
	// Finish already accepted writes in order, without starting more scans.
	for _, op := range q.pending {
		if op.save != nil || op.mutatesRecords() {
			q.paths.searchIO(op)
		}
	}
}

// Freeze dispatch before the confirmation dialog opens. The current scan may
// finish naturally while the user decides, but no queued scan can overtake it.
func (q *searchQueue) exitCommand(req request) {
	if q.ready {
		if req.Mode == q.exit.Mode && req.Ticket == q.exit.Ticket {
			v := searchReply(req, "ready")
			v.Running = q.stopLive()
			q.emit(v)
		} else {
			q.reject(req, "正在退出。")
		}
		return
	}
	failed := len(q.jobs) > 0 && q.jobs[0].Phase == "failed"
	switch req.Mode {
	case "freeze":
		if q.exit.Action == "" {
			q.frozen = true
			q.emit(searchReply(req, "frozen"))
			return
		}
	case "cancel", "stay":
		if q.exit.Action == "" || failed {
			q.exit = request{}
			q.frozen = false
			q.startNext()
			q.emit(searchReply(req, "resumed"))
			// The native host consumes searchExit replies itself.
			q.emit(view{Phase: "resumed"})
			return
		}
	case "confirm":
		if q.frozen && q.exit.Action == "" {
			q.exit = req
			// This is deliberately not searchStop: a normal stop advances
			// the FIFO once saved, while a confirmed exit discards all waiters.
			q.jobs = slices.DeleteFunc(q.jobs, func(j *searchJob) bool { return j.Phase == "queued" })
			q.stopCurrent()
			q.reportExit()
			return
		}
	case "retry", "discard":
		if q.frozen && q.exit.Action != "" && failed {
			q.exit = req
			if req.Mode == "discard" {
				q.complete(q.jobs[0], "cancelled", "")
			} else {
				q.save(q.jobs[0])
				q.reportExit()
			}
			return
		}
	}
	q.reject(req, "退出确认已变化，请重新确认。")
}

func (q *searchQueue) reportExit() {
	if len(q.jobs) > 0 && q.jobs[0].Phase != "failed" || q.ioDone != nil || len(q.pending) > 0 {
		q.emit(searchReply(q.exit, "saving"))
	}
	q.finishExit()
}

func (q *searchQueue) finishExit() {
	if q.exit.Action == "" || q.ready || q.ioDone != nil || len(q.pending) > 0 {
		return
	}
	if len(q.jobs) > 0 {
		if j := q.jobs[0]; j.Phase == "failed" {
			v := searchReply(q.exit, "failed")
			v.ID, v.Message = j.ID, j.Message
			q.emit(v)
		}
		return
	}
	// Host keeps the pipe open until both the durable save and the live
	// recorder's last segment have been acknowledged.
	q.ready = true
	v := searchReply(q.exit, "ready")
	v.Running = q.stopLive()
	q.emit(v)
}
