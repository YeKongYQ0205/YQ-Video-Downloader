package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type followPerson struct {
	Mid  string `json:"mid"`
	Name string `json:"name"`
	Face string `json:"face,omitempty"`
}

const followBatchSize = 50

var followID = regexp.MustCompile(`^[1-9][0-9]{0,15}$`)
var followImageHost = regexp.MustCompile(`^[a-z0-9-]+\.hdslb\.com$`)

func followImage(raw string) string {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u := webURL(raw)
	if u == nil || !followImageHost.MatchString(u.Host) || len(u.EscapedPath()) > 900 {
		return ""
	}
	return "https://" + u.Host + u.EscapedPath()
}

// The list endpoint gives display metadata only. Re-check the canonical
// room, owner and broadcast at capture time, before opening a media stream.
func lookupFollowRooms(ctx context.Context, mids []string) map[string]followRoom {
	result := make(map[string]followRoom, len(mids))
	if len(mids) == 0 || len(mids) > followBatchSize {
		return result
	}
	q := url.Values{}
	for _, id := range mids {
		if !followID.MatchString(id) {
			return result
		}
		q.Add("uids[]", id)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, problem := liveMetadata(ctx, biliLiveAPI+"room/v1/Room/get_status_info_by_uids?"+q.Encode(), biliLiveBase, 2<<20)
	var response struct {
		Code *int
		Data json.RawMessage
	}
	var entries map[string]json.RawMessage
	if problem == "" {
		if json.Unmarshal(data, &response) != nil || response.Code == nil || *response.Code != 0 ||
			!bytes.Equal(response.Data, []byte("[]")) && (json.Unmarshal(response.Data, &entries) != nil || entries == nil) {
			problem = "unknown"
			if response.Code != nil && (*response.Code == -352 || *response.Code == -412 || *response.Code == -429) {
				problem = "verify"
			}
		}
	}
	for _, mid := range mids {
		if problem != "" {
			result[mid] = followRoom{State: problem}
			continue
		}
		raw, ok := entries[mid]
		if !ok {
			result[mid] = followRoom{State: "absent"}
			continue
		}
		var d struct {
			UID             int64
			Room            int64 `json:"room_id"`
			Status          *int  `json:"live_status"`
			Start           int64 `json:"live_time"`
			Title, Keyframe string
			Uname, Face     string
			Cover           string `json:"cover_from_user"`
		}
		room := followRoom{State: "unknown"}
		if json.Unmarshal(raw, &d) == nil && d.Room > 0 && d.Status != nil && strconv.FormatInt(d.UID, 10) == mid {
			room.Room = strconv.FormatInt(d.Room, 10)
			room.Title = cleanTitle(d.Title)
			room.author, room.avatar = cleanTitle(d.Uname), followImage(d.Face)
			room.Cover = cmp.Or(followImage(d.Cover), followImage(d.Keyframe))
			switch *d.Status {
			case 0, 2:
				room.State = "offline"
			case 1:
				if d.Start > 0 && d.Start <= time.Now().Unix()+300 {
					room.State, room.Start = "online", d.Start
				}
			}
		}
		result[mid] = room
	}
	return result
}
