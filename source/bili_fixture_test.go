package main

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Run public metadata and guest playback checks without external requests.
// The UI harness uses the same synthetic episodes as the engine tests.
type biliFixtureTransport struct{ http.RoundTripper }

func (f biliFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "api.bilibili.com" {
		return f.RoundTripper.RoundTrip(req)
	}
	q := req.URL.Query()
	var data string
	switch req.URL.Path {
	case "/pgc/view/web/season":
		if q.Get("season_id") == "990000" || q.Get("ep_id") == "990002" {
			data = `{"result":{"title":"海岸来信","evaluate":"三个关于大海和故乡的故事。","episodes":[
				{"id":990001,"title":"1","long_title":"试看","duration":120000},
				{"id":990002,"title":"2","long_title":"正片","duration":120000},
				{"id":990003,"title":"3","long_title":"受保护","duration":120000}]}}`
		}
	case "/pgc/player/web/v2/playurl":
		switch q.Get("ep_id") {
		case "990001":
			data = `{"result":{"play_check":{"play_detail":"PLAY_PREVIEW"}}}`
		case "990002":
			data = `{"result":{"play_view_business_info":{"episode_info":{"title":"2","long_title":"正片"}},
				"video_info":{"timelength":120000,"quality":64,"durl":[
					{"url":"https://fixture.bilivideo.com/unused.mp4","size":4000000,"length":120000}]}}}`
		case "990003":
			data = `{"result":{"video_info":{"is_drm":true}}}`
		case "990004":
			data = `{"result":{"play_view_business_info":{"is_preview":"1"}}}`
		case "990005":
			data = `{"result":{"is_preview":1}}`
		case "990006":
			data = `{"result":{"video_info":{"isPreview":true}}}`
		case "990007":
			data = `{"result":{"video_info":{"durl":[{"content_protection":{"type":1}}]}}}`
		case "990008":
			data = `{"result":{"drm_type":2}}`
		}
	case "/x/web-interface/view":
		if q.Get("bvid") == "BV1GJ411x7h7" || q.Get("aid") == "90001" {
			data = `{"data":{"bvid":"BV1GJ411x7h7","title":"多段视频","pages":[
				{"page":1,"cid":91,"part":"开场","duration":15},
				{"page":2,"cid":92,"part":"正文","duration":61}]}}`
		}
	}
	status := http.StatusOK
	if data == "" {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func installBiliFixtures(t *testing.T) {
	previous := http.DefaultTransport
	http.DefaultTransport = biliFixtureTransport{previous}
	t.Cleanup(func() { http.DefaultTransport = previous })
}

func TestBiliGuestSeason(t *testing.T) {
	installBiliFixtures(t)
	ctx := t.Context()
	target := videoTarget{url: biliHome + "bangumi/play/ep990002"}
	c, selected := episodeChoices(t, inspect(ctx, locations{}, target, true, "best"))
	if len(c.rows) != 3 || len(selected) != 1 || selected[0] != 2 {
		t.Fatal("wrong guest selection")
	}
	for i, status := range []string{"preview", "resolved", "protected"} {
		item := biliResolve(ctx, c.rows[i].target, "best", false).item
		if item.Status != status || i == 1 && (item.Height != 720 || item.BiliAccess != "public") ||
			i == 2 && item.Message != biliProtected {
			t.Errorf("unexpected guest state at row %d: %s, %s", i+1, item.Status, item.Message)
		}
	}
}

func TestBiliGuestRestrictions(t *testing.T) {
	installBiliFixtures(t)
	for id, reason := range map[string]string{
		"990004": biliPreview, "990005": biliPreview, "990006": biliPreview,
		"990007": biliProtected, "990008": biliProtected,
	} {
		batch := newTask([]string{biliHome + "bangumi/play/ep" + id})
		args, data, message := biliDownload(t.Context(), locations{}, batch, 0)
		if message != reason || data != nil || args != nil {
			t.Errorf("did not block restricted episode %s: %s", id, message)
		}
	}
}

func TestBiliVideoParts(t *testing.T) {
	installBiliFixtures(t)
	const full = biliHome + "video/BV1GJ411x7h7"
	const part = biliHome + "video/av90001?p=2"
	search := func(raw string) inspection {
		return inspect(t.Context(), locations{}, videoTarget{url: raw}, true, "best")
	}
	second := search(part)
	if len(second.rows) != 1 || second.rows[0].item.Duration != "01:01" || second.rows[0].target.url != full+"?p=2" {
		t.Fatal("incorrect part metadata")
	}
	c, picks := episodeChoices(t, search(full), second)
	if len(c.rows) != 2 || len(picks) != 0 || c.warning != "" {
		t.Fatal("BV and av variants not merged")
	}
	if invalid := search(full + "?p=0"); len(invalid.rows) != 0 || invalid.warning == "" {
		t.Fatal("invalid part number selected a different part")
	}
	ctx := usingBili(t.Context(), func(ctx context.Context, q biliQuery) biliResult {
		if q != (biliQuery{BVID: "BV1GJ411x7h7", CID: 92, Download: true}) {
			t.Fatal("wrong BV/cid playback query")
		}
		return sampleBili(t)
	})
	batch, ok := c.selection(request{ID: c.id, Selected: []int{2}})
	if !ok || !slices.Equal(batch.URLs, []string{full + "?p=2"}) || !slices.Equal(batch.CIDs, []int64{92}) {
		t.Fatal("selected wrong part")
	}
	args, data, err := biliDownload(ctx, locations{}, batch, 0)
	if err != "" || !slices.Contains(args, "--load-info-json") || !strings.Contains(string(data), "BV1GJ411x7h7-cid92") {
		t.Fatal("download did not lock the selected CID")
	}
	// 旧任务没有 CID，仍须使用分 P 编号及原归档标识。
	batch.CIDs = nil
	args, data, err = biliDownload(ctx, locations{}, batch, 0)
	if err != "" || !slices.Contains(args, "--load-info-json") || !strings.Contains(string(data), "BV1GJ411x7h7-p2") {
		t.Fatal("download did not target the selected part")
	}
}
