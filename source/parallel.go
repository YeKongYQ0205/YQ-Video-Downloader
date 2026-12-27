package main

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// itemView 是检索卡片和下载卡片共用的数据。Link 在一份列表内从 1 开始，
// Preselected 只用于初始勾选，Preferred 是从 1 开始的画质选项序号。
type itemView struct {
	Issue          string `json:"issue,omitempty"`
	Partial        bool   `json:"partial,omitempty"`
	ImageCount     int    `json:"imageCount,omitempty"`
	ImageDone      int    `json:"imageDone,omitempty"`
	Missing        []int  `json:"missing,omitempty"`
	MissingMask    string `json:"missingMask,omitempty"`
	HasCaption     bool   `json:"hasCaption,omitempty"`
	ReadOnly       bool   `json:"readOnly,omitempty"`
	albumDigest    string
	sourceID       searchIdentity // Recheck saved results and match downloads from changing pages.
	LiveID         string         `json:"liveID,omitempty"`
	LiveState      string         `json:"liveState,omitempty"`
	LiveQualities  []liveQuality  `json:"liveQualities,omitempty"`
	liveSession    string
	liveAvatar     string
	Priority       uint64         `json:"priority,omitempty"`
	work           *workEdition   // Only complete, validated part/episode lists carry a count.
	direct         bool           // 已通过响应头确认是独立文件，不需要另算合并空间。
	BiliAccess     string         `json:"biliAccess,omitempty"`
	Preselected    bool           `json:"preselected,omitempty"`
	PickChanged    bool           `json:"pickChanged,omitempty"`
	OriginalFormat int            `json:"originalFormat,omitempty"`
	OriginalAudio  int            `json:"originalAudio,omitempty"`
	Link           int            `json:"link"`
	Title          string         `json:"title,omitempty"`
	Series         string         `json:"series,omitempty"`
	Author         string         `json:"author,omitempty"`
	Published      string         `json:"published,omitempty"`
	Episode        string         `json:"episode,omitempty"`
	Codec          string         `json:"codec,omitempty"`
	Format         string         `json:"format,omitempty"`
	Thumbnail      string         `json:"thumbnail,omitempty"`
	Duration       string         `json:"duration,omitempty"`
	Source         string         `json:"source,omitempty"`
	Height         int            `json:"height,omitempty"`
	Estimated      bool           `json:"estimated,omitempty"`
	Options        []formatOption `json:"options,omitempty"`
	AudioTracks    []audioOption  `json:"audioTracks,omitempty"`
	Preferred      int            `json:"preferred,omitempty"`
	Status         string         `json:"status"`
	Bytes          int64          `json:"bytes,omitempty"`
	Size           int64          `json:"size,omitempty"`
	Speed          int64          `json:"speed,omitempty"`
	ETA            int64          `json:"eta,omitempty"`
	Attempt        int            `json:"attempt"`
	Message        string         `json:"message,omitempty"`
}

// parallelism 限制同时工作的下载项数。兼容旧记录的零值，至少按串行方式运行。
func parallelism(t task) int {
	return max(1, min(t.Concurrency, len(t.URLs), maxConcurrency))
}

// finishedLinks 将固定下标的完成标记还原为界面编号，便于弹窗重开时恢复已保存列表。
func (t task) finishedLinks() []int {
	var ids []int
	for i, done := range t.Finished {
		if done {
			ids = append(ids, i+1)
		}
	}
	return ids
}

// downloadAttempt 封装单次传输。调度器负责重试和取消，具体命令及输出解析由 download.go 处理。
type downloadAttempt func(context.Context, locations, task, int, *view, func(view)) error

// linkUpdate 区分持续上报的进度与最终结果。done 表示已退出，ok 才表示传输成功。
type linkUpdate struct {
	state   view
	done    bool
	ok      bool
	offline bool
}

// runInput 独占一个队列项及其下载记录。Completed 在这里仅统计该项，
// 调度器收到更新后才把增量计入整批进度。
func runInput(ctx context.Context, p locations, t task, v view, fetch downloadAttempt, updates chan<- linkUpdate) {
	i := v.Link - 1
	t = t.forItem(i)
	var meter transferMeter
	if i < len(t.Estimates) {
		meter.expected = t.Estimates[i].Bytes
	}
	report := func(s view) { updates <- linkUpdate{state: meter.measure(s, time.Now())} }
	ok, offline, blocked := false, false, false
	// 每次启动都必须发出一次终态，包括等待重试期间被取消的情况，否则并发名额无法归还。
	defer func() {
		if ok {
			v.Issue = ""
		} else if ctx.Err() == nil {
			if v.Issue == "" {
				v.Issue = failureCode(v.Message)
			}
			if !blocked && transientStorage(v.Issue) {
				offline = true
			}
		}
		updates <- linkUpdate{state: v, done: true, ok: ok, offline: offline}
	}()
	// 每项最多尝试三轮，重试间隔可以被暂停或取消打断。这一层与下载工具自身的分片重试独立。
	for pass := 1; pass <= 3 && ctx.Err() == nil; pass++ {
		if pass > 1 {
			t.pool.noteRetry()
			v.Status, v.Attempt, v.Message, v.Speed, v.ETA = "retrying", pass, "", 0, 0
			report(v)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		if err := p.checkDestination(t); err != nil {
			v.storageFailure(err)
			return
		}
		// 本项工作线程先核验目录，断连时沿用原重连流程。空间预检没有通过，
		// 则与整批恢复一样等待用户重试，不能通过自动重连绕过预留。
		if r := v.resume; r != nil {
			plan := p.resumeBudget(r.current, readSpace, i+1)
			if ctx.Err() != nil {
				return
			}
			plan = p.addReservations(plan, readSpace, r.others)
			v.resume = nil
			if plan.Block != "" {
				blocked = true
				v.Message, v.Issue = plan.Block, failureCode(plan.Block)
				return
			}
		}
		retryStorage := transientStorage(v.Issue)
		v.Issue = ""
		if err := p.recoverSave(ctx, t, i); err != nil {
			v.storageFailure(err)
			return
		}
		if retryStorage && p.verifiedCount(t, i) == 0 {
			var size sizeEstimate
			if i < len(t.Estimates) {
				size = t.Estimates[i]
			}
			if block := p.transferBlock(t, i, p.readyDir(t, i), size); block != "" {
				v.Message = block
				return
			}
		}
		if err := p.prepareOutput(t, i); err != nil {
			v.Message = outputMissing
			if errors.Is(err, errOutputConflict) {
				v.Message = outputConflict
			}
			return
		}
		attemptCtx, watch := watchConnection(ctx)
		finish := func() {
			// A recovered media transfer may already have sealed its output. Only
			// retry missing sidecars in that case, never re-transfer the main file.
			extraCtx, extras := watchConnection(ctx)
			ok = p.finishItem(extraCtx, t, i, &v, report)
			offline = !ok && extras.lost() && ctx.Err() == nil
			if !ok && ctx.Err() == nil {
				if err := p.checkDestination(t); err != nil {
					v.storageFailure(err)
				}
			}
		}
		if t.Mode == "extras" || len(t.Selection) > 0 && p.verifiedCount(t, i) == 1 {
			// 重新封装前复核曾交付的成品，防止误用同名、同长度、同时间的替换文件。
			if t.OutputVersion > 0 && t.Mode != "extras" && !t.album(i) {
				if files := p.verifiedMedia(t, i); len(files) == 1 && files[0].Hash != "" {
					if digest, err := mediaDigest(ctx, p.out(t), files[0]); err != nil || digest != files[0].Hash {
						v.Message = outputConflict
						return
					}
				}
			}
			finish()
			return
		}
		err := fetch(attemptCtx, p, t, i, &v, report)
		// 进程退出后核对该项的实际文件，不能只看归档行数。
		v.Completed = p.verifiedCount(t, i)
		// 成品已移入保存目录后，下载进程仍可能因暂停或移除而返回取消。
		// 明确勾选的单项以完整回执为准，不能把旧版整表中的一个文件算作整表成功。
		if err != nil && ctx.Err() != nil && len(t.Selection) != 0 && v.Completed == 1 && p.completeCount(t, i) == 1 {
			ok, v.Message = true, ""
			return
		}
		if err == nil && v.Completed > 0 && v.Completed >= v.Total {
			finish()
			return
		}
		if ctx.Err() == nil {
			if e := p.checkDestination(t); e != nil {
				v.storageFailure(e)
				return
			}
			if v.Issue == "temp-full" || v.Issue == "temp-denied" {
				return
			}
			if cause := storageReason(err); cause != "" && cause != "output-unknown" && cause != "output-offline" {
				v.storageFailure(err)
				return
			}
			if cause, ok := watch.reason.Load().(string); ok {
				v.Issue = cause
			}
		}
		if err == nil {
			v.Message = outputMissing
			return
		}
		if ctx.Err() == nil && (errors.Is(err, errDisconnected) || watch.lost()) {
			t.pool.noteRetry()
			offline = true
			return
		}
		// 对有明确原因的非网络错误立即返回，例如授权限制。没有明确消息时仍允许重试。
		if v.Message != "" && !errors.Is(err, errTemporaryDownload) && !errors.Is(err, dyNetwork) {
			return
		}
	}
}

// 暂停和排队卡片会携带标题、封面等信息。限制单帧展示量，不改变真实队列长度。
const maxWaitingItems = 50

// 每个进度快照保留运行项及其余项目的编号，未开始的条目不复制整张卡片。
// 只把用户当前查看的 50 项和全部运行项发给桌面端，不截断原队列。
type queueEntry struct {
	link int
	row  *itemView
}

type queueSnapshot struct {
	active  []itemView
	waiting []queueEntry
}

func (v view) forPage(page int) view {
	q := v.queue
	if q == nil {
		return v
	}
	v.Waiting, v.PageSize = len(q.waiting), maxWaitingItems
	v.Pages = max(1, (v.Waiting+v.PageSize-1)/v.PageSize)
	v.Page = max(1, min(page, v.Pages))
	first := (v.Page - 1) * v.PageSize
	last := min(first+v.PageSize, v.Waiting)
	v.Items = make([]itemView, 0, len(q.active)+last-first)
	v.Items = append(v.Items, q.active...)
	for _, e := range q.waiting[first:last] {
		if e.row != nil {
			v.Items = append(v.Items, *e.row)
		} else {
			v.Items = append(v.Items, itemView{Link: e.link, Status: "queued"})
		}
	}
	// One page can contain many large failed albums. Pack only the visible
	// copies so the full retry list stays available to the engine and history.
	for i := range v.Items {
		r := &v.Items[i]
		if len(r.Missing) <= 1024 || r.ImageCount < 1 || r.ImageCount > dyMaxImages {
			continue
		}
		mask := make([]byte, (r.ImageCount+7)/8)
		for _, n := range r.Missing {
			if n > 0 && n <= r.ImageCount {
				mask[(n-1)/8] |= 1 << ((n - 1) % 8)
			}
		}
		r.MissingMask, r.Missing = hex.EncodeToString(mask), nil
	}
	// 小队列维持原来的编号顺序。翻页时把正在下载的项目固定在每页开头。
	if v.Pages == 1 {
		sort.Slice(v.Items, func(i, j int) bool {
			a, b := v.Items[i], v.Items[j]
			return a.Priority > b.Priority || a.Priority == b.Priority && a.Link < b.Link
		})
	}
	return v
}

// 恢复或停止时保留所有页已有的卡片信息，不用当前可见页覆盖整份队列。
func (v view) knownItems() []itemView {
	if v.queue == nil {
		return v.Items
	}
	rows := slices.Clone(v.queue.active)
	for _, e := range v.queue.waiting {
		if e.row != nil {
			rows = append(rows, *e.row)
		}
	}
	return rows
}

func (s view) item() itemView {
	return itemView{
		Issue: s.Issue, Partial: s.Partial || strings.Contains(s.Message, "部分完成"), ImageCount: s.ImageCount, ImageDone: s.ImageDone, Missing: s.Missing,
		Priority: s.priority,
		Link:     s.Link, Title: s.Title, Status: s.Status, Attempt: s.Attempt,
		Format: s.Format, Thumbnail: s.Thumbnail, Duration: s.Duration,
		Bytes: s.Bytes, Size: s.Size, Speed: s.Speed, ETA: s.ETA, Message: s.Message,
	}
}

func snapshot(v view, active map[int]view, waiting []view, pending ...int) view {
	queue := make([]queueEntry, 0, len(active)+len(waiting)+len(pending))
	v.Paused, v.Failed = 0, 0
	for _, s := range active {
		// 申请了全局名额但尚未获准的项目仍是等待项，只显示在它所属的一页。
		if s.Status == "queued" {
			row := s.item()
			queue = append(queue, queueEntry{row.Link, &row})
		}
	}
	rows := make([]itemView, len(waiting))
	for i := range waiting {
		switch waiting[i].Status {
		case "paused":
			v.Paused++
		case "failed":
			v.Partial = v.Partial || strings.Contains(waiting[i].Message, "部分完成")
			v.Failed++
		}
		rows[i] = waiting[i].item()
		queue = append(queue, queueEntry{rows[i].Link, &rows[i]})
	}
	for _, i := range pending {
		queue = append(queue, queueEntry{link: i + 1})
	}
	if len(queue) > len(pending) {
		rank := func(w queueEntry) uint64 {
			if w.row != nil {
				return w.row.Priority
			}
			return 0
		}
		sort.Slice(queue, func(i, j int) bool {
			a, b := queue[i], queue[j]
			return rank(a) > rank(b) || rank(a) == rank(b) && a.link < b.link
		})
	}
	return v.withActive(active, queue)
}

// 普通进度只更新活动项。已发出的快照仍可能在桌面消息队列中，等待页只读共享。
func (v view) withActive(active map[int]view, waiting []queueEntry) view {
	q := &queueSnapshot{active: make([]itemView, 0, len(active)), waiting: waiting}
	v.queue, v.Speed = q, 0
	for _, s := range active {
		if s.Status == "queued" {
			continue
		}
		q.active = append(q.active, s.item())
		v.Speed += s.Speed
		if v.Links == 1 {
			v.Total = s.Total
		}
	}
	sort.Slice(q.active, func(i, j int) bool { return q.active[i].Link < q.active[j].Link })
	v = v.forPage(1)
	if len(v.Items) == 0 {
		return v
	}
	// 工具栏只跟随活动项，另一个项目失败或暂停不应改变整批状态。
	lead := v.Items[0]
	if len(q.active) > 0 {
		lead = q.active[0]
		for _, s := range q.active {
			if s.Status == "downloading" {
				lead = s
				break
			}
			if lead.Status == "pausing" {
				lead = s
			}
		}
		if lead.Status == "pausing" {
			lead.Status = "preparing"
		}
	} else if len(active) != 0 {
		// 第一页可能全是已暂停或失败的项目，仍应显示整批正在等待名额。
		for _, e := range q.waiting {
			if e.row != nil && e.row.Status == "queued" {
				lead = *e.row
				break
			}
		}
	}
	v.Issue = lead.Issue
	v.Link, v.Title, v.Status, v.Attempt = lead.Link, lead.Title, lead.Status, lead.Attempt
	v.Format, v.Thumbnail, v.Duration = lead.Format, lead.Thumbnail, lead.Duration
	v.Bytes, v.Size = lead.Bytes, lead.Size
	v.batchTime()
	return v
}

// runDownloads 是队列状态和恢复记录的唯一写入者。它发放并发名额、处理用户控制，
// 并在工作协程全部退出后把最终任务交回 session。
func runDownloads(ctx context.Context, p locations, t task, events chan<- event, fetch downloadAttempt) {
	t.retryAssets = maps.Clone(t.retryAssets)
	t.Finished = slices.Clone(t.Finished)
	t.Recorded = slices.Clone(t.Recorded)
	t.Failures = slices.Clone(t.Failures)
	paused := make([]bool, len(t.URLs))
	copy(paused, t.Paused)
	t.Paused = paused
	v := p.batchView(t, "")
	ok := false
	// 即使初始化目录失败也要归还任务，主循环才能切换到可操作的失败状态。
	defer func() { events <- event{state: v, end: &t, ok: ok} }()
	// 重试意图只消费一次，不能随暂停的终态或自动重连传回下一轮。
	defer func() { t.retryAssets = nil }()
	if p.prepareParts() != nil {
		v.Message = "无法访问任务数据或续传目录，请检查本地应用数据目录。"
		return
	}
	if err := p.openDestination(&t); err != nil {
		v.storageFailure(err)
		return
	}
	var changed bool
	var verifyErr error
	v.Completed, changed, verifyErr = p.checkedFinished(&t)
	if verifyErr != nil {
		v.storageFailure(verifyErr)
		return
	}
	v.Finished = t.finishedLinks()
	notices := make(map[int]string)
	for _, link := range v.Finished {
		if msg := p.restoredWarning(t, link-1); msg != "" {
			notices[link] = msg
		}
	}
	// 与进度帧分离，避免每次速度变化都重复发送整个批次的提示。
	defer func() {
		if len(notices) == 0 {
			return
		}
		var all strings.Builder
		all.WriteString(v.Warning)
		for i, done := range t.Finished {
			if !done {
				delete(notices, i+1)
				continue
			}
			all.WriteString(notices[i+1])
		}
		v.Warning, v.ItemWarnings = all.String(), notices
	}()
	if changed && p.save(t) != nil {
		v.Message = "进度写入失败，请检查磁盘空间。"
		return
	}
	// 暂停后原目录可能变更或磁盘已满，只预算这次实际要恢复的项目。
	volume := ""
	if len(v.Finished)+t.removedCount() < len(t.URLs) {
		plan := p.resumeSpace(t, readSpace)
		if reserved, _ := ctx.Value(reservationKey{}).([]task); len(reserved) > 0 {
			plan = p.addReservations(plan, readSpace, reserved)
		}
		if plan.Block != "" {
			v.Message, v.Issue = plan.Block, failureCode(plan.Block)
			return
		}
		// Share a backoff bucket with other aliases of the verified volume.
		volume = plan.outputVolume
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	limit := parallelism(t)
	// 旧串行任务共享分片目录，仍按串行运行。新任务由所有批次共用的并发池分配名额。
	if t.pool != nil && t.Concurrency > 0 {
		limit = min(len(t.URLs), maxConcurrency)
	}
	updates := make(chan linkUpdate, limit)
	// active 和 cancels 使用从 0 开始的下标。waiting 存放暂停或显式恢复的项，pending 保存尚未启动的下标。
	active := make(map[int]view, limit)
	cancels := make(map[int]context.CancelFunc, limit)
	tickets := make(map[int]*slot, limit)
	var next *view
	var waiting []view
	var pending []int
	for i, paused := range t.Paused {
		if !t.unfinished(i) {
			continue
		}
		if paused {
			w := view{Status: "paused", Link: i + 1, Links: len(t.URLs)}
			if msg := t.failure(i); msg != "" {
				w.Status, w.Message = "failed", msg
			}
			// 单项重试也会重建整个队列。只在这里核对一次其余图集的回执，
			// 后续进度和翻页沿用等待项，不重复访问图片目录。
			if t.album(i) && ctx.Err() == nil {
				row := itemView{Status: w.Status}
				p.albumState(t, i, &row)
				w.Title, w.Format = row.Title, row.Format
				w.ImageCount, w.ImageDone, w.Missing = row.ImageCount, row.ImageDone, row.Missing
			}
			waiting = append(waiting, w)
		} else {
			pending = append(pending, i)
		}
	}
	var workers sync.WaitGroup
	// 工作协程只接收执行传输需要的数据，完成标志、暂停标志和操作通道留给调度器。
	inputs := t
	inputs.Finished, inputs.Paused, inputs.Failures, inputs.controls = nil, nil, nil, nil
	inputs.retryAssets = nil
	var err error
	inputs.existing, err = p.existingMedia(t)
	if err != nil {
		v.Message = "无法核对保存位置中的文件，请检查目录权限。"
		return
	}
	// 写入失败时停止继续派发，避免实际下载进度与可恢复记录继续分离。
	checkpoint := func() {
		if err := p.save(t); err != nil {
			v.Message = "进度写入失败，请检查磁盘空间。"
			stop()
		}
	}
	var frame view
	var resumed uint64
	var progress progressWindow
	defer progress.stop()
	deferProgress := false
	var recovery recoveryQueue
	defer recovery.stop()
	for {
		// A pinned item outside the prefetch window must join the global
		// queue immediately. The slot grant still gates every transfer.
		for ctx.Err() == nil && (len(active) < limit || next != nil && t.pool != nil && t.Concurrency > 0) {
			// 用户显式恢复的项目优先取得下一个空闲名额，无需等待整条长队列。
			var s view
			first := next != nil
			if first {
				s, next = *next, nil
			} else if j := slices.IndexFunc(waiting, func(w view) bool { return w.Status == "queued" }); j >= 0 {
				s = waiting[j]
				waiting = slices.Delete(waiting, j, j+1)
			} else if len(pending) > 0 {
				s.Link, s.Links = pending[0]+1, len(t.URLs)
				pending = pending[1:]
			} else {
				break
			}
			i := s.Link - 1
			if t.retryLink == s.Link {
				s.picture = t.retryPicture
				t.retryLink, t.retryPicture = 0, 0
			}
			s.Status, s.Attempt, s.Completed, s.Message = "preparing", 1, 0, ""
			s.Warning = ""
			retryAssets := t.retryAssets[i]
			delete(t.retryAssets, i)
			t.setFailure(i, "")
			if s.resume != nil {
				s.resume.current = t.resumeSnapshot(waiting)
			}
			var ticket *slot
			if t.pool != nil {
				s.Status = "queued"
				ticket = t.pool.requestTarget(t.ID, volume, first)
				s.priority = ticket.priority
				tickets[i] = ticket
			}
			active[i] = s
			// 每个运行项有独立的取消函数，暂停单项不影响其他任务。取消父上下文则停止整批。
			child, cancel := context.WithCancel(ctx)
			cancels[i] = cancel
			workers.Go(func() {
				work := inputs
				if retryAssets {
					work.retryAssets = map[int]bool{i: true}
				}
				if ticket != nil {
					defer ticket.release()
					s.priority = 0
					select {
					case <-ticket.ready:
					case <-child.Done():
					}
					if child.Err() != nil {
						updates <- linkUpdate{state: s, done: true}
						return
					}
					s.Status = "preparing"
					updates <- linkUpdate{state: s}
				}
				runInput(child, p, work, s, fetch, updates)
			})
		}
		// 无活动项时仍可能有待处理的恢复指令，应先消费这些指令再决定是否退出。
		if len(active) == 0 && (ctx.Err() != nil || recovery.wake() == nil && (len(waiting) == 0 || len(t.controls) == 0)) {
			break
		}
		if !deferProgress && ctx.Err() == nil && (len(active) > 0 || recovery.wake() != nil) {
			if frame.queue != nil {
				frame = frame.withActive(active, frame.queue.waiting)
			} else {
				// 旧任务的一条链接可能代表整个列表，不提前展示排队卡片。
				var upcoming []int
				if len(t.Selection) > 0 {
					upcoming = pending
				}
				frame = snapshot(v, active, waiting, upcoming...)
			}
			if recovery.wake() != nil {
				frame.ETA, frame.TimeState = 0, "reconnecting"
				if len(active) == 0 {
					frame.Status = "reconnecting"
					for _, w := range waiting {
						if w.Status == "reconnecting" {
							frame.Issue, frame.Message = w.Issue, w.Message
							break
						}
					}
				}
			}
			select {
			case events <- event{state: frame, resumed: resumed}:
				if t.pool != nil && t.pool.coalesce {
					progress.sent()
				}
			case <-ctx.Done():
			}
		}
		// 取消或写盘失败后继续接收工作协程的终态，防止协程阻塞在发送更新处。
		deferProgress = false
		var u linkUpdate
		var idleDone <-chan struct{}
		if len(active) == 0 {
			idleDone = ctx.Done()
		}
		select {
		case <-progress.alarm:
			continue
		case <-idleDone:
			continue
		case <-recovery.wake():
			recovery.resume(waiting)
			frame = view{}
			continue
		case cmd, open := <-t.controls:
			frame = view{} // 控制指令可能改变等待页或置顶顺序。
			if !open {
				t.controls = nil
				continue
			}
			if cmd.Wake {
				if ctx.Err() == nil {
					recovery.signal(waiting)
				}
				continue
			}
			if cmd.resume != nil {
				resumed = cmd.resume.serial
			}
			i := cmd.Link - 1
			if ctx.Err() != nil || !t.unfinished(i) {
				continue
			}
			if cmd.Priority {
				if t.Paused[i] || t.failure(i) != "" {
					continue
				}
				if s, started := active[i]; started {
					if ticket := tickets[i]; ticket != nil && s.Status == "queued" {
						if rank := ticket.promote(); rank != 0 {
							s.priority = rank
							active[i] = s
						}
					}
					continue
				}
				var s view
				if j := slices.Index(pending, i); j >= 0 {
					pending = slices.Delete(pending, j, j+1)
					s = view{Link: cmd.Link, Links: len(t.URLs), Status: "queued"}
				} else if j := slices.IndexFunc(waiting, func(w view) bool { return w.Link == cmd.Link && w.Status == "queued" }); j >= 0 {
					s = waiting[j]
					waiting = slices.Delete(waiting, j, j+1)
				} else {
					continue
				}
				if t.pool == nil || t.Concurrency == 0 {
					waiting = slices.Insert(waiting, 0, s)
				} else {
					next = &s
				}
				continue
			}
			// 删除先写入恢复记录。活动项必须等子进程退出后再清理，未启动项可以立即移出队列。
			if cmd.Remove {
				if !t.remove(p, i) {
					v.Message = "无法保存任务变更，请重试。"
					stop()
					continue
				}
				v.Removed++
				v.removedItems = slices.Clone(t.Removed)
			} else if t.Paused[i] == cmd.Pause && (cmd.Pause || t.failure(i) == "") {
				continue
			}
			recovery.forget(cmd.Link)
			if s, running := active[i]; running {
				if cmd.Remove || cmd.Pause {
					s.priority = 0
					s.Status, s.Speed, s.ETA = "pausing", 0, 0
					active[i] = s
					cancels[i]()
				}
			} else if cmd.Remove {
				waiting = slices.DeleteFunc(waiting, func(w view) bool { return w.Link == cmd.Link })
				pending = slices.DeleteFunc(pending, func(n int) bool { return n == i })
				_ = p.clearRemoved(t, i+1) // 被占用时由批次停止、恢复或结算流程重试。
			} else if j := slices.IndexFunc(waiting, func(w view) bool { return w.Link == cmd.Link }); j >= 0 {
				waiting[j].resume = cmd.resume
				if !cmd.Pause {
					t.retryMissingAssets(i)
				}
				waiting[j].Status, waiting[j].Message = "queued", ""
				waiting[j].picture = cmd.Picture
				t.setFailure(i, "")
				if cmd.Pause {
					waiting[j].Status = "paused"
				}
			} else if j := slices.Index(pending, i); cmd.Pause && j >= 0 {
				pending = slices.Delete(pending, j, j+1)
				waiting = append(waiting, view{Link: cmd.Link, Links: len(t.URLs), Status: "paused"})
			} else {
				continue
			}
			// 删除状态已由 remove 保存，这里只为普通暂停和恢复同步状态。
			if !cmd.Remove {
				t.Paused[i] = cmd.Pause
				checkpoint()
			}
			continue
		case u = <-updates:
		}
		i := u.state.Link - 1
		if u.done || active[i].Status == "queued" || u.state.Status == "queued" {
			frame = view{} // 完成、交接名额时重建等待页和计数。
		}
		// 只有经过成品核验的终态才计入整批，下载器的归档进度不能先行记为成功。
		if u.done && u.ok {
			v.Completed += u.state.Completed
			if u.state.Warning != "" {
				notices[i+1] = u.state.Warning
			}
		}
		pausing := active[i].Status == "pausing"
		if !u.done {
			// 取消信号发出后可能还有迟到进度，不让旧速度和剩余时间覆盖暂停提示。
			if pausing {
				u.state.Status, u.state.Speed, u.state.ETA = "pausing", 0, 0
			}
			deferProgress = progress.deferUpdate(t.pool, active[i], u)
			active[i] = u.state
			continue
		}
		cancels[i]()
		delete(cancels, i)
		delete(active, i)
		delete(tickets, i)
		if u.state.Issue == "progress-write" && !pausing && !t.removed(i) {
			v.storageFailure(errProgressWrite)
			stop()
		}
		if u.offline && !pausing && !t.removed(i) && ctx.Err() == nil && (u.state.Issue != "output-busy" || recovery.rounds[i+1] < 3) {
			s := u.state
			recovery.park(&s)
			waiting = append(waiting, s)
			continue
		}
		recovery.forget(i + 1)
		if t.removed(i) && !u.ok {
			_ = p.clearRemoved(t, i+1)
		} else if u.ok {
			// 完成与暂停或删除同时发生时，以已保存成功为准，并撤销相应的删除标记。
			if t.removed(i) {
				t.Removed[i] = false
				v.Removed--
				v.removedItems = slices.Clone(t.Removed)
			}
			t.Finished[i], t.Paused[i] = true, false
			v.Finished = t.finishedLinks()
			if err := p.history().recordFinished(&t, i); err != nil {
				v.Warning = historyWarning
			}
			checkpoint()
		} else if pausing {
			// 原进程和合并子进程已经退出。若退出期间用户又点了恢复，
			// 此时才能重新排队并安全复用分片，避免两个进程同时写同一个文件。
			s := u.state
			s.Status, s.Speed, s.ETA, s.Message = "paused", 0, 0, ""
			if !t.Paused[i] {
				s.Status = "queued"
			}
			waiting = append(waiting, s)
		} else if ctx.Err() == nil {
			// 主动暂停、关闭桌面端都不能当成下载失败。真实失败立即落盘，其他项继续运行。
			s := u.state
			s.Status, s.Speed, s.ETA = "failed", 0, 0
			s.Message = cmp.Or(s.Message, "未保存成功，请核对链接和下载目录后重试。")
			t.setFailure(i, s.Message)
			waiting = append(waiting, s)
			checkpoint()
		}
	}
	// 所有工作协程交回状态后重新统计磁盘记录，最终结果不依赖最后一条进度消息。
	workers.Wait()
	v.Completed, changed, verifyErr = p.checkedFinished(&t)
	if verifyErr != nil {
		v.storageFailure(verifyErr)
		return
	}
	if changed {
		v.Finished = t.finishedLinks()
		checkpoint()
	}
	if ctx.Err() != nil {
		return
	}
	for i := range t.Failures {
		if message := t.failure(i); message != "" {
			v.Link, v.Message = i+1, message
			v.Issue = failureCode(message)
			return
		}
	}
	if len(waiting) > 0 {
		v = snapshot(v, active, waiting)
		v.Status = "paused"
		return
	}
	if v.Completed == 0 {
		v.Message = cmp.Or(v.Message, "部分视频未保存成功，请核对链接和下载目录后重试。")
		return
	}
	ok = true
}
