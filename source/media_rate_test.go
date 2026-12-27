package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

func TestBandwidthServesOnlyReadersAndRebalancesInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := newSlots(8)
		pool.configure(4, 64)
		// One idle, two competing, then one remaining. Rates cover every batch.
		a, b, c := pool.reserve("a"), pool.reserve("b"), pool.reserve("c")
		defer a.release()
		defer b.release()
		defer c.release()
		start := time.Now()
		completed := make(chan time.Duration, 2)
		for _, n := range []int{16 << 10, 48 << 10} {
			go func() {
				ctx := context.WithValue(t.Context(), mediaRateKey{}, &pool.bandwidth)
				data, err := io.ReadAll(pacedMedia(ctx, bytes.NewReader(make([]byte, n))))
				if err != nil || len(data) != n {
					t.Errorf("read %d/%d %v", len(data), n, err)
				}
				completed <- time.Since(start)
			}()
		}
		if took := <-completed; took < 420*time.Millisecond || took > 580*time.Millisecond {
			t.Errorf("unfair initial split: %v", took)
		}
		if took := <-completed; took < 990*time.Millisecond || took > 1050*time.Millisecond {
			t.Fatalf("idle slots reserved bandwidth or exceeded cap: %v", took)
		}
	})
}

func TestBandwidthChangeRepricesPendingBlocksAndWakesWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := newSlots(3)
		pool.configure(3, 1)
		start := time.Now()
		done := make(chan error, 2)
		go func() { done <- pool.bandwidth.wait(t.Context(), 2048) }()
		synctest.Wait()
		time.Sleep(time.Second)
		pool.configure(2, 4)
		pool.configure(3, -1)
		pool.configure(3, 1048577)
		if err := <-done; err != nil || time.Since(start) < 1240*time.Millisecond || time.Since(start) > 1280*time.Millisecond {
			t.Fatalf("in-flight: %v %v", time.Since(start), err)
		}
		for range 2 {
			go func() { done <- pool.bandwidth.wait(t.Context(), 1<<20) }()
		}
		synctest.Wait()
		pool.configure(2, 0)
		start = time.Now()
		for range 2 {
			if err := <-done; err != nil || time.Since(start) != 0 {
				t.Fatal("limit removal stalled", err)
			}
		}
	})
}

func TestLowerRateWhileLargeBlockIsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var budget mediaBudget
		budget.configure(64 << 10)
		done := make(chan error, 1)
		start := time.Now()
		go func() { done <- budget.wait(t.Context(), 64<<10) }()
		synctest.Wait()
		time.Sleep(500 * time.Millisecond)
		budget.configure(16 << 10)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed < 2450*time.Millisecond || elapsed > 2650*time.Millisecond {
			t.Fatalf("lowered cap did not take effect in flight: %v", elapsed)
		}
	})
}

func TestBandwidthCancelHeadDoesNotDelayOtherBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var budget mediaBudget
		budget.configure(1024)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- budget.wait(ctx, 1<<20) }()
		synctest.Wait()
		cancel()
		if !errors.Is(<-done, context.Canceled) {
			t.Fatal("cancel")
		}
		start := time.Now()
		if err := budget.wait(t.Context(), 256); err != nil || time.Since(start) > 270*time.Millisecond {
			t.Fatal("inherited cancelled transfer's debt", err)
		}
	})
}

func TestDirectBandwidthPacingAndCancellation(t *testing.T) {
	var budget mediaBudget
	budget.configure(12800)
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), mediaRateKey{}, &budget))
	defer cancel()
	raw := bytes.Repeat([]byte("x"), 6400)
	start := time.Now()
	data, err := io.ReadAll(pacedMedia(ctx, bytes.NewReader(raw)))
	if err != nil || !bytes.Equal(data, raw) || time.Since(start) < 470*time.Millisecond {
		t.Fatal("not paced", time.Since(start), err)
	}
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, pacedMedia(ctx, bytes.NewReader(raw))); done <- err }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("pause blocked by rate limiter")
	}
}
