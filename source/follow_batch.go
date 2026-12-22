package main

import (
	"cmp"
	"context"
)

// A batch has its own native picker ticket, distinct from global ("") and
// per-creator (numeric) preferences. Renderer-supplied paths are never used.
const batchFolderSlot = "batch"

type followIssue struct {
	Mid     string `json:"mid"`
	Message string `json:"message"`
}

type followReview struct {
	req     request
	options followOptions
	cancel  context.CancelFunc
}

func (h *followHub) rejectStart(req request, reason string) {
	h.send(view{Status: "followBatch", ID: req.ID, Mode: req.Mode, Ticket: req.Ticket, Running: len(h.live.jobs), Message: reason})
}

func (h *followHub) submit(req request) {
	if !h.visible || !h.ready || h.diskError != "" || len(req.Records) < 1 || len(req.Records) > followBatchSize {
		h.rejectStart(req, cmp.Or(h.diskError, "请在当前列表中选择 1 至 50 位正在直播的主播。"))
		return
	}
	// Preserve the quick action on a single card.
	if req.Mode == "" && len(req.Records) == 1 {
		mid := req.Records[0]
		if reason := h.start(mid, h.rooms[mid], followOptions{}); reason != "" {
			h.rejectStart(req, reason)
			return
		}
		delete(h.failures, mid)
		h.send(view{Status: "followBatch", ID: h.owner, Running: len(h.live.jobs), Completed: 1})
		return
	}
	if req.Mode != "batch" || h.review != nil || len(req.FollowSessions) != len(req.Records) {
		h.rejectStart(req, "请选择需要录制的场次并确认设置。")
		return
	}
	var overrides followOptions
	if e := req.FollowEdit; e != nil {
		o, ok := e.options(followOptions{}, h.draft, false)
		if !ok || e.Ticket < 0 || e.Ticket > 0 && h.draftMid != batchFolderSlot {
			h.rejectStart(req, "请重新确认本次画质、分段时长和保存位置。")
			return
		}
		overrides = o
	}
	seen := make(map[string]bool, len(req.Records))
	var ids []string
	for _, mid := range req.Records {
		key := req.FollowSessions[mid]
		if seen[mid] || !followID.MatchString(mid) || !followKey.MatchString(key) {
			h.rejectStart(req, "选择的场次无效，请重新选择。")
			return
		}
		seen[mid] = true
		if h.people[mid].Mid != "" && h.rooms[mid].key() == key {
			ids = append(ids, mid)
		}
	}
	ctx, cancel := context.WithCancel(h.ctx)
	h.review = &followReview{req, overrides, cancel}
	if len(ids) == 0 {
		h.finishReview(nil)
		return
	}
	// A browsing poll may be up to two minutes old. Recheck all selected
	// rooms in one request, without blocking other jobs or their stop buttons.
	done := make(chan map[string]followRoom, 1)
	h.checked = done
	go func() { defer cancel(); done <- lookupFollowRooms(ctx, ids) }()
}

func (h *followHub) cancelReview() {
	if h.review == nil {
		return
	}
	h.review.cancel()
	h.rejectStart(h.review.req, "列表已关闭或账号已变化，本次录制未提交。")
	h.review, h.checked = nil, nil
}

func (h *followHub) finishReview(rooms map[string]followRoom) {
	review := h.review
	if review == nil {
		return
	}
	review.cancel()
	h.review, h.checked = nil, nil
	req := review.req
	if req.ID != h.owner || !h.visible || h.stopping || !h.ready || h.diskError != "" {
		h.rejectStart(req, cmp.Or(h.diskError, "关注列表已变化，请刷新后重试。"))
		return
	}
	result := view{Status: "followBatch", Mode: "batch", Ticket: req.Ticket, ID: req.ID, Total: len(req.Records)}
	for _, mid := range req.Records {
		current, fresh := h.rooms[mid], rooms[mid]
		expected := req.FollowSessions[mid]
		reason := ""
		switch {
		case h.people[mid].Mid == "":
			reason = "不在当前关注列表中"
		case current.State == "offline" || fresh.State == "offline" || fresh.State == "absent":
			reason = "已下播"
		case current.key() != expected || fresh.key() != "" && fresh.key() != expected:
			reason = "直播场次已变化"
		case fresh.key() == "":
			reason = liveSourceMessage(fresh.State)
		case h.live.occupied(liveRoom{liveBili, fresh.Room}):
			reason = "已在录制"
		default:
			fresh.Title = cmp.Or(fresh.Title, current.Title)
			fresh.Cover = cmp.Or(fresh.Cover, current.Cover)
			reason = h.start(mid, fresh, review.options)
		}
		if reason != "" {
			result.FollowFailures = append(result.FollowFailures, followIssue{mid, reason})
			h.next[mid] = 0
		} else {
			result.Completed++
			delete(h.failures, mid)
		}
	}
	if result.Completed > 0 && h.draftMid == batchFolderSlot {
		h.draft.folder = ""
	}
	result.Running = len(h.live.jobs)
	result.Failed = len(result.FollowFailures)
	h.send(result)
}
