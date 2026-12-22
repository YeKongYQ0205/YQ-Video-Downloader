package main

import (
	"cmp"
	"context"
	"slices"
	"time"
)

type followPage struct {
	Items []followPerson `json:"items"`
	Total int            `json:"total"`
	More  bool           `json:"more"`
	Error string         `json:"error"`
}

type followCard struct {
	followPerson
	followRoom
	Rule    followRule `json:"rule"`
	Message string     `json:"message,omitempty"`
}

type followUpdate struct {
	Settings followSettings `json:"settings"`
	Items    []followCard   `json:"items,omitempty"`
	Reset    bool           `json:"reset,omitempty"`
	Loading  bool           `json:"loading,omitempty"`
	Error    string         `json:"error,omitempty"`
	Current  int            `json:"current,omitempty"`
	Total    int            `json:"total,omitempty"`
}

type followFailure struct {
	key, reason string
	retry       int64
	options     followOptions
}

// All mutable fields live on the desktop command loop. Network workers own
// only snapshots. The account window alone can supply a roster page.
type followHub struct {
	review                                *followReview
	checked                               <-chan map[string]followRoom
	ctx                                   context.Context
	send                                  func(view)
	paths                                 locations
	book                                  followBook
	live                                  *liveManager
	root, owner                           string
	initialized, visible, ready, stopping bool
	ticket, page, total                   int
	readBy, refreshAt, verifiedAt         int64
	diskError, readError                  string
	people                                map[string]followPerson
	order                                 []string
	pending                               map[string]followPerson
	nextOrder                             []string
	rooms                                 map[string]followRoom
	next                                  map[string]int64
	failures                              map[string]followFailure
	lookup                                <-chan map[string]followRoom
	cancel                                context.CancelFunc
	scanAt                                int64
	draft                                 folderDraft
	draftMid                              string
}

func newFollowHub(ctx context.Context, p locations, l *liveManager, send func(view)) *followHub {
	b, err := p.loadFollowBook()
	h := &followHub{paths: p, root: p.root, ctx: ctx, live: l, send: send, book: b}
	if err != nil {
		h.diskError = err.Error()
	}
	return h
}

func (h *followHub) close() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	h.lookup = nil
}

func (h *followHub) pickFolder(req request) string {
	if !h.visible || req.ID != h.owner || req.ID == "" || req.Record != "" && req.Record != batchFolderSlot && h.people[req.Record].Mid == "" {
		return ""
	}
	if req.Record == h.draftMid && req.Ticket == h.draft.ticket && h.draft.folder != "" {
		return h.draft.folder
	}
	r := h.book.rule(h.owner, req.Record)
	if req.Ticket == -1 {
		if req.Record == "" {
			return h.root
		}
		r.Folder = ""
	}
	return r.effective(h.book.Settings, h.root).Folder
}

func (h *followHub) folderChoice(req request, choice folderResult) view {
	v := view{Status: "followFolder", Reply: req.Action, ID: req.ID, Record: req.Record}
	if h.pickFolder(req) == "" {
		v.Message = "关注列表已变化，请刷新。"
		return v
	}
	if choice.folder != "" && (h.paths.prepareRoot(choice.folder) != nil || storagePath(choice.folder) != nil) {
		v.Message = "无法使用此文件夹，请重新选择。"
		return v
	}
	d := h.draft.preview(h.paths, req.Action, choice)
	if d.Ticket > 0 {
		h.draftMid = req.Record
	}
	v.Folder, v.Ticket, v.Message = d.Folder, d.Ticket, d.Warning
	return v
}

func (h *followHub) switchOwner(owner string) {
	h.cancelReview()
	h.close()
	if !followID.MatchString(owner) {
		owner = ""
	}
	h.owner = owner
	h.ticket++
	h.ready, h.visible = false, false
	h.page, h.refreshAt, h.verifiedAt, h.scanAt = 0, 0, 0, 0
	h.readError, h.draft.folder, h.draftMid = "", "", ""
	h.pending, h.nextOrder, h.order = nil, nil, nil
	h.people = map[string]followPerson{}
	h.rooms = map[string]followRoom{}
	h.next = map[string]int64{}
	h.failures = map[string]followFailure{}
	if h.diskError != "" && owner != "" {
		h.send(view{Status: "followNotice", ID: owner, Message: h.diskError})
	}
	if h.needed() {
		h.loadRoster()
	}
}

func (h *followHub) needed() bool {
	if h.owner == "" || h.stopping {
		return false
	}
	if h.visible {
		return true
	}
	for _, rule := range h.book.Accounts[h.owner] {
		if rule.Plan != "" {
			return true
		}
	}
	return false
}

func (h *followHub) loadRoster() {
	if h.page != 0 || !h.needed() {
		return
	}
	// While a new set of pages is in flight, old membership may still be
	// displayed, but cannot authorize a new capture.
	h.close()
	h.ready = false
	h.ticket++
	h.page, h.total = 1, 0
	h.pending = make(map[string]followPerson)
	h.nextOrder = nil
	h.readError = ""
	h.requestPage()
}

func (h *followHub) requestPage() {
	h.readBy = time.Now().Unix() + 60
	h.send(view{Status: "followRead", ID: h.owner, Ticket: h.ticket, Page: h.page})
	h.publish(nil, false, "", "")
}

func (h *followHub) failRoster(now int64) {
	h.pending, h.nextOrder, h.page = nil, nil, 0
	h.readError = "暂时无法核对关注列表，已暂停新录制。请刷新重试。"
	h.ready = false
	h.refreshAt = now + 60
	h.close()
	h.publish(nil, false, "", "")
}

func (h *followHub) receivePage(req request, now int64) {
	if h.page == 0 || req.Ticket != h.ticket || req.Page != h.page {
		return
	}
	part := req.FollowPage
	if part == nil || part.Error != "" || len(part.Items) > followBatchSize || part.Total < 0 || part.Total > 10000 ||
		h.page > 1 && h.total != part.Total {
		h.failRoster(now)
		return
	}
	h.total = part.Total
	before := len(h.nextOrder)
	for _, u := range part.Items {
		if !followID.MatchString(u.Mid) || u.Mid == h.owner || h.pending[u.Mid].Mid != "" {
			h.failRoster(now)
			return
		}
		u.Name = cmp.Or(cleanTitle(u.Name), "UID "+u.Mid)
		u.Face = followImage(u.Face)
		h.pending[u.Mid] = u
		h.nextOrder = append(h.nextOrder, u.Mid)
	}
	if len(h.nextOrder) > h.total || part.More && len(h.nextOrder) == h.total {
		h.failRoster(now)
		return
	}
	if len(h.nextOrder) < h.total {
		if len(h.nextOrder) == before || h.page >= 200 {
			h.failRoster(now)
			return
		}
		h.page++
		h.requestPage()
		return
	}
	h.close()
	h.people, h.order = h.pending, h.nextOrder
	h.pending, h.nextOrder, h.page = nil, nil, 0
	h.ready, h.verifiedAt, h.refreshAt = true, now, now+600
	h.readError = ""
	for mid := range h.rooms {
		if h.people[mid].Mid == "" {
			delete(h.rooms, mid)
			delete(h.failures, mid)
		}
	}
	// A partially read or failed page is never evidence of an unfollow.
	changed := false
	for mid, r := range h.book.Accounts[h.owner] {
		if r.Plan != "" && h.people[mid].Mid == "" {
			h.book.set(h.owner, mid, r.withoutPlan())
			changed = true
		}
	}
	if changed {
		h.persist()
	}
	h.next = map[string]int64{}
	h.scanAt = 0
	h.publish(h.order, true, "", "")
}

func (h *followHub) publish(ids []string, reset bool, reply, msg string) {
	if !h.visible {
		return
	}
	for {
		n := min(len(ids), followBatchSize)
		state := &followUpdate{Settings: h.book.Settings, Reset: reset, Loading: h.page > 0, Error: cmp.Or(h.diskError, h.readError), Current: len(h.nextOrder), Total: h.total}
		for _, id := range ids[:n] {
			if h.people[id].Mid == "" {
				continue
			}
			s := h.rooms[id]
			r := h.book.rule(h.owner, id)
			state.Items = append(state.Items, followCard{h.people[id], s, r, h.failures[id].reason})
		}
		h.send(view{Status: "followState", ID: h.owner, Reply: reply, Message: msg, Following: state})
		ids = ids[n:]
		if len(ids) == 0 {
			break
		}
		reset, reply, msg = false, "", ""
	}
}

func (h *followHub) persist() bool {
	if h.diskError != "" {
		return false
	}
	if h.paths.saveFollowBook(h.book) == nil {
		return true
	}
	h.diskError = "关注直播设置保存失败，已暂停自动录制。请检查磁盘空间和权限后重启。"
	h.send(view{Status: "followNotice", ID: h.owner, Message: h.diskError})
	return false
}

func (h *followHub) tick(now int64) {
	if h.page != 0 && now >= h.readBy {
		h.failRoster(now)
	}
	if !h.needed() {
		return
	}
	if h.page == 0 && now >= h.refreshAt {
		h.loadRoster()
	}
	if !h.ready || h.lookup != nil || now < h.scanAt || now-h.verifiedAt > 720 {
		return
	}
	ids := h.due(now)
	if len(ids) == 0 {
		return
	}
	check, cancel := context.WithCancel(h.ctx)
	done := make(chan map[string]followRoom, 1)
	h.lookup, h.cancel = done, cancel
	go func() { defer cancel(); done <- lookupFollowRooms(check, ids) }()
}

func (h *followHub) due(now int64) []string {
	var ids []string
	// Check enrolled creators first. Browsing a large list must not delay
	// their detection, and hiding the page stops scans of unrelated creators.
	for _, watching := range []bool{true, false} {
		if !watching && !h.visible {
			break
		}
		first := len(ids)
		for _, id := range h.order {
			r := h.book.rule(h.owner, id)
			if (r.Plan != "") == watching && h.next[id] <= now {
				ids = append(ids, id)
			}
		}
		if len(ids) >= followBatchSize {
			slices.SortStableFunc(ids[first:], func(a, b string) int { return cmp.Compare(h.next[a], h.next[b]) })
			return ids[:followBatchSize]
		}
	}
	return ids
}

func (h *followHub) observe(rooms map[string]followRoom, now int64) {
	h.close()
	if !h.ready || h.stopping {
		return
	}
	var changed, launch []string
	h.scanAt = now + 1
	dirty := false
	for mid, s := range rooms {
		if h.people[mid].Mid == "" {
			continue
		}
		prior := h.book.rule(h.owner, mid)
		r, start := prior.observe(s)
		if s.State != "online" && s.State != "offline" && s.State != "absent" {
			// Keep the active task addressable even when its public status fails.
			// key() still requires a new, positively identified online session.
			prev := h.rooms[mid]
			s.Room, s.Start, s.Title, s.Cover = prev.Room, prev.Start, prev.Title, prev.Cover
		}
		h.rooms[mid] = s
		changed = append(changed, mid)
		h.next[mid] = now + 120
		if r.Plan != "" {
			h.next[mid] = now + 20
		}
		if s.State == "verify" {
			h.scanAt = now + 60
		}
		if r != prior {
			h.book.set(h.owner, mid, r)
			dirty = true
		}
		failed := h.failures[mid]
		if s.key() != "" && s.key() != failed.key || s.State == "offline" {
			delete(h.failures, mid)
		}
		if start && (failed.key != s.key() || now >= failed.retry) {
			launch = append(launch, mid)
		}
	}
	// Never start a single-use recording before the exact session is durable.
	if dirty {
		h.persist()
	}
	if h.diskError == "" {
		for _, mid := range launch {
			if !h.live.occupied(liveRoom{liveBili, h.rooms[mid].Room}) {
				h.start(mid, h.rooms[mid], h.failures[mid].options)
			}
		}
	}
	h.publish(changed, false, "", "")
}

func (h *followHub) start(mid string, room followRoom, overrides followOptions) string {
	if !h.ready || h.stopping || h.diskError != "" || h.people[mid].Mid == "" || room.key() == "" {
		return "直播状态已变化，请刷新。"
	}
	r := h.book.rule(h.owner, mid)
	settings := overrides.withDefaults(r.effective(h.book.Settings, h.root))
	return h.live.startFollow(h.ctx, h.paths, h.owner, h.people[mid], room, settings, h.send)
}

func (h *followHub) stopped(id string) {
	job, ok := h.live.jobs[id]
	if !ok || job.room.platform != liveBili {
		return
	}
	key := job.room.id + "@" + job.session
	owner, mid := job.owner, job.mid
	if owner == "" {
		owner = h.owner
		for id, s := range h.rooms {
			if s.lastSession() == key {
				mid = id
				break
			}
		}
	}
	if mid == "" || owner == "" {
		return
	}
	r := h.book.rule(owner, mid)
	r.Stopped = key
	h.book.set(owner, mid, r)
	h.persist()
	if owner == h.owner {
		h.publish([]string{mid}, false, "", "")
	}
}

func (h *followHub) finished(v view) {
	if v.Phase != "done" && v.Phase != "failed" {
		return
	}
	j, ok := h.live.jobs[v.ID]
	if !ok || j.mid == "" || h.stopping {
		return
	}
	key := j.room.id + "@" + j.session
	// An explicit restriction or no matching grade is final for this
	// broadcast. A transient network failure may retry the same session.
	skip := v.LiveState == "quality" || v.LiveState == "denied" || v.LiveState == "unsupported" || v.LiveState == "verify"
	if v.LiveState == "offline" || v.LiveState == "changed" || v.LiveState == "quality" {
		r := h.book.rule(j.owner, j.mid)
		if r.Bound == key {
			r = r.withoutPlan()
		}
		r.Stopped = key
		h.book.set(j.owner, j.mid, r)
		h.persist()
	} else if skip {
		h.stopped(v.ID)
	}
	if j.owner != h.owner {
		return
	}
	if v.Phase == "failed" && (skip || h.book.rule(h.owner, j.mid).Stopped != key) {
		h.failures[j.mid] = followFailure{key: key, reason: v.Message, retry: time.Now().Unix() + 120, options: j.settings}
	}
	h.next[j.mid] = 0
	h.publish([]string{j.mid}, false, "", "")
}

func (h *followHub) handle(req request) {
	if req.Action == "followExit" {
		h.stopping = true
		h.cancelReview()
		h.close()
		h.book.Run = ""
		if h.book.clearBookings() {
			h.persist()
		}
		return
	}
	if req.Action == "followAccount" {
		// Only the native window sends this message. Validate the lifetime
		// before loading any roster, even when launching while signed out.
		if !h.initialized {
			h.initialized = true
			run := req.FollowRun
			if !followRunID.MatchString(run) {
				run = ""
			}
			migrate := h.book.Version < 3
			clear := h.book.Version == 1 || run == "" || run != h.book.Run
			h.book.Version, h.book.Run = 3, run
			if clear && h.book.clearBookings() || migrate {
				h.persist()
			}
		}
		if h.owner != req.ID {
			h.switchOwner(req.ID)
		}
		return
	}
	if req.ID != h.owner || h.owner == "" || h.stopping {
		if req.Action == "followStart" {
			h.rejectStart(req, "请重新确认登录状态。")
		}
		return
	}
	now := time.Now().Unix()
	switch req.Action {
	case "followPage":
		h.receivePage(req, now)
	case "followView":
		h.visible = req.Mode != "close"
		if !h.visible {
			h.cancelReview()
			if !h.needed() {
				h.close()
				if h.page != 0 {
					h.pending, h.nextOrder, h.page = nil, nil, 0
				}
			}
			return
		}
		if !h.ready || req.Mode == "refresh" || now-h.verifiedAt > 120 {
			h.loadRoster()
		}
		h.publish(h.order, true, "", "")
	case "followEdit":
		if !h.visible {
			return
		}
		msg := h.edit(req)
		h.publish([]string{req.Record}, false, req.Mode, msg)
	case "followStart":
		h.submit(req)
	}
}

func (h *followHub) edit(req request) string {
	if h.diskError != "" {
		return h.diskError
	}
	mid := req.Record
	if mid != "" && h.people[mid].Mid == "" || mid == "" && req.Mode != "save" {
		return "关注列表已变化，请刷新。"
	}
	prev := h.book.rule(h.owner, mid)
	settings := h.book.Settings
	r := prev
	switch req.Mode {
	case "star":
		r.Star = req.Confirmed
	case "once":
		if r.Plan != "" || !slices.Contains([]string{"offline", "absent"}, h.rooms[mid].State) {
			return "请在主播未开播时预约。"
		}
		r.Plan = "once"
	case "cancel":
		if r.Plan != "once" {
			return "预约状态已变化。"
		}
		r = r.withoutPlan()
	case "save":
		e := req.FollowEdit
		if e == nil || e.Ticket > 0 && h.draftMid != mid {
			return "请选择有效的录制设置。"
		}
		prior := r.followOptions
		if mid == "" {
			prior = settings.followOptions
		}
		options, ok := e.options(prior, h.draft, mid == "")
		if !ok {
			return "录制设置无效，请检查画质、时长或保存位置。"
		}
		if mid == "" {
			value := followSettings{followOptions: options, Priority: e.Priority, NeverRemind: e.NeverRemind}
			if !value.valid() {
				return "请检查录制画质和分段设置。"
			}
			h.book.Settings = value
		} else {
			r.followOptions = options
			if e.Always {
				r = r.withoutPlan()
				r.Plan = "always"
			} else if r.Plan == "always" {
				r = r.withoutPlan()
			}
		}
		h.draft.folder = ""
	default:
		return "无效的录制操作。"
	}
	if mid != "" {
		h.book.set(h.owner, mid, r)
	}
	if !h.persist() {
		h.book.Settings = settings
		if mid != "" {
			h.book.set(h.owner, mid, prev)
		}
		return h.diskError
	}
	if mid != "" && req.Mode != "star" {
		// Enabling a rule must use a fresh sample, not a stale card.
		if r.Plan != "" && prev.Plan != r.Plan {
			h.close()
		}
		h.next[mid] = 0
		delete(h.failures, mid)
	}
	return ""
}
