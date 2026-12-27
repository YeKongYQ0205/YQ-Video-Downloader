package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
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
	retryDouyin  *douyinQuery
	searchID     string
	revision     string
	ordinals     []int
	picks        *searchPicks
	searchSource string
	restored     bool
	id           string
	phase        string
	quality      string
	warning      string
	attempt      int
	completed    int
	total        int
	rows         []candidate
	groups       []inspection
	updates      <-chan inspectionUpdate
	cancel       context.CancelFunc
	fromSpace    bool
	buffered     int
	reopen       *historyEntry
	reuseSpec    bool

	pickedFolder  string
	recentFolders []string
}

func (c *videoCatalog) stop() {
	if c.cancel != nil {
		c.cancel()
	}
	c.cancel, c.updates, c.attempt = nil, nil, 0
}

func (c *videoCatalog) close() {
	c.stop()
	*c = videoCatalog{}
}

func (c *videoCatalog) dismiss(send func(view)) {
	c.phase = "closed"
	send(c.snapshot())
	c.close()
}

func (c *videoCatalog) snapshot(items ...itemView) view {
	return view{Status: "catalog", ID: c.id, Phase: c.phase, Attempt: c.attempt, Completed: c.completed, Total: c.total,
		SearchID: c.searchID, SearchSource: c.searchSource, Restored: c.restored, SelectionSaved: c.picks != nil,
		Quality: c.quality, Warning: c.warning, RetryDouyin: c.retryDouyin, Items: items}
}

type probeBudgetKey struct{}

// The foreground catalog and a queued search can be active together. Reserve
// a slot only for a running probe, never for a job waiting in the FIFO.
func inspectTargets(ctx context.Context, p locations, id string, targets []inspectionTarget, concurrency int, flat bool, quality string, accept func(inspectionUpdate)) {
	pool, _ := ctx.Value(probeBudgetKey{}).(*transferSlots)
	probe := func(ctx context.Context, target videoTarget) inspection {
		if pool != nil {
			slot := pool.reserve(id)
			defer slot.release()
			select {
			case <-ctx.Done():
				return inspection{}
			case <-slot.ready:
			}
		}
		if ctx.Err() != nil {
			return inspection{}
		}
		return inspect(ctx, p, target, flat, quality)
	}
	if !flat {
		resolveTargets(ctx, targets, concurrency, probe, accept)
		return
	}
	runProbes(ctx, len(targets), concurrency, func(i int) {
		job := targets[i]
		result := probe(ctx, job.target)
		if ctx.Err() == nil || result.partial {
			accept(inspectionUpdate{job.number, result})
		}
	})
}

func (c *videoCatalog) run(ctx context.Context, p locations, targets []inspectionTarget, concurrency int) {
	ctx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.completed, c.total = 0, len(targets)
	updates := make(chan inspectionUpdate, maxConcurrency)
	c.updates = updates
	go inspectTargets(ctx, p, c.id, targets, concurrency, c.phase == "searching", c.quality, func(u inspectionUpdate) {
		select {
		case <-ctx.Done():
		case updates <- u:
		}
	})
}

type searchInput struct {
	source      string
	urls        []string
	concurrency int
	reopen      *historyEntry
	reuseSpec   bool
}

func replayInput(e historyEntry, concurrency int, reuse bool) searchInput {
	target := e.Details.Page
	// The old page number may identify different content. Match by CID.
	if id := biliTarget(target); biliBV.MatchString(id) {
		target = biliHome + "video/" + id
	}
	return searchInput{source: "history", urls: []string{target}, concurrency: concurrency, reopen: &e, reuseSpec: reuse}
}

// Freeze the validated targets at submission, including the concrete history
// record. No later navigation or draft edit can change a waiting job.
func prepareSearch(p locations, req request) (searchInput, string) {
	s := searchInput{source: "home", urls: req.URLs, concurrency: req.Concurrency}
	if !validOptions(req.Concurrency, req.Quality) {
		return s, "请检查并发数和画质设置。"
	}
	switch {
	case req.Record != "":
		if req.FromBasket || req.FromSpace {
			return s, "请选择一条有效的历史记录。"
		}
		e, err := p.history().find(req.Record)
		if err != nil {
			return s, err.Error()
		}
		if e.Details.Page == "" {
			return s, errNoPage.Error()
		}
		s = replayInput(e, req.Concurrency, req.ReuseSpec)
	case req.FromBasket:
		if req.FromSpace || !validQueue(req.URLs) || slices.ContainsFunc(req.URLs, func(raw string) bool {
			kind, id := douyinTarget(raw)
			return kind != "video" && kind != "note" || dyPageURL(kind, id) != raw
		}) {
			return s, "请在暂存篮中重新选择作品，每批最多 1000 部。"
		}
		s.source, s.concurrency = "basket", min(req.Concurrency, 2)
	case req.FromSpace:
		if !validSpaceLinks(req.URLs) {
			return s, "请返回个人空间重新选择作品，每批最多 1000 个。"
		}
		s.source, s.concurrency = "space", min(req.Concurrency, 2)
	case !validLinks(req.URLs):
		return s, "请使用 1–50 个有效链接，并检查并发数。"
	}
	return s, ""
}

func (c *videoCatalog) beginSearch(id string, s searchInput) []inspectionTarget {
	*c = videoCatalog{id: id, phase: "searching", total: len(s.urls), groups: make([]inspection, len(s.urls)),
		fromSpace: s.source == "space" || s.source == "basket", reopen: s.reopen, reuseSpec: s.reuseSpec}
	targets := make([]inspectionTarget, len(s.urls))
	for i, raw := range s.urls {
		targets[i] = inspectionTarget{i, videoTarget{url: raw}}
	}
	return targets
}

func (c *videoCatalog) handle(ctx context.Context, p locations, req request, send func(view), notify func(string)) bool {
	var targets []inspectionTarget
	switch req.Action {
	case "search":
		if c.id != "" {
			notify("请先关闭当前检索结果。")
			return true
		}
		s, msg := prepareSearch(p, req)
		if msg != "" {
			notify(msg)
			return true
		}
		targets = c.beginSearch(newTask(nil).ID, s)
		req.Concurrency = s.concurrency
	case "resolve", "edit", "stopResolve":
		if c.id == "" || c.id != req.ID {
			notify("检索结果已过期，请重新检索。")
			return true
		}
		if req.Action == "edit" {
			c.dismiss(send)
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
		c.phase, c.quality, c.attempt = "resolving", req.Quality, 1
		targets = make([]inspectionTarget, 0, len(picked))
		for i := range c.rows {
			if _, ok := picked[i+1]; !ok {
				continue
			}
			targets = append(targets, inspectionTarget{i, c.rows[i].target})
			item := &c.rows[i].item
			item.Status, item.Message, item.BiliAccess = "pending", "", ""
			item.Attempt = 0
			item.Size, item.Height, item.Estimated = 0, 0, false
			item.Options, item.Preferred, item.AudioTracks = nil, 0, nil
			item.OriginalFormat, item.OriginalAudio, item.PickChanged = 0, 0, false
			item.direct, item.Codec = false, ""
		}
	default:
		return false
	}
	c.run(ctx, p, targets, req.Concurrency)
	send(c.snapshot())
	return true
}

func (c *videoCatalog) collect(update inspectionUpdate) {
	c.groups[update.number] = update.result
	if c.fromSpace {
		c.buffered += len(update.result.rows)
		if c.buffered > 2*maxExpandedLinks {
			c.trimSpaceRows()
		}
	}
}

func (c *videoCatalog) finishSearch() (*collectionView, bool) {
	collection := sharedCollection(c.groups)
	needDouyin := slices.ContainsFunc(c.groups, func(g inspection) bool { return g.warning == dyPermission })
	c.combine()
	return collection, needDouyin
}

func (c *videoCatalog) publishResults(collection *collectionView, needDouyin bool, send func(view)) {
	// Stream bounded chunks even if every result has a long thumbnail URL.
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
	v.Collection, v.NeedDouyin = collection, needDouyin
	send(v)
}

func (c *videoCatalog) receive(update inspectionUpdate, send func(view)) {
	if update.number == startRetryRound {
		c.attempt++
		send(c.snapshot())
		return
	}
	c.completed++
	if c.phase == "searching" {
		c.collect(update)
		if c.completed < c.total {
			send(c.snapshot())
			return
		}
		c.stop()
		collection, needDouyin := c.finishSearch()
		c.publishResults(collection, needDouyin, send)
		return
	}
	// A resolution always updates the row that was inspected. Reordering
	// by completion time would move selections to unrelated videos.
	row := &c.rows[update.number]
	result := update.result
	if c.restored {
		result = verifySearchResolution(*row, result)
	}
	if len(result.rows) != 1 || result.warning != "" {
		row.item.Status, row.item.Message = "error", cmp.Or(result.warning, resolveWarning)
	} else {
		next := result.rows[0].item
		next.Link = row.item.Link
		next.Preselected = row.item.Preselected
		next.work = row.item.work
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
		if c.reuseSpec && c.reopen != nil && c.reopen.Key == row.target.historyKey() {
			c.reopen.restoreVariant(&row.item)
		}
		c.applyPicks(&row.item)
	}
	if c.attempt > 1 {
		row.item.Attempt = c.attempt
	}
	if c.completed == c.total {
		c.stop()
		c.phase = "resolved"
	}
	send(c.snapshot(row.item))
}

// A watch history may expand a whole season for each episode. Keep only
// the first unique rows in input order plus explicitly requested episodes.
// The latter are reserved even when an earlier request completes late.
func (c *videoCatalog) trimSpaceRows() {
	explicit := make(map[videoTarget]bool)
	for _, group := range c.groups {
		if group.preselect.url != "" {
			explicit[group.preselect.identity()] = true
		}
	}
	seen := make(map[videoTarget]bool)
	for i, group := range c.groups {
		keep := group.rows[:0]
		for _, row := range group.rows {
			key := row.target.identity()
			if seen[key] {
				continue
			}
			if len(seen) >= maxExpandedLinks && !explicit[key] {
				c.warning = limitWarning
				continue
			}
			seen[key] = true
			keep = append(keep, row)
		}
		if len(keep) < len(group.rows) {
			c.groups[i].rows = slices.Clone(keep)
		}
	}
	c.buffered = len(seen)
}

func (c *videoCatalog) combine() {
	// Gather explicit targets before deduplication. A season may arrive
	// before one of its episode links. Reserve space even at the list limit.
	requested := make(map[videoTarget]bool)
	whole := make(map[string]bool)
	for _, group := range c.groups {
		if group.preselect.url != "" {
			requested[group.preselect.identity()] = true
		} else if c.fromSpace && group.collection != nil {
			whole[group.collection.key] = true
		}
	}
	if c.reopen != nil {
		clear(requested)
		for _, group := range c.groups {
			for _, row := range group.rows {
				v := row.target
				if c.reopen.Key == v.historyKey() {
					requested[v.identity()] = true
				}
			}
		}
		if c.reopen.Key == "" {
			c.warning = "原下载历史已删除，已按队列中的公开链接重新检索。请核对后选择分集和规格。"
		} else if len(requested) == 0 {
			c.warning = "原分集未在当前列表中找到，未自动勾选。请核对后选择。"
		}
	}
	seen := make(map[videoTarget]int)
	failed := 0
	for i, group := range c.groups {
		if group.warning != "" {
			failed++
			if c.warning == "" {
				c.warning = group.warning
				c.retryDouyin = group.retryDouyin
				if len(c.groups) > 1 {
					c.warning = fmt.Sprintf("第 %d 个链接：%s", i+1, c.warning)
				}
			}
		}
		for _, row := range group.rows {
			key := row.target.identity()
			if at, ok := seen[key]; ok {
				// A stale Douyin share resolves to its owner's room. Keep its
				// position, but only a separate online result can enable recording.
				prev := &c.rows[at].item
				if prev.Source == liveDouyin && prev.LiveState == "changed" && row.item.Source == liveDouyin &&
					row.item.LiveState == "online" && row.item.LiveID == prev.LiveID {
					row.item.Link, row.item.Preselected = prev.Link, prev.Preselected
					c.rows[at] = row
				}
				continue
			}
			// A work selected by its cover includes all parts. History can
			// instead point to one episode, unless its season was also picked.
			row.item.Preselected = requested[key] || c.fromSpace && (group.preselect.url == "" ||
				group.collection != nil && whole[group.collection.key])
			if row.item.Preselected {
				delete(requested, key)
			}
			if len(c.rows)+len(requested) >= maxExpandedLinks {
				c.warning = limitWarning
				continue
			}
			seen[key] = len(c.rows)
			row.item.Link = len(c.rows) + 1
			c.rows = append(c.rows, row)
		}
	}
	if failed > 1 && c.warning != limitWarning {
		c.warning = fmt.Sprintf("%d 个链接检索不完整。%s", failed, c.warning)
	}
	if c.warning == limitWarning {
		c.retryDouyin = nil
	}
	c.groups = nil
}

func (item *itemView) selectable(mode string) bool {
	return item.Status != "preview" && item.Status != "protected" && item.Status != "live" &&
		!(mode == "audio" && item.ImageCount > 0)
}

// nil means unselected. Automatic choices share a single empty option.
// Catalog formats are read-only. A custom audio mix gets its own value.
func (c *videoCatalog) selectedFormats(req request) map[int]*formatOption {
	if len(req.Selected) == 0 || len(req.Selected) > len(c.rows) {
		return nil
	}
	picked := make(map[int]*formatOption, len(req.Selected))
	automatic := &formatOption{}
	for _, n := range req.Selected {
		if n < 1 || n > len(c.rows) || picked[n] != nil {
			return nil
		}
		mode := req.Mode
		if c.rows[n-1].item.ImageCount > 0 && req.SaveImages != nil {
			mode = "" // Gallery or gallery attachments. Never select its audio.
		}
		if !c.rows[n-1].item.selectable(mode) {
			return nil
		}
		picked[n] = automatic
	}
	for n, opt := range req.Formats {
		if picked[n] == nil || c.rows[n-1].item.ImageCount > 0 || opt < 1 || opt > len(c.rows[n-1].item.Options) {
			return nil
		}
		f := &c.rows[n-1].item.Options[opt-1]
		if !validFormat(f.selector) {
			return nil
		}
		picked[n] = f
	}
	for n, index := range req.AudioTracks {
		f := picked[n]
		if f == nil || req.Mode == "extras" {
			return nil
		}
		item := &c.rows[n-1].item
		if item.ImageCount > 0 || item.Status != "resolved" || index < 1 || index > len(item.AudioTracks) {
			return nil
		}
		track := item.AudioTracks[index-1]
		if !formatToken.MatchString(track.selector) {
			return nil
		}
		if req.Mode == "audio" {
			audio := track.standalone()
			picked[n] = &audio
		} else if f.Video == nil {
			return nil
		} else if index != 1 {
			// 默认组合已经包含最高音质，也可能有来源提供的精确总大小。
			mix := combineAudio(*f, track)
			picked[n] = &mix
		}
	}
	return picked
}

func (c *videoCatalog) selection(req request) (task, bool) {
	return c.selectionWithSkips(req, nil)
}

func (c *videoCatalog) selectionWithSkips(req request, skipParts map[int]string) (task, bool) {
	if c.cancel != nil || c.id == "" || c.id != req.ID {
		return task{}, false
	}
	if !req.MediaOptions.valid(req.Mode) || !validOutputOptions(req.Mode, req.Codec, req.Cover || req.Caption || len(req.Danmaku) > 0 || req.images(req.Mode), req.Subtitles) || req.Mode != "" && len(req.Formats) > 0 {
		return task{}, false
	}
	// 旧请求不带开关，沿用原命名。跳过重复项后以真正下载的数量判断是否为批量。
	batch := len(req.Selected) > 1
	unnumbered := batch && req.AutoNumber != nil && !*req.AutoNumber
	galleryExtras := !req.images(req.Mode) && slices.ContainsFunc(req.Selected, func(n int) bool {
		return n > 0 && n <= len(c.rows) && c.rows[n-1].item.ImageCount > 0
	})
	if req.Naming == "" && (unnumbered || req.Mode == "extras" || galleryExtras) {
		// 走本机命名和重名保护，避免下载器为多项强加前缀或接管同名文件。
		req.Naming = "{标题}"
		if batch && !unnumbered {
			req.Naming = "{序号} - {标题}"
		}
	}
	picked := c.selectedFormats(req)
	if picked == nil || !validNaming(req.Naming) {
		return task{}, false
	}
	// 按目录顺序写到同一组下标。未手选的格式保留空槽，兼容旧任务。
	n := len(picked)
	t := newTask(make([]string, n))
	t.Expanded, t.Selection = true, make([]int, n)
	t.Details, t.Estimates = make([]mediaDetails, n), make([]sizeEstimate, n)
	t.Mode, t.Codec, t.Naming = req.Mode, req.Codec, req.Naming
	t.MediaOptions, t.OutputVersion = req.MediaOptions, 1
	t.Danmaku = slices.Clone(req.Danmaku)
	if t.ExtraAudio {
		t.AudioBytes = make([]int64, n)
	}
	t.Cover, t.Caption, t.Subtitles = req.Cover, req.Caption, slices.Clone(req.Subtitles)
	if t.Naming != "" {
		t.Names = make([]nameFields, n)
	}
	if len(req.Formats) > 0 || len(req.AudioTracks) > 0 {
		t.FormatIDs, t.Specs = make([]string, n), make([]trackSpec, n)
		if t.ExtraAudio {
			t.AudioSpecs = make([]trackSpec, n)
		}
	}
	if len(skipParts) > 0 {
		t.SkipParts = make([]string, n)
	}
	j := 0
	for i := range c.rows {
		selected := picked[i+1]
		if selected == nil {
			continue
		}
		row := &c.rows[i]
		if c.restored && row.item.Status != "resolved" {
			return task{}, false
		}
		t.URLs[j], t.Selection[j], t.Details[j] = row.target.url, row.target.index, row.details(*selected)
		t.Details[j].Origin = row.origin()
		choice := req.Formats[i+1]
		if choice == 0 {
			if req.Codec != "" {
				choice = codecPreference(row.item.Options, req.Quality, req.Codec)
			}
		} else if code := codecLabel(selected.Codec); code != "" {
			if t.ChosenCodecs == nil {
				t.ChosenCodecs = make([]string, n)
			}
			t.ChosenCodecs[j] = code
		}
		if t.FormatIDs != nil {
			t.FormatIDs[j], t.Specs[j] = selected.selector, selected.trackSpec()
			if id := t.audioID(j); t.ExtraAudio && id != "" {
				audio := formatOption{selector: id, AudioCodec: selected.AudioCodec, AudioRate: selected.AudioRate, Language: selected.Language}
				t.AudioSpecs[j] = audio.trackSpec()
			}
		}
		if t.SkipParts != nil {
			t.SkipParts[j] = skipParts[i+1]
		}
		itemTask := t.forItem(j)
		if itemTask.Mode == "audio" && t.ExtraAudio {
			t.Estimates[j] = outputEstimate(row.item, 0, "audio")
			if selected.AudioSize > 0 {
				t.Estimates[j] = sizeEstimate{Bytes: selected.AudioSize, Estimated: true, Merge: true}
			}
		} else if req.AudioTracks[i+1] > 0 {
			t.Estimates[j] = sizeEstimate{Bytes: selected.Size, Estimated: selected.Estimated || req.Mode == "audio", Merge: true}
		} else {
			t.Estimates[j] = outputEstimate(row.item, choice, itemTask.Mode)
		}
		itemTask.updateEstimate(j, row.item.Duration, selected.AudioSize)
		if row.item.direct && row.item.Status == "resolved" && row.item.Size > 0 && !row.item.Estimated && row.item.ImageCount == 0 && row.target.index == 0 && itemTask.Mode == "" && !itemTask.ExtraAudio && choice == 0 && len(row.item.Options) == 0 {
			if len(t.Direct) == 0 {
				t.Direct = make([]bool, n)
			}
			t.Direct[j] = true
		}
		if t.Names != nil {
			t.Names[j] = row.nameFields(i+1, choice, *selected)
		}
		if row.target.cid != 0 {
			if t.CIDs == nil {
				t.CIDs = make([]int64, n)
			}
			t.CIDs[j] = row.target.cid
		}
		j++
	}
	t.PrefixNumber = batch && req.AutoNumber != nil && *req.AutoNumber && t.Naming != "" && !strings.Contains(t.Naming, "{序号}")
	t.disambiguate()
	return t, validQueue(t.URLs) && t.validSelection()
}

// 可选字段允许整列省略。存在时必须与它所描述的那一列逐项对应。
func alignedColumns(count int, lengths ...int) bool {
	for _, n := range lengths {
		if n != 0 && n != count {
			return false
		}
	}
	return true
}

func (t task) validSelection() bool {
	// 旧版整批任务没有逐项选择，也就不能有逐项画质、大小估计或 CID。
	if !alignedColumns(len(t.URLs), len(t.Details), len(t.Recorded), len(t.Selection)) ||
		!alignedColumns(len(t.Selection), len(t.FormatIDs), len(t.Estimates), len(t.CIDs), len(t.Direct)) ||
		!alignedColumns(len(t.FormatIDs), len(t.Specs), len(t.AudioSpecs)) || !alignedColumns(len(t.Selection), len(t.SkipParts), len(t.AudioBytes)) || len(t.Selection) != 0 && !t.Expanded ||
		!t.validNames() || !t.validOutputOptions() {
		return false
	}
	for i, item := range t.Details {
		// 同一目标无需计算两遍摘要。分 P 调序、别名或分享参数不同时仍按原身份核对。
		v := item.target()
		if _, ok := item.checkedPage(); !ok || v.url != "" && v != t.target(i) && v.historyKey() != t.historyKey(i) {
			return false
		}
	}
	for i, spec := range t.Specs {
		if !spec.valid(t.FormatIDs[i]) {
			return false
		}
	}
	for i, spec := range t.AudioSpecs {
		if !t.ExtraAudio || spec.Height != 0 || !spec.valid(t.audioID(i)) {
			return false
		}
	}
	for i, part := range t.SkipParts {
		if !t.ExtraAudio || part != "" && (part != "video" && part != "audio" || t.details(i).ImageCount > 0) {
			return false
		}
	}
	for i, n := range t.AudioBytes {
		if !t.ExtraAudio || n < 0 || n > 18e15 || n > 0 && (!t.forItem(i).ExtraAudio || i >= len(t.Estimates) || n > t.Estimates[i].Bytes) {
			return false
		}
	}
	for i, cid := range t.CIDs {
		if cid != 0 && (cid < 1 || cid > maxBiliCID || t.Selection[i] != 0 || !biliBV.MatchString(biliTarget(t.URLs[i]))) {
			return false
		}
	}
	return !slices.ContainsFunc(t.Estimates, func(e sizeEstimate) bool { return e.Bytes < 0 || e.Bytes > 18e15 }) &&
		!slices.ContainsFunc(t.FormatIDs, func(id string) bool { return id != "" && !validFormat(id) }) &&
		!slices.ContainsFunc(t.Selection, func(i int) bool { return i < 0 || i > maxExpandedLinks })
}
