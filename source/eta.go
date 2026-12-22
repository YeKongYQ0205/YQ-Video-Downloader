package main

import (
	"math"
	"time"
)

// Transfer time excludes conversion, merging, file verification and any
// waiting time imposed by a manual pause. Never infer speed from a saved
// resume offset or from an earlier network attempt.
const recentWindow = 8 * time.Second

type rateSample struct {
	at    time.Time
	bytes int64
}

type transferMeter struct {
	expected, completed int64
	lastStatus          string
	samples             []rateSample
}

func secondsRemaining(bytes, speed int64) int64 {
	if bytes <= 0 || speed <= 0 {
		return 0
	}
	return 1 + (bytes-1)/speed
}

func (m *transferMeter) measure(s view, now time.Time) view {
	prev := m.lastStatus
	m.lastStatus = s.Status
	s.ETA = 0
	if s.planned > 0 {
		m.expected = s.planned
	}
	if s.Status != "downloading" {
		if s.Status == "merging" && prev == "downloading" {
			m.completed += s.Bytes
		} else if s.Status != "merging" {
			m.completed = 0
		}
		m.samples = m.samples[:0]
		s.Speed = 0
		return s
	}
	// Separate video and audio tracks may each start with a new byte
	// counter. Keep the display and time estimate scoped to the whole item.
	raw := s.Bytes
	if raw <= 0 || len(m.samples) > 0 && raw < m.samples[len(m.samples)-1].bytes {
		m.samples = m.samples[:0]
	}
	if s.Size > 0 {
		s.Size += m.completed
	}
	s.Size = max(s.Size, m.expected)
	s.Bytes += m.completed
	if raw <= 0 {
		return s
	}
	for len(m.samples) > 0 && now.Sub(m.samples[0].at) > recentWindow {
		m.samples = m.samples[1:]
	}
	if len(m.samples) == 0 {
		m.samples = append(m.samples, rateSample{now, raw})
		return s
	}
	first, last := m.samples[0], m.samples[len(m.samples)-1]
	// Bound storage even for a noisy progress source.
	if now.Sub(last.at) >= 150*time.Millisecond {
		m.samples = append(m.samples, rateSample{now, raw})
	}
	elapsed := now.Sub(first.at)
	if elapsed >= 400*time.Millisecond {
		s.Speed = int64(math.Round(float64(raw-first.bytes) / elapsed.Seconds()))
		s.ETA = secondsRemaining(s.Size-s.Bytes, s.Speed)
	}
	return s
}

// Include queued work on every page, not just the first active transfer.
// A batch that cannot finish without further input has no finite ETA.
func (v *view) batchTime() {
	v.ETA, v.TimeState = 0, ""
	if v.queue == nil {
		return
	}
	if v.Paused > 0 || v.Failed > 0 || v.Status == "paused" || v.Status == "failed" {
		if v.Failed > 0 || v.Status == "failed" {
			v.TimeState = "failed"
		} else {
			v.TimeState = "paused"
		}
		return
	}
	var remaining int64
	add := func(n int64) bool {
		if n <= 0 || n > math.MaxInt64-remaining {
			v.TimeState = "unknown"
			return false
		}
		remaining += n
		return true
	}
	for _, r := range v.queue.active {
		if r.Status != "downloading" {
			v.TimeState = r.Status
			return
		}
		if !add(r.Size - r.Bytes) {
			return
		}
		if r.ETA <= 0 || r.Speed <= 0 {
			v.TimeState = "sampling"
			return
		}
	}
	if len(v.queue.active) == 0 {
		v.TimeState = "queued"
		return
	}
	for _, entry := range v.queue.waiting {
		i := entry.link - 1
		var n int64
		if i >= 0 && i < len(v.estimates) {
			n = v.estimates[i].Bytes
		}
		if r := entry.row; r != nil && r.Size > 0 {
			n = r.Size - r.Bytes
		}
		if !add(n) {
			return
		}
	}
	v.ETA = secondsRemaining(remaining, v.Speed)
}
