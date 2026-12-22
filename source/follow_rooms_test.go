package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFollowRoomsVerifyOwnerAndExplicitState(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.live.bilibili.com" || r.URL.Path != "/room/v1/Room/get_status_info_by_uids" || r.Header.Get("Cookie") != "" || len(r.URL.Query()["uids[]"]) != 6 {
			t.Fatal("unexpected public status request")
		}
		return liveResponse(`{"code":0,"data":{
   "2":{"uid":2,"room_id":60,"live_status":1,"live_time":123456,"title":"  直播中 ","cover_from_user":"http://i0.hdslb.com/cover.jpg?private","extra":"private"},
   "3":{"uid":3,"room_id":70,"live_status":2,"keyframe":"https://untrusted.test/private"},
   "4":{"uid":999,"room_id":60,"live_status":1,"live_time":123456},
   "5":{"uid":5,"room_id":71,"live_time":123456},
   "6":{"uid":6,"room_id":72,"live_status":1}
  }}`), nil
	})
	x := lookupFollowRooms(t.Context(), []string{"2", "3", "4", "5", "6", "7"})
	if x["2"].key() != "60@123456" || x["2"].Title != "直播中" || x["2"].Cover != "https://i0.hdslb.com/cover.jpg" {
		t.Fatalf("incorrect normalized metadata %+v", x["2"])
	}
	if x["3"].State != "offline" || x["7"].State != "absent" {
		t.Fatal("replay or absent room handling")
	}
	for _, id := range []string{"4", "5", "6"} {
		if x[id].State != "unknown" {
			t.Fatalf("ambiguous state is not offline: %v", x[id])
		}
	}
	raw, _ := json.Marshal(x)
	if strings.Contains(string(raw), "private") {
		t.Fatal("raw response or query leaked")
	}
}

func TestFollowStatusFailureIsNotEndOfBroadcast(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, body := range []string{`{"code":-352}`, `{"code":0,"data":null}`, `{}`, `invalid`} {
		http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) { return liveResponse(body), nil })
		s := lookupFollowRooms(t.Context(), []string{"2"})["2"]
		if s.State != "network" && s.State != "verify" && s.State != "unknown" {
			t.Fatal("a failed check was interpreted as success", s)
		}
	}
}

func TestFollowEmptyRoomMap(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) { return liveResponse(`{"code":0,"data":[]}`), nil })
	if lookupFollowRooms(t.Context(), []string{"1"})["1"].State != "absent" {
		t.Fatal("no room must allow booking a future broadcast")
	}
}
