package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// 每个并发测试独占工作目录和任务，避免相同编号的临时文件在用例之间互相影响。
func parallelFixture(t *testing.T) (locations, task) {
	base := t.TempDir()
	p := locations{root: filepath.Join(base, "Downloads"), work: filepath.Join(base, "DSH-Go", stateDirectory, "active"), bin: base}
	b := newTask([]string{"https://test.example/1", "https://test.example/2", "https://test.example/3", "https://test.example/4"})
	b.Concurrency, b.Expanded = 2, true
	return p, b
}

// 检查实际传入下载工具的路径、分片并发和画质参数，兼顾旧版串行任务的续传位置。
func TestDownloadArgs(t *testing.T) {
	p, b := parallelFixture(t)
	for _, q := range []string{"", "best", "720", "1080"} {
		b.Quality = q
		for i := range b.URLs {
			args := downloadArgs(p, b, i)
			prefix := fmt.Sprintf("%02d", i+1)
			if !slices.Contains(args, "temp:"+filepath.Join(p.parts(), prefix)) ||
				!slices.Contains(args, p.archive(i)) || !strings.HasPrefix(args[slices.Index(args, "-o")+1], prefix+" - ") ||
				args[slices.Index(args, "--concurrent-fragments")+1] != "3" {
				t.Fatal("paths or fragment limit", args)
			}
			if q == "720" || q == "1080" {
				if !slices.Contains(args, "bv*[height<=?"+q+"]+ba/b[height<=?"+q+"]") {
					t.Fatal("missing quality cap", args)
				}
			} else if slices.Contains(args, "-f") {
				t.Fatal("unexpected format override")
			}
		}
	}
	b.Concurrency = 0
	if parallelism(b) != 1 || !slices.Contains(downloadArgs(p, b, 0), "temp:"+p.parts()) {
		t.Fatal("legacy partial file location or serial mode changed")
	}
}

// 用不同顺序完成和中断各项，检查进度快照不会被随后写入修改，恢复时只启动尚未完成的项。
func TestParallelCheckpoint(t *testing.T) {
	p, b := parallelFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	release, second := make(chan struct{}), make(chan struct{})
	events := make(chan event)
	fetch := func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		v.Status, v.Speed = "downloading", int64(i+1)
		report(*v)
		// 让第 2 项一直运行到第 3 项失败，稳定覆盖失败卡片与两个活动项同时出现的情况。
		ready := release
		if i == 1 {
			ready = second
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ready:
		}
		if i == 2 {
			v.Message = "暂不支持此链接。"
			return errors.New("unsupported")
		}
		return fakeSave(p, b, i)
	}
	go runDownloads(ctx, p, b, events, fetch)
	var first []itemView
	sawFailure := false
	previous := 0
	for {
		ev := <-events
		v := ev.state
		failed := 0
		for _, item := range v.Items {
			if item.Status == "failed" {
				failed++
				if item.Link != 3 || item.Message == "" {
					t.Errorf("unexpected failed item: %+v", item)
				}
			}
		}
		if v.Completed < previous || v.Links != 4 || len(v.Items)-failed > b.Concurrency || failed != v.Failed || failed > 1 {
			t.Fatal("invalid progress", v)
		}
		if failed == 1 && !sawFailure {
			if v.Completed != 1 || len(v.Items) != 3 || v.Items[0].Link != 2 || v.Items[2].Link != 4 {
				t.Errorf("failed link did not give its slot to the fourth transfer: %+v", v.Items)
			}
			sawFailure = true
			close(second)
		}
		previous = v.Completed
		if ev.end != nil {
			if ev.ok || !sawFailure || v.Completed != 3 || v.Message == "" || len(v.Items) != 0 ||
				len(first) != 2 || first[0].Link != 1 || first[1].Link != 2 {
				t.Fatal("partial batch or mutable snapshot", v, first)
			}
			break
		}
		if first == nil && v.Speed == 3 {
			first = v.Items
			close(release)
		}
	}
	got, err := p.load()
	if err != nil || !slices.Equal(got.Finished, []bool{true, true, false, true}) || slices.Contains(b.Finished, true) {
		t.Fatal("checkpoint", got.Finished, err)
	}
	go runDownloads(ctx, p, got, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		if i != 2 {
			t.Errorf("repeated finished link %d", i)
		}
		return fakeSave(p, b, i)
	})
	for {
		ev := <-events
		if ev.end != nil {
			if !ev.ok || ev.state.Completed != 4 {
				t.Fatal("resume", ev.state)
			}
			break
		}
	}
}

// 取消后必须等待运行中的执行单元退出，等待期间不能再调度排队项，也不能提前报告清理完成。
func TestCancelWaitsForWorkers(t *testing.T) {
	p, b := parallelFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan event)
	exited := make(chan int, len(b.URLs))
	go runDownloads(ctx, p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		// Only a running transfer contributes to the aggregate speed.
		v.Status, v.Speed = "downloading", 1
		report(*v)
		<-ctx.Done()
		for range 8 {
			report(*v)
		}
		exited <- i
		return ctx.Err()
	})
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.state.Speed == 2 {
				cancel()
			}
			if ev.end != nil {
				if ev.ok || len(exited) != 2 || slices.Contains(ev.end.Finished, true) {
					t.Fatal("premature end or additional inputs launched")
				}
				return
			}
		case <-deadline:
			t.Fatal("cancellation blocked")
		}
	}
}

// 在测试目录模拟一次成功落盘，供调度测试观察哪些条目真正完成。
func fakeSave(p locations, b task, i int) error {
	path := filepath.Join(p.out(b), fmt.Sprintf("%02d - sample.mp4", i+1))
	if err := os.WriteFile(path, []byte("video"), 0600); err != nil {
		return err
	}
	if err := p.recordOutput(b, i, path); err != nil {
		return err
	}
	return os.WriteFile(p.archive(i), []byte("generic clip\n"), 0600)
}

// 暂停单项要及时让出并发名额，恢复时还要沿用该项已有的下载进度。
func TestPauseResumeOneInput(t *testing.T) {
	p, b := parallelFixture(t)
	controls := make(chan itemControl, 4)
	b.Concurrency, b.controls = 1, controls
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan event)
	releaseSecond := make(chan struct{})
	// 只给一个并发名额，让恢复项先等待补位的任务结束。
	// 名额再次空出时，它应排在两个尚未启动的输入之前。
	var starts []int
	go runDownloads(ctx, p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		starts = append(starts, i)
		switch {
		case len(starts) == 1:
			v.Status, v.Title, v.Format, v.Thumbnail, v.Duration = "downloading", "视频", "720p", "https://test.example/1.jpg", "02:13"
			v.Bytes, v.Size, v.Speed = 30, 100, 7
			report(*v)
			<-ctx.Done()
			return ctx.Err()
		case i == 1:
			select {
			case <-releaseSecond:
			case <-ctx.Done():
				return ctx.Err()
			}
		case i == 0:
			if v.Bytes != 30 || v.Title != "视频" {
				t.Error("resumed worker lost progress")
			}
		}
		return fakeSave(p, b, i)
	})
	stage := 0
	for {
		ev := <-events
		if ev.end != nil {
			if !ev.ok || stage != 3 || ev.state.Completed != 4 || !slices.Equal(starts, []int{0, 1, 0, 2, 3}) || slices.Contains(ev.end.Paused, true) {
				t.Fatal("unexpected resume order", stage, starts, ev.state)
			}
			break
		}
		item := ev.state.Items[0]
		switch {
		case stage == 0 && item.Status == "downloading":
			controls <- itemControl{Link: 1, Pause: true}
			stage++
		case stage == 1 && item.Status == "paused":
			if item.Bytes != 30 || item.Speed != 0 || item.Title != "视频" || item.Format != "720p" || item.Thumbnail == "" || item.Duration != "02:13" || ev.state.Link != 2 {
				t.Fatal("paused snapshot", ev.state)
			}
			got, err := p.load()
			if err != nil || !got.Paused[0] || got.Finished[0] {
				t.Fatal("missing pause checkpoint", err)
			}
			controls <- itemControl{Link: 1}
			stage++
		case stage == 2 && item.Status == "queued":
			close(releaseSecond)
			stage++
		}
	}
}

// 最后一个活动项暂停后，整批应进入可恢复的暂停状态，且保留对应卡片。
func TestPauseLastInput(t *testing.T) {
	for _, success := range []bool{false, true} {
		p, b := parallelFixture(t)
		b = newTask(b.URLs[:1])
		controls := make(chan itemControl, 1)
		b.controls = controls
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		events := make(chan event)
		go runDownloads(ctx, p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
			v.Title = "视频"
			if !success {
				return errors.New("retry")
			}
			v.Status = "merging"
			report(*v)
			<-ctx.Done()
			return fakeSave(p, b, i)
		})
		for {
			ev := <-events
			if ev.end != nil {
				cancel()
				if ev.ok != success || ev.end.Finished[0] != success || ev.end.Paused[0] == success {
					t.Fatal("unexpected result", ev)
				}
				if !success && (ev.state.Status != "paused" || len(ev.state.Items) != 1 || ev.state.Items[0].Title != "视频" || ev.state.Items[0].Status != "paused") {
					t.Fatal("paused card lost", ev.state)
				}
				break
			}
			if ev.state.Status == "retrying" || ev.state.Status == "merging" {
				controls <- itemControl{Link: 1, Pause: true}
			}
		}
	}
}

// 大批量暂停时也要限制状态快照的字节数，防止单帧超出本地通信上限。
func TestBoundPausedSnapshots(t *testing.T) {
	waiting := make([]view, maxExpandedLinks)
	for i := range waiting {
		waiting[i] = view{Link: i + 1, Status: "paused", Thumbnail: strings.Repeat("&", 2048), Title: strings.Repeat("测", 120)}
	}
	v := snapshot(view{}, nil, waiting)
	payload, err := json.Marshal(v)
	if err != nil || len(payload) > 1024*1024 || len(v.Items) != 50 {
		t.Fatal("oversized message", len(payload), err)
	}
}

func TestSharedPoolTicketsArePagedAsWaiting(t *testing.T) {
	waiting := make([]view, maxWaitingItems)
	for i := range waiting {
		waiting[i] = view{Link: i + 1, Status: "paused"}
	}
	active := map[int]view{50: {Link: 51, Status: "queued"}}
	s := snapshot(view{Links: 51}, active, waiting)
	if s.Status != "queued" || s.Link != 51 || s.Pages != 2 || s.Waiting != 51 || len(s.Items) != 50 {
		t.Fatal("queued ticket bypassed page or lost batch status", s.Status, s.Waiting)
	}
	if last := s.forPage(100); last.Page != 2 || len(last.Items) != 1 || last.Items[0].Link != 51 {
		t.Fatal("missing ticket on last page")
	}
	active[50] = view{Link: 51, Status: "downloading"}
	s = snapshot(view{Links: 51}, active, waiting)
	if s.Status != "downloading" || s.Pages != 1 || s.Waiting != 50 || len(s.Items) != 51 {
		t.Fatal("running item not pinned")
	}
}

// 桌面端所有批次共用一个管道，翻页和单项控制必须始终按批次 ID 和原编号路由。
func TestDesktopPagingAndRetryCommands(t *testing.T) {
	base, _ := parallelFixture(t)
	urls := make([]string, maxExpandedLinks)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://example.test/%d.mp4", i+1)
	}
	b := newTask(urls)
	b.Concurrency, b.Expanded, b.Selection = 1, true, make([]int, len(urls))
	b.setFailure(999, "没有符合所选画质的视频格式。")
	if _, err := base.createBatch(b); err != nil {
		t.Fatal(err)
	}
	other := newTask(urls[:75])
	other.Expanded, other.Concurrency = true, 1
	if _, err := base.createBatch(other); err != nil {
		t.Fatal(err)
	}
	displays := map[string]view{}
	m := newBatchManager(base, t.Context(), func(v view) { displays[v.ID] = v })
	defer m.shutdown()
	var calls []int
	m.run = func(ctx context.Context, p locations, tsk task, events chan<- event) {
		runDownloads(ctx, p, tsk, events, func(_ context.Context, p locations, tsk task, i int, _ *view, _ func(view)) error {
			calls = append(calls, i+1)
			return fakeSave(p, tsk, i)
		})
	}
	if warning := m.restore(); warning != "" {
		t.Fatal(warning)
	}
	if v := displays[b.ID]; v.Waiting != 1000 || v.Page != 1 || v.Pages != 20 || v.Paused != 999 || v.Failed != 1 {
		t.Fatal("incorrect restored counts", v.Page, v.Pages, v.Paused, v.Failed)
	}
	m.command(request{Action: "page", ID: b.ID, Page: 2})
	if v := displays[b.ID]; len(v.Items) != 50 || v.Items[0].Link != 51 || v.Items[0].Title == "" {
		t.Fatal("missing item 51")
	}
	m.command(request{Action: "removeItem", ID: b.ID, Link: 51, Confirmed: true})
	if v := displays[b.ID]; v.Page != 2 || v.Removed != 1 || len(v.Items) != 50 || v.Items[0].Link != 52 {
		t.Fatal("removed the wrong item or jumped to first page")
	}
	m.command(request{Action: "page", ID: b.ID, Page: 999})
	if v := displays[b.ID]; v.Page != 20 || len(v.Items) != 49 || v.Items[48].Link != 1000 || v.Items[48].Status != "failed" {
		t.Fatal("lost final failure")
	}
	m.command(request{Action: "retryFailed", ID: b.ID})
	deadline := time.After(5 * time.Second)
	for m.running != 0 {
		select {
		case ev := <-m.events:
			m.receive(ev)
		case <-deadline:
			t.Fatal("retry did not finish")
		}
	}
	if v := displays[b.ID]; !slices.Equal(calls, []int{1000}) || v.Page != 20 || v.Completed != 1 || v.Paused != 998 || v.Failed != 0 || len(v.Items) != 48 || v.Status != "paused" {
		t.Fatal("retry affected other items", calls, v.Page, v.Completed, v.Paused, v.Failed)
	}
	if v := displays[other.ID]; v.Page != 1 || v.Waiting != 75 || v.Paused != 75 || v.Status != "paused" {
		t.Fatal("command affected another batch")
	}
}

func TestResumeOneKeepsOtherAlbumRetries(t *testing.T) {
	for _, count := range []int{4, 1030} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			base, _ := parallelFixture(t)
			b := newTask([]string{dyNoteBase + dyOne, dyNoteBase + dyTwo, "https://test.example/3"})
			b.Root, b.Expanded, b.Selection = base.root, true, []int{0, 0, 0}
			b.Details = make([]mediaDetails, len(b.URLs))
			for i, size := range []int{4, count} {
				b.Details[i] = mediaDetails{Title: fmt.Sprintf("图集%d", i+1), Page: b.URLs[i], Platform: "抖音",
					ImageCount: size, AlbumDigest: strings.Repeat("a", 64)}
				b.setFailure(i, "部分图片未保存。")
			}
			b.setFailure(2, "视频下载失败。")
			p, err := base.createBatch(b)
			if err != nil {
				t.Fatal(err)
			}
			dir := p.itemDir(b, 1)
			if p.prepareParts() != nil || os.MkdirAll(dir, 0700) != nil {
				t.Fatal("album setup")
			}
			// Only 002 belongs to the receipt. The other file is not ours.
			if err := os.WriteFile(filepath.Join(dir, "002.png"), attachmentPNG(t), 0600); err != nil {
				t.Fatal(err)
			}
			untouched := filepath.Join(dir, "004.png")
			if err := os.WriteFile(untouched, []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			files := make([]savedOutput, count)
			if files[1], err = sidecarInfo(dir, "cover", "002.png"); err != nil || saveJSON(p.receipt(1), files) != nil {
				t.Fatal("album receipt")
			}
			var last view
			m := newBatchManager(base, t.Context(), func(v view) { last = v })
			defer m.shutdown()
			m.run = func(ctx context.Context, p locations, job task, events chan<- event) {
				runDownloads(ctx, p, job, events, func(_ context.Context, _ locations, _ task, i int, v *view, report func(view)) error {
					if i != 0 || v.picture != 1 {
						t.Errorf("unexpected retry %d/%d", i, v.picture)
					}
					v.Status = "downloading"
					report(*v)
					v.Message = "图片仍然缺失。"
					return errors.New("fixture")
				})
			}
			if warning := m.restore(); warning != "" || len(last.Items) != 3 {
				t.Fatal("restore", warning)
			}
			want := last.Items[1]
			if want.ImageDone != 1 || count == 4 && !slices.Equal(want.Missing, []int{1, 3, 4}) ||
				count > 1024 && !strings.HasPrefix(want.MissingMask, "fdff") {
				t.Fatal("missing picture choices on restore")
			}
			m.command(request{Action: "resumeItem", ID: b.ID, Link: 1, Picture: 1})
			var running view
			deadline := time.After(5 * time.Second)
			for m.running != 0 {
				select {
				case ev := <-m.events:
					m.receive(ev)
					if last.Status == "downloading" {
						running = last
					}
				case <-deadline:
					t.Fatal("single-picture retry did not finish")
				}
			}
			if len(running.Items) != 3 || running.Items[2].ImageCount != 0 || running.Items[2].Message != b.failure(2) {
				t.Fatal("unexpected waiting items")
			}
			got := running.Items[1]
			if got.Link != want.Link || got.Status != "failed" || got.Message != want.Message || got.Title != want.Title ||
				got.Format != want.Format || got.ImageCount != count || got.ImageDone != 1 ||
				!slices.Equal(got.Missing, want.Missing) || got.MissingMask != want.MissingMask {
				t.Fatalf("second album lost retry choices while the first was running: %d/%d", got.ImageDone, got.ImageCount)
			}
			if data, err := os.ReadFile(untouched); err != nil || string(data) != "unrelated" {
				t.Fatal("unowned picture changed")
			}
		})
	}
}

func TestDouyinManyAlbumRetriesFitQueue(t *testing.T) {
	missing := make([]int, dyMaxImages-1)
	for i := range missing {
		missing[i] = i + 2
	}
	var waiting []view
	for n := 1; n <= maxWaitingItems+1; n++ {
		waiting = append(waiting, view{Link: n, Status: "failed", ImageCount: dyMaxImages, ImageDone: 1, Missing: missing, Thumbnail: strings.Repeat("&", 2048), Title: strings.Repeat("图", 240)})
	}
	s := snapshot(view{Links: len(waiting)}, nil, waiting)
	for _, page := range []int{1, 2, 1} {
		v := s.forPage(page)
		raw, err := json.Marshal(v)
		if err != nil || len(raw) > 2<<20 {
			t.Fatal("oversize failed album queue", len(raw), err)
		}
		var decoded struct {
			Items []struct {
				MissingMask string
				Missing     []int
			}
		}
		if json.Unmarshal(raw, &decoded) != nil || len(decoded.Items) == 0 {
			t.Fatal("missing retry controls")
		}
		for _, r := range decoded.Items {
			if len(r.Missing) > 0 || len(r.MissingMask) != (dyMaxImages+7)/8*2 || !strings.HasPrefix(r.MissingMask, "feff") {
				t.Fatal("incorrect retry mask")
			}
		}
	}
	if !slices.Equal(s.queue.waiting[0].row.Missing, missing) {
		t.Fatal("mutated queue")
	}
}

// 活动项在每页都可操作，未启动、暂停和失败项各自只出现一次。长封面经 JSON 转义后仍应小于单帧上限。
func TestAllQueuePagesBounded(t *testing.T) {
	active := map[int]view{}
	var waiting []view
	var pending []int
	for i := range maxExpandedLinks {
		row := view{Link: i + 1, Title: strings.Repeat("测", 120), Thumbnail: strings.Repeat("&", 2048)}
		switch {
		case i < maxConcurrency:
			row.Status = "downloading"
			active[i] = row
		case i == maxExpandedLinks-1:
			row.Status = "failed"
			row.Message = "磁盘空间不足。"
			waiting = append(waiting, row)
		case i%17 == 0:
			pending = append(pending, i)
		default:
			row.Status = "paused"
			waiting = append(waiting, row)
		}
	}
	s := snapshot(view{Links: maxExpandedLinks}, active, waiting, pending...)
	seen := map[int]bool{}
	for n := 1; n <= s.Pages; n++ {
		v := s.forPage(n)
		raw, err := json.Marshal(v)
		if err != nil || len(raw) >= 1024*1024 || v.Failed != 1 || v.Paused+v.Failed+len(pending) != v.Waiting || v.Page != n || len(v.Items) > maxWaitingItems+maxConcurrency {
			t.Fatal("invalid frame", n, len(raw), v.Waiting, v.Failed, v.Paused)
		}
		for i, item := range v.Items {
			if i < maxConcurrency {
				if item.Link != i+1 || item.Status != "downloading" {
					t.Fatal("missing active row")
				}
				continue
			}
			if seen[item.Link] {
				t.Fatal("duplicate", item.Link)
			}
			seen[item.Link] = true
		}
	}
	if len(seen) != maxExpandedLinks-maxConcurrency || !seen[maxExpandedLinks] || s.Page != 1 {
		t.Fatal("missing row or mutated snapshot")
	}
}
