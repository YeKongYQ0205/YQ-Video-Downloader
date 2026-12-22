package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecentFoldersPersistAndKeepMostRecentFirst(t *testing.T) {
	p, sample := parallelFixture(t)
	one, two := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	old := historyEntry{ID: sample.ID, Key: strings.Repeat("a", 64), Root: one, File: savedOutput{Name: "clip.mp4", Size: 2}}
	newer := old
	newer.Root = two
	if err := saveJSON(p.history().path, []historyEntry{newer, old, old}); err != nil {
		t.Fatal(err)
	}
	previous := p.loadRecentFolders()
	if !slices.Equal(previous, []string{two, one}) {
		t.Fatal("first launch should use the distinct roots of previous downloads", previous)
	}
	list, err := p.rememberFolder(previous, strings.ToUpper(one))
	if err != nil || !slices.Equal(previous, []string{two, one}) ||
		!slices.Equal(list, []string{strings.ToUpper(one), two}) || !slices.Equal(p.loadRecentFolders(), list) {
		t.Fatal("reordering or restart", previous, list, err)
	}
	if root, err := p.loadRoot(); err != nil || root != p.root {
		t.Fatal("recent folders changed the default", err)
	}
	var expected []string
	for i := 0; i < 12; i++ {
		folder := t.TempDir()
		expected = append([]string{folder}, expected...)
		if list, err = p.rememberFolder(list, folder); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(p.loadRecentFolders(), expected[:10]) {
		t.Fatal("recent list must be bounded and ordered", list)
	}
	if err := saveJSON(p.recentPath(), []string{"relative", p.work, one, two, one}); err != nil ||
		!slices.Equal(p.loadRecentFolders(), []string{one, two}) {
		t.Fatal("invalid folder records should be ignored", err)
	}
	if err := os.WriteFile(p.recentPath(), []byte("{"), 0600); err != nil || len(p.loadRecentFolders()) != 0 {
		t.Fatal("damaged recent list", err)
	}
}

func TestRecentFolderSelectionIsBoundToResults(t *testing.T) {
	p, sample := parallelFixture(t)
	other := t.TempDir()
	c := videoCatalog{id: "results", pickedFolder: t.TempDir(), recentFolders: []string{p.root, other, filepath.Join(other, "offline")}, rows: []candidate{{
		target: videoTarget{url: sample.URLs[0]}, item: itemView{Link: 1, Size: 1024, direct: true},
	}}}
	r := request{ID: c.id, Selected: []int{1}, Concurrency: 2, RecentFolder: 2}
	for _, action := range []string{"plan", "startSelected"} {
		r.Action = action
		job, plan := p.review(&c, r, p.root, p.history())
		if plan.Block != "" || job.Root != other || plan.OutputNeed != 1024 {
			t.Fatal("wrong recent directory", job.Root, plan)
		}
	}
	for _, invalid := range []request{
		{ID: c.id, RecentFolder: -1}, {ID: c.id, RecentFolder: 4},
		{ID: "stale", RecentFolder: 2}, {ID: c.id, RecentFolder: 2, UsePickedFolder: true},
	} {
		if _, ok := c.destination(invalid, p.root); ok {
			t.Fatal("accepted an invalid folder reference", invalid)
		}
	}
	r.RecentFolder = 3
	if _, plan := p.review(&c, r, p.root, p.history()); plan.Block == "" || !plan.OutputUnavailable {
		t.Fatal("missing recent directory silently redirected")
	}
	if _, err := os.Stat(c.recentFolders[2]); !os.IsNotExist(err) {
		t.Fatal("recreated a missing directory")
	}
}

func TestBatchFolderOnlyAppliesToCurrentSelection(t *testing.T) {
	p, sample := parallelFixture(t)
	other := t.TempDir()
	c := videoCatalog{id: "results", rows: []candidate{{
		target: videoTarget{url: sample.URLs[0]}, item: itemView{Link: 1, Size: 1024, direct: true},
	}}}
	r := request{Action: "plan", ID: c.id, Selected: []int{1}, Concurrency: 2, UsePickedFolder: true}
	if _, plan := p.review(&c, r, p.root, p.history()); plan.Block == "" {
		t.Fatal("missing selection must not fall back to the default")
	}
	if v := p.batchFolderChoice(&c, "expired", folderResult{folder: other}); v.Warning == "" || c.pickedFolder != "" {
		t.Fatal("accepted a selection from different results")
	}
	if v := p.batchFolderChoice(&c, c.id, folderResult{folder: p.work}); v.Warning == "" || c.pickedFolder != "" {
		t.Fatal("accepted an internal directory")
	}
	if v := p.batchFolderChoice(&c, c.id, folderResult{folder: other}); v.Folder != other || v.ID != c.id || v.Warning != "" {
		t.Fatal("valid selection rejected", v)
	}
	if v := p.batchFolderChoice(&c, c.id, folderResult{}); v.Folder != "" || v.Warning != "" || c.pickedFolder != other {
		t.Fatal("cancelling the picker changed the pending selection")
	}
	for _, action := range []string{"plan", "startSelected"} {
		r.Action = action
		job, plan := p.review(&c, r, p.root, p.history())
		if plan.Block != "" || job.Root != other || plan.OutputNeed != 1024 {
			t.Fatal("wrong batch destination", job.Root, plan)
		}
	}
	if root, err := p.loadRoot(); err != nil || root != p.root {
		t.Fatal("a folder preview changed preferences", err)
	}
	r.UsePickedFolder = false
	if job, plan := p.review(&c, r, p.root, p.history()); job.Root != p.root || plan.Block != "" {
		t.Fatal("default selection used a stale folder", job.Root, plan)
	}
	c.close()
	if c.pickedFolder != "" {
		t.Fatal("folder leaked into the next search")
	}
}

func TestDesktopPlanRechecksDuplicateDecision(t *testing.T) {
	p, sample := parallelFixture(t)
	c := videoCatalog{id: "selection"}
	for i, u := range sample.URLs[:2] {
		c.rows = append(c.rows, candidate{target: videoTarget{url: u}, item: itemView{Title: "示例", Link: i + 1, Size: int64(i+1) * 100, direct: true}})
	}
	first, ok := c.selection(request{ID: c.id, Selected: []int{1}})
	if !ok {
		t.Fatal("fixture")
	}
	path, err := p.createBatch(first)
	if err != nil || path.prepareParts() != nil {
		t.Fatal("batch", err)
	}
	dst := filepath.Join(path.out(first), "clip.mp4")
	if os.WriteFile(dst, []byte("complete"), 0600) != nil || path.recordOutput(first, 0, dst) != nil || path.history().remember(first) != nil {
		t.Fatal("initial file")
	}
	// 重新构造读取方，模拟重启。请求顺序与目录顺序不一致也要匹配正确的条目。
	r := request{Action: "startSelected", ID: c.id, Selected: []int{2, 1}, Naming: "{集号} {标题}", Concurrency: 2}
	_, plan := p.review(&c, r, p.root, p.history())
	if plan.Block != "" || !plan.Confirm || !slices.Equal(plan.Duplicates, []int{1}) || plan.TempFolder != filepath.Join(p.stateRoot(), "batches") {
		t.Fatal(plan)
	}
	r.Repeat = "skip"
	r.Duplicates = []int{2}
	if _, plan = p.review(&c, r, p.root, p.history()); !plan.Confirm {
		t.Fatal("forged skip")
	}
	r.Duplicates = []int{1}
	rest, plan := p.review(&c, r, p.root, p.history())
	if plan.OutputNeed != 200 || plan.Confirm || plan.Block != "" || !slices.Equal(rest.URLs, sample.URLs[1:2]) || rest.Names[0].Episode != "2" {
		t.Fatal("filtered plan", plan, rest.Names)
	}
	r.Selected = []int{1}
	if _, plan = p.review(&c, r, p.root, p.history()); plan.Block == "" {
		t.Fatal("all skipped started a batch")
	}
	r.Repeat = "again"
	again, plan := p.review(&c, r, p.root, p.history())
	if plan.Confirm || plan.Block != "" || again.ID == first.ID || plan.OutputNeed != 100 {
		t.Fatal("redownload", plan)
	}
	if err := os.Rename(dst, dst+".moved"); err != nil {
		t.Fatal(err)
	}
	if _, plan = p.review(&c, r, p.root, p.history()); plan.Block == "" || plan.Confirm {
		t.Fatal("stale confirmation accepted")
	}
}

func TestSkipPreservesOrderAndOriginalTrackChoices(t *testing.T) {
	req := request{Selected: []int{3, 1, 2}, Formats: map[int]int{1: 3, 3: 2}, AudioTracks: map[int]int{1: 2, 2: 3}}
	filtered := req.without([]int{1})
	if !slices.Equal(filtered.Selected, []int{3, 2}) || len(filtered.Formats) != 1 || filtered.Formats[3] != 2 ||
		len(filtered.AudioTracks) != 1 || filtered.AudioTracks[2] != 3 {
		t.Fatal("skip changed another selection")
	}
	if !slices.Equal(req.Selected, []int{3, 1, 2}) || req.Formats[1] != 3 || req.AudioTracks[1] != 2 {
		t.Fatal("skip changed the original request")
	}
}

func TestRepeatPolicyAndPerItemReview(t *testing.T) {
	p, sample := parallelFixture(t)
	c := videoCatalog{id: "selection"}
	for i, u := range sample.URLs[:3] {
		c.rows = append(c.rows, candidate{target: videoTarget{url: u}, item: itemView{Link: i + 1, Title: "秋日", Status: "resolved", Options: []formatOption{
			{selector: "v1080+a", Height: 1080, Codec: "H.264", Size: 1200},
			{selector: "v720+a", Height: 720, Codec: "H.264", Size: 700},
		}}})
	}
	base := request{ID: c.id, Selected: []int{1, 2}, Formats: map[int]int{1: 1, 2: 2}}
	task, ok := c.selection(base)
	if !ok {
		t.Fatal("fixture selection")
	}
	path, err := p.createBatch(task)
	if err != nil || path.prepareParts() != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"a.mp4", "b.mp4"} {
		dst := filepath.Join(path.out(task), name)
		if os.WriteFile(dst, []byte("complete"), 0600) != nil || path.recordMedia(task, i, dst, []int{1080, 720}[i], "H.264", "") != nil {
			t.Fatal("receipt")
		}
	}
	if err = path.history().remember(task); err != nil {
		t.Fatal(err)
	}
	review := func(raw string) (taskOut int, pOut downloadPlan, first string) {
		t.Helper()
		var r request
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		job, plan := p.review(&c, r, p.root, p.history())
		if len(job.URLs) > 0 {
			first = job.URLs[0]
		}
		return len(job.URLs), plan, first
	}
	raw := `{"action":"startSelected","id":"selection","selected":[3,1,2],"formats":{"1":1,"2":1,"3":1},"naming":"{序号} - {集号}","repeatPolicy":"match"`
	_, plan, _ := review(raw + "}")
	if !plan.Confirm || !slices.Equal(plan.Duplicates, []int{1, 2}) {
		t.Fatal("mixed confirmation", plan)
	}
	data, _ := json.Marshal(plan)
	var got struct {
		Matches []struct {
			Link, Height, SavedHeight int
			Status                    string
		}
		Revision string
	}
	if json.Unmarshal(data, &got) != nil || len(got.Matches) != 2 || got.Matches[0].Status != "same" || got.Matches[1].Status != "different" ||
		got.Matches[1].SavedHeight != 720 || got.Matches[1].Height != 1080 || got.Revision == "" {
		t.Fatal("missing exact or changed format", string(data))
	}
	choice := raw + `,"duplicates":[1,2],"revision":"` + got.Revision + `","repeat":"partial","skip":`
	if n, plan, u := review(choice + `[1]}`); n != 2 || plan.Confirm || plan.Block != "" || plan.Example != "01 - 2" || plan.OutputNeed != 2400 || u != sample.URLs[1] {
		t.Fatal("per-item preview", n, plan, u)
	}
	for _, invalid := range []string{"[3]", "[1,1]", "[2,1]", "[0]", "[-1]", "[1,3]"} {
		if _, plan, _ := review(choice + invalid + "}"); !plan.Confirm && plan.Block == "" {
			t.Fatal("forged skip", invalid)
		}
	}
	if _, plan, _ := review(strings.Replace(choice+`[1]}`, got.Revision, "outdated", 1)); !plan.Confirm {
		t.Fatal("stale revision")
	}
	if n, plan, _ := review(strings.Replace(raw, "match", "copy", 1) + "}"); n != 3 || plan.Confirm || plan.Block != "" {
		t.Fatal("copy", plan)
	}
	onlyExact := strings.Replace(raw, `"2":1`, `"2":2`, 1)
	if n, plan, u := review(onlyExact + "}"); n != 1 || plan.Confirm || plan.Block != "" || u != sample.URLs[2] || plan.Example != "01 - 3" {
		t.Fatal("match", n, plan)
	}
	if _, plan, _ := review(strings.Replace(strings.Replace(onlyExact, "[3,1,2]", "[1,2]", 1), `,"3":1`, "", 1) + "}"); plan.Block == "" || plan.Confirm {
		t.Fatal("created empty batch")
	}
	if _, plan, _ := review(strings.Replace(onlyExact, "match", "unknown", 1) + "}"); !plan.Confirm && plan.Block == "" {
		t.Fatal("unexpected automatic action")
	}
	// A resolved source can recycle a format identifier. Measured height must agree too.
	c.rows[0].item.Options[0].Height = 480
	if _, plan, _ := review(onlyExact + "}"); !plan.Confirm {
		t.Fatal("format ID alone is not sufficient")
	}
	c.rows[0].item.Options[0].Height = 1080
	for _, changed := range []formatOption{
		{FPS: 60}, {AudioRate: 128}, {AudioCodec: "Opus"}, {Language: "ja"}, {Width: 1440},
	} {
		first := &c.rows[0].item.Options[0]
		before := *first
		first.FPS, first.AudioRate, first.AudioCodec, first.Language, first.Width = changed.FPS, changed.AudioRate, changed.AudioCodec, changed.Language, changed.Width
		if _, plan, _ := review(onlyExact + "}"); !plan.Confirm || plan.Matches[0].Status != "different" {
			t.Fatalf("reused selector with changed specs must not auto-skip %+v", changed)
		}
		*first = before
	}
	entries, err := p.history().read()
	if err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		entries[i].File.Height = 0
	}
	if saveJSON(p.history().path, entries) != nil {
		t.Fatal("old history write")
	}
	if _, plan, _ := review(onlyExact + "}"); !plan.Confirm {
		t.Fatal("legacy metadata must not auto-skip")
	}
	for i := range entries {
		entries[i].Codec = ""
		entries[i].AudioID = ""
		entries[i].Track = ""
	}
	if saveJSON(p.history().path, entries) != nil {
		t.Fatal("old history write")
	}
	if _, plan, _ := review(onlyExact + "}"); !plan.Confirm || len(plan.Matches) != 2 || plan.Matches[0].Status != "unknown" {
		t.Fatal("legacy history without codec or audio must be reviewed", plan)
	}
}

func TestDesktopPlanKeepsCatalogSnapshot(t *testing.T) {
	p, sample := parallelFixture(t)
	c := videoCatalog{id: "a", rows: []candidate{{target: videoTarget{url: sample.URLs[0]}, item: itemView{Title: "原名", Size: 80}}}}
	q := newPreviews()
	defer close(q.stop)
	for i := 1; i <= 20; i++ {
		r := request{Action: "plan", Ticket: i, ID: c.id, Naming: "{标题}", Selected: []int{1}}
		q.submit(previewRequest{p, c, r, p.root, nil})
	}
	c.rows[0].item.Title = "新标题"
	timer := time.After(3 * time.Second)
	for {
		select {
		case v := <-q.done:
			if v.Reply != "plan" || v.Plan.Example != "原名" || v.ID != "a" || v.Plan.OutputNeed != 80 {
				t.Fatal(v.Plan)
			}
			if v.Ticket == 20 {
				return
			}
		case <-timer:
			t.Fatal("latest plan was lost")
		}
	}
}

func TestDesktopRunningSpaceReservations(t *testing.T) {
	p, sample := parallelFixture(t)
	sample.Estimates = []sizeEstimate{{Bytes: 100}, {Bytes: 200}, {Bytes: 300}, {Bytes: 400}}
	m := newBatchManager(p, t.Context(), func(view) {})
	state := view{Finished: []int{1}, Items: []itemView{{Link: 2, Status: "paused"}, {Link: 3, Status: "failed"}}}
	m.jobs[sample.ID] = &batchJob{savedBatch: savedBatch{p, sample}, state: state, cancel: func() {}}
	current := newTask([]string{"https://example.test/1"})
	current.Estimates = []sizeEstimate{{Bytes: 200, Merge: true}}
	same := true
	probe := func(path string, _ bool) (volumeSpace, error) {
		if !same && path == p.root {
			return volumeSpace{"output", 700}, nil
		}
		return volumeSpace{"shared", 799}, nil
	}
	active := m.reservations()
	s := p.measureReserved(current, probe, active)
	if !s.Same || s.SharedNeed != 800 || s.Block == "" {
		t.Fatal("combined volume", s)
	}
	same = false
	s = p.measureReserved(current, probe, active)
	if s.Same || s.OutputNeed != 600 || s.TempNeed != 800 || s.Block == "" {
		t.Fatal("separate volumes", s)
	}
	m.jobs[sample.ID].cancel = nil
	if s = p.measureReserved(current, probe, m.reservations()); s.Block != "" || s.OutputNeed != 200 || s.TempNeed != 400 {
		t.Fatal("paused job charged", s)
	}
}
