package main

import (
	"reflect"
	"testing"
	"time"
)

func TestProgressKeepsEarlierPagesAndRecomputesETA(t *testing.T) {
	base := view{Links: maxWaitingItems + 2, estimates: make([]sizeEstimate, maxWaitingItems+2)}
	active := map[int]view{0: {Link: 1, Status: "downloading", Bytes: 100, Size: 1000, Speed: 100, ETA: 9}}
	var pending []int
	for i := 1; i < base.Links; i++ {
		base.estimates[i].Bytes = 100
		pending = append(pending, i)
	}
	first := snapshot(base, active, nil, pending...)
	last := first.forPage(2)
	active[0] = view{Link: 1, Status: "downloading", Bytes: 700, Size: 1000, Speed: 300, ETA: 1}
	next := first.withActive(active, first.queue.waiting)
	want := snapshot(base, active, nil, pending...)
	if !reflect.DeepEqual(next, want) || !reflect.DeepEqual(next.forPage(2), want.forPage(2)) {
		t.Fatal("incremental update differs from a full page rebuild")
	}
	if first.ETA == next.ETA || last.Items[0].Bytes != 100 || !reflect.DeepEqual(first.forPage(2), last) {
		t.Fatal("progress changed a previously published page or retained its ETA")
	}
}

func TestETAWindowResumeTracksAndNonTransferStates(t *testing.T) {
	var m transferMeter
	clock := time.Unix(0, 0)
	sample := func(sec int64, status string, n, size int64) view {
		return m.measure(view{Bytes: n, Size: size, Status: status, ETA: 99, Speed: 90000}, clock.Add(time.Duration(sec)*time.Second))
	}
	if v := sample(0, "downloading", 6000, 10000); v.ETA != 0 {
		t.Fatal("resume offset was counted as traffic")
	}
	if v := sample(2, "downloading", 6400, 10000); v.ETA != 18 || v.Speed != 200 {
		t.Fatal(v.Speed, v.ETA)
	}
	if v := sample(4, "downloading", 6600, 10000); v.ETA != 23 || v.Speed != 150 {
		t.Fatal(v.Speed, v.ETA)
	}
	if v := sample(11, "downloading", 7300, 10000); v.ETA != 27 || v.Speed != 100 {
		t.Fatal("stale sample", v.Speed, v.ETA)
	}
	for _, status := range []string{"paused", "preparing", "retrying", "merging", "failed", "pausing"} {
		if v := sample(12, status, 7400, 10000); v.ETA != 0 || v.Speed != 0 {
			t.Fatal(status)
		}
	}
	sample(13, "downloading", 100, 0)
	if v := sample(14, "downloading", 400, 0); v.ETA != 0 || v.Speed != 300 {
		t.Fatal("unknown length", v.Speed, v.ETA)
	}
	m = transferMeter{expected: 11000}
	sample(16, "downloading", 9000, 10000)
	if v := sample(17, "downloading", 9500, 10000); v.ETA != 3 || v.Size != 11000 {
		t.Fatal("remaining audio omitted")
	}
	sample(18, "merging", 10000, 10000)
	sample(19, "downloading", 100, 1000)
	if v := sample(20, "downloading", 400, 1000); v.Bytes != 10400 || v.Size != 11000 || v.ETA != 2 {
		t.Fatal("new track", v.Bytes, v.Size, v.ETA)
	}
}

func TestBatchETAIncludesOtherPagesAndHonorsStates(t *testing.T) {
	n := maxWaitingItems + 4
	s := view{Links: n, estimates: make([]sizeEstimate, n)}
	var pending []int
	for i := 2; i < n; i++ {
		s.estimates[i].Bytes = 100
		pending = append(pending, i)
	}
	active := map[int]view{
		0: {Link: 1, Status: "downloading", Bytes: 500, Size: 1000, Speed: 100, ETA: 5},
		1: {Link: 2, Status: "downloading", Bytes: 300, Size: 500, Speed: 100, ETA: 2},
	}
	v := snapshot(s, active, nil, pending...).forPage(2)
	if v.ETA != 30 || v.Speed != 200 || v.Pages < 2 || v.Items[0].ETA != 5 {
		t.Fatal("expected (500+200+5200)/200 rounded up", v.Speed, v.ETA)
	}
	s.estimates[n-1].Bytes = 0
	v = snapshot(s, active, nil, pending...)
	if v.ETA != 0 || v.TimeState != "unknown" {
		t.Fatal("ignored an unknown size off-page")
	}
	v = snapshot(s, active, []view{{Link: 3, Status: "paused"}})
	if v.ETA != 0 || v.TimeState != "paused" {
		t.Fatal("paused queue must not have a total estimate")
	}
	active[1] = view{Link: 2, Status: "merging"}
	v = snapshot(s, active, nil)
	if v.ETA != 0 || v.TimeState != "merging" {
		t.Fatal("merging")
	}
}
