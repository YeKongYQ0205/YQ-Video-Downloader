package main

import (
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

func newFollowFixture(t *testing.T) (*followHub, *[]view) {
	t.Helper()
	p, _ := parallelFixture(t)
	old := http.DefaultTransport
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, io.EOF })
	var sent []view
	m := &liveManager{}
	h := newFollowHub(t.Context(), p, m, func(v view) { sent = append(sent, v) })
	t.Cleanup(func() { h.close(); m.close(); http.DefaultTransport = old })
	h.handle(request{Action: "followAccount", ID: "100"})
	h.handle(request{Action: "followView", ID: "100", Mode: "open"})
	if len(sent) == 0 || !slices.ContainsFunc(sent, func(v view) bool { return v.Status == "followRead" && v.ID == "100" }) {
		t.Fatal("authenticated follow page never requested")
	}
	h.handle(request{Action: "followPage", ID: "100", Ticket: h.ticket, Page: 1, FollowPage: &followPage{Items: []followPerson{{Mid: "11", Name: "A"}, {Mid: "22", Name: "B"}}, Total: 2}})
	return h, &sent
}
func TestFollowHubOneShotNoRelaunch(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	off := followRoom{Room: "301", State: "offline"}
	live := followRoom{Room: "301", State: "online", Start: now}
	h.observe(map[string]followRoom{"11": off}, now)
	h.handle(request{Action: "followEdit", ID: "100", Mode: "once", Record: "11"})
	if h.book.rule("100", "11").Plan != "once" {
		t.Fatal("no reservation")
	}
	h.handle(request{Action: "followView", ID: "100", Mode: "close"})
	h.observe(map[string]followRoom{"11": live}, now+2)
	h.observe(map[string]followRoom{"11": live}, now+3)
	if len(h.live.jobs) != 1 || h.book.rule("100", "11").Bound != live.key() {
		t.Fatal("should start only once while hidden")
	}
	persisted, err := h.paths.loadFollowBook()
	if err != nil || persisted.rule("100", "11").Bound != live.key() {
		t.Fatal("binding not durable")
	}
	for id := range h.live.jobs {
		h.stopped(id)
		h.live.requestStop(id)
	}
	h.live.close()
	h.observe(map[string]followRoom{"11": live}, now+5)
	if len(h.live.jobs) != 0 {
		t.Fatal("stopped show restarted")
	}
	live.Start += 100
	h.observe(map[string]followRoom{"11": live}, now+101)
	if len(h.live.jobs) != 0 || h.book.rule("100", "11").Plan != "" {
		t.Fatal("rolled booking into second show")
	}
}

func TestFollowManualStopDuringTransientLookup(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	c := liveCatalogFixture()
	c.rows[0].item.liveSession = strconv.FormatInt(now, 10)
	h.live.catalog = &c
	h.book.set("100", "11", followRule{Plan: "always"})
	var id string
	h.live.start(t.Context(), h.paths, h.root, request{ID: c.id, Rooms: []liveOptions{{Link: 1, Segment: 60, Quality: "best"}}}, func(v view) {
		if v.Status == "live" {
			id = v.ID
		}
	})
	room := followRoom{Room: "321", State: "online", Start: now}
	h.observe(map[string]followRoom{"11": room}, now)
	h.observe(map[string]followRoom{"11": {State: "network"}}, now+20)
	if id == "" || len(h.live.jobs) != 1 || h.rooms["11"].key() != "" {
		t.Fatal("initial home recording or uncertain status not preserved")
	}
	h.stopped(id)
	h.live.requestStop(id)
	h.live.close()
	book, err := h.paths.loadFollowBook()
	if err != nil || book.rule("100", "11").Stopped != room.key() {
		t.Error("stop during a failed lookup was not durable")
	}
	h.observe(map[string]followRoom{"11": room}, now+40)
	if len(h.live.jobs) != 0 {
		t.Fatal("auto-record restarted the show manually stopped on the home page")
	}
	room.Start += 60
	h.observe(map[string]followRoom{"11": room}, now+60)
	if len(h.live.jobs) != 1 {
		t.Fatal("stop also prevented the next broadcast")
	}
}

func TestFollowAccountAndMembershipGuard(t *testing.T) {
	h, _ := newFollowFixture(t)
	req := request{Action: "followEdit", ID: "100", Mode: "save", Record: "999", FollowEdit: &followEdit{Always: true}}
	h.handle(req)
	if h.book.rule("100", "999").Plan != "" {
		t.Fatal("accepted user outside follow list")
	}
	req.Record = "22"
	h.handle(req)
	if h.book.rule("100", "22").Plan != "always" {
		t.Fatal("failed to save recurring rule")
	}
	s := map[string]followRoom{"22": {Room: "302", Start: 12345, State: "online"}}
	h.observe(s, time.Now().Unix())
	if len(h.live.jobs) != 1 {
		t.Fatal("did not record an online room")
	}
	req.FollowEdit.Always = false
	h.handle(req)
	for _, j := range h.live.jobs {
		select {
		case <-j.done:
			t.Fatal("unchecking automatic capture stopped an active show")
		default:
		}
	}
	if h.book.rule("100", "22").Plan != "" {
		t.Fatal("automatic rule was retained")
	}
	old := h.ticket
	h.handle(request{Action: "followAccount", ID: "200"})
	h.handle(request{Action: "followPage", ID: "100", Ticket: old, Page: 1, FollowPage: &followPage{Items: []followPerson{{Mid: "11", Name: "A"}}}})
	if len(h.people) != 0 || len(h.live.jobs) != 1 {
		t.Fatal("old account leaked or recording cancelled")
	}
	req.FollowEdit.Always = true
	h.handle(req)
	if h.book.rule("100", "22").Plan != "" || h.book.rule("200", "22").Plan != "" {
		t.Fatal("accepted stale command")
	}
}

func TestFollowHubResumesWaitingBookingAfterSleep(t *testing.T) {
	h, sent := newFollowFixture(t)
	now := time.Now().Unix()
	h.observe(map[string]followRoom{"11": {State: "offline"}}, now)
	h.handle(request{Action: "followEdit", ID: "100", Mode: "once", Record: "11"})
	h.observe(map[string]followRoom{"11": {State: "network"}}, now+180)
	if len(h.live.jobs) != 0 || !h.needed() || slices.ContainsFunc(*sent, func(v view) bool { return v.Status == "followNotice" }) {
		t.Fatal("lost connection should neither record nor pause a waiting reservation")
	}
	h.handle(request{Action: "followView", ID: "100", Mode: "close"})
	s := followRoom{Room: "303", State: "online", Start: now + 100}
	h.observe(map[string]followRoom{"11": s}, now+36*3600)
	if len(h.live.jobs) != 1 || h.book.rule("100", "11").Bound != s.key() {
		t.Fatal("did not record first live broadcast seen after sleep in tray")
	}
}

func TestFollowDesktopLifetime(t *testing.T) {
	h, _ := newFollowFixture(t)
	create := func(run string) *followHub {
		hub := newFollowHub(t.Context(), h.paths, h.live, func(view) {})
		hub.handle(request{Action: "followAccount", FollowRun: run, ID: "100"})
		t.Cleanup(hub.close)
		return hub
	}
	const first = "11112222333344445555666677778888"
	start := create(first)
	preferences := followRule{Star: true, Stopped: "301@999", followOptions: followOptions{Segment: 900}}
	start.book.set("100", "11", preferences)
	start.book.set("100", "22", followRule{Plan: "always"})
	start.visible = true
	start.people = map[string]followPerson{"11": {Mid: "11"}}
	start.rooms["11"] = followRoom{State: "offline"}
	start.handle(request{Action: "followEdit", ID: "100", Record: "11", Mode: "once"})
	start.handle(request{Action: "followView", ID: "100", Mode: "close"})
	start.handle(request{Action: "followAccount", ID: "200"})
	if start.book.rule("100", "11").Plan != "once" {
		t.Fatal("switching accounts removed a booking")
	}
	reconnected := create(first)
	if reconnected.book.rule("100", "11").Plan != "once" {
		t.Fatal("engine reconnect lost reservation")
	}
	reconnected.handle(request{Action: "followExit"})
	got, err := h.paths.loadFollowBook()
	if err != nil || got.rule("100", "11") != preferences || got.rule("100", "22").Plan != "always" {
		t.Fatal("exit should release once immediately and preserve stored preferences", err)
	}
}

func TestFollowStartupDiscardsOnlyStaleReservations(t *testing.T) {
	h, _ := newFollowFixture(t)
	legacy := `{"version":1,"settings":{"quality":"best","segment":300,"fallback":"strict","missed":"ask","hours":24},
	"accounts":{"100":{"11":{"plan":"once","paused":true,"booked":1234,"last":1300,"star":true,"segment":60},"22":{"plan":"always"}},
	"200":{"33":{"plan":"once","booked":1234,"last":1300,"bound":"301@1300","quality":"250"}}}}`
	if err := os.MkdirAll(h.paths.stateRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.paths.followPath(), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	load := func(run string) *followHub {
		fresh := newFollowHub(t.Context(), h.paths, h.live, func(view) {})
		fresh.handle(request{Action: "followAccount", FollowRun: run})
		t.Cleanup(fresh.close)
		return fresh
	}
	fresh := load("aaaa1111222233334444555566667777")
	b, err := h.paths.loadFollowBook()
	if err != nil || fresh.diskError != "" || b.Settings.Segment != 300 || b.Version != 3 || b.Settings.Priority != defaultFollowSettings().Priority ||
		b.rule("100", "11").Plan != "" || !b.rule("100", "11").Star || b.rule("100", "11").Segment != 60 || b.rule("100", "22").Plan != "always" ||
		b.rule("200", "33").Bound != "" || b.rule("200", "33").Plan != "" || b.rule("200", "33").Quality != "250" {
		t.Fatal("legacy migration lost preferences or restored bookings", err)
	}
	fresh.handle(request{Action: "followAccount", ID: "100"})
	fresh.visible = true
	fresh.people = map[string]followPerson{"11": {Mid: "11"}}
	fresh.rooms["11"] = followRoom{State: "offline"}
	fresh.handle(request{Action: "followEdit", ID: "100", Record: "11", Mode: "once"})
	if fresh.book.rule("100", "11").Plan != "once" {
		t.Fatal("could not make new booking")
	}
	next := load("bbbb1111222233334444555566667777")
	if next.book.rule("100", "11").Plan != "" || next.book.rule("100", "22").Plan != "always" {
		t.Fatal("new app launch after abnormal termination restored an old booking")
	}
}

func TestFollowFailedRosterDoesNotRemoveOrLaunch(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	h.book.set("100", "22", followRule{Plan: "always", Star: true})
	h.loadRoster()
	h.receivePage(request{Ticket: h.ticket, Page: 1, FollowPage: &followPage{Total: 2, More: true, Items: []followPerson{{Mid: "11"}}}}, now)
	h.observe(map[string]followRoom{"22": {Room: "301", State: "online", Start: now}}, now)
	if len(h.live.jobs) > 0 {
		t.Fatal("new launch before membership was confirmed")
	}
	h.receivePage(request{Ticket: h.ticket, Page: 2, FollowPage: &followPage{Error: "network"}}, now)
	if h.ready || h.book.rule("100", "22").Plan != "always" || h.readError == "" {
		t.Fatal("partial roster cleared a lasting rule")
	}
	h.loadRoster()
	h.receivePage(request{Ticket: h.ticket, Page: 1, FollowPage: &followPage{Total: 1, Items: []followPerson{{Mid: "11"}, {Mid: "33"}}}}, now)
	if h.ready || h.book.rule("100", "22").Plan != "always" {
		t.Fatal("inconsistent roster treated as proof of an unfollow")
	}
	h.loadRoster()
	h.receivePage(request{Ticket: h.ticket, Page: 1, FollowPage: &followPage{Total: 1, Items: []followPerson{{Mid: "11"}}}}, now)
	if !h.ready || h.book.rule("100", "22") != (followRule{Star: true}) {
		t.Fatal("confirmed unfollow should clear only the plan")
	}
}

func TestFollowUnknownStatusRetainsLastDisplayButNotPermission(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	room := followRoom{Room: "303", State: "online", Start: now, Title: "原场次"}
	h.observe(map[string]followRoom{"11": room}, now)
	h.book.set("100", "11", followRule{Plan: "once", Bound: room.key()})
	h.observe(map[string]followRoom{"11": {State: "network"}}, now+21)
	u := h.rooms["11"]
	if u.Room != "303" || u.Title != room.Title || u.State != "network" || u.key() != "" || h.start("11", h.rooms["11"], followOptions{}) == "" ||
		h.book.rule("100", "11").Bound != room.key() {
		t.Fatal("unknown status lost room controls or unlocked a new recording")
	}
}

func TestFollowFairPollingAndHiddenView(t *testing.T) {
	h, _ := newFollowFixture(t)
	for n := 200; n < 400; n++ {
		mid := strconv.Itoa(n)
		h.order = append(h.order, mid)
		h.next[mid] = 100
		h.people[mid] = followPerson{Mid: mid}
	}
	h.next["399"] = 90
	h.book.set("100", "311", followRule{Plan: "always"})
	h.book.set("100", "312", followRule{Plan: "once"})
	got := h.due(110)
	if len(got) != 50 || got[0] != "311" || !slices.Contains(got, "399") {
		t.Fatal("newer requests starved older checks", got)
	}
	h.visible = false
	if !slices.Equal(h.due(110), []string{"311", "312"}) {
		t.Fatal("hidden view polled people without active plans")
	}
	h.next["311"], h.next["312"] = 120, 120
	if len(h.due(110)) != 0 {
		t.Fatal("polled before deadline")
	}
}

func TestFollowVerifiedEndCleansBoundAndSuppressesStaleReplay(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	room := followRoom{Room: "303", State: "online", Start: now}
	h.book.set("100", "11", followRule{Plan: "once"})
	h.observe(map[string]followRoom{"11": room}, now)
	for id := range h.live.jobs {
		h.finished(view{ID: id, Phase: "done", LiveState: "offline"})
	}
	if h.book.rule("100", "11").Plan != "" {
		t.Fatal("confirmed end didn't immediately release booking")
	}
	h.live.close()
	h.observe(map[string]followRoom{"11": room}, now+1)
	if len(h.live.jobs) > 0 {
		t.Fatal("stale live summary re-launched a finished show")
	}
}

func TestFollowSkipReportedWithoutChangingForeground(t *testing.T) {
	h, _ := newFollowFixture(t)
	c := liveCatalogFixture()
	h.live.catalog = &c
	now := time.Now().Unix()
	s := followRoom{Room: "321", State: "online", Start: now}
	h.book.set("100", "11", followRule{Plan: "always"})
	h.observe(map[string]followRoom{"11": s}, now)
	var sent view
	for id, job := range h.live.jobs {
		v := view{ID: id, Status: "live", LiveID: s.Room, Phase: "failed", LiveState: "quality", Message: "指定画质不可用"}
		h.finished(v)
		h.live.receive(v, func(out view) { sent = out })
		<-job.done
	}
	if sent.LiveState != "quality" || c.rows[0].item.LiveState != "online" {
		t.Fatal("skip was mislabeled or invalidated the search")
	}
	b, err := h.paths.loadFollowBook()
	if err != nil || b.rule("100", "11").Stopped != s.key() || b.rule("100", "11").Plan != "always" {
		t.Fatal("did not preserve skip across restarts")
	}
	h.book = b
	h.observe(map[string]followRoom{"11": s}, now+3600)
	if len(h.live.jobs) != 0 {
		t.Fatal("strict quality rule retried a skipped show")
	}
	s.Start += 3601
	h.observe(map[string]followRoom{"11": s}, now+3602)
	if len(h.live.jobs) != 1 {
		t.Fatal("skip also prevented the next broadcast")
	}
}

func TestFollowQualitySkipConsumesOnlyTheBoundBooking(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	room := followRoom{Room: "321", State: "online", Start: now}
	h.book.set("100", "11", followRule{Plan: "once", Star: true, followOptions: followOptions{Quality: "150"}})
	h.observe(map[string]followRoom{"11": room}, now)
	if len(h.live.jobs) != 1 || h.book.rule("100", "11").Bound != room.key() {
		t.Fatal("booking did not bind its first show")
	}
	for id := range h.live.jobs {
		h.finished(view{ID: id, Phase: "failed", LiveState: "quality", Message: "无匹配画质"})
	}
	r := h.book.rule("100", "11")
	if r.Plan != "" || r.Bound != "" || r.Stopped != room.key() || !r.Star || r.Quality != "150" {
		t.Fatalf("lost stored preferences or retained a skipped booking: %+v", r)
	}
	h.live.close()
	room.Start += 3600
	h.observe(map[string]followRoom{"11": room}, now+3600)
	if len(h.live.jobs) > 0 {
		t.Fatal("a skipped booking must not roll over")
	}
}

func TestFollowDoesNotLaunchRepeatedBlockedJobs(t *testing.T) {
	h, _ := newFollowFixture(t)
	now := time.Now().Unix()
	s := followRoom{Room: "321", State: "online", Start: now}
	h.book.set("100", "11", followRule{Plan: "always"})
	h.observe(map[string]followRoom{"11": s}, now)
	for id := range h.live.jobs {
		h.finished(view{ID: id, Phase: "failed", LiveState: "denied", Message: "直播间受限"})
	}
	h.live.close()
	h.observe(map[string]followRoom{"11": s}, now+3600)
	if len(h.live.jobs) != 0 || h.failures["11"].reason == "" {
		t.Fatal("blocked show was polled for a new media attempt")
	}
}
