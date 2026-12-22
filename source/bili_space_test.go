package main

import (
	"fmt"
	"testing"
)

func TestSpaceSearchScope(t *testing.T) {
	links := make([]string, maxExpandedLinks)
	for i := range links {
		links[i] = fmt.Sprintf("%svideo/av%d", biliHome, i+1)
	}
	if validLinks(links[:51]) || !validSpaceLinks(links) || validSpaceLinks(append(links, links[0])) || validSpaceLinks(nil) {
		t.Fatal("pasted links and space selection must keep separate limits")
	}
	for _, raw := range []string{
		"https://example.test/video/av1", biliHome + "video/av3#token", biliHome + "video/av2?p=9",
		biliHome + "bangumi/play/ep0", "http://www.bilibili.com/video/av1", biliHome + "video/BV123",
	} {
		if validSpaceLinks([]string{links[0], raw}) {
			t.Errorf("accepted non-canonical space link %q", raw)
		}
	}
}

func TestSpaceSearchSelection(t *testing.T) {
	installBiliFixtures(t)
	const video = biliHome + "video/BV1GJ411x7h7"
	const episode = biliHome + "bangumi/play/ep990002"
	const season = biliHome + "bangumi/play/ss990000"
	for _, tc := range []struct {
		urls  []string
		space bool
		want  string
	}{
		{[]string{video}, false, "--"},
		{[]string{video}, true, "++"},
		{[]string{season}, true, "+++"},
		{[]string{episode}, true, "-+-"},
		{[]string{video, episode}, true, "++-+-"},
		{[]string{episode, season}, true, "+++"},
		{[]string{season, episode}, false, "-+-"},
	} {
		var c videoCatalog
		send := func(view) {}
		req := request{Action: "search", URLs: tc.urls, FromSpace: tc.space, Concurrency: 2}
		c.handle(t.Context(), locations{}, req, send, func(message string) { t.Fatal(message) })
		for c.phase == "searching" {
			c.receive(<-c.updates, send)
		}
		got := ""
		for _, row := range c.rows {
			if row.item.Preselected {
				got += "+"
			} else {
				got += "-"
			}
		}
		if got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.urls, got, tc.want)
		}
		c.close()
	}
}

func TestSpaceLargeListsBoundPendingEpisodes(t *testing.T) {
	// Model long seasons arriving out of order, including many history
	// entries referring to different episodes of the very same season.
	const n = 16
	c := videoCatalog{phase: "searching", total: n, fromSpace: true, groups: make([]inspection, n)}
	send := func(view) {}
	for i := n - 1; i >= 0; i-- {
		group := inspection{collection: &collectionView{Kind: "season", key: fmt.Sprint(i / 2)}}
		for j := range maxExpandedLinks {
			row := candidate{target: videoTarget{url: fmt.Sprintf("%d-%d", i/2, j)}}
			group.rows = append(group.rows, row)
			if j == i {
				group.preselect = row.target
			}
		}
		c.receive(inspectionUpdate{i, group}, send)
		buffered := 0
		for _, g := range c.groups {
			buffered += cap(g.rows)
		}
		if buffered > 4*maxExpandedLinks {
			t.Fatalf("retained too many rows while searching: %d", buffered)
		}
	}
	if c.warning != limitWarning || len(c.rows) != maxExpandedLinks || c.rows[0].target.url != "0-0" {
		t.Fatal("missing limit warning or wrong list order")
	}
	picked := 0
	for _, row := range c.rows {
		if row.item.Preselected {
			if row.target.url != fmt.Sprintf("%d-%d", picked/2, picked) {
				t.Fatalf("lost a selected episode at %d", picked)
			}
			picked++
		}
	}
	if picked != n {
		t.Fatalf("only kept %d requested episodes", picked)
	}
}
