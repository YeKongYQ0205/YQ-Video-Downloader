package main

import "time"

// One timer per busy batch, only when progress is pending. Compose the
// latest visible page after the burst. Commands and state changes bypass it.
type progressWindow struct {
	last  time.Time
	timer *time.Timer
	alarm <-chan time.Time
}

func (w *progressWindow) stop() {
	if w.timer != nil {
		w.timer.Stop()
	}
	w.alarm = nil
}
func (w *progressWindow) sent() {
	w.stop()
	w.last = time.Now()
}
func (w *progressWindow) deferUpdate(p *transferSlots, before view, u linkUpdate) bool {
	after := u.state
	if p == nil || !p.coalesce || u.done || before.Status != "downloading" || after.Status != before.Status ||
		after.Link != before.Link || after.Attempt != before.Attempt || after.Title != before.Title || after.Format != before.Format ||
		after.Issue != before.Issue || after.Message != before.Message || after.Warning != before.Warning || after.ImageDone != before.ImageDone ||
		after.Completed != before.Completed || after.Bytes < before.Bytes || after.Size != before.Size || after.Size > 0 && after.Bytes >= after.Size {
		return false
	}
	interval := 200 * time.Millisecond
	if p.background.Load() {
		interval = time.Second
	}
	left := interval - time.Since(w.last)
	if left <= 0 {
		return false
	}
	if w.alarm == nil {
		if w.timer == nil {
			w.timer = time.NewTimer(left)
		} else {
			w.timer.Reset(left)
		}
		w.alarm = w.timer.C
	}
	return true
}
