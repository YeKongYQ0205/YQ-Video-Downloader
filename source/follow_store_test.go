package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestFollowStoreAccountIsolationAndFolderTickets(t *testing.T) {
	p, _ := parallelFixture(t)
	b, err := p.loadFollowBook()
	if err != nil || b.Settings.NeverRemind || b.Settings.Segment != 600 {
		t.Fatal("new installation", err)
	}
	dir := t.TempDir()
	draft := folderDraft{folder: dir, ticket: 4}
	var edit followEdit
	if err = json.Unmarshal([]byte(`{"folder":"X:/not-approved","segment":1800,"quality":"250","ticket":4}`), &edit); err != nil {
		t.Fatal(err)
	}
	opts, ok := edit.options(followOptions{}, draft, false)
	if !ok || opts.Folder != dir || opts.Segment != 1800 {
		t.Fatalf("invalid preferences %+v", opts)
	}
	edit.Ticket = 9
	if _, ok = edit.options(opts, draft, false); ok {
		t.Fatal("reused unknown directory ticket")
	}
	edit = followEdit{Segment: 5, Quality: "unsafe"}
	if _, ok = edit.options(opts, draft, false); ok {
		t.Fatal("invalid profile")
	}
	b.set("101", "202", followRule{Star: true, Plan: "always", followOptions: opts, Stopped: "601@1000"})
	b.set("303", "202", followRule{Plan: "once", Bound: "601@1100"})
	if err = p.saveFollowBook(b); err != nil {
		t.Fatal(err)
	}
	got, err := p.loadFollowBook()
	if err != nil || got.rule("101", "202").Stopped != "601@1000" || got.rule("101", "202").Folder != dir || got.rule("303", "202").Plan != "once" || got.rule("303", "202").Bound != "601@1100" || got.rule("404", "202").Plan != "" {
		t.Fatal("per-account plan or pinned session lost", err)
	}
	if _, err := os.Stat(filepath.Join(p.stateRoot(), "folder.json")); !os.IsNotExist(err) {
		t.Fatal("ordinary download prefs modified")
	}
	if err = os.WriteFile(p.followPath(), []byte(`{"version":1,"settings":{"segment":123}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.loadFollowBook(); err == nil {
		t.Fatal("malformed file accepted")
	}
}

func TestFollowOverridesAndFolderReset(t *testing.T) {
	base := defaultFollowSettings()
	base.Folder = "saved"
	personal := followRule{followOptions: followOptions{Segment: 900}}
	if x := personal.effective(base, "root"); x.Segment != 900 || x.Folder != "saved" || x.Quality != "" || x.priority != base.Priority {
		t.Fatalf("missing inheritance: %+v", x)
	}
	e := followEdit{Ticket: -1}
	o, ok := e.options(followOptions{Folder: "saved"}, folderDraft{}, false)
	if !ok || o.Folder != "" {
		t.Fatal("reset must drop just this override")
	}
}

func TestFollowPrioritySettingsMigrationAndValidation(t *testing.T) {
	p, _ := parallelFixture(t)
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	const old = `{"version":2,"settings":{"quality":"250","segment":600,"fallback":"strict","neverRemind":true},"accounts":{"11":{"22":{"quality":"150","plan":"always"}}}}`
	if err := os.WriteFile(p.followPath(), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := p.loadFollowBook()
	if err != nil || b.Settings.Priority != legacyFollowPriority("250", "strict") || b.Settings.Quality != "" || !b.Settings.NeverRemind || b.rule("11", "22").Quality != "150" {
		t.Fatal("v2 migration", b, err)
	}
	b.Version = 3
	b.Settings.Priority = followPriority{{"80", true}, {"400", false}, {"150", true}, {"250", true}, {"10000", false}}
	if err := p.saveFollowBook(b); err != nil {
		t.Fatal(err)
	}
	loaded, err := p.loadFollowBook()
	if err != nil || loaded.Settings != b.Settings || loaded.rule("11", "22") != b.rule("11", "22") {
		t.Fatal("restart", err)
	}
	for _, id := range []string{"", "best", "400", "998"} {
		invalid := loaded.Settings
		invalid.Priority[0].ID = id
		if invalid.valid() {
			t.Fatalf("bad priority accepted %q", id)
		}
	}
	data, _ := json.Marshal(b.Settings.Priority)
	var extra followPriority
	if json.Unmarshal(append(data[:len(data)-1], []byte(`,{"id":"250","enabled":true}]`)...), &extra) == nil && extra.valid() {
		t.Fatal("extra priority entries ignored")
	}
}
