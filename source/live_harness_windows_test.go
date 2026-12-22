//go:build windows && uitest

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func followFixture(r *http.Request, root, phase string, base int64) string {
	flag, _ := os.ReadFile(filepath.Join(root, "follow-stage.txt"))
	online := func(mid int) int {
		if mid == 202 && strings.TrimSpace(string(flag)) == "batch-partial" {
			return 0
		}
		if mid >= 200 && mid <= 203 || mid == 204 && strings.TrimSpace(string(flag)) == "open" ||
			phase == "follow-restart" && (mid == 205 || mid == 206) {
			return 1
		}
		return 0
	}
	start := func(mid int) int64 { return base + int64((mid%8)*565) }
	q := r.URL.Query()
	if r.URL.Path == "/room/v1/Room/get_status_info_by_uids" {
		if strings.TrimSpace(string(flag)) == "batch-none" && len(q["uids[]"]) == 3 {
			_ = os.WriteFile(filepath.Join(root, "follow-stage.txt"), nil, 0600)
			online = func(int) int { return 0 }
		}
		entries := map[string]any{}
		for _, id := range q["uids[]"] {
			mid, _ := strconv.Atoi(id)
			entries[id] = map[string]any{"uid": mid, "room_id": mid + 1000, "live_status": online(mid), "live_time": start(mid),
				"title":           []string{"沿着海岸线走到灯塔", "今晚一起看星空", "在图书馆读一本好书", "用镜头记录城市的清晨", "山川与森林 · 水彩风景", "晚风下的街区", "山间邮局的春天", "一起做一顿家常菜"}[mid%8],
				"cover_from_user": fmt.Sprintf("https://i0.hdslb.com/bfs/yq-test/%d.svg?test-private", mid%8)}
		}
		body, _ := json.Marshal(map[string]any{"code": 0, "data": entries})
		return string(body)
	}
	room, _ := strconv.Atoi(q.Get("room_id"))
	mid := room - 1000
	if r.URL.Path == "/room/v1/Room/get_info" {
		return fmt.Sprintf(`{"code":0,"data":{"room_id":%d}}`, room)
	}
	body := liveBiliFixture(online(mid), "fixture-secret")
	return strings.NewReplacer(`"room_id":321`, fmt.Sprintf(`"room_id":%d,"uid":%d`, room, mid),
		`"live_time":123456`, fmt.Sprintf(`"live_time":%d`, start(mid)), "video.flv", fmt.Sprintf("%d.flv", mid)).Replace(body)
}

// Keep the release code, timers and FFmpeg pipes intact. Only the room
// endpoints and their synthetic non-musical FLV bodies are substituted.
func useLiveFixtures(t *testing.T, p locations, root, phase string) {
	saved := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = saved })
	var biliOpens, dyOpens, finishingRoom, followedOpens atomic.Int32
	base := time.Now().Unix() - 7800
	if strings.HasPrefix(phase, "follow-") {
		path := filepath.Join(root, "follow-start.txt")
		if b, err := os.ReadFile(path); err == nil {
			base, _ = strconv.ParseInt(string(b), 10, 64)
		} else if err := os.WriteFile(path, []byte(strconv.FormatInt(base, 10)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		host := r.URL.Hostname()
		switch host {
		case "127.0.0.1":
			return saved.RoundTrip(r)
		case "b23.tv", "v.douyin.com":
			next := "https://live.bilibili.com/6?from=discard"
			if host == "v.douyin.com" {
				next = dyReflowBase + "9876543210123456789?from=discard"
				if r.URL.Path == "/Ordinary/" {
					next = douyinBase + "7719846097094479154"
				}
			}
			res := liveResponse("")
			res.StatusCode = 302
			res.Header.Set("Location", next)
			return res, nil
		case "webcast.amemv.com":
			data, _ := json.Marshal([]any{1, `d:["$","$L",null,{"data":{"user":{"webRid":"77"},"room":{"idStr":"9876543210123456789","owner":{"webRid":"321"}}}}]`})
			return liveResponse("<script>self.__rsc_f.push(" + string(data) + ")</script>"), nil
		case "api.live.bilibili.com":
			if strings.HasPrefix(phase, "follow-") {
				return liveResponse(followFixture(r, root, phase, base)), nil
			}
			if r.URL.Path == "/room/v1/Room/get_info" {
				return liveResponse(`{"code":0,"data":{"room_id":321,"title":"城市风光 · 江畔日落","uname":"江畔摄影","face":"https://i0.hdslb.com/bfs/yq-test/4.svg","user_cover":"https://i0.hdslb.com/bfs/yq-test/0.svg"}}`), nil
			}
			return liveResponse(liveBiliFixture(1, "fixture-secret")), nil
		case "live.douyin.com":
			id := strings.Trim(r.URL.Path, "/")
			if id == "999" || id == "555" && finishingRoom.Add(1) > 1 {
				return liveResponse(livePage(id, 4, "{}")), nil
			}
			if id == "222" {
				return liveResponse("安全验证"), nil
			}
			page := livePage(id, 2, fmt.Sprintf(`{"flv_pull_url":{"HD1":"https://pull-flv-t13.douyincdn.com/thirdgame/stream-%s_hd.flv?token=fixture-secret","SD1":"https://pull-flv-t13.douyincdn.com/thirdgame/stream-%s_sd.flv?token=fixture-secret"}}`, id, id))
			// Playback remains available when the page hides its own save actions.
			const active = `\"status\":2`
			page = strings.Replace(page, active, active+`,\"allow_record\":false,\"allow_download\":false,\"can_play\":true`, 1)
			return liveResponse(page), nil
		case "pull-flv-t13.douyincdn.com":
			// The delivery host binds its route to both the original pull host
			// and the chosen rendition. Never expose this address to the UI.
			res := liveResponse("")
			res.StatusCode = http.StatusFound
			res.Header.Set("Location", "https://rq110n.jomodns.com/"+host+r.URL.EscapedPath()+"?token=fixture-secret")
			return res, nil
		case "stream.bilivideo.com", "rq110n.jomodns.com":
			args := []string{"-nostdin", "-v", "error", "-re", "-f", "lavfi", "-i", "testsrc2=s=480x270:r=15", "-f", "lavfi", "-i", "anullsrc=sample_rate=44100:channel_layout=stereo", "-c:v", "libopenh264", "-b:v", "580k", "-g", "15", "-threads", "2", "-c:a", "aac"}
			if host == "stream.bilivideo.com" {
				if biliOpens.Add(1) == 1 && phase == "douyin-record" {
					args = append(args, "-t", "4")
				}
				if phase == "follow-live" && r.URL.Path == "/live/204.flv" {
					args = append(args, "-t", "6")
				}
			} else {
				dyOpens.Add(1)
				if phase == "douyin-record" && strings.Contains(r.URL.Path, "/stream-765_") && followedOpens.Add(1) == 1 {
					args = append(args, "-t", "4")
				}
			}
			cmd := dyTool(r.Context(), p, "ffmpeg", append(args, "-f", "flv", "pipe:1")...)
			rd, wr := io.Pipe()
			cmd.Stdout = wr
			if err := cmd.Start(); err != nil {
				rd.Close()
				wr.Close()
				return nil, err
			}
			go func() { _ = cmd.Wait(); _ = wr.Close() }()
			res := liveResponse("")
			res.Body = rd
			return res, nil
		}
		return nil, fmt.Errorf("unexpected fixture host")
	})
	t.Cleanup(func() {
		if strings.HasPrefix(phase, "follow-") {
			return
		}
		_ = os.WriteFile(filepath.Join(root, "live-counts.txt"), []byte(fmt.Sprintf("bili=%d dy=%d", biliOpens.Load(), dyOpens.Load())), 0600)
	})
}
