package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestLiveCanonicalPages(t *testing.T) {
	for _, raw := range []string{"https://live.bilibili.com/123", "https://live.bilibili.com/h5/123?source=a", "http://live.bilibili.com/blanc/123/"} {
		page := originalPage(raw)
		if page != "https://live.bilibili.com/123" || (mediaDetails{Page: page}).workID() != "123" {
			t.Errorf("unrecognized room: %s", raw)
		}
	}
}

func TestLiveCardsFromDirectLinks(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/room/v1/Room/get_info":
			return liveResponse(`{"code":0,"data":{"room_id":321,"uid":42,"title":"午后","user_cover":"//i0.hdslb.com/cover.jpg?private"}}`), nil
		case "/room/v1/Room/get_status_info_by_uids":
			return liveResponse(`{"code":0,"data":{"42":{"uid":42,"room_id":321,"live_status":1,"live_time":123456,"uname":"远山","face":"//i0.hdslb.com/profile.jpg?private"}}}`), nil
		default:
			return liveResponse(strings.Replace(liveBiliFixture(1, "private"), `"room_id":321`, `"room_id":321,"uid":42`, 1)), nil
		}
	})
	bili := inspect(t.Context(), locations{}, videoTarget{url: "https://live.bilibili.com/321"}, true, "").rows[0].item
	dy := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(`<script>{"roomStore":{"roomInfo":{"web_rid":"321","roomId":"1234567890","room":{"status":2,"id_str":"1234567890","title":"山峰","owner":{"nickname":"小天","avatar_thumb":{"url_list":["https://evil.invalid/a","https://p3.douyinpic.com/face.jpg"]}},"cover":{"url_list":["https://p3.douyinpic.com/scene.jpg"]},"stream_url":{"flv_pull_url":{"HD1":"https://foo.douyincdn.com/a.flv"}}}}}}</script>`))
	for _, tc := range []struct {
		item              itemView
		name, face, cover string
	}{
		{bili, "远山", "https://i0.hdslb.com/profile.jpg", "https://i0.hdslb.com/cover.jpg"},
		{dy.inspection().rows[0].item, "小天", "https://p3.douyinpic.com/face.jpg", "https://p3.douyinpic.com/scene.jpg"},
	} {
		v := tc.item
		if v.Author != tc.name || v.Thumbnail != tc.cover {
			t.Errorf("%s: incomplete or unfiltered live metadata", tc.name)
		}
		p, _ := parallelFixture(t)
		m := liveManager{}
		ctx, stop := context.WithCancel(t.Context())
		stop()
		m.launch(ctx, p, p.root, liveRoom{v.Source, v.LiveID}, v, liveOptions{Quality: "best", Segment: 60}, func(s view) {
			data, _ := json.Marshal(s)
			var got struct{ Avatar, Author, Thumbnail string }
			if json.Unmarshal(data, &got) != nil || got.Avatar != tc.face || got.Author != tc.name || got.Thumbnail != tc.cover || strings.Contains(string(data), "private") {
				t.Errorf("%s: task did not carry the source's safe portrait, creator name and cover", tc.name)
			}
		})
		m.close()
	}
}

func liveBiliFixture(status int, secret string) string {
	return fmt.Sprintf(`{"code":0,"data":{"room_id":321,"short_id":6,"live_status":%d,"live_time":123456,"playurl_info":{"playurl":{"g_qn_desc":[{"qn":10000,"desc":"原画"},{"qn":250,"desc":"超清"},{"qn":150,"desc":"高清"}],"stream":[{"protocol_name":"http_stream","format":[{"format_name":"flv","codec":[{"codec_name":"avc","base_url":"/live/video.flv","url_info":[{"host":"https://stream.bilivideo.com","extra":"?token=%s"}],"accept_qn":[10000,250,150],"current_qn":250,"is_pushing":true,"drm":false}]}]}]}}}}`, status, secret)
}
func TestBiliLiveSources(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var body string
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "b23.tv" {
			res := liveResponse("")
			res.StatusCode = 302
			res.Header.Set("Location", "https://live.bilibili.com/6?share=123")
			return res, nil
		}
		if r.URL.Host != "api.live.bilibili.com" {
			t.Error("unsafe origin")
			return nil, io.EOF
		}
		if r.URL.Path == "/room/v1/Room/get_info" {
			return liveResponse(`{"code":0,"data":{"room_id":321,"title":"城市夜景"}}`), nil
		}
		if r.URL.Query().Get("qn") == "150" {
			return liveResponse(strings.Replace(body, `"current_qn":250`, `"current_qn":150`, 1)), nil
		}
		return liveResponse(body), nil
	})
	base := liveBiliFixture(1, "secret")
	for _, tr := range []struct{ raw, want string }{
		{base, "online"}, {liveBiliFixture(2, "secret"), "offline"}, {liveBiliFixture(0, "secret"), "offline"},
		{strings.Replace(base, `"drm":false`, `"drm":true`, 1), "denied"},
		{strings.Replace(base, `"live_status"`, `"encrypted":true,"live_status"`, 1), "denied"},
		{strings.Replace(base, "stream.bilivideo.com", "127.0.0.1", 1), "unavailable"},
		{`{"code":-352}`, "verify"},
	} {
		body = tr.raw
		probe := inspect(t.Context(), locations{}, videoTarget{url: "https://b23.tv/abc"}, true, "")
		if len(probe.rows) != 1 {
			t.Fatal("missing result")
		}
		v := probe.rows[0].item
		if v.LiveState != tr.want {
			t.Fatalf("got %s want %s", v.LiveState, tr.want)
		}
		if tr.want == "online" {
			if v.LiveID != "321" || v.Title != "城市夜景" || len(v.LiveQualities) != 2 || v.LiveQualities[0].ID != "250" || v.LiveQualities[1].ID != "150" {
				t.Error("wrong quality or room")
			}
		} else if len(v.LiveQualities) != 0 {
			t.Error("unselectable room exposed a quality")
		}
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "secret") {
			t.Fatal("leaked source address")
		}
	}
}
func TestLiveBiliUnavailableQuality(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		return liveResponse(liveBiliFixture(1, "abc")), nil
	})
	q := liveRoom{liveBili, "321"}.lookup(t.Context(), "")
	if len(q.variants) != 1 || q.variants[0].ID != "250" {
		t.Error("a lower qn was advertised but the service only returned a different one")
	}
}
func TestDouyinLiveRoomScopeAndRestrictions(t *testing.T) {
	const flv = `{"flv_pull_url":{"HD1":"http://foo.douyincdn.com/a.flv"}}`
	normal := livePage("321", 2, flv)
	for _, tr := range []struct{ body, want string }{
		{normal, ""}, {livePage("321", 4, flv), "offline"}, {livePage("123", 2, flv), "changed"},
		{strings.Replace(normal, "foo.douyincdn.com", "foo.douyincdn.com.attacker.invalid", 1), "unavailable"},
		{strings.Replace(normal, `\"status\":2`, `\"status\":2,\"paid_live_data\":{\"paid_type\":1}`, 1), "denied"},
		{"<html>安全验证</html>", "verify"},
		{livePage("321", 2, `{"flv_pull_url":{"HD1":"https://foo.douyincdn.com/a.flv"},"live_core_sdk_data":{"pull_data":{"options":{"qualities":[{"sdk_key":"hd","disable":1}]}}}}`), "unavailable"},
	} {
		info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(tr.body))
		if info.problem != tr.want {
			t.Errorf("expected %q got %q", tr.want, info.problem)
		}
	}
}

func TestDouyinLivePlaybackIndependentOfExportOptions(t *testing.T) {
	const stream = `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/stream.flv"}}`
	page := livePage("321", 2, stream)
	for _, tc := range []struct {
		flags, want string
	}{
		{`"allow_download":false`, ""},
		{`"allow_download":0,"allow_record":true`, ""},
		{`"allow_download":false,"allow_record":1,"allow_play":"1","can_play":true`, ""},
		{`"allow_download":false,"allow_record":false`, ""},
		{`"allow_record":0`, ""},
		{`"allow_record":"false"`, ""},
		{`"allow_record":null`, ""},
		{`"allow_download":true,"allow_record":"0"`, ""},
		{`"allow_download":false,"allow_record":"unknown"`, ""},
		{`"allow_record":false,"allow_play":false`, "denied"},
		{`"allow_record":false,"can_play":"0"`, "denied"},
		{`"is_private":0`, ""},
		{`"is_protected":"false"`, ""},
		{`"paid_live_data":{"paid_type":"0"}`, ""},
		{`"allow_record":false,"allow_play":1,"can_play":"true","is_private":0,"is_protected":"false","paid_live_data":{"paid_type":"0"}`, ""},
		{`"allow_record":false,"allow_play":"true","can_play":"1","is_private":"false","is_protected":0,"paid_live_data":{"paid_type":false}`, ""},
		{`"allow_record":false,"is_private":"0","is_protected":"0","paid_live_data":{"paid_type":"false"}`, ""},
		{`"allow_record":null,"can_play":null,"allow_play":null,"is_private":null,"is_protected":null,"paid_live_data":{"paid_type":null}`, ""},
		{`"allow_record":false,"is_private":true`, "denied"},
		{`"allow_record":false,"is_private":"true","can_play":true`, "denied"},
		{`"allow_record":false,"is_private":1,"is_protected":0`, "denied"},
		{`"allow_record":false,"is_protected":true`, "denied"},
		{`"allow_record":false,"is_private":0,"is_protected":"1"`, "denied"},
		{`"allow_record":false,"is_protected":1,"allow_play":"1"`, "denied"},
		{`"allow_record":false,"paid_live_data":{"paid_type":1}`, "denied"},
		{`"allow_record":false,"paid_live_data":{"paid_type":"2"}`, "denied"},
		{`"allow_record":false,"paid_live_data":{"paid_type":true}`, "denied"},
		{`"allow_record":false,"is_preview":1`, "denied"},
		{`"allow_record":false,"is_trial":true`, "denied"},
		{`"allow_record":false,"is_preview":0,"is_trial":"false"`, ""},
		{`"allow_download":true,"allow_play":false`, "denied"},
		{`"allow_download":true,"allow_play":0`, "denied"},
		{`"allow_download":true,"can_play":false`, "denied"},
		{`"allow_download":true,"is_private":true`, "denied"},
		{`"allow_download":true,"is_protected":true`, "denied"},
	} {
		flags := strings.ReplaceAll(tc.flags, `"`, `\"`)
		body := strings.Replace(page, `\"status\":2`, `\"status\":2,`+flags, 1)
		info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(body))
		if info.problem != tc.want || tc.want != "" && len(info.variants) != 0 ||
			tc.want == "" && (len(info.variants) != 1 || len(info.variants[0].urls) != 1 || info.variants[0].urls[0] != "https://pull.douyincdn.com/stream.flv") {
			t.Errorf("%s: state=%q variants=%d", tc.flags, info.problem, len(info.variants))
		}
	}
}

func TestDouyinLiveEncryptionAliasesApplyPerQuality(t *testing.T) {
	const stream = `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/hd.flv","SD1":"https://pull.douyincdn.com/sd.flv"},"live_core_sdk_data":{"pull_data":{"stream_data":{"data":{"hd":{"main":{%s}}}}}}}`
	for _, tc := range []struct {
		flags  string
		locked bool
	}{
		{`"enableEncryption":false,"enable_encryption":"0"`, false},
		{`"enableEncryption":0,"enable_encryption":"false"`, false},
		{`"enableEncryption":null,"enable_encryption":null`, false},
		{`"enable_encryption":true`, true},
		{`"enable_encryption":"1","enableEncryption":false`, true},
		{`"enableEncryption":"true","enable_encryption":0`, true},
	} {
		page := livePage("321", 2, fmt.Sprintf(stream, tc.flags))
		info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(page))
		if info.problem != "" || len(info.variants) == 0 || info.variants[len(info.variants)-1].ID != "sd" {
			t.Errorf("%s: playable sd missing, state=%q", tc.flags, info.problem)
			continue
		}
		if tc.locked && len(info.variants) != 1 || !tc.locked && (len(info.variants) != 2 || info.variants[0].ID != "hd") {
			t.Errorf("%s: incorrect hd availability, variants=%d", tc.flags, len(info.variants))
		}
	}
}

func TestDouyinLiveRequiresSameRoomAndPlayableStream(t *testing.T) {
	const valid = `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/stream.flv"}}`
	const encrypted = `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/stream.flv"},"live_core_sdk_data":{"pull_data":{"stream_data":{"data":{"hd":{"main":{"enableEncryption":true}}}}}}}`
	for _, tc := range []struct{ body, want string }{
		{livePage("321", 2, "{}"), "unavailable"},
		{livePage("321", 2, encrypted), "unavailable"},
		{livePage("321", 2, strings.Replace(valid, "douyincdn.com", "douyincdn.com.invalid", 1)), "unavailable"},
		{livePage("321", 4, valid), "offline"},
		{livePage("123", 2, valid), "changed"},
		{strings.Replace(livePage("321", 2, valid), `\"id_str\":\"9876543210123456789`, `\"id_str\":\"12345`, 1), "changed"},
		{livePage("321", 2, "{}") + livePage("123", 2, valid), "unavailable"},
	} {
		body := strings.Replace(tc.body, `\"status\":`, `\"allow_record\":false,\"status\":`, 1)
		info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(body))
		if info.problem != tc.want || len(info.variants) != 0 {
			t.Errorf("expected %q, got %q with %d streams", tc.want, info.problem, len(info.variants))
		}
	}
}

func TestEmbeddedStreamDescription(t *testing.T) {
	const stream = `{"data":{"origin":{"main":{"flv":"http://cdn.douyincdn.com/a.flv"}},"hd":{"main":{"flv":"https://cdn.douyincdn.com/b.flv","enableEncryption":true}}}}`
	const pull = `{"live_core_sdk_data":{"pull_data":{"stream_data":"$1a","options":{"qualities":[{"sdk_key":"hd","level":3},{"sdk_key":"origin","level":5,"resolution":"1920x1080"}]}}}}`
	data, _ := json.Marshal([]any{1, fmt.Sprintf("1a:T%x,%s", len(stream), stream)})
	doc := livePage("321", 2, pull) + "<script>self.__pace_f.push(" + string(data) + ")</script>"
	info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(doc))
	if len(info.variants) != 1 || info.variants[0].ID != "origin" || info.variants[0].urls[0] != "https://cdn.douyincdn.com/a.flv" || info.variants[0].Label != "原画 · 1080p" {
		t.Fatal("incorrect source quality")
	}
}

func TestDouyinOptionalRoomID(t *testing.T) {
	const stream = `{"flv_pull_url":{"HD1":"https://cdn.douyincdn.com/video.flv"}}`
	for _, tc := range []struct {
		name                  string
		status                int
		outer, inner, problem string
	}{
		{"empty on an ended room", 4, "", "", "offline"},
		{"inner id confirms the show", 2, "", "123", ""},
		{"matching ids", 2, "123", "123", ""},
		{"different show", 2, "124", "123", "changed"},
		{"missing both ids", 2, "", "", "unavailable"},
		{"unrecognized outer id", 2, "abc", "123", "changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := strings.NewReplacer(
				`\"roomId\":\"9876543210123456789\"`, `\"roomId\":\"`+tc.outer+`\"`,
				`\"id_str\":\"9876543210123456789\"`, `\"id_str\":\"`+tc.inner+`\"`,
			).Replace(livePage("321", tc.status, stream))
			info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(page))
			if info.problem != tc.problem || tc.problem == "" && info.session != "123" || (len(info.variants) > 0) != (tc.problem == "") {
				t.Fatalf("state=%q options=%d", info.problem, len(info.variants))
			}
		})
	}
}

func TestDouyinLiveScriptContainsMultipleRecords(t *testing.T) {
	const stream = `{"flv_pull_url":{"HD1":"https://cdn.douyincdn.com/video.flv"}}`
	r := liveRoom{liveDouyin, "321"}
	page := livePage("321", 2, stream)
	placeholder, _ := json.Marshal([]any{1, `b:{"roomStore":{"roomInfo":{"web_rid":"321"}}}`})
	first := "self.__pace_f.push(" + string(placeholder) + ")"
	for name, doc := range map[string]string{
		"placeholder":     "<script>" + first + "</script>" + page,
		"same script":     strings.Replace(page, "<script>", "<script>self.__pace_f.push([0]);", 1),
		"split in script": strings.Replace(page, `roomStore`, `room"]);self.__pace_f.push([1,"Store`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			info := readDouyinRoom(r, []byte(doc))
			if info.problem != "" || info.session != "9876543210123456789" || len(info.variants) != 1 || info.variants[0].ID != "hd" {
				t.Fatalf("valid room hidden by an incomplete record, state=%q variants=%d", info.problem, len(info.variants))
			}
		})
	}
}

func TestDouyinStreamReferencesUseWholeRecordID(t *testing.T) {
	const stream = `{"data":{"hd":{"main":{"flv":"https://cdn.douyincdn.com/requested.flv"}}}}`
	const other = `{"data":{"hd":{"main":{"flv":"https://cdn.douyincdn.com/other.flv"}}}}`
	const pull = `{"live_core_sdk_data":{"pull_data":{"stream_data":"$a","options":{"qualities":[{"sdk_key":"hd","level":3}]}}}}`
	for _, include := range []bool{false, true} {
		text := fmt.Sprintf("\n1a:T%x,%s", len(other), other)
		if include {
			text += fmt.Sprintf("a:T%x,%s", len(stream), stream)
		}
		data, _ := json.Marshal([]any{1, text})
		doc := livePage("321", 2, pull) + "<script>self.__pace_f.push(" + string(data) + ")</script>"
		info := readDouyinRoom(liveRoom{liveDouyin, "321"}, []byte(doc))
		if !include && len(info.variants) != 0 {
			t.Error("used an unrelated record for a missing stream")
		}
		if include && (len(info.variants) != 1 || info.variants[0].urls[0] != "https://cdn.douyincdn.com/requested.flv") {
			t.Error("a suffix of another record matched the requested stream")
		}
	}
}

func TestLiveQualityRestrictionsApplyToFallbacks(t *testing.T) {
	const tiers = `{"flv_pull_url":{"HD1":"https://cdn.douyincdn.com/hd.flv","ORIGIN":"https://cdn.douyincdn.com/raw.flv"},"live_core_sdk_data":{"pull_data":{"options":{"qualities":[{"sdk_key":"hd","level":2}]}}}}`
	r := liveRoom{liveDouyin, "321"}
	info := readDouyinRoom(r, []byte(livePage("321", 2, tiers)))
	if len(info.variants) != 1 || info.variants[0].ID != "hd" {
		t.Error("unadvertised quality offered")
	}
	const invalid = `{"flv_pull_url":{"ORIGIN":"https://cdn.douyincdn.com/raw.flv"},"live_core_sdk_data":{"pull_data":{"stream_data":"$a1"}}}`
	if v := readDouyinRoom(r, []byte(livePage("321", 2, invalid))); len(v.variants) != 0 {
		t.Error("unverified stream data offered")
	}
	const disabled = `{"flv_pull_url":{"HD1":"https://cdn.douyincdn.com/hd.flv"},"live_core_sdk_data":{"pull_data":{"options":{"qualities":[{"sdk_key":"hd","disable":true}]}}}}`
	doc := strings.Replace(livePage("321", 2, disabled), `\"roomId\"`, `\"web_stream_url\":{\"flv_pull_url\":{\"HD1\":\"https://cdn.douyincdn.com/alt.flv\"}},\"roomId\"`, 1)
	if v := readDouyinRoom(r, []byte(doc)); len(v.variants) != 0 {
		t.Error("alternate source re-enabled disabled quality")
	}
}

type liveTransportFunc func(*http.Request) (*http.Response, error)

func (f liveTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func liveResponse(s string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(s))}
}
func livePage(id string, status int, stream string) string {
	room := fmt.Sprintf(`{"roomStore":{"roomInfo":{"web_rid":"%s","roomId":"9876543210123456789","room":{"status":%d,"title":"灯光秀","id_str":"9876543210123456789","owner":{"nickname":"主播","avatar_thumb":{"url_list":["https://p3.douyinpic.com/2.svg"]}},"cover":{"url_list":["https://p3.douyinpic.com/7.svg"]},"stream_url":%s}}}}`, id, status, stream)
	block, _ := json.Marshal([]any{1, "a:" + room})
	return "<script>self.__pace_f.push(" + string(block) + ")</script>"
}
func TestLiveDouyinResolvesRoomInsteadOfPlaceholder(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://live.douyin.com/321" {
			t.Errorf("unexpected host or path")
			return nil, io.EOF
		}
		return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"http://pull.douyincdn.com/live/abc.flv?token=mediaSecret"}}`)), nil
	})
	p := inspect(context.Background(), locations{}, videoTarget{url: "https://live.douyin.com/321?share=tracker"}, true, "")
	if len(p.rows) != 1 {
		t.Fatal("missing room")
	}
	row := p.rows[0].item
	raw, _ := json.Marshal(row)
	if row.Title != "灯光秀" || row.Author != "主播" || row.Status != "live" || !strings.Contains(string(raw), "liveQualities") || strings.Contains(string(raw), "mediaSecret") {
		t.Fatal("expected actual room metadata without a playback URL")
	}
}

// A public room can send its FLV connection to a regional delivery node.
// That node is not a valid starting URL, even if the page lists it directly.
func TestDouyinLiveDeliveryRedirects(t *testing.T) {
	const pull = "pull-flv-t13.douyincdn.com"
	const file = "/thirdgame/stream-123456_uhd.flv"
	const source = "https://" + pull + file
	const relay = "https://rj110n.jomodns.com/" + pull + file
	const byteNode = "https://121-22-33-44.bytefcdnrd.com" + file
	const tcNode = "https://0123456789abcdef0123456789abcdef.v.smtcdns.net/" + pull + file
	const mediaFile = "/media/stream-123456.flv"
	const mediaSource = "https://pull-hs-f1.flive.douyincdn.com" + mediaFile
	const mediaNode = "https://121-22-33-44.bytefcdnrd.com" + mediaFile
	const header = "FLV\x01\x05\x00\x00\x00\x09"
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, tc := range []struct {
		name, first, next, last string
		want                    int
	}{
		{"regional relay", source, relay + "?route=a%2Bb", "", 2},
		{"alternate relay", source, strings.Replace(relay, "rj110n", "rq3388n", 1), "", 2},
		{"regional byte node", source, byteNode, "", 2},
		{"regional tc node", source, tcNode, "", 2},
		{"flive media", mediaSource, mediaNode, "", 2},
		{"flive different path", mediaSource, byteNode, "", 1},
		{"flive unrelated subdomain", strings.Replace(mediaSource, ".flive.", ".static.", 1), mediaNode, "", 1},
		{"flive another redirect", mediaSource, mediaNode, source, 2},
		{"other stream", source, strings.Replace(relay, "123456", "654321", 1), "", 1},
		{"other quality", source, strings.Replace(byteNode, "uhd", "sd", 1), "", 1},
		{"wrong pull host", source, strings.Replace(relay, pull, "pull-q5.douyincdn.com", 1), "", 1},
		{"unrelated origin", strings.Replace(source, pull, "images.douyincdn.com", 1), byteNode, "", 1},
		{"missing origin prefix", source, "https://rl1531n.jomodns.com" + file, "", 1},
		{"encoded stream path", source, strings.Replace(relay, "123456", "%3123456", 1), "", 1},
		{"non-stream redirect", "https://" + pull + "/admin", "https://rj110n.jomodns.com/" + pull + "/admin", "", 1},
		{"unrelated node", source, strings.Replace(relay, "rj110n", "user", 1), "", 1},
		{"lookalike", source, strings.Replace(relay, ".com/", ".com.invalid/", 1), "", 1},
		{"userinfo", source, strings.Replace(relay, "//", "//user@", 1), "", 1},
		{"port", source, strings.Replace(byteNode, ".com/", ".com:444/", 1), "", 1},
		{"fragment", source, tcNode + "#fragment", "", 1},
		{"downgrade", source, strings.Replace(relay, "https:", "http:", 1), "", 1},
		{"another redirect", source, relay, source, 2},
		{"bilibili", "https://a.bilivideo.com" + file, byteNode, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			room := liveRoom{liveDouyin, "321"}
			if strings.HasPrefix(tc.first, "https://a.bilivideo.com/") {
				room.platform = liveBili
			}
			calls := 0
			http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get("Referer") != room.page() || r.Header.Get("Cookie") != "" || r.URL.Scheme != "https" {
					t.Fatal("unsafe media request")
				}
				if calls > tc.want || calls == 2 && r.URL.String() != tc.next {
					t.Fatal("unexpected destination")
				}
				dest := tc.next
				if calls == 2 {
					dest = tc.last
				}
				if dest == "" {
					return liveResponse(header), nil
				}
				res := liveResponse("")
				res.StatusCode = 302
				res.Header.Set("Location", dest)
				return res, nil
			})
			src, state := openLiveInput(t.Context(), room, []string{tc.first})
			if src != nil {
				src.close()
			}
			wantOpen := tc.want == 2 && tc.last == ""
			if calls != tc.want || (src != nil) != wantOpen || wantOpen && state != "" || !wantOpen && state != "delivery" {
				t.Fatalf("requests=%d state=%q opened=%t", calls, state, src != nil)
			}
			if liveMediaURL(liveDouyin, tc.next) {
				t.Error("relay accepted as a starting URL")
			}
		})
	}
}

func TestBiliLiveRegionalDelivery(t *testing.T) {
	const host = "d1--cn-gotcha2b.bilivideo.com"
	const path = "/live-bvc/123/live_sample_1.flv"
	const source = "https://" + host + path
	const node = "https://0123456789abcdef0123456789abcdef.v.smtcdns.net"
	const target = node + "/" + host + path
	header := "FLV\x01\x05\x00\x00\x00\x09"
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, tt := range []struct {
		name, start, destination string
		redirectAgain, success   bool
	}{
		{"same origin and stream", source, target + "?route=example", false, true},
		{"other stream", source, strings.Replace(target, "sample_1", "sample_2", 1), false, false},
		{"other origin", source, strings.Replace(target, "d1--", "d2--", 1), false, false},
		{"non-live asset", "https://" + host + "/cover.jpg", node + "/" + host + "/cover.jpg", false, false},
		{"direct CDN entry", target, source, false, false},
		{"different scheme", source, strings.Replace(target, "https:", "http:", 1), false, false},
		{"another hop", source, target, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				switch {
				case calls == 1 && r.URL.Host == host && r.URL.String() == tt.start:
					res := liveResponse("")
					res.StatusCode = http.StatusFound
					res.Header.Set("Location", tt.destination)
					return res, nil
				case calls == 2 && (tt.success || tt.redirectAgain) && r.URL.String() == tt.destination:
					if tt.redirectAgain {
						res := liveResponse("")
						res.StatusCode = http.StatusFound
						res.Header.Set("Location", source)
						return res, nil
					}
					return liveResponse(header), nil
				default:
					t.Fatal("unexpected delivery request")
					return nil, io.EOF
				}
			})
			src, state := openLiveInput(t.Context(), liveRoom{liveBili, "321"}, []string{tt.start})
			if src != nil {
				src.close()
			}
			if (src != nil) != tt.success || tt.success && state != "" || !tt.success && state != "delivery" {
				t.Errorf("calls=%d opened=%v status=%s", calls, src != nil, state)
			}
		})
	}
}

func TestLiveDeliveryAndNetworkFallback(t *testing.T) {
	const base = "https://pull-q5.douyincdn.com/third/stream-"
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
		res := liveResponse("")
		switch r.URL.String() {
		case base + "unknown.flv":
			res.StatusCode = 302
			res.Header.Set("Location", "https://unknown.invalid/third/stream-unknown.flv")
		case base + "offline.flv":
			return nil, io.EOF
		case base + "busy.flv":
			res.StatusCode = 503
		case base + "short.flv":
			return liveResponse("FLV"), nil
		case base + "html.flv":
			return liveResponse("<html></html>"), nil
		case base + "restricted.flv":
			res.StatusCode = 403
		case base + "healthy.flv":
			return liveResponse("FLV\x01\x05\x00\x00\x00\x09"), nil
		default:
			t.Fatal("followed an untrusted redirect")
		}
		return res, nil
	})
	for _, tc := range []struct{ first, second, want string }{
		{"unknown", "unknown", "delivery"},
		{"unknown", "offline", "network"},
		{"busy", "unknown", "network"},
		{"unknown", "short", "network"},
		{"unknown", "html", "unsupported"},
		{"html", "offline", "network"},
		{"offline", "restricted", "verify"},
		{"unknown", "healthy", ""},
	} {
		urls := []string{base + tc.first + ".flv", base + tc.second + ".flv"}
		src, state := openLiveInput(t.Context(), liveRoom{liveDouyin, "321"}, urls)
		if src != nil {
			src.close()
		}
		if state != tc.want || (src != nil) != (tc.want == "") {
			t.Errorf("%s + %s: state=%q, want %q", tc.first, tc.second, state, tc.want)
		}
	}
}

func TestPublicLiveRoomMetadata(t *testing.T) {
	if os.Getenv("YQ_TEST_BILI_ROOM") == "" && os.Getenv("YQ_TEST_DOUYIN_ROOM") == "" {
		t.Skip("set YQ_TEST_BILI_ROOM or YQ_TEST_DOUYIN_ROOM to check a public room")
	}
	for _, key := range []string{"YQ_TEST_BILI_ROOM", "YQ_TEST_DOUYIN_ROOM"} {
		if id := os.Getenv(key); id != "" {
			if !dyIDPattern.MatchString(id) {
				t.Error("invalid room number in", key)
				continue
			}
			page := "https://live.bilibili.com/" + id
			if strings.Contains(key, "DOUYIN") {
				page = dyLiveBase + id
			}
			i := inspect(t.Context(), locations{}, videoTarget{url: page}, true, "")
			if len(i.rows) != 1 || i.rows[0].item.LiveID == "" {
				t.Error("no recognized room")
				continue
			}
			v := i.rows[0].item
			t.Log(v.Source, v.LiveState, "options", len(v.LiveQualities), v.Message)
			header := os.Getenv("YQ_TEST_LIVE_HEADER") == "1"
			capture := os.Getenv("YQ_TEST_LIVE_CAPTURE") == "1"
			if !header && !capture && v.LiveState == "offline" {
				continue
			}
			if v.LiveState != "online" || len(v.LiveQualities) == 0 || v.liveSession == "" {
				t.Error("room not available")
				continue
			}
			if capture {
				checkPublicCapture(t, i.rows[0])
			}
			if !header {
				continue
			}
			room := liveRoom{v.Source, v.LiveID}
			fresh := room.lookup(t.Context(), "best")
			if fresh.problem != "" || fresh.session != v.liveSession || len(fresh.variants) == 0 {
				t.Error("no matching session", fresh.problem)
				continue
			}
			src, state := openLiveInput(t.Context(), room, fresh.variants[0].urls)
			if src == nil {
				t.Error("no live header", state)
				continue
			}
			src.close()
			t.Log(v.Source, "FLV video header verified", fresh.variants[0].Label)
			if room.platform == liveDouyin && os.Getenv("YQ_TEST_LIVE_SHARE") == "1" {
				check := douyinLiveShare(t.Context(), fresh.session)
				if len(check.rows) != 1 || check.rows[0].item.LiveID != room.id || check.rows[0].item.liveSession != fresh.session || check.rows[0].item.LiveState != "online" {
					t.Error("mobile share did not match the active broadcast")
				} else {
					t.Log("verified mobile share for same active broadcast")
				}
			}
			if os.Getenv("YQ_TEST_LIVE_LOW") == "1" && len(v.LiveQualities) > 1 {
				choice := v.LiveQualities[len(v.LiveQualities)-1]
				if room.platform == liveBili {
					fresh = room.lookup(t.Context(), choice.ID)
				}
				verified := false
				for _, q := range fresh.variants {
					if q.ID != choice.ID || fresh.session != v.liveSession {
						continue
					}
					in, _ := openLiveInput(t.Context(), room, q.urls)
					if in != nil {
						in.close()
						t.Log(v.Source, "alternate quality FLV header verified", q.Label)
						verified = true
					}
					break
				}
				if !verified {
					t.Error("could not confirm alternate quality", choice.Label)
				}
			}
		}
	}
}

func TestLiveMobileShare(t *testing.T) {
	const ref = "https://webcast.amemv.com/douyin/webcast/reflow/9876543210123456789"
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, id := range []string{"9876543210123456789", "123"} {
		calls := 0
		http.DefaultTransport = liveTransportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			switch r.URL.String() {
			case "https://v.douyin.com/LiveRoom/":
				res := liveResponse("")
				res.StatusCode = 302
				res.Header.Set("Location", ref+"?from=discard")
				return res, nil
			case ref:
				data, _ := json.Marshal([]any{1, fmt.Sprintf(`a:T6,示例b:T3,{}!d:["$","$L",null,{"data":{"user":{"webRid":"77"},"room":{"idStr":"%s","owner":{"webRid":"321","shortId":"99"}}}}]`, id)})
				return liveResponse("<script>self.__rsc_f.push(" + string(data) + ")</script>"), nil
			case dyLiveBase + "321":
				return liveResponse(livePage("321", 2, `{"flv_pull_url":{"HD1":"https://pull.douyincdn.com/live.flv"}}`)), nil
			}
			t.Errorf("unexpected request host or parameters")
			return nil, io.EOF
		})
		x := inspect(t.Context(), locations{}, videoTarget{url: "https://v.douyin.com/LiveRoom/"}, true, "")
		if id == "123" {
			if len(x.rows) != 0 || calls != 2 {
				t.Error("wrong session accepted")
			}
		} else if len(x.rows) != 1 || x.rows[0].item.LiveID != "321" || x.rows[0].target.url != dyLiveBase+"321" || calls != 3 {
			t.Error("missing owner web ID")
		}
	}
}
