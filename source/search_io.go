package main

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
)

type searchIO struct {
	req     request
	save    *searchSnapshot
	frontID string
}

type searchIOResult struct {
	searchIO
	reply  view
	record searchSnapshot
	keep   int
	err    error
}

func (op searchIO) mutatesRecords() bool {
	return op.req.Action == "searchLimit" || op.req.Action == "searchForget"
}

// The queue owns at most one pending result. Disk work is serialized off the
// command loop, so a slow save never blocks cancellation or browser replies.
func (q *searchQueue) submitIO(op searchIO) {
	// List requests carry tickets; only the newest page is displayed.
	// Do not move a read across a write, a save, or a catalog open.
	if n := len(q.pending); op.req.Action == "searchList" && n > 0 && q.pending[n-1].req.Action == "searchList" {
		old := q.pending[n-1].req
		q.pending[n-1] = op
		q.emit(searchReply(old, "superseded"))
		return
	}
	if q.ioDone != nil && op.save == nil && len(q.pending) >= 8 {
		q.reject(op.req, "检索记录正在读写，请稍后重试。")
		return
	}
	if op.mutatesRecords() {
		q.writes++
		q.emit(view{Phase: "writing"})
	}
	if q.ioDone != nil {
		q.pending = append(q.pending, op)
		return
	}
	q.startIO(op)
}

func (q *searchQueue) startIO(op searchIO) {
	done := make(chan searchIOResult, 1)
	q.ioDone = done
	go func() { done <- q.paths.searchIO(op) }()
}

func (q *searchQueue) finishIO(result searchIOResult, recent []string) {
	q.ioDone = nil
	if result.mutatesRecords() {
		q.writes--
	}
	if len(q.pending) > 0 {
		op := q.pending[0]
		q.pending[0] = searchIO{}
		q.pending = q.pending[1:]
		q.startIO(op)
	}
	if result.save != nil {
		j := q.jobs[0]
		if result.err != nil && !errors.Is(result.err, errSearchCleanup) {
			j.Phase, j.Message = "failed", errSearchSave.Error()
			q.terminal(j, "failed", j.Message)
			q.finishExit()
			return
		}
		msg := ""
		if result.err != nil {
			msg = errSearchCleanup.Error()
		}
		q.pruneFresh(result.keep - 1)
		q.complete(j, "saved", msg)
		return
	}

	req := result.req
	switch {
	case result.err != nil:
		q.reject(req, result.err.Error())
	case req.Action == "searchOpen":
		if result.frontID != q.front.id || q.frozen {
			q.reject(req, "检索页面已变化，请重新打开。")
		} else {
			q.open(req, result.record, nil, recent)
		}
	default:
		if req.Action == "searchForget" {
			q.fresh = slices.DeleteFunc(q.fresh, func(j *searchJob) bool { return j.ID == req.ID })
		}
		if req.Action == "searchLimit" && result.reply.Phase == "ok" {
			q.pruneFresh(result.reply.SearchLimit)
		}
		q.emit(result.reply)
	}
	q.finishExit()
}

func (p locations) searchIO(op searchIO) searchIOResult {
	r := searchIOResult{searchIO: op}
	if op.save != nil {
		r.keep, r.err = p.commitSearchRecord(*op.save)
		return r
	}
	req := op.req
	r.reply = searchReply(req, "ok")
	switch req.Action {
	case "searchOpen":
		r.record, r.err = p.loadSearchRecord(req.ID)
	case "searchForget":
		if !req.Confirmed {
			r.err = errors.New("请先确认删除这条检索记录。")
			break
		}
		r.err = p.deleteSearchRecord(req.ID)
	case "searchList", "searchLimit":
		r.err = p.searchPage(req, &r.reply)
		if r.err != nil && r.reply.SearchRows != nil {
			r.reply.Warning, r.err = r.err.Error(), nil
		}
	}
	return r
}

var errSearchReview = errors.New("检索记录已变化，请重新确认。")

// 确认、保存和分页共用本次扫描。等待用户确认时不持锁，收到确认后重新扫描。
func (p locations) searchPage(req request, v *view) error {
	v.SearchQueueView = &SearchQueueView{}
	changing := req.Action == "searchLimit"
	if changing && (req.Limit < 1 || req.Limit > maxSearchLimit) {
		return errors.New("请填写 1 到 200 之间的整数。")
	}
	searchAccess.Lock()
	defer searchAccess.Unlock()
	dir, err := p.searchDirectory(false)
	if err != nil {
		return err
	}
	limit, settingsErr := readSearchLimit(dir)
	if changing && settingsErr != nil {
		return settingsErr
	}
	all, warning := scanSearchRecords(dir)
	if changing && warning != nil && !errors.Is(warning, errSearchSkipped) {
		return warning
	}
	if changing && confirmSearchLimit(req, v, limit, all) {
		limit = req.Limit
		switch err := p.saveSearchLimit(limit, all); err {
		case nil:
			all = all[:min(limit, len(all))]
		case errSearchCleanup:
			// 清理中断时目录可能已变化，重新检查路径并列出实际保留的记录。
			v.Warning = err.Error()
			if _, err := p.searchDirectory(false); err != nil {
				return err
			}
			all, warning = scanSearchRecords(dir)
		default:
			return err
		}
	}
	v.SearchTotal, v.SearchLimit = len(all), limit
	v.SearchPage = max(1, min(req.Page, (len(all)+searchPageSize-1)/searchPageSize))
	start := (v.SearchPage - 1) * searchPageSize
	rows := make([]searchSummary, 0, searchPageSize)
	for _, entry := range all[start:min(start+searchPageSize, len(all))] {
		rows = append(rows, entry.summary)
	}
	v.SearchRows = &rows
	return cmp.Or(settingsErr, warning)
}

// 确认绑定到将移除的每条记录的编号和内容，数量相同也要重新核对。
func confirmSearchLimit(req request, v *view, old int, all []searchEntry) bool {
	if req.Limit >= old && req.Limit >= len(all) {
		return true
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d/%d/", req.Limit, old)
	for i := req.Limit; i < len(all); i++ {
		fmt.Fprintf(h, "%s/%s/", all[i].summary.ID, all[i].digest)
	}
	token := fmt.Sprintf("%x", h.Sum(nil))
	if req.Confirmed && req.Revision == token {
		return true
	}
	v.Phase, v.Revision = "confirm", token
	v.SearchRemove = max(0, len(all)-req.Limit)
	if req.Confirmed {
		v.Message = errSearchReview.Error()
	}
	return false
}
