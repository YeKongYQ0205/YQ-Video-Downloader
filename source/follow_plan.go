package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

type followRoom struct {
	author, avatar string
	Room           string `json:"room,omitempty"`
	Start          int64  `json:"start,omitempty"`
	State          string `json:"state"`
	Title          string `json:"title,omitempty"`
	Cover          string `json:"cover,omitempty"`
}

func (r followRoom) key() string {
	if r.State != "online" {
		return ""
	}
	return r.lastSession()
}

// A previous observation may identify a job to stop, never one to start.
func (r followRoom) lastSession() string {
	if r.Start <= 0 || r.Room == "" {
		return ""
	}
	return r.Room + "@" + strconv.FormatInt(r.Start, 10)
}

type followGrade struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// The array is also the per-recording snapshot. Moving a grade in the UI
// never mutates an already running job or its reconnect attempts.
type followPriority [5]followGrade

func (p *followPriority) UnmarshalJSON(data []byte) error {
	// encoding/json normally discards the tail of overlong arrays.
	var list []struct {
		ID      string
		Enabled *bool
	}
	if err := json.Unmarshal(data, &list); err != nil || len(list) != len(p) {
		return errors.New("invalid follow priority")
	}
	for i, g := range list {
		if g.Enabled == nil {
			return errors.New("missing follow grade state")
		}
		p[i] = followGrade{g.ID, *g.Enabled}
	}
	return nil
}

var followGrades = [...]string{"10000", "400", "250", "150", "80"}

func (p followPriority) valid() bool {
	for i, g := range p {
		if !slices.Contains(followGrades[:], g.ID) || slices.ContainsFunc(p[:i], func(other followGrade) bool { return other.ID == g.ID }) {
			return false
		}
	}
	return true
}

func legacyFollowPriority(quality, fallback string) followPriority {
	var order followPriority
	index := slices.Index(followGrades[:], quality)
	ids := followGrades
	if index >= 0 {
		ids[0] = quality
		if fallback == "lower" {
			n := copy(ids[1:], followGrades[index+1:])
			copy(ids[1+n:], followGrades[:index])
			slices.Reverse(ids[1+n:])
		} else {
			copy(ids[1:], followGrades[:index])
		}
	}
	for i, id := range ids {
		order[i] = followGrade{id, i == 0 || quality == "best" || fallback != "strict"}
	}
	return order
}

type followOptions struct {
	priority followPriority
	Quality  string `json:"quality,omitempty"`
	Segment  int    `json:"segment,omitempty"`
	Folder   string `json:"folder,omitempty"`
}

type followSettings struct {
	followOptions
	Priority    followPriority `json:"priority"`
	Fallback    string         `json:"fallback,omitempty"` // read only for v1/v2 migration
	NeverRemind bool           `json:"neverRemind"`
}

type followRule struct {
	followOptions
	Star    bool   `json:"star,omitempty"`
	Plan    string `json:"plan,omitempty"`
	Bound   string `json:"bound,omitempty"`
	Stopped string `json:"stopped,omitempty"`
}

func defaultFollowSettings() followSettings {
	return followSettings{followOptions: followOptions{Segment: 600}, Priority: legacyFollowPriority("best", "")}
}
func (r followRule) withoutPlan() followRule {
	r.Plan, r.Bound = "", ""
	return r
}

// A waiting reservation survives missed checks. Once bound, it can only
// reconnect to the same broadcast, even after a long sleep.
func (r followRule) observe(s followRoom) (followRule, bool) {
	if r.Plan == "" {
		return r, false
	}
	key := s.key()
	if r.Plan == "once" {
		if r.Bound == "" {
			r.Bound = key
		} else if s.State == "offline" || key != "" && key != r.Bound {
			return r.withoutPlan(), false
		}
	}
	return r, key != "" && r.Stopped != key
}

// Room variants are ordered from highest to lowest by the platform parser.
// Manual recordings from home keep their original, exact-ID selection.
func chooseLiveVariant(choices []liveVariant, quality string, priority followPriority) liveVariant {
	if quality != "" {
		for _, q := range choices {
			if quality == "best" || quality == q.ID {
				return q
			}
		}
	}
	for _, g := range priority {
		if !g.Enabled {
			continue
		}
		for _, q := range choices {
			if q.ID == g.ID {
				return q
			}
		}
	}
	return liveVariant{}
}

func (p followPriority) first() string {
	for _, g := range p {
		if g.Enabled {
			return g.ID
		}
	}
	return ""
}
