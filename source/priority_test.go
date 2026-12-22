package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestPriorityNextFreeSlotAcrossBatches(t *testing.T) {
	pool := newSlots(2)
	a, b := pool.reserve("a"), pool.reserve("b")
	c, d, e := pool.reserve("new"), pool.reserve("b"), pool.reserve("a")
	if a.promote() != 0 || d.promote() == 0 || e.promote() == 0 {
		t.Fatal("only waiters accept priority")
	}
	pool.resize(1)
	a.release()
	if !b.granted || c.granted || d.granted || e.granted {
		t.Fatal("preempted or exceeded new budget")
	}
	b.release()
	if !e.granted || c.granted || d.granted {
		t.Fatal("most recent pin did not win")
	}
	e.release()
	if !d.granted || c.granted {
		t.Fatal("lost earlier priority")
	}
	d.release()
	if !c.granted {
		t.Fatal("normal dispatch did not resume")
	}
	c.release()
}

func TestPriorityFromLaterPageDoesNotUnpauseOrPreempt(t *testing.T) {
	p, _ := parallelFixture(t)
	urls := make([]string, 2*maxWaitingItems+7)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://test.example/%d", i+1)
	}
	b := newTask(urls)
	b.Concurrency, b.Expanded = 1, true
	b.pool = newSlots(1)
	b.Selection = make([]int, len(urls))
	b.controls = make(chan itemControl, 8)
	b.Paused = make([]bool, len(urls))
	b.Paused[4] = true
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	events := make(chan event, 64)
	started := make(chan int, 8)
	finish := make(chan struct{})
	go runDownloads(ctx, p, b, events, func(c context.Context, p locations, t task, i int, v *view, report func(view)) error {
		started <- i + 1
		select {
		case <-c.Done():
			return c.Err()
		case <-finish:
			v.Message = "fixture"
			return fmt.Errorf("fixture")
		}
	})
	expect := func(n int) {
		t.Helper()
		select {
		case got := <-started:
			if got != n {
				t.Fatalf("expected %d got %d", n, got)
			}
		case <-ctx.Done():
			t.Fatalf("never started %d", n)
		}
	}
	expect(1)
	b.controls <- itemControl{Link: 5, Priority: true}
	b.controls <- itemControl{Link: 6, Priority: true}
	b.controls <- itemControl{Link: len(urls), Priority: true}
outer:
	for {
		select {
		case e := <-events:
			if e.end != nil {
				t.Fatal("premature exit")
			}
			s := e.state.forPage(1)
			if len(s.Items) > 1 && s.Items[1].Link == len(urls) && s.Items[1].Priority > 0 {
				if s.Items[0].Link != 1 || s.Items[2].Link != 6 || s.Paused != 1 || s.Waiting != len(urls)-1 {
					t.Fatal("dropped queued or paused items")
				}
				break outer
			}
		case <-ctx.Done():
			t.Fatal("no pin update")
		}
	}
	select {
	case n := <-started:
		t.Fatalf("started %d before free slot", n)
	default:
	}
	finish <- struct{}{}
	expect(len(urls))
	finish <- struct{}{}
	expect(6)
	cancel()
	for {
		select {
		case e := <-events:
			if e.end != nil {
				if !e.end.Paused[4] {
					t.Fatal("lost manual pause")
				}
				return
			}
		case <-time.After(3 * time.Second):
			t.Fatal("workers did not stop")
		}
	}
}
