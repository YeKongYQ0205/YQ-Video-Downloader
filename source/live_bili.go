package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
)

const biliLiveAPI = "https://api.live.bilibili.com/"

var biliLivePullHost = regexp.MustCompile(`^d[0-9]+--cn-gotcha[0-9]+[a-z]?\.bilivideo\.com$`)
var biliLivePullPath = regexp.MustCompile(`^/live-bvc/[0-9]+/live_[A-Za-z0-9_-]+\.flv$`)
var biliLiveRelay = regexp.MustCompile(`^[0-9a-f]{32}\.v\.smtcdns\.net$`)

// The regional host must echo both the original CDN hostname and the
// unmodified stream path. It is never a starting URL or a redirector.
func biliDeliveryNode(from, to *url.URL) bool {
	return biliLivePullHost.MatchString(from.Host) && biliLivePullPath.MatchString(from.EscapedPath()) &&
		dyTrustedURL(to.String(), "smtcdns.net") && biliLiveRelay.MatchString(to.Host) &&
		to.EscapedPath() == "/"+from.Host+from.EscapedPath()
}

type biliLiveCodec struct {
	Codec   string                         `json:"codec_name"`
	Quality int                            `json:"current_qn"`
	Choices []int                          `json:"accept_qn"`
	Base    string                         `json:"base_url"`
	DRM     bool                           `json:"drm"`
	Pushing *bool                          `json:"is_pushing"`
	Hosts   []struct{ Host, Extra string } `json:"url_info"`
}
type biliLiveResponse struct {
	Code int
	Data struct {
		UID       int64 `json:"uid"`
		Room      int64 `json:"room_id"`
		Short     int64 `json:"short_id"`
		Started   int64 `json:"live_time"`
		Status    *int  `json:"live_status"`
		Hidden    bool  `json:"is_hidden"`
		Locked    bool  `json:"is_locked"`
		Encrypted bool
		Play      struct {
			List struct {
				Descriptions []struct {
					QN   int
					Desc string
				} `json:"g_qn_desc"`
				Streams []struct {
					Protocol string `json:"protocol_name"`
					Formats  []struct {
						Format string          `json:"format_name"`
						Codecs []biliLiveCodec `json:"codec"`
					} `json:"format"`
				} `json:"stream"`
			} `json:"playurl"`
		} `json:"playurl_info"`
	}
}

func biliLiveInfo(ctx context.Context, r liveRoom, key string) liveInfo {
	l := liveInfo{liveRoom: r}
	qn := 10000
	if key != "" && key != "best" {
		n, err := strconv.Atoi(key)
		if err != nil || n <= 0 || n > 100000 {
			l.problem = "quality"
			return l
		}
		qn = n
	}
	raw, problem := liveMetadata(ctx, fmt.Sprintf("%sxlive/web-room/v2/index/getRoomPlayInfo?room_id=%s&protocol=0,1&format=0,1,2&codec=0,1&qn=%d&platform=web&ptype=8", biliLiveAPI, r.id, qn), biliLiveBase, 2<<20)
	if problem != "" {
		l.problem = problem
		return l
	}
	var reply biliLiveResponse
	if json.Unmarshal(raw, &reply) != nil {
		l.problem = "unavailable"
		return l
	}
	d := reply.Data
	switch {
	case reply.Code == -101 || reply.Code == -352 || reply.Code == -412 || reply.Code == -403:
		l.problem = "verify"
		return l
	case reply.Code != 0 || d.Room <= 0:
		l.problem = "missing"
		return l
	case d.Hidden || d.Locked || d.Encrypted:
		l.problem = "denied"
		return l
	}
	l.id = strconv.FormatInt(d.Room, 10)
	l.mid = strconv.FormatInt(d.UID, 10)
	if r.id != l.id && strconv.FormatInt(d.Short, 10) != r.id {
		l.problem = "changed"
		return l
	}
	if d.Status == nil || *d.Status < 0 || *d.Status > 2 {
		l.problem = "unavailable"
		return l
	}
	if *d.Status != 1 {
		l.problem = "offline"
		return l
	}
	if d.Started <= 0 {
		l.problem = "unavailable"
		return l
	}
	l.session = strconv.FormatInt(d.Started, 10)
	names := map[int]string{}
	for _, desc := range d.Play.List.Descriptions {
		names[desc.QN] = desc.Desc
	}
	var choices []int
	protected := false
	maxQuality := 0
	for _, st := range d.Play.List.Streams {
		if st.Protocol != "http_stream" {
			continue
		}
		for _, format := range st.Formats {
			if format.Format != "flv" {
				continue
			}
			// Prefer AVC when both codecs represent the same source quality.
			for _, codecName := range []string{"avc", "hevc"} {
				for _, codec := range format.Codecs {
					if codec.DRM {
						protected = true
						continue
					}
					if codec.Codec != codecName || codec.Pushing != nil && !*codec.Pushing || codec.Quality <= 0 || len(codec.Base) < 2 || codec.Base[0] != '/' {
						continue
					}
					id := strconv.Itoa(codec.Quality)
					for _, host := range codec.Hosts {
						l.add(id, cmp.Or(names[codec.Quality], "画质 "+id), host.Host+codec.Base+host.Extra)
					}
					if slices.ContainsFunc(l.variants, func(q liveVariant) bool { return q.ID == id }) {
						maxQuality = max(maxQuality, codec.Quality)
						choices = append(choices, codec.Choices...)
					}
				}
			}
		}
	}
	if protected && len(l.variants) == 0 {
		l.problem = "denied"
		return l
	}
	// accept_qn is only a hint. A guest request for another quality can
	// silently return the original one. Offer only confirmed current_qn values
	// for this room and broadcast, with a bounded budget for extra probes.
	if key == "" || key == "best" {
		seen := map[int]bool{}
		for _, qn := range choices {
			if len(seen) >= 6 || ctx.Err() != nil {
				break
			}
			if seen[qn] || qn <= 0 || qn > maxQuality || names[qn] == "" || len(l.variants) >= 12 {
				continue
			}
			seen[qn] = true
			id := strconv.Itoa(qn)
			if slices.ContainsFunc(l.variants, func(q liveVariant) bool { return q.ID == id }) {
				continue
			}
			l.otherQualities = append(l.otherQualities, liveQuality{id, names[qn]})
		}
	}
	if key == "" {
		l.confirmBiliQualities(ctx)
	} else {
		l.sortBiliQualities()
	}
	return l
}

func (l *liveInfo) confirmBiliQualities(ctx context.Context) {
	check, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, q := range l.otherQualities {
		if check.Err() != nil || len(l.variants) >= 12 {
			break
		}
		other := biliLiveInfo(check, l.liveRoom, q.ID)
		if other.problem == "verify" || other.problem == "denied" || other.problem == "offline" || other.problem == "changed" {
			l.problem = other.problem
			break
		}
		if other.problem != "" {
			continue
		}
		if other.liveRoom != l.liveRoom || other.session != l.session || other.mid != l.mid {
			l.problem = "changed"
			break
		}
		for _, v := range other.variants {
			if v.ID == q.ID {
				l.add(q.ID, q.Label, v.urls...)
			}
		}
	}
	l.otherQualities = nil
	l.sortBiliQualities()
}

func (l *liveInfo) sortBiliQualities() {
	slices.SortStableFunc(l.variants, func(a, b liveVariant) int {
		x, _ := strconv.Atoi(a.ID)
		y, _ := strconv.Atoi(b.ID)
		return cmp.Compare(y, x)
	})
}

// Fetch display-only metadata for a direct URL. Following and reconnects
// already have a snapshot and must not wait on a second profile lookup.
func (l *liveInfo) biliSummary(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := liveMetadata(ctx, biliLiveAPI+"room/v1/Room/get_info?room_id="+l.id, biliLiveBase, 2<<20)
	var info struct {
		Code int
		Data struct {
			ID              int64 `json:"room_id"`
			UID             int64
			Uname, Face     string
			Title, Keyframe string
			Cover           string `json:"user_cover"`
		}
	}
	if err == "" && json.Unmarshal(body, &info) == nil && info.Code == 0 && strconv.FormatInt(info.Data.ID, 10) == l.id &&
		(info.Data.UID == 0 || strconv.FormatInt(info.Data.UID, 10) == l.mid) {
		l.title = info.Data.Title
		l.cover = cmp.Or(followImage(info.Data.Cover), followImage(info.Data.Keyframe))
		l.author, l.avatar = cleanTitle(info.Data.Uname), followImage(info.Data.Face)
	}
	if followID.MatchString(l.mid) && (l.author == "" || l.avatar == "" || l.cover == "") {
		room := lookupFollowRooms(ctx, []string{l.mid})[l.mid]
		if room.Room == l.id {
			l.author, l.avatar = cmp.Or(l.author, room.author), cmp.Or(l.avatar, room.avatar)
			if room.Start == 0 || strconv.FormatInt(room.Start, 10) == l.session {
				l.title, l.cover = cmp.Or(l.title, room.Title), cmp.Or(l.cover, room.Cover)
			}
		}
	}
}
