package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestCoalescingOnlyOrdinaryBytesAndNeverTerminalState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w progressWindow
		p := newSlots(5)
		p.coalesce = true
		before := view{Link: 1, Status: "downloading", Bytes: 100, Size: 1024}
		next := before
		next.Bytes++
		w.sent()
		for range 1000 {
			if !w.deferUpdate(p, before, linkUpdate{state: next}) {
				t.Fatal("progress burst not merged")
			}
		}
		if w.alarm == nil {
			t.Fatal("latest frame lost")
		}
		start := time.Now()
		<-w.alarm
		if time.Since(start) != 200*time.Millisecond {
			t.Fatal("foreground rate")
		}
		w.sent()
		p.background.Store(true)
		if !w.deferUpdate(p, before, linkUpdate{state: next}) {
			t.Fatal("background")
		}
		for _, v := range []view{
			{Link: 1, Status: "merging"}, {Link: 1, Status: "failed"}, {Link: 1, Status: "paused"},
			{Link: 1, Status: "downloading", Bytes: 120, Size: 1024, Message: "warn"},
			{Link: 1, Status: "downloading", Bytes: 12, Size: 1024},
		} {
			if w.deferUpdate(p, before, linkUpdate{state: v}) {
				t.Fatal("important change held")
			}
		}
		if w.deferUpdate(p, before, linkUpdate{state: next, done: true}) {
			t.Fatal("lost completion")
		}
		start = time.Now()
		<-w.alarm
		if time.Since(start) != time.Second {
			t.Fatal("background rate")
		}
		w.sent()
		if w.alarm != nil {
			t.Fatal("idle timer")
		}
	})
}
