package main

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// 错误说明属于具体编号，不能被末帧覆盖。移除失败项后，它的原因不能留在下一次恢复里。
func TestDistinctFailures(t *testing.T) {
	p, b := parallelFixture(t)
	b.Paused = []bool{true, false, false, false}
	run := runBatchTest(t, p, b, func(ctx context.Context, p locations, b task, i int, v *view, _ func(view)) error {
		switch i {
		case 1:
			v.Message = "没有符合所选画质的视频格式。"
		case 2:
			v.Message = "磁盘空间不足，请腾出空间再继续。"
		default:
			return fakeSave(p, b, i)
		}
		return errors.New("unshown diagnostic")
	})
	if run.ok {
		t.Fatal("should fail")
	}
	next, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	v := p.batchView(next, "paused")
	next.showStopped(&v, nil)
	if len(v.Items) != 3 || v.Items[0].Status != "paused" || v.Items[1].Message != "没有符合所选画质的视频格式。" || v.Items[2].Message != "磁盘空间不足，请腾出空间再继续。" {
		t.Fatalf("lost failure details: %+v", v.Items)
	}
	if !next.remove(p, 1) {
		t.Fatal("remove failed")
	}
	next, err = p.load()
	if err != nil {
		t.Fatal(err)
	}
	next.showStopped(&v, nil)
	if len(v.Items) != 2 || v.Items[1].Link != 3 || v.Items[1].Status != "failed" || v.Items[1].Message != "磁盘空间不足，请腾出空间再继续。" {
		t.Fatal("wrong item after removal")
	}
}

func TestRetryDoesNotParseDisplayText(t *testing.T) {
	p, _ := parallelFixture(t)
	b := newTask([]string{"https://example.test/clip.mp4"})
	attempts := 0
	runBatchTest(t, p, b, func(_ context.Context, _ locations, _ task, _ int, v *view, _ func(view)) error {
		attempts++
		v.Message = "此链接需要在本地网络中授权。"
		return errors.New("access denied")
	})
	if attempts != 1 {
		t.Errorf("localized message triggered %d attempts", attempts)
	}
}

func TestLegacyDouyinFailureMessage(t *testing.T) {
	const old = "作者或平台未允许保存这部作品。"
	const retry = "上次未能读取这部抖音作品，请重试。"
	for _, tc := range []struct{ url, saved, want string }{
		{douyinBase + "123", old, retry},
		{dyNoteBase + "123", "图片已保存，" + old, "图片已保存，" + retry},
		{douyinBase + "123", "视频已保存，" + old, "视频已保存，" + retry},
		{douyinBase + "123", "音频已保存，" + old, "音频已保存，" + retry},
		{douyinBase + "123", "这部抖音作品受到保护，无法保存。", "这部抖音作品受到保护，无法保存。"},
		{douyinBase + "123", old + "其他提示", old + "其他提示"},
		{douyinBase + "123", "其他提示，" + old, "其他提示，" + old},
		{"https://example.test/clip", old, old},
		{"https://example.test/clip", "B站视频不可用。", "bilibili 视频不可用。"},
	} {
		b := newTask([]string{tc.url})
		b.setFailure(0, tc.saved)
		if got := b.failure(0); got != tc.want || b.Failures[0] != tc.saved {
			t.Errorf("saved %q, displayed %q, want %q", b.Failures[0], got, tc.want)
		}
	}
}

func TestLegacyDouyinFailureAfterRestart(t *testing.T) {
	const old = "图片已保存，作者或平台未允许保存这部作品。"
	const want = "图片已保存，上次未能读取这部抖音作品，请重试。"
	p, b := parallelFixture(t)
	b.URLs[1] = dyNoteBase + "123"
	b.Paused = []bool{true, true, true, false}
	b.setFailure(1, old)
	ev := runBatchTest(t, p, b, func(_ context.Context, p locations, b task, i int, _ *view, _ func(view)) error {
		if i != 3 {
			t.Errorf("unexpected transfer %d", i)
		}
		return fakeSave(p, b, i)
	})
	if ev.ok || ev.state.Link != 2 || ev.state.Message != want {
		t.Errorf("unexpected batch summary %d %q", ev.state.Link, ev.state.Message)
	}
	saved, err := p.load()
	if err != nil {
		t.Fatal(err)
	}
	v := p.batchView(saved, "paused")
	saved.showStopped(&v, []itemView{{Link: 2, Title: old + ".mp4"}})
	if len(v.Items) != 3 || v.Failed != 1 || v.Items[1].Status != "failed" || v.Items[1].Message != want ||
		v.Message != want || v.Items[1].Title != old+".mp4" || saved.Failures[1] != old {
		t.Errorf("restored failure or title changed: %+v", v.Items)
	}
	saved.resumeOnly(0)
	if !slices.Equal(saved.Paused, []bool{true, false, true, false}) {
		t.Errorf("retry selection changed: %v", saved.Paused)
	}
}

// 重启后第 1 项仍由用户暂停，第 2、3 项失败，第 4 项已完成。
// 先单独恢复第 3 项，再只重试其余失败项，两次都不能拉起第 1 项。
func TestRetryOnlyFailedPreservesPauseAfterRestart(t *testing.T) {
	p, b := parallelFixture(t)
	b.Concurrency = 1
	b.Paused = []bool{true, false, false, false}
	ev := runBatchTest(t, p, b, func(_ context.Context, p locations, b task, i int, v *view, _ func(view)) error {
		if i == 3 {
			return fakeSave(p, b, i)
		}
		v.Message = "无法保存视频。"
		return errors.New("fixture")
	})
	if ev.ok || ev.state.Completed != 1 {
		t.Fatal("wrong initial batch")
	}
	for _, step := range []struct{ link, expected int }{{3, 2}, {0, 1}} {
		saved, err := p.load()
		if err != nil {
			t.Fatal(err)
		}
		saved.resumeOnly(step.link)
		var called []int
		ev = runBatchTest(t, p, saved, func(_ context.Context, p locations, b task, i int, _ *view, _ func(view)) error {
			called = append(called, i)
			return fakeSave(p, b, i)
		})
		if ev.ok || !slices.Equal(called, []int{step.expected}) || !ev.end.Paused[0] {
			t.Fatalf("retry %d touched %v", step.link, called)
		}
	}
	if ev.state.Status != "paused" || ev.state.Completed != 3 || len(ev.state.Items) != 1 ||
		ev.state.Items[0].Link != 1 || ev.state.Items[0].Message != "" || ev.state.Failed != 0 {
		t.Fatal("lost manually paused item", ev.state)
	}
}

func TestCorruptFailureCheckpoint(t *testing.T) {
	_, b := parallelFixture(t)
	b.Failures = []string{"failed"}
	if b.validFailures() {
		t.Fatal("accepted truncated failure list")
	}
	b.Failures = []string{"failed", "", "", ""}
	b.Finished = nil
	if b.validFailures() {
		t.Fatal("accepted missing completion bitmap")
	}
}
