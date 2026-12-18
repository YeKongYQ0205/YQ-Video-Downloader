package main

import (
	"context"
	"testing"
	"time"
)

func TestSharedSlotsFairnessAndLimits(t *testing.T) {
	pool := newSlots(2)
	ready := func(s *slot, want bool) {
		t.Helper()
		select {
		case <-s.ready:
			if !want {
				t.Fatal("granted too early", s.id)
			}
		default:
			if want {
				t.Fatal("no slot for", s.id)
			}
		}
	}
	a := pool.reserve("a")
	b := pool.reserve("a")
	c := pool.reserve("a")
	d := pool.reserve("b")
	e := pool.reserve("c")
	ready(a, true)
	ready(b, true)
	ready(c, false)
	ready(d, false)
	ready(e, false)
	a.release()
	ready(d, true)
	ready(c, false)
	ready(e, false)
	pool.resize(1)
	b.release()
	ready(c, false)
	ready(e, false)
	d.release()
	ready(e, true)
	ready(c, false)
	// One queued batch is cancelled before its slot becomes available.
	c.release()
	x := pool.reserve("x")
	ready(x, false)
	pool.resize(2)
	ready(x, true)
	e.release()
	x.release()
	for _, n := range []int{0, -1, 9} {
		pool.resize(n)
	}
	first, second, third := pool.reserve("f"), pool.reserve("g"), pool.reserve("h")
	ready(first, true)
	ready(second, true)
	ready(third, false)
	third.release()
	first.release()
	second.release()
}

func TestSharedSlotsRoundRobin(t *testing.T) {
	pool := newSlots(1)
	first := pool.reserve("a")
	var pending []*slot
	for _, id := range []string{"a", "a", "b", "b", "c", "c"} {
		pending = append(pending, pool.reserve(id))
	}
	first.release()
	for _, i := range []int{2, 4, 0, 3, 5, 1} {
		select {
		case <-pending[i].ready:
		default:
			t.Fatal("an older batch monopolized the queue", i)
		}
		pending[i].release()
	}
}

func TestQueuedBatchCanPauseWithoutStarting(t *testing.T) {
	p, b := parallelFixture(t)
	b.pool = newSlots(1)
	b.Selection = make([]int, len(b.URLs))
	held := b.pool.reserve("another")
	defer held.release()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	events := make(chan event, 32)
	go runDownloads(ctx, p, b, events, func(context.Context, locations, task, int, *view, func(view)) error {
		t.Error("started a transfer without permission")
		return nil
	})
	first := <-events
	if first.state.Status != "queued" || len(first.state.Items) != 4 {
		t.Fatal("no queued state", first.state.Status)
	}
	cancel()
	for {
		select {
		case e := <-events:
			if e.end != nil {
				if e.ok {
					t.Fatal("queued batch marked complete")
				}
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cancelling queued batch hung")
		}
	}
}
