package main

import "testing"

func TestFollowOnlyFirstBroadcastAndManualStop(t *testing.T) {
	now := int64(1820000000)
	first := followRoom{State: "online", Room: "301", Start: now}
	other := followRoom{State: "online", Room: "301", Start: now + 10}
	waiting := followRule{Plan: "once", Star: true}
	bound, record := waiting.observe(first)
	if !record || bound.Plan != "once" || bound.Bound == "" {
		t.Fatal("booking should bind the first valid session before capture")
	}
	for _, s := range []followRoom{{State: "network"}, {State: "unknown"}, {State: "unavailable"}} {
		next, start := bound.observe(s)
		if start || next.Bound != bound.Bound || next.Plan != "once" {
			t.Fatal("unknown is not a confirmed end", s)
		}
	}
	resumed, record := bound.observe(first)
	if !record || resumed.Bound != first.key() {
		t.Fatal("a bound reservation can only reconnect to the same broadcast")
	}
	resumed.Stopped = first.key()
	if _, record = resumed.observe(first); record {
		t.Fatal("manual stop retriggered")
	}
	for _, s := range []followRoom{{State: "offline", Room: "301"}, other} {
		ended, again := resumed.observe(s)
		if again || ended.Plan != "" || !ended.Star || ended.Bound != "" {
			t.Fatal("one-time reservation leaked into next session or cleared unrelated prefs")
		}
	}
	repeated := followRule{Plan: "always", Stopped: first.key()}
	if _, record = repeated.observe(first); record {
		t.Fatal("stopped session was restarted")
	}
	if _, record = repeated.observe(other); !record {
		t.Fatal("next session was not recorded")
	}
}

func TestFollowWaitsForConfirmedBroadcast(t *testing.T) {
	r := followRule{Plan: "once"}
	for _, state := range []string{"absent", "offline", "unknown", "network", "verify", "online"} {
		if next, ok := r.observe(followRoom{Room: "404", State: state}); ok || next != r {
			t.Fatalf("waiting plan changed on inconclusive check %s: %+v", state, next)
		}
	}
	first := followRoom{Room: "404", Start: 100, State: "online"}
	if next, ok := r.observe(first); !ok || next.Bound != "404@100" {
		t.Fatal("first confirmed session must bind immediately")
	}
}

func TestFollowQualityChoices(t *testing.T) {
	choices := []liveVariant{{liveQuality: liveQuality{"10000", "原画"}}, {liveQuality: liveQuality{"150", "高清"}}, {liveQuality: liveQuality{"80", "流畅"}}}
	order := followPriority{{"250", true}, {"150", true}, {"10000", false}, {"400", false}, {"80", false}}
	for _, c := range []struct {
		pref      string
		available []liveVariant
		want      string
	}{
		{"", choices, "150"}, {"10000", choices, "10000"}, {"400", choices, "150"}, {"best", choices, "10000"},
		{"", choices[2:], ""}, {"250", choices[2:], ""}, {"80", choices[2:], "80"}, {"best", nil, ""},
	} {
		if got := chooseLiveVariant(c.available, c.pref, order); got.ID != c.want {
			t.Errorf("pref %q got %q want %q", c.pref, got.ID, c.want)
		}
	}
	allOff := order
	for i := range allOff {
		allOff[i].Enabled = false
	}
	if !allOff.valid() || chooseLiveVariant(choices, "", allOff).ID != "" || chooseLiveVariant(choices, "150", allOff).ID != "150" {
		t.Fatal("disabled grades must neither force a fallback nor block an explicit choice")
	}
	if chooseLiveVariant(choices, "250", followPriority{}).ID != "" || chooseLiveVariant(choices, "best", followPriority{}).ID != "10000" {
		t.Fatal("home room must keep its own selection")
	}
	for _, c := range []struct{ pref, policy, want string }{
		{"250", "lower", "150"}, {"250", "highest", "10000"}, {"250", "strict", ""},
		{"150", "highest", "150"}, {"best", "strict", "10000"},
	} {
		if got := chooseLiveVariant(choices, "", legacyFollowPriority(c.pref, c.policy)); got.ID != c.want {
			t.Errorf("migration %q %q got %q want %q", c.pref, c.policy, got.ID, c.want)
		}
	}
	higher := []liveVariant{{liveQuality: liveQuality{"10000", "原画"}}, {liveQuality: liveQuality{"400", "蓝光"}}}
	if chooseLiveVariant(higher, "", legacyFollowPriority("250", "lower")).ID != "400" {
		t.Fatal("legacy lower must prefer the closest higher option when no lower grade exists")
	}
}

func TestFollowPrioritySnapshot(t *testing.T) {
	global := defaultFollowSettings()
	global.Priority[0], global.Priority[2] = global.Priority[2], global.Priority[0]
	global.Priority[2].Enabled = false
	rule := followRule{followOptions: followOptions{Quality: "10000"}}
	batch := followOptions{Quality: "150"}
	active := batch.withDefaults(rule.effective(global, "root"))
	global.Priority[0].Enabled = false
	retry := active.withDefaults(rule.effective(global, "new"))
	if retry != active || active.Quality != "150" || active.priority[0].ID != "250" || !active.priority[0].Enabled || active.priority[2].Enabled {
		t.Fatalf("recording preference changed on reconnect: %+v", retry)
	}
}
