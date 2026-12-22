package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

func TestBandwidthFixedSharesAcrossSlotsAndFragments(t *testing.T) {
	p, b := parallelFixture(t)
	pool := newSlots(8)
	pool.configure(2, 1024)
	first, second, queued := pool.reserve("a"), pool.reserve("b"), pool.reserve("c")
	if first.rateBytes+second.rateBytes != 1024*1024 || queued.granted {
		t.Fatal("wrong bandwidth budget")
	}
	pool.configure(1, 256)
	first.release()
	if queued.granted || second.rateBytes != 512*1024 {
		t.Fatal("reconfigured a live transfer")
	}
	second.release()
	if queued.rateBytes != 256*1024 {
		t.Fatal("did not capture new limit on grant")
	}
	b.rateBytes = queued.rateBytes
	args := downloadBase(p, b, 0)
	arg := func(key string) string {
		i := slices.Index(args, key)
		if i < 0 || i == len(args)-1 {
			return ""
		}
		return args[i+1]
	}
	if arg("--limit-rate") != "262144" || arg("--concurrent-fragments") != "1" {
		t.Fatal("fragment workers could exceed the limit")
	}
	pool.configure(3, -1)
	pool.configure(4, 1048577)
	if pool.limit != 1 || pool.rateBytes != 262144 {
		t.Fatal("accepted invalid rates")
	}
	queued.release()
	pool.configure(2, 0)
	unrestricted := pool.reserve("d")
	b.rateBytes = unrestricted.rateBytes
	if b.rateBytes != 0 || slices.Contains(downloadBase(p, b, 0), "--limit-rate") {
		t.Fatal("could not disable rate cap")
	}
	unrestricted.release()
}

func TestDirectBandwidthPacingAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), mediaRateKey{}, int64(12800)))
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
