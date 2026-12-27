package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

// This port only carries a typed media query. No page, header or account
// information is needed for the browser to make a Bilibili play request.
type biliQuery struct {
	Ep        int64  `json:"ep,omitempty"`
	BVID      string `json:"bvid,omitempty"`
	CID       int64  `json:"cid,omitempty"`
	Download  bool   `json:"download,omitempty"`
	AudioOnly bool   `json:"audioOnly,omitempty"`
	Subtitles bool   `json:"subtitles,omitempty"`
}

type biliResult struct {
	Access      string
	Issue       resolveIssue `json:"issue,omitempty"`
	Preview     bool
	Unavailable bool
	Protected   bool
	Title       string
	Info        biliInfo
	Subtitles   []biliSubtitle
	ViewPoints  json.RawMessage `json:"view_points,omitempty"`
}

// Public playback responses use booleans, numbers and strings for the same
// flags. Treat unexpected nonempty protection metadata as restricted.
type biliFlag bool

func (f *biliFlag) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "null", "false", "0", `"0"`, `""`:
		*f = false
	default:
		*f = true
	}
	return nil
}

type biliProtection struct {
	DRM               biliFlag `json:"is_drm"`
	DRMType           biliFlag `json:"drm_type"`
	ContentProtection biliFlag `json:"content_protection"`
}

func (p biliProtection) protected() bool {
	return bool(p.DRM || p.DRMType || p.ContentProtection)
}

type biliInfo struct {
	biliProtection
	Duration  int64 `json:"timelength"`
	Quality   int
	Preview   biliFlag `json:"is_preview"`
	IsPreview biliFlag `json:"isPreview"`
	Dash      struct {
		Video []biliTrack
		Audio []biliTrack
		Dolby struct {
			biliProtection
			Audio []biliTrack
		}
		Flac struct {
			biliProtection
			Audio *biliTrack
		}
	}
	Durl []biliDirect
}
type biliTrack struct {
	biliProtection
	ID, Width, Height, Codecid int
	Size, Bandwidth            int64
	Codecs                     string
	FrameRate                  biliFPS  `json:"frame_rate,omitempty"`
	FrameRateAlt               biliFPS  `json:"frameRate,omitempty"`
	URL                        string   `json:"base_url"`
	Backup                     []string `json:"backup_url"`
	URLAlt                     string   `json:"baseUrl,omitempty"`
	BackupAlt                  []string `json:"backupUrl,omitempty"`
}

// 播放接口可返回小数或 24000/1001 形式的分数。坏帧率只影响额外说明。
type biliFPS float64

func (fps *biliFPS) UnmarshalJSON(data []byte) error {
	*fps = 0
	if len(data) > 32 {
		return nil
	}
	num, den, ratio := strings.Cut(strings.Trim(string(data), `"`), "/")
	value, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return nil
	}
	if ratio {
		d, err := strconv.ParseFloat(den, 64)
		if err != nil || !(d > 0) {
			return nil
		}
		value /= d
	}
	if value > 0 && value <= 1000 {
		*fps = biliFPS(value)
	}
	return nil
}

type biliDirect struct {
	biliProtection
	Length, Size int64
	URL          string
	Backup       []string `json:"backup_url"`
	BackupAlt    []string `json:"backupUrl,omitempty"`
}

type biliSessionKey struct{}
type biliPlay func(context.Context, biliQuery) biliResult

// browserBridge 为两站的异步查询统一编号。只在当前连接上匹配编号和站点，
// 同时到达的播放查询可以乱序返回，只有 session 主循环会向桌面宿主写入。
type browserBridge struct {
	requests chan view
	mu       sync.Mutex
	sequence uint64
	pending  map[string]browserWait
}
type browserWait struct {
	kind  string
	reply chan request
}

func newBrowserBridge() *browserBridge {
	return &browserBridge{requests: make(chan view, maxConcurrency), pending: make(map[string]browserWait)}
}

// 先登记再发送，避免极快的结果丢失。排队和回复共用一个超时。
// 接收通道只缓存一次结果，等待者恰好取消时不会阻塞主循环。
func (b *browserBridge) ask(ctx context.Context, q view, limit time.Duration) request {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	reply := make(chan request, 1)
	b.mu.Lock()
	b.sequence++
	q.ID = strconv.FormatUint(b.sequence, 10)
	b.pending[q.ID] = browserWait{q.Status, reply}
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.pending, q.ID); b.mu.Unlock() }()
	if ctx.Err() != nil {
		return request{}
	}
	select {
	case b.requests <- q:
	case <-ctx.Done():
		return request{}
	}
	select {
	case res := <-reply:
		return res
	case <-ctx.Done():
		// 通知桌面宿主及时停止读取并关闭临时页面。
		if q.Douyin != nil {
			select {
			case b.requests <- view{Status: "douyinCancel", ID: q.ID}:
			default:
			}
		}
		return request{}
	}
}

func (b *browserBridge) play(ctx context.Context, q biliQuery) biliResult {
	r := b.ask(ctx, view{Status: "bili", Bili: &q}, 30*time.Second)
	if r.Bili == nil {
		return biliResult{Access: "error", Issue: issueTimeout}
	}
	return *r.Bili
}

func (b *browserBridge) douyin(ctx context.Context, q douyinQuery) douyinResult {
	r := b.ask(ctx, view{Status: "douyin", Douyin: &q}, 90*time.Second)
	if r.Douyin == nil {
		return douyinResult{State: "timeout"}
	}
	return *r.Douyin
}

func (b *browserBridge) receive(req request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w, ok := b.pending[req.ID]
	if !ok || (req.Bili != nil) == (req.Douyin != nil) || (w.kind == "bili") != (req.Bili != nil) {
		return
	}
	delete(b.pending, req.ID)
	w.reply <- req
}
