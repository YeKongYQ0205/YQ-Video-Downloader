package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var dyPullHost = regexp.MustCompile(`^pull-[a-z0-9-]+\.douyincdn\.com$`)
var dyPullPath = regexp.MustCompile(`^/third(?:game)?/stream-[a-zA-Z0-9_-]+\.flv$`)
var dyFliveHost = regexp.MustCompile(`^pull-[a-z0-9-]+\.flive\.douyincdn\.com$`)
var dyFlivePath = regexp.MustCompile(`^/media/stream-[a-zA-Z0-9_-]+\.flv$`)
var dyByteNode = regexp.MustCompile(`^(?:[0-9]{1,3}-){3}[0-9]{1,3}\.bytefcdnrd\.com$`)
var dyRelayNode = regexp.MustCompile(`^(?:r[jlq][0-9]{1,5}n\.jomodns\.com|[0-9a-f]{32}\.v\.smtcdns\.net)$`)

// A regional node may only deliver the exact stream redirected by the
// Douyin pull host. Shared CDNs are never standalone sources or redirectors.
func dyDeliveryNode(from, to *url.URL) bool {
	path := from.EscapedPath()
	if !dyTrustedURL(to.String(), "bytefcdnrd.com", "jomodns.com", "smtcdns.net") {
		return false
	}
	if dyFliveHost.MatchString(from.Host) && dyFlivePath.MatchString(path) {
		return dyByteNode.MatchString(to.Host) && to.EscapedPath() == path
	}
	if !dyPullHost.MatchString(from.Host) || !dyPullPath.MatchString(path) {
		return false
	}
	return dyByteNode.MatchString(to.Host) && to.EscapedPath() == path ||
		dyRelayNode.MatchString(to.Host) && to.EscapedPath() == "/"+from.Host+path
}

type dyLiveTier struct {
	Key              string `json:"sdk_key"`
	Level            int
	Name, Resolution string
	Disable          json.RawMessage
}

type dyPull struct {
	FLV  map[string]string `json:"flv_pull_url"`
	Core struct {
		Pull struct {
			Stream  json.RawMessage `json:"stream_data"`
			Options struct {
				Qualities []dyLiveTier
			}
		} `json:"pull_data"`
	} `json:"live_core_sdk_data"`
}

type dyLiveImage struct {
	URLs []string `json:"url_list"`
}

func dyLivePicture(images ...dyLiveImage) string {
	for _, image := range images {
		for _, u := range image.URLs {
			if validThumbnail(u) && dyTrustedURL(u, "douyinpic.com", "douyinpic.cn", "byteimg.com", "douyincdn.com", "pstatp.com") {
				return u
			}
		}
	}
	return ""
}

type dyLiveOwner struct {
	Nickname string
	Thumb    dyLiveImage `json:"avatar_thumb"`
	Medium   dyLiveImage `json:"avatar_medium"`
	Large    dyLiveImage `json:"avatar_large"`
}

type dyRoomInfo struct {
	WebID     json.Number     `json:"web_rid"`
	RoomID    json.RawMessage `json:"roomId"`
	Anchor    dyLiveOwner
	WebStream dyPull `json:"web_stream_url"`
	Room      struct {
		ID     string `json:"id_str"`
		Title  string
		Status *int
		Owner  dyLiveOwner
		Cover  dyLiveImage
		Paid   struct {
			Kind json.RawMessage `json:"paid_type"`
		} `json:"paid_live_data"`
		Private   json.RawMessage `json:"is_private"`
		Protected json.RawMessage `json:"is_protected"`
		Preview   json.RawMessage `json:"is_preview"`
		Trial     json.RawMessage `json:"is_trial"`
		AllowPlay json.RawMessage `json:"allow_play"`
		CanPlay   json.RawMessage `json:"can_play"`
		Stream    dyPull          `json:"stream_url"`
	}
}

func douyinLiveInfo(ctx context.Context, r liveRoom) liveInfo {
	raw, problem := liveMetadata(ctx, r.page(), dyLiveBase, 10<<20)
	if problem != "" {
		return liveInfo{liveRoom: r, problem: problem}
	}
	return readDouyinRoom(r, raw)
}

// Only decode the room data embedded in the public page. Never evaluate site
// scripts, inspect a browser profile, or hand a remote URL to a media process.
func dyLiveChunks(raw []byte, prefix string) []byte {
	z := html.NewTokenizer(bytes.NewReader(raw))
	var chunks bytes.Buffer
	for t := z.Next(); t != html.ErrorToken; t = z.Next() {
		if t != html.StartTagToken {
			continue
		}
		name, attr := z.TagName()
		if string(name) != "script" {
			continue
		}
		render := false
		for attr {
			var k, v []byte
			k, v, attr = z.TagAttr()
			if string(k) == "id" && string(v) == "RENDER_DATA" {
				render = true
			}
		}
		if z.Next() != html.TextToken {
			continue
		}
		body := z.Text()
		if render {
			if obj, err := url.PathUnescape(string(body)); err == nil {
				chunks.WriteString(obj)
			}
			continue
		}
		if json.Valid(body) && bytes.Contains(body, []byte(`"roomStore"`)) {
			chunks.Write(body)
			continue
		}
		// The bootstrap and several data records can share one script.
		// Advance past the entire decoded array so a title containing the
		// marker is never mistaken for another push.
		for {
			_, after, ok := bytes.Cut(body, []byte(prefix))
			if !ok {
				break
			}
			var data []json.RawMessage
			var text string
			decoder := json.NewDecoder(bytes.NewReader(after))
			if decoder.Decode(&data) != nil {
				break
			}
			body = after[decoder.InputOffset():]
			if len(data) > 1 && json.Unmarshal(data[1], &text) == nil {
				chunks.WriteString(text)
			}
		}
	}
	return chunks.Bytes()
}

// A mobile share names a single broadcast. Resolve its owner's web room
// only, then make sure that very broadcast is still on the air.
func douyinLiveShare(ctx context.Context, id string) inspection {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	raw, problem := liveMetadata(ctx, dyReflowBase+id, dyLiveBase, 3<<20)
	if problem != "" {
		return inspection{warning: liveSourceMessage(problem)}
	}
	remaining := dyLiveChunks(raw, "__rsc_f.push(")
	for len(remaining) > 0 {
		// Text records are byte-counted. They can contain line breaks and
		// the next record may start immediately after the text.
		_, body, ok := bytes.Cut(remaining, []byte(":"))
		if !ok || len(body) == 0 {
			break
		}
		if body[0] == 'T' {
			_, remaining = dyTextRecord(body[1:])
			continue
		}
		payload, rest, _ := bytes.Cut(body, []byte("\n"))
		remaining = rest
		var fields []json.RawMessage
		if json.Unmarshal(payload, &fields) != nil || len(fields) < 4 {
			continue
		}
		var page struct {
			Data struct {
				Room struct {
					ID    string `json:"idStr"`
					Owner struct {
						WebID json.Number `json:"webRid"`
					}
				}
			}
		}
		if json.Unmarshal(fields[3], &page) != nil || page.Data.Room.ID != id {
			continue
		}
		webID := page.Data.Room.Owner.WebID.String()
		if !dyIDPattern.MatchString(webID) {
			continue
		}
		info := liveRoom{liveDouyin, webID}.lookup(ctx, "")
		if info.problem == "" && info.session != id {
			info.problem = "changed"
			info.variants = nil
		}
		return info.inspection()
	}
	return inspection{warning: "无法确认这场抖音直播，请粘贴直播间完整链接。"}
}

func readDouyinRoom(r liveRoom, raw []byte) liveInfo {
	l := liveInfo{liveRoom: r, problem: "unavailable"}
	data := dyLiveChunks(raw, "__pace_f.push(")
	remaining := data
	// Multiple server-rendered chunks may contain an empty placeholder before
	// the requested room. Ignore recommendation cards and other room numbers.
	for attempt := 0; attempt < 24; attempt++ {
		_, after, ok := bytes.Cut(remaining, []byte(`"roomStore"`))
		if !ok {
			break
		}
		remaining = after
		after = bytes.TrimSpace(after)
		if len(after) < 2 || after[0] != ':' {
			continue
		}
		var store struct {
			Info dyRoomInfo `json:"roomInfo"`
		}
		if json.NewDecoder(bytes.NewReader(after[1:])).Decode(&store) != nil {
			continue
		}
		info := store.Info
		if info.WebID.String() == "" {
			continue
		}
		if info.WebID.String() != r.id {
			l.problem = "changed"
			continue
		}
		room := info.Room
		l.title = room.Title
		l.author = cmp.Or(room.Owner.Nickname, info.Anchor.Nickname)
		l.cover = dyLivePicture(room.Cover)
		l.avatar = dyLivePicture(room.Owner.Thumb, room.Owner.Medium, room.Owner.Large, info.Anchor.Thumb, info.Anchor.Medium, info.Anchor.Large)
		// Native download and recording options do not describe playback access.
		if dyEnabled(room.Paid.Kind) || dyEnabled(room.Private) || dyEnabled(room.Protected) ||
			dyEnabled(room.Preview) || dyEnabled(room.Trial) || dyLiveDisallowed(room.AllowPlay) || dyLiveDisallowed(room.CanPlay) {
			l.problem = "denied"
			return l
		}
		if room.Status == nil {
			continue // an unpopulated store does not confirm the end of a show
		}
		if *room.Status != 2 {
			l.problem = "offline"
			return l
		}
		// The optional outer ID can be an empty string, even when the
		// nested room has a valid id_str. Do not lose the room's access
		// flags or offline status to a numeric decode of that placeholder.
		var outer json.Number
		if len(info.RoomID) != 0 && string(info.RoomID) != `""` && json.Unmarshal(info.RoomID, &outer) != nil {
			l.problem = "changed"
			return l
		}
		l.session = cmp.Or(room.ID, outer.String())
		if l.session == "" {
			l.problem = "unavailable"
			continue
		}
		if !dyIDPattern.MatchString(l.session) || outer != "" && l.session != outer.String() {
			l.problem = "changed"
			return l
		}
		l.problem = ""
		stream := room.Stream
		if len(stream.Core.Pull.Stream) == 0 && len(stream.Core.Pull.Options.Qualities) == 0 && len(stream.FLV) == 0 {
			stream = info.WebStream
		}
		l.addDouyinStreams(stream, data)
		if len(l.variants) == 0 {
			l.problem = "unavailable"
		}
		return l
	}
	if bytes.Contains(raw, []byte("安全验证")) || bytes.Contains(raw, []byte("验证后继续")) || bytes.Contains(raw, []byte("登录后观看")) {
		l.problem = "verify"
	}
	return l
}

var dyStreamRef = regexp.MustCompile(`^\$[a-f0-9]{1,8}$`)
var dyTextStart = regexp.MustCompile(`(?:^|[\n}\]])([a-f0-9]{1,8}):T`)

func dyStreamJSON(raw json.RawMessage, data []byte) []byte {
	if len(raw) == 0 || raw[0] != '"' {
		return raw
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return nil
	}
	if !dyStreamRef.MatchString(text) {
		return []byte(text)
	}
	// A long stream description can be split across script elements. Its text
	// record uses a hex UTF-8 byte length rather than a rune count.
	// A reference to $a must not pick up $1a. Skip the whole text record,
	// including any record-like strings inside the other stream's payload.
	for len(data) > 0 {
		m := dyTextStart.FindSubmatchIndex(data)
		if m == nil {
			break
		}
		content, rest := dyTextRecord(data[m[1]:])
		if string(data[m[2]:m[3]]) == text[1:] {
			return content
		}
		data = rest
	}
	return nil
}

func dyTextRecord(block []byte) ([]byte, []byte) {
	size, body, ok := bytes.Cut(block, []byte(","))
	if !ok || len(size) > 8 {
		return nil, nil
	}
	n, err := strconv.ParseUint(string(size), 16, 32)
	if err != nil || n > uint64(len(body)) || n > 2<<20 {
		return nil, nil
	}
	return body[:n], body[n:]
}
func dyLiveDisallowed(raw json.RawMessage) bool {
	switch string(raw) {
	case "", "null", "true", "1", `"1"`, `"true"`:
		return false
	}
	return true
}
func dyEnabled(raw json.RawMessage) bool {
	switch string(raw) {
	case "", "null", "false", "0", `"0"`, `"false"`:
		return false
	}
	return true
}
func (l *liveInfo) addDouyinStreams(st dyPull, data []byte) {
	pull := st.Core.Pull
	var core struct {
		Data map[string]struct {
			Main struct {
				Flv             string
				Encryption      json.RawMessage `json:"enableEncryption"`
				EncryptionSnake json.RawMessage `json:"enable_encryption"`
			}
		}
	}
	if len(pull.Stream) > 0 && string(pull.Stream) != "null" && string(pull.Stream) != `""` {
		if json.Unmarshal(dyStreamJSON(pull.Stream, data), &core) != nil || core.Data == nil {
			return
		}
	}
	levels := pull.Options.Qualities
	slices.SortStableFunc(levels, func(a, b dyLiveTier) int { return cmp.Compare(b.Level, a.Level) })
	allowed := map[string]string{"origin": "原画", "uhd": "蓝光", "hd": "超清", "sd": "高清", "ld": "标清", "md": "流畅"}
	keys := map[string]string{"origin": "ORIGIN", "uhd": "FULL_HD1", "hd": "HD1", "sd": "SD1", "ld": "SD2", "md": "LD1"}
	if len(levels) == 0 {
		for _, key := range []string{"origin", "uhd", "hd", "sd", "ld", "md"} {
			levels = append(levels, dyLiveTier{Key: key})
		}
	}
	for _, q := range levels {
		key := q.Key
		if allowed[key] == "" {
			continue
		}
		src := core.Data[key].Main
		if dyEnabled(q.Disable) || dyEnabled(src.Encryption) || dyEnabled(src.EncryptionSnake) {
			continue
		}
		label := cmp.Or(q.Name, allowed[key])
		if w, h, ok := strings.Cut(q.Resolution, "x"); ok {
			a, _ := strconv.Atoi(w)
			b, _ := strconv.Atoi(h)
			if a > 0 && b > 0 && max(a, b) <= 16384 {
				label += fmt.Sprintf(" · %dp", min(a, b))
			}
		}
		l.add(key, label, src.Flv, st.FLV[keys[key]])
	}
}
