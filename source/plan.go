package main

import (
	"path/filepath"
	"slices"
)

// 预览和真正提交共用本机校验。链接、文件名与容量都由已验证的目录生成。
// 界面按检索编号和请求序号忽略过期预览。
type downloadPlan struct {
	spacePlan
	duplicateReport
	AllSkipped bool   `json:"allSkipped,omitempty"`
	Skipped    []int  `json:"skipped,omitempty"`
	Confirm    bool   `json:"confirm,omitempty"`
	Example    string `json:"example,omitempty"`
	Warning    string `json:"warning,omitempty"`
}

func (req request) reply(plan downloadPlan) view {
	return view{Status: "plan", ID: req.ID, Ticket: req.Ticket, Reply: req.Action, Plan: &plan}
}

func (req request) without(links []int) request {
	skip := make(map[int]bool, len(links))
	for _, n := range links {
		skip[n] = true
	}
	picked, formats, tracks := req.Selected, req.Formats, req.AudioTracks
	req.Selected = nil
	req.Formats = map[int]int{}
	req.AudioTracks = map[int]int{}
	for _, n := range picked {
		if skip[n] {
			continue
		}
		req.Selected = append(req.Selected, n)
		if option, ok := formats[n]; ok {
			req.Formats[n] = option
		}
		if track, ok := tracks[n]; ok {
			req.AudioTracks[n] = track
		}
	}
	return req
}

// 先核对历史快照，再接受逐项选择。未确认的不同规格或旧记录必须交回用户决定。
func (result *downloadPlan) decide(req request) []int {
	links := result.Duplicates
	if req.RepeatPolicy != "" && req.RepeatPolicy != "ask" && req.RepeatPolicy != "match" && req.RepeatPolicy != "copy" {
		result.Block = "请重新选择重复下载策略。"
		return nil
	}
	explicit := req.Repeat != "" || len(req.Duplicates) > 0 || len(req.Skip) > 0 || req.Revision != ""
	if len(links) == 0 {
		if explicit {
			result.Block = "已保存的文件发生变化，请重新确认下载。"
		}
		return nil
	}
	if explicit {
		if slices.Equal(links, req.Duplicates) && (req.Revision == result.Revision || req.Revision == "" && req.RepeatPolicy == "") {
			switch req.Repeat {
			case "again":
				if len(req.Skip) == 0 {
					return nil
				}
			case "skip":
				if len(req.Skip) == 0 {
					return links
				}
			case "partial":
				if req.Revision != "" && slices.IsSorted(req.Skip) && len(req.Skip) <= len(links) {
					for i, n := range req.Skip {
						if i > 0 && req.Skip[i-1] == n || !slices.Contains(links, n) {
							result.Confirm = true
							return nil
						}
					}
					return req.Skip
				}
			}
		}
		result.Confirm = true
		return nil
	}
	if req.RepeatPolicy == "copy" {
		return nil
	}
	if req.RepeatPolicy == "match" && len(result.Matches) == len(links) &&
		!slices.ContainsFunc(result.Matches, func(m duplicateMatch) bool { return m.Status != "same" }) {
		return links
	}
	result.Confirm = req.Action == "startSelected"
	return nil
}

// 预览本身没有写操作，提交时重新核对成品，不能信任旧窗口发来的跳过列表。
func (p locations) review(c *videoCatalog, req request, root string, h downloadHistory, active ...task) (task, downloadPlan) {
	var result downloadPlan
	root, ok := c.destination(req, root)
	if !ok {
		result.Block = "下载位置已失效，请重新选择文件夹。"
		return task{}, result
	}
	if !validNaming(req.Naming) {
		result.Block = namingHelp
		return task{}, result
	}
	t, ok := c.selection(req)
	if !ok || !validOptions(req.Concurrency, req.Quality) {
		result.Block = "请在当前检索结果中选择视频，并检查画质和并发数。"
		return task{}, result
	}
	report, err := h.checkDuplicates(t, req.Selected)
	if err != nil {
		result.Warning = historyWarning
	}
	result.duplicateReport = report
	result.Skipped = result.decide(req)
	if result.Block != "" {
		return task{}, result
	}
	if len(result.Skipped) > 0 {
		filtered := req.without(result.Skipped)
		if len(filtered.Selected) == 0 {
			result.AllSkipped = true
			if req.Action == "startSelected" {
				result.Block = "所选项目均已保存，本次已全部跳过。"
			}
			return task{}, result
		}
		if t, ok = c.selection(filtered); !ok {
			result.Block = "勾选已变化，请重新确认。"
			return task{}, result
		}
		t.skipped = result.Skipped
	}
	t.Root, t.Concurrency, t.Quality, t.Notify = root, req.Concurrency, req.Quality, req.Notify
	// 新任务的临时目录属于 batches。active 只承载旧版任务。
	planRoot := p
	planRoot.work = filepath.Join(p.stateRoot(), "batches", t.ID)
	result.spacePlan = planRoot.measureReserved(t, readSpace, active)
	if req.RecentFolder > 0 && result.OutputUnavailable {
		result.Block = "无法访问此位置，请检查设备连接或重新选择文件夹。"
	}
	result.TempFolder = filepath.Dir(planRoot.work)
	if t.Naming != "" {
		result.Example = t.stem(0, 0, "")
	}
	return t, result
}

// 仅保留最新的一份待执行预览。已提交任务的命名和保存位置只由提交时的复核决定。
type previewRequest struct {
	p       locations
	catalog videoCatalog
	req     request
	root    string
	active  []task
}
type previews struct {
	requests chan previewRequest
	done     chan view
	stop     chan struct{}
}

func newPreviews() *previews {
	q := &previews{make(chan previewRequest, 1), make(chan view, 1), make(chan struct{})}
	go func() {
		for {
			select {
			case <-q.stop:
				return
			case job := <-q.requests:
				_, plan := job.p.review(&job.catalog, job.req, job.root, job.p.history(), job.active...)
				select {
				case q.done <- job.req.reply(plan):
				case <-q.stop:
					return
				}
			}
		}
	}()
	return q
}
func (q *previews) submit(j previewRequest) {
	// 仅目录行会被后续解析替换，选项切片一经发布不再修改。
	j.catalog.rows = slices.Clone(j.catalog.rows)
	j.catalog.groups = nil
	select {
	case <-q.requests:
	default:
	}
	q.requests <- j
}
