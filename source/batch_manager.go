package main

import (
	"context"
	"errors"
)

const maxBatchNumber = 1_000_000_000

// All mutations happen on the engine's command loop. Workers own a copy of
// their task until the terminal event hands the checkpoint back to the loop.
type batchJob struct {
	savedBatch
	page            int
	state           view
	cancel          context.CancelFunc
	stop, cleanupTo string
}

type batchManager struct {
	base            locations
	client          context.Context
	send            func(view)
	events          chan event
	pool            *transferSlots
	run             func(context.Context, locations, task, chan<- event)
	jobs            map[string]*batchJob
	serial, running int
}

func newBatchManager(base locations, ctx context.Context, send func(view)) *batchManager {
	return &batchManager{base: base, client: ctx, send: send, events: make(chan event, 32),
		pool: newSlots(5), run: prepareBatch, jobs: make(map[string]*batchJob)}
}

func (m *batchManager) publish(b *batchJob, reply string) {
	s := b.state
	if b.page > 0 && b.page != s.Page {
		s = s.forPage(b.page)
	}
	if s.Page > 0 {
		b.page = s.Page
	}
	s.ID, s.Batch, s.Reply, s.Running = b.task.ID, b.task.Batch, reply, m.running
	s.Quality = b.task.Quality
	s.Caption = b.task.Caption
	if reply == "startSelected" {
		s.Skipped = b.task.skipped
	}
	s.Mode, s.Codec, s.Cover, s.Subtitles = b.task.Mode, b.task.Codec, b.task.Cover, b.task.Subtitles
	m.send(s)
}

func (m *batchManager) restore() string {
	saved, warning := m.base.restoreBatches()
	// Reserve persisted numbers before labelling legacy jobs. An untouched
	// legacy checkpoint must keep its number when newer jobs are added.
	numbers := make(map[int]string)
	for _, record := range saved {
		if n := record.task.Batch; n > 0 && numbers[n] == "" {
			numbers[n] = record.task.ID
		}
	}
	next := 1
	for _, record := range saved {
		b := &batchJob{savedBatch: record}
		if numbers[b.task.Batch] != b.task.ID {
			for numbers[next] != "" {
				next++
			}
			b.task.Batch = next
			numbers[next] = b.task.ID
		}
		m.serial = max(m.serial, b.task.Batch)
		m.jobs[b.task.ID] = b
		b.state = b.paths.batchView(b.task, "paused")
		if b.paths.cancelled(b.task.ID) {
			// 清理被占用的文件时退出过。不得再把用户取消的批次恢复为下载任务。
			b.cleanupTo = "removed"
			m.clear(b, "removed", "restore")
			continue
		}
		m.stopped(b, "restore")
	}
	return warning
}

func (m *batchManager) start(t task, reply string) error {
	if _, exists := m.jobs[t.ID]; exists {
		return errors.New("duplicate batch")
	}
	t.Batch = m.serial + 1
	if t.Batch > maxBatchNumber {
		// A restored, valid label at the ceiling must not make subsequent
		// checkpoints unreadable. Only reuse numbers of absent batches.
		used := make(map[int]bool, len(m.jobs))
		for _, other := range m.jobs {
			used[other.task.Batch] = true
		}
		t.Batch = 1
		for used[t.Batch] {
			t.Batch++
		}
		if t.Batch > maxBatchNumber {
			return errors.New("no available batch number")
		}
	}
	dir, err := m.base.createBatch(t)
	if err != nil {
		return err
	}
	m.serial = max(m.serial, t.Batch)
	b := &batchJob{savedBatch: savedBatch{dir, t}}
	m.jobs[t.ID] = b
	m.launch(b, reply)
	return nil
}

func (m *batchManager) launch(b *batchJob, reply string) {
	b.stop = ""
	b.task.controls = make(chan itemControl, 32)
	b.task.pool = m.pool
	ctx, cancel := context.WithCancel(m.client)
	b.cancel = cancel
	m.running++
	b.state = b.paths.batchView(b.task, "preparing")
	m.publish(b, reply)
	go m.run(ctx, b.paths, b.task, m.events)
}

func (m *batchManager) forget(b *batchJob, reply, message string) {
	delete(m.jobs, b.task.ID)
	m.send(view{Status: "removed", ID: b.task.ID, Batch: b.task.Batch, Running: m.running, Reply: reply, Message: message})
}

func (m *batchManager) clear(b *batchJob, target, reply string) {
	saved := b.state.Completed
	if b.cleanupTo == "" {
		if err := b.paths.history().remember(b.task); err != nil {
			m.send(view{Status: "note", ID: b.task.ID, Reply: "history", Running: m.running, Message: historyWarning})
		}
	}
	if err := b.paths.finishBatch(b.task, target == "removed"); err != nil {
		b.cleanupTo = target
		b.state = b.paths.batchView(b.task, "cleanup")
		b.state.Completed = saved
		b.state.Message = "临时文件被占用。关闭占用程序后，请重试清理。"
		m.publish(b, reply)
		return
	}
	b.cleanupTo = ""
	if target != "done" {
		m.forget(b, reply, "已取消本批下载并清理未完成的任务，已保存的文件会保留。")
		return
	}
	b.state = view{Status: "done", ID: b.task.ID, Folder: b.paths.out(b.task), Links: len(b.task.URLs),
		Completed: saved, Notify: b.task.Notify, Finished: b.task.finishedLinks(), Removed: b.task.removedCount()}
	m.publish(b, reply)
	// Only the receipt and output path are needed for this window's history.
	b.task = task{ID: b.task.ID, Batch: b.task.Batch, Quality: b.task.Quality, Mode: b.task.Mode, Codec: b.task.Codec, Cover: b.task.Cover, Caption: b.task.Caption, Subtitles: b.task.Subtitles}
}

func (m *batchManager) stopped(b *batchJob, reply string) {
	b.state.Completed, _ = b.paths.verifyFinished(&b.task)
	b.task.showStopped(&b.state, nil, b.paths)
	switch {
	case b.state.Removed == len(b.task.URLs):
		m.clear(b, "removed", reply)
	case len(b.state.Finished)+b.state.Removed == len(b.task.URLs) && b.state.Completed > 0:
		m.clear(b, "done", reply)
	default:
		m.retryRemoved(b)
		m.publish(b, reply)
	}
}

// 仅在所有写入者都停止后，才可同时处理多个已移除项。
func (m *batchManager) retryRemoved(b *batchJob) {
	if b.task.removedCount() > 0 && b.paths.clearRemoved(b.task, 0) != nil {
		m.send(view{Status: "note", ID: b.task.ID, Reply: "cleanup", Running: m.running,
			Message: "已移除下载项。部分临时文件暂时无法清理，将在重新打开或本批结束时重试。"})
	}
}

func (m *batchManager) command(req request) {
	note := func(msg string) {
		m.send(view{Status: "note", ID: req.ID, Reply: req.Action, Message: msg, Running: m.running})
	}
	b := m.jobs[req.ID]
	if b == nil {
		note("该批次已结束，请重新选择。")
		return
	}
	action := req.Action
	switch {
	case b.state.Status == "done":
		if action == "reset" {
			m.forget(b, action, "")
		} else {
			m.publish(b, action)
		}
	case action == "page":
		b.page = max(1, min(req.Page, max(1, b.state.Pages)))
		m.publish(b, action)
	case b.stop != "":
		m.publish(b, action)
	case b.cleanupTo != "":
		if action == "clean" {
			m.clear(b, b.cleanupTo, action)
		} else {
			m.publish(b, action)
		}
	case action == "prioritize":
		queued := false
		if q := b.state.queue; b.cancel != nil && q != nil {
			for _, entry := range q.waiting {
				if entry.link == req.Link && (entry.row == nil || entry.row.Status == "queued") {
					queued = true
					break
				}
			}
		}
		if !queued {
			note("仅排队中的项目可以置顶。")
			return
		}
		select {
		case b.task.controls <- itemControl{Link: req.Link, Priority: true}:
			b.page = 1
			m.publish(b, action)
		default:
			note("操作过于频繁，请稍后再试。")
		}
	case action == "pauseItem" || action == "resumeItem" || action == "removeItem":
		i, remove := req.Link-1, action == "removeItem"
		switch {
		case req.Link < 1 || req.Link > b.state.Links:
			note("此下载项已失效。")
		case req.Picture != 0 && (action != "resumeItem" || req.Picture < 1 || req.Picture > b.task.details(i).ImageCount || !b.task.album(i)):
			note("图片序号已失效，请重新核对。")
		case remove && !req.Confirmed:
			note("请先确认要删除的下载项。")
		case b.cancel != nil && b.state.queue == nil && !b.task.Expanded && b.task.Concurrency > 1 && !b.task.hasItemState():
			// The next snapshot may refer to different URLs at these positions.
			note("正在确认列表顺序，请在下载项显示后重试。")
		case b.cancel != nil:
			select {
			case b.task.controls <- itemControl{Link: req.Link, Pause: action == "pauseItem", Remove: remove, Picture: req.Picture}:
				m.publish(b, action)
			default:
				note("操作过于频繁，请稍后再试。")
			}
		case !b.task.unfinished(i):
			m.publish(b, action)
		case remove:
			if !b.task.remove(b.paths, i) {
				note("无法保存任务变更，请重试。")
				return
			}
			m.stopped(b, action)
		case action == "resumeItem":
			b.task.resumeOnly(req.Link)
			b.task.retryLink, b.task.retryPicture = req.Link, req.Picture
			m.launch(b, action)
		default:
			m.publish(b, action)
		}
	case action == "cancel" && !req.Confirmed:
		note("请先确认要取消的批次。")
	case action == "retryFailed" && b.cancel == nil:
		if b.state.Failed == 0 {
			note("本批没有需要重试的失败项。")
			return
		}
		b.task.resumeOnly(0)
		m.launch(b, action)
	case action == "resume" && b.cancel == nil:
		b.task.Paused = nil
		m.launch(b, action)
	case action == "cancel" && b.cancel == nil:
		m.clear(b, "removed", action)
	case b.cancel != nil && (action == "pause" || action == "cancel"):
		b.stop, b.state.Status = action, "pausing"
		if action == "cancel" {
			b.state.Status = "cancelling"
		}
		m.publish(b, action)
		b.cancel()
	default:
		m.publish(b, action)
	}
}

func (m *batchManager) receive(ev event) {
	b := m.jobs[ev.state.ID]
	if b == nil || b.cancel == nil {
		return
	}
	if ev.end == nil {
		if b.stop == "" {
			b.state = ev.state
			m.publish(b, "")
		}
		return
	}
	b.cancel()
	m.running--
	last := b.state.knownItems()
	b.cancel, b.task, b.state = nil, *ev.end, ev.state
	b.task.controls, b.task.pool, b.task.existing = nil, nil, nil
	stop := b.stop
	b.stop = ""
	switch {
	case b.task.removedCount() == len(b.task.URLs):
		m.clear(b, "removed", "")
	case ev.ok:
		m.clear(b, "done", "")
	case stop == "cancel":
		m.clear(b, "removed", "")
	default:
		b.state.Completed, _ = b.paths.verifyFinished(&b.task)
		b.state.Speed, b.state.ETA = 0, 0
		if stop == "pause" || b.state.Status == "paused" {
			b.state.Status, b.state.Message = "paused", ""
		} else {
			b.state.Status = "failed"
		}
		b.task.showStopped(&b.state, last, b.paths)
		m.retryRemoved(b)
		m.publish(b, "")
	}
}

// Do not release the single-instance lock until all file writers have exited.
// The pipe is already closed, so no new UI acknowledgements are attempted.
func (m *batchManager) shutdown() {
	for _, b := range m.jobs {
		if b.cancel != nil {
			b.cancel()
		}
	}
	for m.running > 0 {
		ev := <-m.events
		if ev.end == nil {
			continue
		}
		b := m.jobs[ev.end.ID]
		if b == nil || b.cancel == nil {
			continue
		}
		b.cancel = nil
		m.running--
		if ev.ok || b.stop == "cancel" || ev.end.removedCount() == len(ev.end.URLs) {
			_ = b.paths.history().remember(*ev.end)
			_ = b.paths.finishBatch(*ev.end, !ev.ok)
		}
	}
}
