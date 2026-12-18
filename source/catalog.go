package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
)

// A partial resolution's queue position can differ from its catalog row.
type inspectionTarget struct {
	number int
	target videoTarget
}

type inspectionUpdate struct {
	number int
	result inspection
}

// 作品资料只在检索结束时发送一次。内部标识用于合并多个指向同一作品的链接，
// 不以标题判断同名作品，也不把介绍、海报或标识写入下载任务。
type collectionView struct {
	key       string
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Intro     string `json:"intro,omitempty"`
}

func sharedCollection(groups []inspection) *collectionView {
	// 其他来源只在单个列表明确提供了统一的剧名和站点时才合并展示。
	if len(groups) == 1 && groups[0].collection == nil && len(groups[0].rows) > 1 {
		rows := groups[0].rows
		first := rows[0].item
		if first.Series != "" && first.Source != "" && !slices.ContainsFunc(rows[1:], func(r candidate) bool {
			return r.item.Series != first.Series || r.item.Source != first.Source
		}) {
			return &collectionView{Kind: "playlist", Title: first.Series}
		}
	}
	var common *collectionView
	for _, group := range groups {
		if len(group.rows) == 0 {
			continue
		}
		info := group.collection
		if info == nil || info.Title == "" || common != nil && (common.Kind != info.Kind || common.key != info.key) {
			return nil
		}
		if common == nil {
			common = info
		}
	}
	return common
}

// The catalog is scoped to this native port. Only session's command loop
// mutates it. Replacing the updates channel also isolates cancelled scans.
type videoCatalog struct {
	id        string
	phase     string
	quality   string
	warning   string
	completed int
	total     int
	rows      []candidate
	groups    []inspection
	updates   <-chan inspectionUpdate
	cancel    context.CancelFunc

	pickedFolder  string
	recentFolders []string
}

func (c *videoCatalog) stop() {
	if c.cancel != nil {
		c.cancel()
	}
	c.cancel, c.updates = nil, nil
}

func (c *videoCatalog) close() {
	c.stop()
	*c = videoCatalog{}
}

func (c *videoCatalog) snapshot(items ...itemView) view {
	return view{Status: "catalog", ID: c.id, Phase: c.phase, Completed: c.completed, Total: c.total,
		Quality: c.quality, Warning: c.warning, Items: items}
}

func (c *videoCatalog) run(ctx context.Context, p locations, targets []inspectionTarget, concurrency int) {
	ctx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.completed, c.total = 0, len(targets)
	updates := make(chan inspectionUpdate, maxConcurrency)
	c.updates = updates
	flat, quality := c.phase == "searching", c.quality
	if !flat {
		targetsOnly := make([]videoTarget, len(targets))
		for i, job := range targets {
			targetsOnly[i] = job.target
		}
		ctx = withBiliDetails(ctx, targetsOnly)
	}
	go runProbes(ctx, len(targets), concurrency, func(i int) {
		job := targets[i]
		result := inspect(ctx, p, job.target, flat, quality)
		select {
		case <-ctx.Done():
		case updates <- inspectionUpdate{job.number, result}:
		}
	})
}

func (c *videoCatalog) handle(ctx context.Context, p locations, req request, send func(view), notify func(string)) bool {
	var targets []inspectionTarget
	switch req.Action {
	case "search":
		if c.id != "" || !validLinks(req.URLs) || !validOptions(req.Concurrency, req.Quality) {
			notify("请使用 1–50 个有效链接，并检查并发数。")
			return true
		}
		c.id, c.phase = newTask(nil).ID, "searching"
		c.groups = make([]inspection, len(req.URLs))
		targets = make([]inspectionTarget, len(req.URLs))
		for i, raw := range req.URLs {
			targets[i] = inspectionTarget{i, videoTarget{url: raw}}
		}
	case "resolve", "edit", "stopResolve":
		if c.id == "" || c.id != req.ID {
			notify("检索结果已过期，请重新检索。")
			return true
		}
		if req.Action == "edit" {
			c.phase = "closed"
			send(c.snapshot())
			c.close()
			return true
		}
		if req.Action == "stopResolve" {
			if c.phase == "resolving" {
				c.stop()
				c.phase = "results"
			}
			send(c.snapshot())
			return true
		}
		if c.cancel != nil || len(c.rows) == 0 || !validOptions(req.Concurrency, req.Quality) {
			notify("请等待检索完成，并检查画质和并发数。")
			return true
		}
		picked := c.selectedFormats(req)
		if picked == nil {
			notify("请在当前检索结果中勾选要解析的视频。")
			return true
		}
		c.phase, c.quality = "resolving", req.Quality
		targets = make([]inspectionTarget, 0, len(picked))
		for i := range c.rows {
			if _, ok := picked[i+1]; !ok {
				continue
			}
			targets = append(targets, inspectionTarget{i, c.rows[i].target})
			item := &c.rows[i].item
			item.Status, item.Message, item.BiliAccess = "pending", "", ""
			item.Size, item.Height, item.Estimated = 0, 0, false
			item.Options, item.Preferred, item.AudioTracks = nil, 0, nil
			item.direct, item.Codec = false, ""
		}
	default:
		return false
	}
	c.run(ctx, p, targets, req.Concurrency)
	send(c.snapshot())
	return true
}

func (c *videoCatalog) receive(update inspectionUpdate, send func(view)) {
	c.completed++
	if c.phase == "searching" {
		c.groups[update.number] = update.result
		if c.completed < c.total {
			send(c.snapshot())
			return
		}
		c.stop()
		collection := sharedCollection(c.groups)
		c.combine()
		// Native Messaging has a per-message size limit. Stream bounded
		// chunks even if every result has a long thumbnail URL.
		for chunk := range slices.Chunk(c.rows, 24) {
			items := make([]itemView, len(chunk))
			for i, row := range chunk {
				items[i] = row.item
			}
			send(c.snapshot(items...))
		}
		c.phase = "results"
		c.completed, c.total = 0, len(c.rows)
		v := c.snapshot()
		v.Collection = collection
		send(v)
		return
	}
	// A resolution always updates the row that was inspected. Reordering
	// by completion time would move selections to unrelated videos.
	row := &c.rows[update.number]
	result := update.result
	if len(result.rows) != 1 || result.warning != "" {
		row.item.Status, row.item.Message = "error", cmp.Or(result.warning, resolveWarning)
	} else {
		next := result.rows[0].item
		next.Link = row.item.Link
		next.Series = cmp.Or(row.item.Series, next.Series)
		next.Episode = cmp.Or(row.item.Episode, next.Episode)
		next.Author = cmp.Or(next.Author, row.item.Author)
		next.Published = cmp.Or(next.Published, row.item.Published)
		next.Thumbnail = cmp.Or(next.Thumbnail, row.item.Thumbnail)
		next.Format = cmp.Or(next.Format, row.item.Format)
		if next.Duration == "" && next.Status != "preview" {
			next.Duration = row.item.Duration
			next.estimateSizes()
		}
		if next.Title == fallbackItem(row.target).Title && row.item.Title != "" {
			next.Title = row.item.Title
		}
		row.item = next
	}
	if c.completed == c.total {
		c.stop()
		c.phase = "resolved"
	}
	send(c.snapshot(row.item))
}

func (c *videoCatalog) combine() {
	// Gather explicit targets before deduplication. A season may arrive
	// before one of its episode links. Reserve space even at the list limit.
	requested := make(map[videoTarget]bool)
	for _, group := range c.groups {
		if group.preselect.url != "" {
			requested[group.preselect] = true
		}
	}
	seen := make(map[videoTarget]bool)
	failed := 0
	for i, group := range c.groups {
		if group.warning != "" {
			failed++
			if c.warning == "" {
				c.warning = group.warning
				if len(c.groups) > 1 {
					c.warning = fmt.Sprintf("第 %d 个链接：%s", i+1, c.warning)
				}
			}
		}
		for _, row := range group.rows {
			if seen[row.target] {
				continue
			}
			row.item.Preselected = requested[row.target]
			if row.item.Preselected {
				delete(requested, row.target)
			}
			if len(c.rows)+len(requested) >= maxExpandedLinks {
				c.warning = limitWarning
				continue
			}
			seen[row.target] = true
			row.item.Link = len(c.rows) + 1
			c.rows = append(c.rows, row)
		}
	}
	if failed > 1 && c.warning != limitWarning {
		c.warning = fmt.Sprintf("%d 个链接检索不完整。%s", failed, c.warning)
	}
	c.groups = nil
}

// Validate the entire selection before changing any row. Resolution and
// download use the same one-based links, with optional formats for downloads.
func (c *videoCatalog) selectedFormats(req request) map[int]formatOption {
	if len(req.Selected) == 0 || len(req.Selected) > len(c.rows) {
		return nil
	}
	picked := make(map[int]formatOption, len(req.Selected))
	for _, n := range req.Selected {
		if _, duplicate := picked[n]; duplicate || n < 1 || n > len(c.rows) {
			return nil
		}
		switch c.rows[n-1].item.Status {
		case "preview", "protected":
			return nil
		}
		picked[n] = formatOption{}
	}
	for n, opt := range req.Formats {
		if _, ok := picked[n]; !ok || opt < 1 || opt > len(c.rows[n-1].item.Options) {
			return nil
		}
		picked[n] = c.rows[n-1].item.Options[opt-1]
		if !validFormat(picked[n].selector) {
			return nil
		}
	}
	for n, index := range req.AudioTracks {
		if _, ok := picked[n]; !ok || req.Mode == "extras" {
			return nil
		}
		item := c.rows[n-1].item
		if item.Status != "resolved" || index < 1 || index > len(item.AudioTracks) {
			return nil
		}
		track := item.AudioTracks[index-1]
		if !formatToken.MatchString(track.selector) {
			return nil
		}
		if req.Mode == "audio" {
			picked[n] = track.standalone()
		} else if picked[n].Video == nil {
			return nil
		} else if index != 1 {
			// 默认组合已经包含最高音质，也可能有来源提供的精确总大小。
			picked[n] = combineAudio(picked[n], track)
		}
	}
	return picked
}

func (c *videoCatalog) selection(req request) (task, bool) {
	if c.cancel != nil || c.id == "" || c.id != req.ID {
		return task{}, false
	}
	if !validOutputOptions(req.Mode, req.Codec, req.Cover, req.Subtitles) || req.Mode != "" && len(req.Formats) > 0 {
		return task{}, false
	}
	if req.Mode == "extras" && req.Naming == "" {
		req.Naming = "{标题}"
		if len(req.Selected) > 1 {
			req.Naming = "{序号} - {标题}"
		}
	}
	picked := c.selectedFormats(req)
	if picked == nil {
		return task{}, false
	}
	var urls, selectors []string
	var indices []int
	var cids []int64
	var chosenCodecs []string
	var specs []trackSpec
	var estimates []sizeEstimate
	var names []nameFields
	if !validNaming(req.Naming) {
		return task{}, false
	}
	for i, row := range c.rows {
		if selected, ok := picked[i+1]; ok {
			urls = append(urls, row.target.url)
			indices = append(indices, row.target.index)
			choice := req.Formats[i+1]
			if choice > 0 {
				code := codecLabel(selected.Codec)
				if code != "" {
					if chosenCodecs == nil {
						chosenCodecs = make([]string, len(picked))
					}
					chosenCodecs[len(urls)-1] = code
				}
			} else if req.Codec != "" {
				choice = codecPreference(row.item.Options, req.Quality, req.Codec)
			}
			var estimate sizeEstimate
			if req.AudioTracks[i+1] > 0 {
				estimate = sizeEstimate{Bytes: selected.Size, Estimated: selected.Estimated || req.Mode == "audio", Merge: true}
			} else {
				estimate = outputEstimate(row.item, choice, req.Mode)
			}
			estimates = append(estimates, estimate)
			if req.Naming != "" {
				names = append(names, row.nameFields(i+1, choice, selected))
			}
			if row.target.cid != 0 {
				if cids == nil {
					cids = make([]int64, len(picked))
				}
				cids[len(urls)-1] = row.target.cid
			}
			// 只要本批次有手选格式，就为每一项保留对应槽位。未指定的项用空串表示自动选择。
			if len(req.Formats) > 0 || len(req.AudioTracks) > 0 {
				selectors = append(selectors, selected.selector)
				specs = append(specs, selected.trackSpec())
			}
		}
	}
	t := newTask(urls)
	t.Expanded, t.Selection, t.FormatIDs, t.CIDs = true, indices, selectors, cids
	t.Specs = specs
	t.Estimates = estimates
	t.Mode, t.Cover, t.Subtitles, t.Codec, t.ChosenCodecs = req.Mode, req.Cover, slices.Clone(req.Subtitles), req.Codec, chosenCodecs
	t.Naming, t.Names = req.Naming, names
	t.disambiguate()
	return t, validQueue(urls) && t.validSelection()
}

// validSelection 检查已展开任务的切片长度、格式标识和条目范围，同时接受旧版整批任务。
func (t task) validSelection() bool {
	if !t.validNames() || !t.validOutputOptions() {
		return false
	}
	if len(t.Specs) > 0 {
		if len(t.Specs) != len(t.URLs) || len(t.Specs) != len(t.FormatIDs) {
			return false
		}
		for i, spec := range t.Specs {
			if !spec.valid(t.FormatIDs[i]) {
				return false
			}
		}
	}
	if len(t.Estimates) > 0 && (len(t.Estimates) != len(t.URLs) || len(t.Selection) != len(t.URLs) ||
		slices.ContainsFunc(t.Estimates, func(e sizeEstimate) bool { return e.Bytes < 0 || e.Bytes > 18e15 })) {
		return false
	}
	if len(t.CIDs) != 0 {
		if len(t.CIDs) != len(t.URLs) || len(t.Selection) != len(t.URLs) {
			return false
		}
		for i, cid := range t.CIDs {
			if cid != 0 && (cid < 1 || cid > maxBiliCID || t.Selection[i] != 0 || !biliBV.MatchString(biliTarget(t.URLs[i]))) {
				return false
			}
		}
	}
	if len(t.Selection) == 0 {
		return len(t.FormatIDs) == 0 // 旧版整批任务不含逐项画质选择。
	}
	if !t.Expanded || len(t.Selection) != len(t.URLs) || (len(t.FormatIDs) > 0 && len(t.FormatIDs) != len(t.URLs)) {
		return false
	}
	return !slices.ContainsFunc(t.FormatIDs, func(id string) bool { return id != "" && !validFormat(id) }) &&
		!slices.ContainsFunc(t.Selection, func(i int) bool { return i < 0 || i > maxExpandedLinks })
}
