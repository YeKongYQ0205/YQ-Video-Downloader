package main

import (
	"os"
	"slices"
	"testing"
)

// Opt-in. Only public requests, no installed profile or user download directory.
func TestBiliPublicList(t *testing.T) {
	if os.Getenv("YQ_BILI_LIVE") != "1" {
		t.Skip("set YQ_BILI_LIVE=1 to check public Bilibili metadata")
	}
	for _, test := range []struct {
		url   string
		picks []int
	}{
		{ss1177, nil}, {ep34489, []int{1}},
		{"https://www.bilibili.com/bangumi/play/ep34500?spm_id_from=333.337.0.0", []int{12}},
	} {
		list := inspect(t.Context(), locations{}, videoTarget{url: test.url}, true, "best")
		c, picks := episodeChoices(t, list)
		t.Logf("source %s, rows %d, selected %v, warning %s", biliTarget(test.url), len(c.rows), picks, c.warning)
		if len(c.rows) != 23 || c.rows[0].target.url != ep34489 || c.rows[11].target.url != biliHome+"bangumi/play/ep34500" ||
			c.warning != "" || !slices.Equal(picks, test.picks) {
			t.Error("unexpected season or episode selection")
		}
	}
	list := inspect(t.Context(), locations{}, videoTarget{url: "https://www.bilibili.com/video/BV1GJ411x7h7"}, true, "best")
	if c, picks := episodeChoices(t, list); len(c.rows) == 0 || len(picks) != 0 {
		t.Error("ordinary video lost or preselected")
	}
}

func TestBiliPublicPlay(t *testing.T) {
	if os.Getenv("YQ_BILI_LIVE") != "1" {
		t.Skip("set YQ_BILI_LIVE=1 to check public playback")
	}
	for _, raw := range []string{ep34489, biliHome + "bangumi/play/ep34500", biliHome + "video/BV1GJ411x7h7"} {
		item := biliResolve(t.Context(), videoTarget{url: raw}, "best", false).item
		t.Log(biliTarget(raw), item.Status, item.Height, item.Message)
		if item.Status == "error" || (raw == ep34489 && item.Status != "resolved") || (raw == biliHome+"bangumi/play/ep34500" && item.Status != "preview") {
			t.Error("unexpected access status")
		}
	}
}
