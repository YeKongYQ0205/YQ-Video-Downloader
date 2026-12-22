package main

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

func reviewedRooms(t *testing.T, raw string) (*followHub, *[]view) {
	t.Helper()
	h, sent := newFollowFixture(t)
	h.rooms["11"] = followRoom{Room: "301", State: "online", Start: 150}
	h.rooms["22"] = followRoom{Room: "302", State: "online", Start: 160}
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/room/v1/Room/get_status_info_by_uids" {
			return liveResponse(raw), nil
		}
		<-r.Context().Done()
		return nil, io.EOF
	})
	return h, sent
}

const reviewedStart = `{"action":"followStart","id":"100","mode":"batch","ticket":7,"records":["11","22"],"followSessions":{"11":"301@150","22":"302@160"},"followEdit":{"segment":900}}`

func finishChecked(t *testing.T, h *followHub) {
	t.Helper()
	select {
	case rooms := <-h.checked:
		h.finishReview(rooms)
	case <-time.After(2 * time.Second):
		t.Fatal("no batch recheck")
	}
}

func batchRequest(t *testing.T, body string) request {
	t.Helper()
	var req request
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestFollowBatchRejectsUnreviewedSessions(t *testing.T) {
	h, sent := newFollowFixture(t)
	h.rooms["11"] = followRoom{Room: "301", State: "online", Start: 151}
	for _, data := range []string{
		`{"action":"followStart","id":"100","mode":"batch","records":["11"],"followSessions":{"11":"301@150"}}`,
		`{"action":"followStart","id":"100","mode":"batch","records":["11"],"followSessions":{"11":"301@151"},"followEdit":{"segment":42}}`,
		`{"action":"followStart","id":"100","mode":"batch","records":["11"],"followSessions":{"11":"301@151"},"followEdit":{"ticket":89}}`,
		`{"action":"followStart","id":"100","mode":"batch","records":["11","11"],"followSessions":{"11":"301@151"}}`,
	} {
		h.handle(batchRequest(t, data))
		last := (*sent)[len(*sent)-1]
		if len(h.live.jobs) != 0 || last.Status != "followBatch" || last.Completed != 0 {
			t.Fatal("unreviewed broadcast or untrusted settings were submitted")
		}
	}
}

func TestFollowBatchUsesTemporarySettings(t *testing.T) {
	h, sent := reviewedRooms(t, `{"code":0,"data":{"11":{"uid":11,"room_id":301,"live_status":1,"live_time":150},"22":{"uid":22,"room_id":302,"live_status":1,"live_time":160}}}`)
	h.book.set("100", "11", followRule{followOptions: followOptions{Segment: 60, Quality: "250", Folder: t.TempDir()}})
	h.handle(batchRequest(t, reviewedStart))
	finishChecked(t, h)
	for _, j := range h.live.jobs {
		if j.settings.Segment != 900 || j.mid == "11" && (j.settings.Quality != "250" || j.settings.Folder != h.book.rule("100", "11").Folder) ||
			j.mid == "22" && (j.settings.Quality != "" || j.settings.priority != h.book.Settings.Priority || j.settings.Folder != h.root) {
			t.Fatal("per-field defaults did not match preview")
		}
	}
	for _, v := range *sent {
		if v.Status == "live" && v.Segment != 900 {
			t.Errorf("ignored temporary segment for %s", v.LiveID)
		}
	}
	if len(h.live.jobs) != 2 || h.book.rule("100", "11").Segment != 60 || h.book.Settings.Segment != 600 {
		t.Fatal("overrides leaked or batch did not start")
	}
}

func TestFollowBatchReturnsPerCreatorFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		code      string
		completed int
	}{
		{"partial", `{"code":0,"data":{"11":{"uid":11,"room_id":301,"live_status":1,"live_time":150},"22":{"uid":22,"room_id":302,"live_status":0}}}`, 1},
		{"changed", `{"code":0,"data":{"11":{"uid":11,"room_id":301,"live_status":1,"live_time":151},"22":{"uid":22,"room_id":302,"live_status":0}}}`, 0},
		{"unavailable", `{"code":-352}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, sent := reviewedRooms(t, tc.code)
			h.handle(batchRequest(t, reviewedStart))
			finishChecked(t, h)
			v := (*sent)[len(*sent)-1]
			if v.Status != "followBatch" || v.Ticket != 7 || v.Mode != "batch" || v.Completed != tc.completed || len(h.live.jobs) != tc.completed ||
				len(v.FollowFailures) != 2-tc.completed || v.FollowFailures[v.Failed-1].Mid != "22" || v.FollowFailures[0].Message == "" {
				t.Error("failed to report rejected rooms or recorded a changed session")
			}
		})
	}
}

func TestFollowBatchKeepsFourOfFiveWithTheirOwnSettings(t *testing.T) {
	h, sent := reviewedRooms(t, `{"code":0,"data":{
		"11":{"uid":11,"room_id":301,"live_status":1,"live_time":150},
		"22":{"uid":22,"room_id":302,"live_status":1,"live_time":160},
		"33":{"uid":33,"room_id":303,"live_status":0},
		"44":{"uid":44,"room_id":304,"live_status":1,"live_time":180},
		"55":{"uid":55,"room_id":305,"live_status":1,"live_time":190}
	}}`)
	req := batchRequest(t, reviewedStart)
	req.FollowEdit = &followEdit{}
	for mid, room := range map[string]followRoom{
		"33": {Room: "303", Start: 170, State: "online"},
		"44": {Room: "304", Start: 180, State: "online"},
		"55": {Room: "305", Start: 190, State: "online"},
	} {
		h.people[mid] = followPerson{Mid: mid, Name: mid}
		h.rooms[mid] = room
		req.Records = append(req.Records, mid)
		req.FollowSessions[mid] = room.key()
	}
	h.book.set("100", "11", followRule{followOptions: followOptions{Quality: "250"}})
	h.book.set("100", "44", followRule{followOptions: followOptions{Segment: 60}})
	h.book.set("100", "55", followRule{followOptions: followOptions{Folder: t.TempDir()}})
	h.handle(req)
	finishChecked(t, h)
	got := (*sent)[len(*sent)-1]
	if got.Completed != 4 || len(h.live.jobs) != 4 || len(got.FollowFailures) != 1 ||
		got.FollowFailures[0] != (followIssue{Mid: "33", Message: "已下播"}) {
		t.Fatal("a single unavailable broadcaster should not block the remaining four")
	}
	for _, job := range h.live.jobs {
		if job.mid == "33" || job.settings != h.book.rule("100", job.mid).effective(h.book.Settings, h.root) {
			t.Fatal("batch lost an individual preference or switched broadcasts")
		}
	}
}

func TestFollowBatchSkipsAJobStartedDuringConfirmation(t *testing.T) {
	h, sent := reviewedRooms(t, `{"code":0,"data":{"11":{"uid":11,"room_id":301,"live_status":1,"live_time":150},"22":{"uid":22,"room_id":302,"live_status":1,"live_time":160}}}`)
	h.handle(batchRequest(t, reviewedStart))
	if reason := h.start("11", h.rooms["11"], followOptions{}); reason != "" {
		t.Fatal(reason)
	}
	finishChecked(t, h)
	got := (*sent)[len(*sent)-1]
	if got.Completed != 1 || len(h.live.jobs) != 2 || len(got.FollowFailures) != 1 ||
		got.FollowFailures[0] != (followIssue{Mid: "11", Message: "已在录制"}) {
		t.Fatal("must not replace or start another job for the same broadcast")
	}
}

func TestFollowBatchCancelOnAccountChange(t *testing.T) {
	h, sent := reviewedRooms(t, `{"code":0,"data":{"11":{"uid":11,"room_id":301,"live_status":1,"live_time":150}}}`)
	h.handle(batchRequest(t, reviewedStart))
	pending := h.checked
	h.handle(request{Action: "followAccount", ID: "101"})
	select {
	case rooms := <-pending:
		h.finishReview(rooms)
	case <-time.After(2 * time.Second):
		t.Fatal("owner switch did not release the review")
	}
	if len(h.live.jobs) != 0 || h.checked != nil || h.review != nil || (*sent)[len(*sent)-1].Status != "followBatch" {
		t.Fatal("completed review leaked across accounts")
	}
}

func TestFollowBatchFolderIsOnlyUsedForThisSubmission(t *testing.T) {
	h, _ := reviewedRooms(t, `{"code":0,"data":{"11":{"uid":11,"room_id":301,"live_status":1,"live_time":150}}}`)
	dir := t.TempDir()
	choice := h.folderChoice(request{Action: "followChoose", Record: "batch", ID: "100"}, folderResult{folder: dir})
	if choice.Ticket <= 0 || choice.Folder != dir {
		t.Fatal("could not select temporary destination")
	}
	req := batchRequest(t, reviewedStart)
	req.FollowEdit.Ticket = choice.Ticket
	req.FollowEdit.Quality = "150"
	h.handle(req)
	finishChecked(t, h)
	if len(h.live.jobs) != 1 {
		t.Fatal("eligible room not submitted")
	}
	for _, j := range h.live.jobs {
		if j.settings.Folder != dir || j.settings.Quality != "150" {
			t.Fatal("temporary directory or quality ignored")
		}
	}
	if h.book.Settings.Folder != "" || h.book.rule("100", "11").Folder != "" || h.draft.folder != "" {
		t.Fatal("temporary path retained")
	}
}
