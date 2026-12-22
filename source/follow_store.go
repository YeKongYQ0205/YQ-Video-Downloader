package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// Store only local choices and broadcast identifiers. No account cookies,
// creator names, covers, addresses or temporary streaming URLs are persisted.
const followFileLimit = 4 << 20

var followKey = regexp.MustCompile(`^[1-9][0-9]{0,18}@[1-9][0-9]{0,11}$`)
var followRunID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type followBook struct {
	Version  int                              `json:"version"`
	Run      string                           `json:"run,omitempty"`
	Settings followSettings                   `json:"settings"`
	Accounts map[string]map[string]followRule `json:"accounts"`
}
type followEdit struct {
	Quality     string         `json:"quality"`
	Segment     int            `json:"segment"`
	Ticket      int            `json:"ticket"`
	Always      bool           `json:"always"`
	Priority    followPriority `json:"priority"`
	NeverRemind bool           `json:"neverRemind"`
}

func (p locations) followPath() string { return filepath.Join(p.stateRoot(), "follow-live.json") }

func (o followOptions) valid(global bool) bool {
	return (o.Quality == "" || o.Quality == "best" || slices.Contains(followGrades[:], o.Quality)) &&
		(o.Segment == 0 && !global || slices.Contains([]int{60, 300, 600, 900, 1800, 3600}, o.Segment)) && len(o.Folder) <= 4096
}

func (s followSettings) valid() bool {
	return s.followOptions.valid(true) && s.Quality == "" && s.Fallback == "" && s.Priority.valid()
}

func (p locations) loadFollowBook() (followBook, error) {
	fresh := followBook{Version: 3, Settings: defaultFollowSettings(), Accounts: map[string]map[string]followRule{}}
	bad := errors.New("无法读取关注直播设置，已暂停监测。请检查本机的 follow-live.json。")
	if p.checkStateRoot() != nil || stateFile(p.followPath()) != nil {
		return fresh, bad
	}
	fi, err := os.Stat(p.followPath())
	if os.IsNotExist(err) {
		return fresh, nil
	}
	if err != nil || fi.Size() > followFileLimit {
		return fresh, bad
	}
	data, err := os.ReadFile(p.followPath())
	var b followBook
	if err != nil || json.Unmarshal(data, &b) != nil || (b.Version < 1 || b.Version > 3) || b.Accounts == nil ||
		b.Run != "" && !followRunID.MatchString(b.Run) ||
		b.Settings.Folder != "" && !p.safeRoot(b.Settings.Folder) {
		return fresh, bad
	}
	if b.Version < 3 {
		s := &b.Settings
		if s.Quality == "" || !s.followOptions.valid(true) || !slices.Contains([]string{"lower", "highest", "strict"}, s.Fallback) {
			return fresh, bad
		}
		s.Priority = legacyFollowPriority(s.Quality, s.Fallback)
		s.Quality, s.Fallback = "", ""
	}
	if !b.Settings.valid() {
		return fresh, bad
	}
	for owner, rules := range b.Accounts {
		if !followID.MatchString(owner) {
			return fresh, bad
		}
		for mid, r := range rules {
			if !followID.MatchString(mid) || !r.followOptions.valid(false) || r.Folder != "" && !p.safeRoot(r.Folder) ||
				!slices.Contains([]string{"", "always", "once"}, r.Plan) ||
				r.Bound != "" && !followKey.MatchString(r.Bound) || r.Stopped != "" && !followKey.MatchString(r.Stopped) ||
				r.Plan != "once" && r.Bound != "" {
				return fresh, bad
			}
		}
	}
	return b, nil
}
func (p locations) saveFollowBook(b followBook) error {
	if err := p.checkStateRoot(); err != nil {
		return err
	}
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		return err
	}
	return saveBoundedJSON(p.followPath(), b, followFileLimit)
}

func (b followBook) set(owner, mid string, r followRule) {
	if r == (followRule{}) {
		delete(b.Accounts[owner], mid)
		return
	}
	if b.Accounts[owner] == nil {
		b.Accounts[owner] = map[string]followRule{}
	}
	b.Accounts[owner][mid] = r
}
func (b followBook) rule(owner, mid string) followRule { return b.Accounts[owner][mid] }

// All accounts share the desktop lifetime, including accounts that are no
// longer signed in. Keep persistent choices and per-broadcast stop markers.
func (b followBook) clearBookings() bool {
	changed := false
	for owner, rules := range b.Accounts {
		for mid, r := range rules {
			if r.Plan == "once" {
				b.set(owner, mid, r.withoutPlan())
				changed = true
			}
		}
	}
	return changed
}

// A setting can retain its native folder, revert to inheritance, or use a
// ticket issued by the picker for this owner and slot. Never accept a path.
func (e followEdit) options(prior followOptions, d folderDraft, global bool) (followOptions, bool) {
	o := followOptions{Quality: e.Quality, Segment: e.Segment, Folder: prior.Folder}
	switch e.Ticket {
	case -1:
		o.Folder = ""
	case 0:
	default:
		if d.folder == "" || d.ticket != e.Ticket {
			return followOptions{}, false
		}
		o.Folder = d.folder
	}
	return o, o.valid(global)
}

func (r followRule) effective(s followSettings, root string) followOptions {
	s.priority = s.Priority
	s.Folder = cmp.Or(s.Folder, root)
	return r.followOptions.withDefaults(s.followOptions)
}

func (o followOptions) withDefaults(d followOptions) followOptions {
	if o.priority == (followPriority{}) {
		o.priority = d.priority
	}
	o.Quality = cmp.Or(o.Quality, d.Quality)
	o.Segment = cmp.Or(o.Segment, d.Segment)
	o.Folder = cmp.Or(o.Folder, d.Folder)
	return o
}
