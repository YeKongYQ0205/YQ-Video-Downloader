// The desktop client uses framed JSON over private pipes.
package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxFrame = 512 * 1024
	// Only a gallery reply can carry a long list of individual media URLs.
	// Ordinary commands and all other page data keep the normal frame limit.
	maxGalleryFrame  = 2 * 1024 * 1024
	maxResponseFrame = 2 * 1024 * 1024 // desktop/host/Engine.cs MaxResponse
	maxExpandedLinks = 1000
	maxConcurrency   = 8
	// Covers a full expanded queue including JSON-escaped URLs, title
	// fields, track selections and per-item recovery information.
	maxTaskBytes = 96 << 20
)

type request struct {
	MediaOptions
	invalidCommand  bool
	Fresh           bool              `json:"fresh,omitempty"`
	Transient       bool              `json:"transient,omitempty"`
	Limit           int               `json:"limit,omitempty"`
	FollowSessions  map[string]string `json:"followSessions,omitempty"`
	FollowRun       string            `json:"followRun,omitempty"`
	FollowPage      *followPage       `json:"followPage,omitempty"`
	FollowEdit      *followEdit       `json:"followEdit,omitempty"`
	Caption         bool              `json:"caption,omitempty"`
	Picture         int               `json:"picture,omitempty"`
	Rooms           []liveOptions     `json:"rooms,omitempty"`
	Filter          historyFilter     `json:"filter,omitempty"`
	Record          string            `json:"record,omitempty"`
	Records         []string          `json:"records,omitempty"`
	PickedFile      string            `json:"pickedFile,omitempty"`
	ReuseSpec       bool              `json:"reuseSpec,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	Codec           string            `json:"codec,omitempty"`
	Cover           bool              `json:"cover,omitempty"`
	Subtitles       []string          `json:"subtitles,omitempty"`
	Douyin          *douyinResult     `json:"douyin,omitempty"`
	Bili            *biliResult       `json:"bili,omitempty"`
	Action          string            `json:"action"`
	ID              string            `json:"id"`
	Link            int               `json:"link"`
	Page            int               `json:"page,omitempty"`
	URLs            []string          `json:"urls"`
	Totals          []int             `json:"totals,omitempty"`
	FromSpace       bool              `json:"fromSpace,omitempty"`
	FromBasket      bool              `json:"fromBasket,omitempty"`
	Concurrency     int               `json:"concurrency"`
	PerformanceMode string            `json:"performanceMode,omitempty"`
	RateKiB         int               `json:"rateKiB,omitempty"`
	Quality         string            `json:"quality"`
	Notify          bool              `json:"notify"`
	Selected        []int             `json:"selected"`
	Formats         map[int]int       `json:"formats"`
	AudioTracks     map[int]int       `json:"audioTracks,omitempty"`
	Naming          string            `json:"naming,omitempty"`
	AutoNumber      *bool             `json:"autoNumber,omitempty"`
	Ticket          int               `json:"ticket,omitempty"`
	Confirmed       bool              `json:"confirmed"`
	Repeat          string            `json:"repeat,omitempty"`
	RepeatPolicy    string            `json:"repeatPolicy,omitempty"`
	Revision        string            `json:"revision,omitempty"`
	Skip            []int             `json:"skip,omitempty"`
	Duplicates      []int             `json:"duplicates,omitempty"`

	UsePickedFolder bool `json:"usePickedFolder,omitempty"`
	RecentFolder    int  `json:"recentFolder,omitempty"`
	RememberFolder  bool `json:"rememberFolder,omitempty"`
	DraftFolder     bool `json:"draftFolder,omitempty"`
}

type view struct {
	Schedule string `json:"schedule,omitempty"`
	Issue    string `json:"issue,omitempty"`
	MediaOptions
	Partial bool `json:"partial,omitempty"`
	*SearchQueueView
	SearchID       string        `json:"searchID,omitempty"`
	SearchSource   string        `json:"searchSource,omitempty"`
	Restored       bool          `json:"restored,omitempty"`
	SelectionSaved bool          `json:"selectionSaved,omitempty"`
	FollowFailures []followIssue `json:"followFailures,omitempty"`
	Avatar         string        `json:"avatar,omitempty"`
	Following      *followUpdate `json:"following,omitempty"`
	LiveID         string        `json:"liveID,omitempty"`
	LivePlatform   string        `json:"livePlatform,omitempty"`
	LiveState      string        `json:"liveState,omitempty"`
	Caption        bool          `json:"caption,omitempty"`
	ImageCount     int           `json:"imageCount,omitempty"`
	ImageDone      int           `json:"imageDone,omitempty"`
	Missing        []int         `json:"missing,omitempty"`
	picture        int
	resume         *itemReservation
	Author         string `json:"author,omitempty"`
	Elapsed        int    `json:"elapsed,omitempty"`
	StopAt         int64  `json:"stopAt,omitempty"`
	Segment        int    `json:"segment,omitempty"`
	priority       uint64
	planned        int64
	estimates      []sizeEstimate
	TimeState      string       `json:"timeState,omitempty"`
	History        *historyPage `json:"history,omitempty"`
	Record         string       `json:"record,omitempty"`
	NativeValue    string       `json:"nativeValue,omitempty"`
	actualFormat   formatOption
	Mode           string        `json:"mode,omitempty"`
	Codec          string        `json:"codec,omitempty"`
	Cover          bool          `json:"cover,omitempty"`
	Subtitles      []string      `json:"subtitles,omitempty"`
	Batch          int           `json:"batch,omitempty"`
	Reply          string        `json:"reply,omitempty"`
	Running        int           `json:"running,omitempty"`
	Douyin         *douyinQuery  `json:"douyin,omitempty"`
	Bili           *biliQuery    `json:"bili,omitempty"`
	CanBili        bool          `json:"canBili,omitempty"`
	Status         string        `json:"status"`
	ID             string        `json:"id,omitempty"`
	Folder         string        `json:"folder,omitempty"`
	CanChoose      bool          `json:"canChoose,omitempty"`
	CanSearch      bool          `json:"canSearch,omitempty"`
	CanPlan        bool          `json:"canPlan,omitempty"`
	Plan           *downloadPlan `json:"plan,omitempty"`
	Ticket         int           `json:"ticket,omitempty"`
	Phase          string        `json:"phase,omitempty"`
	Quality        string        `json:"quality,omitempty"`
	Custom         bool          `json:"custom,omitempty"`
	Warning        string        `json:"warning,omitempty"`
	NeedDouyin     bool          `json:"needDouyin,omitempty"`
	RetryDouyin    *douyinQuery  `json:"retryDouyin,omitempty"`
	Title          string        `json:"title,omitempty"`
	Format         string        `json:"format,omitempty"`
	Thumbnail      string        `json:"thumbnail,omitempty"`
	Duration       string        `json:"duration,omitempty"`
	Message        string        `json:"message,omitempty"`
	Links          int           `json:"links,omitempty"`
	Link           int           `json:"link,omitempty"`
	Attempt        int           `json:"attempt,omitempty"`
	Completed      int           `json:"completed"`
	Finished       []int         `json:"finished,omitempty"`
	Skipped        []int         `json:"skipped,omitempty"`
	Removed        int           `json:"removed,omitempty"`
	Paused         int           `json:"paused,omitempty"`
	Failed         int           `json:"failed,omitempty"`
	Page           int           `json:"page,omitempty"`
	Pages          int           `json:"pages,omitempty"`
	PageSize       int           `json:"pageSize,omitempty"`
	Waiting        int           `json:"waiting,omitempty"`
	queue          *queueSnapshot
	removedItems   []bool
	Total          int        `json:"total,omitempty"`
	Bytes          int64      `json:"bytes,omitempty"`
	Size           int64      `json:"size,omitempty"`
	Speed          int64      `json:"speed,omitempty"`
	ETA            int64      `json:"eta,omitempty"`
	Items          []itemView `json:"items,omitempty"`
	Notify         bool       `json:"notify,omitempty"`

	Collection     *collectionView `json:"collection,omitempty"`
	CanChooseBatch bool            `json:"canChooseBatch,omitempty"`
	RecentFolders  []string        `json:"recentFolders,omitempty"`
	Episodes       []episodeState  `json:"episodes,omitempty"`
	Covers         []coverState    `json:"covers,omitempty"`
	ItemWarnings   map[int]string  `json:"itemWarnings,omitempty"`
}

type locations struct{ root, legacyRoot, work, bin string }

type itemControl struct {
	resume   *itemReservation
	Wake     bool
	Picture  int
	Priority bool
	Link     int
	Pause    bool
	Remove   bool
}

type task struct {
	MediaOptions
	ParentIdentity          string `json:"parentIdentity,omitempty"`
	Destination             string `json:"destination,omitempty"`
	OutputVersion           int    `json:"outputVersion,omitempty"`
	materialDir             string
	reuseVideoTrack         string // selected video track, only while filling a missing audio file
	durationMS              int64
	autoLang                *string
	Caption                 bool `json:"caption,omitempty"`
	retryLink, retryPicture int
	retryAssets             map[int]bool      // 仅本次用户重试，断点和断网自动恢复不继承。
	Mode                    string            `json:"mode,omitempty"`
	Codec                   string            `json:"codec,omitempty"`
	Cover                   bool              `json:"cover,omitempty"`
	Subtitles               batchList[string] `json:"subtitles,omitempty"`
	Batch                   int               `json:"batch,omitempty"`
	ID                      string            `json:"id"`
	Root                    string            `json:"root,omitempty"`
	Concurrency             int               `json:"concurrency,omitempty"`
	Quality                 string            `json:"quality,omitempty"`
	Notify                  bool              `json:"notify,omitempty"`
	Expanded                bool              `json:"expanded,omitempty"`
	// For selected videos, zero denotes a single video URL and a positive
	// number denotes one specific entry on a multi-video page.
	Selection      batchList[int]          `json:"selection,omitempty"`
	ChosenCodecs   batchList[string]       `json:"chosenCodecs,omitempty"`
	CIDs           batchList[int64]        `json:"cids,omitempty"`
	FormatIDs      batchList[string]       `json:"formatIDs,omitempty"`
	Specs          batchList[trackSpec]    `json:"specs,omitempty"`
	AudioSpecs     batchList[trackSpec]    `json:"audioSpecs,omitempty"`
	AudioBytes     batchList[int64]        `json:"audioBytes,omitempty"`
	SkipParts      batchList[string]       `json:"skipParts,omitempty"`
	Direct         batchList[bool]         `json:"direct,omitempty"`
	Estimates      batchList[sizeEstimate] `json:"estimates,omitempty"`
	Naming         string                  `json:"naming,omitempty"`
	PrefixNumber   bool                    `json:"prefixNumber,omitempty"`
	Names          batchList[nameFields]   `json:"names,omitempty"`
	Details        batchList[mediaDetails] `json:"details,omitempty"`
	Recorded       batchList[bool]         `json:"recorded,omitempty"`
	URLs           batchList[string]       `json:"urls"`
	Finished       batchList[bool]         `json:"finished"`
	Paused         batchList[bool]         `json:"paused,omitempty"`
	Removed        batchList[bool]         `json:"removed,omitempty"`
	Failures       batchList[string]       `json:"failures,omitempty"`
	ReceiptVersion int                     `json:"receiptVersion,omitempty"`
	Legacy         bool                    `json:"-"`
	existing       map[string]bool
	skipped        []int // 仅在创建批次的回执中用于同步原始勾选项与预览
	controls       chan itemControl
	pool           *transferSlots
	attachmentFor  *historyEntry
}

var idPattern = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{8}$`)

func validLinks(urls []string) bool {
	return len(urls) <= 50 && validQueue(urls)
}

func webURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 8192 || u.Hostname() == "" || u.User != nil ||
		(u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(raw, "\r\n\t \\") {
		return nil
	}
	return u
}

func validQueue(urls []string) bool {
	return len(urls) > 0 && len(urls) <= maxExpandedLinks &&
		!slices.ContainsFunc(urls, func(raw string) bool { return webURL(raw) == nil })
}

func validOptions(concurrency int, quality string) bool {
	// Empty options identify a legacy checkpoint or an older popup.
	return concurrency >= 0 && concurrency <= maxConcurrency &&
		(quality == "" || quality == "best" || quality == "1080" || quality == "720")
}

func newTask(urls []string) task {
	salt := make([]byte, 4)
	rand.Read(salt)
	id := time.Now().Format("20060102-150405-") + hex.EncodeToString(salt)
	return task{ID: id, ReceiptVersion: 1, URLs: urls, Finished: make([]bool, len(urls))}
}

// Generic extractors often use the basename (e.g. video.mp4) as their ID.
// Use one resume index per input, so two distinct URLs are not conflated.
func (p locations) archive(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.ids", i+1))
}
func (p locations) out(t task) string { return filepath.Join(p.taskRoot(t), t.ID) }
func (p locations) save(t task) error {
	if !p.owns(t.ID) {
		return errors.New("checkpoint does not belong to this batch")
	}
	if err := p.checkWork(); err != nil {
		return err
	}
	data, err := t.checkpoint()
	if err != nil {
		return err
	}
	return saveStateBytes(filepath.Join(p.work, "task.json"), data)
}

func saveJSON(name string, value any) error {
	return saveBoundedJSON(name, value, 0)
}

func saveBoundedJSON(name string, value any, limit int) error {
	data, err := boundedJSON(value, limit)
	if err != nil {
		return err
	}
	return saveStateBytes(name, data)
}

func boundedJSON(value any, limit int) ([]byte, error) {
	data, err := json.Marshal(value)
	if limit > 0 && len(data) > limit {
		return nil, errors.New("保存的数据过大，未修改原记录。")
	}
	return data, err
}

func saveStateBytes(name string, data []byte) error {
	if err := stateFile(name); err != nil {
		return err
	}
	if err := stateFile(name + ".tmp"); err != nil {
		return err
	}
	// A previous interrupted write may leave a staging name. Never truncate
	// an existing file by that name: even an ordinary file can be a hard link.
	tmp := name + ".tmp"
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil && (strings.HasSuffix(name, ".pending.json") || strings.HasSuffix(name, ".files.json") || strings.HasSuffix(name, ".completed.json") || filepath.Base(name) == "transfer.json" || filepath.Base(name) == "task.json") {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(tmp, name)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func (p locations) load() (task, error) {
	var t task
	if err := p.checkWork(); err != nil {
		return t, err
	}
	b, err := readStateBytes(filepath.Join(p.work, "task.json"), maxCheckpointBytes, nil)
	if err != nil {
		return t, err
	}
	if err := decodeCheckpoint(b, &t); err != nil {
		return task{}, errors.New("invalid task")
	}
	// Checkpoints predating folder selection belong to the original Downloads directory.
	if t.Root == "" && filepath.Base(p.work) == "active" {
		t.Root = p.legacyRoot
	}
	t.Legacy = t.ReceiptVersion == 0
	if t.ParentIdentity != "" && (t.Destination != "" || !validTrackDigest(t.ParentIdentity)) || t.Destination != "" && !validTrackDigest(t.Destination) || t.ReceiptVersion < 0 || t.ReceiptVersion > 1 || !p.owns(t.ID) || t.Batch < 0 || t.Batch > maxBatchNumber || !validQueue(t.URLs) ||
		len(t.URLs) != len(t.Finished) || (len(t.Paused) != 0 && len(t.Paused) != len(t.URLs)) || !p.safeRoot(p.taskRoot(t)) ||
		!validOptions(t.Concurrency, t.Quality) || (!t.Expanded && len(t.URLs) > 50) || !t.validSelection() ||
		(len(t.Removed) != 0 && len(t.Removed) != len(t.URLs)) || !t.validFailures() {
		return task{}, errors.New("invalid task")
	}
	// The scheduler clears a removal if a finished file wins the race.
	// Never count one slot twice and clean up an unrelated pending slot.
	for i, removed := range t.Removed {
		if removed && t.Finished[i] {
			return task{}, errors.New("conflicting task state")
		}
	}
	return t, nil
}

func (p locations) cleanup() error {
	return p.clearWork("", false)
}

func (p locations) clearWork(id string, completed bool) error {
	if err := p.checkWork(); err != nil {
		return err
	}
	names := []string{"task.json.tmp", "task.json"}
	if id != "" && !p.owns(id) {
		return errors.New("unexpected batch id")
	}
	if completed {
		names = append(names, id+".completed.json")
	} else if id != "" {
		// 独立的零字节标记不需要重写被占用的记录，也不复制任务中的链接。
		// 先标记，再清分片和任务记录。只有最后一步才移除标记。
		marker := id + ".cancelled"
		f, err := os.OpenFile(filepath.Join(p.work, marker), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsNotExist(err) {
			return nil // 工作目录已经清理，无需重建。
		}
		if err == nil {
			err = f.Close()
		}
		if err != nil && !p.cancelled(id) {
			return err
		}
		names = append(names, marker)
	}
	// Remove temporary parts before the checkpoint, so an interrupted cleanup
	// keeps a recoverable checkpoint. Do not recurse outside our parts folder.
	if err := p.clearParts(0); err != nil {
		return err
	}
	for _, name := range names {
		path := filepath.Join(p.work, name)
		if err := stateFile(path); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if entries, e := os.ReadDir(p.work); e == nil && len(entries) == 0 {
		_ = os.Remove(p.work)
	}
	return nil
}

func readMessage(r io.Reader) (request, error) {
	var n uint32
	var req request
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return req, err
	}
	if n == 0 || n > maxGalleryFrame {
		return req, errors.New("invalid message size")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return req, err
	}
	err := json.Unmarshal(b, &req)
	if n > maxFrame {
		if req.Action != "douyinResult" || req.ID == "" {
			return request{}, errors.New("invalid message size")
		}
		if req.Douyin == nil || req.Douyin.Kind != "note" || req.Douyin.State != "ok" ||
			len(req.Douyin.Tracks) != 0 || req.Douyin.ImageCount < 1 || req.Douyin.ImageCount != len(req.Douyin.Images) {
			return request{Action: req.Action, ID: req.ID, Douyin: &douyinResult{State: "error"}}, nil
		}
	}
	// Release a pending roster lookup without accepting any partial page.
	if err != nil && req.Action == "followPage" {
		return request{Action: req.Action, ID: req.ID, Ticket: req.Ticket, Page: req.Page, Mode: "invalid"}, nil
	}
	// Playback metadata comes from a remote service. An unexpected field
	// type invalidates that one lookup, not the whole engine connection.
	if req.Action == "douyinResult" && req.ID != "" && (err != nil || req.Douyin == nil || req.Bili != nil) {
		return request{Action: req.Action, ID: req.ID, Douyin: &douyinResult{State: "error"}}, nil
	}
	if req.Action == "biliResult" && req.ID != "" && (err != nil || req.Bili == nil || req.Douyin != nil) {
		return request{Action: req.Action, ID: req.ID, Bili: &biliResult{Access: "error"}}, nil
	}
	// The whole bounded frame was consumed, so the next header is still
	// aligned. Keep only reply identifiers, never execute a partial command.
	if err != nil || req.Action == "" {
		return request{invalidCommand: true, Action: cleanTitle(req.Action), ID: cleanTitle(req.ID),
			Record: cleanTitle(req.Record), Ticket: req.Ticket, Mode: cleanTitle(req.Mode)}, nil
	}
	return req, nil
}

// Match the host's acknowledgement types to release pending dialogs and
// start counters without changing the busy state of other work.
func (req request) rejection(downloads, recordings int) view {
	v := view{Status: "note", ID: req.ID, Reply: req.Action, Ticket: req.Ticket,
		Running: downloads, Message: "请求格式不正确，请检查输入后重试。"}
	switch {
	case req.Action == "liveStart":
		v.Status, v.Running = "liveBatch", recordings
	case req.Action == "followStart":
		v.Status, v.Running, v.Mode = "followBatch", recordings, req.Mode
	case req.Action == "liveChoose":
		v.Status = "liveFolder"
	case req.Action == "followChoose":
		v.Status, v.Record = "followFolder", req.Record
	case isHistoryAction(req.Action):
		v.Status, v.Record = "historyResult", req.Record
	case req.Action == "plan":
		v.Status, v.Plan = "plan", &downloadPlan{}
		v.Plan.Block = v.Message
	}
	return v
}

func writeMessage(w io.Writer, v view) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// The host closes the entire pipe on an oversized response. In
	// particular, the history platform list spans every page. Reply to the
	// original ticket with a bounded error and keep other jobs connected.
	if len(b) > maxResponseFrame {
		small := view{Status: "note", ID: cleanTitle(v.ID), Reply: cleanTitle(v.Reply), Ticket: v.Ticket,
			Running: v.Running, Message: "返回内容过大，无法显示，请缩小范围后重试。"}
		if v.Status == "historyResult" {
			small.Status, small.Record = v.Status, cleanTitle(v.Record)
			small.Message = "历史记录内容过大，无法显示本页。已保留原记录。"
		}
		b, err = json.Marshal(small)
		if err != nil {
			return err
		}
	}
	out := make([]byte, 4+len(b))
	binary.LittleEndian.PutUint32(out, uint32(len(b)))
	copy(out[4:], b)
	n, err := w.Write(out)
	if err == nil && n != len(out) {
		return io.ErrShortWrite
	}
	return err
}

type event struct {
	state   view
	end     *task
	ok      bool
	resumed uint64
}

func (p locations) batchView(t task, status string) view {
	finished := t.finishedLinks()
	return view{MediaOptions: t.MediaOptions, Status: status, Mode: t.Mode, Codec: t.Codec, Cover: t.Cover, Caption: t.Caption, Subtitles: t.Subtitles, ID: t.ID, Folder: p.out(t), Links: len(t.URLs),
		Completed: len(finished), Finished: finished, Removed: t.removedCount(), removedItems: slices.Clone(t.Removed), estimates: t.Estimates}
}

// A paused legacy job can acquire per-input state before its first
// expansion. Re-indexing it would move removals and retries to other URLs.
func (t task) hasItemState() bool {
	return slices.Contains(t.Finished, true) || len(t.Paused) > 0 || len(t.Removed) > 0 ||
		len(t.Failures) > 0 || len(t.Recorded) > 0 || len(t.Details) > 0
}

// Freeze the resolved list before starting the first transfer. Its order is
// part of the checkpoint: each index owns its file prefix and resume archive.
func prepareBatch(ctx context.Context, p locations, t task, events chan<- event) {
	if !t.Expanded && t.Concurrency > 1 {
		resolved := t
		resolved.Expanded = true
		if !t.hasItemState() {
			urls, err := expandLinks(ctx, p, t.URLs, t.Concurrency)
			if err != nil || !validQueue(urls) {
				v := view{ID: t.ID, Folder: p.out(t), Links: len(t.URLs), Message: "列表解析未完成，请重试。"}
				events <- event{state: v, end: &t}
				return
			}
			resolved.URLs, resolved.Finished = urls, make([]bool, len(urls))
		}
		if err := p.save(resolved); err != nil {
			v := view{ID: t.ID, Folder: p.out(t), Links: len(t.URLs), Message: "无法保存视频列表，请检查磁盘空间。"}
			events <- event{state: v, end: &t}
			return
		}
		t = resolved
	}
	runDownloads(ctx, p, t, events, attempt)
}

func session(p locations, owner uintptr, chooseFolder func(string, uintptr) (string, error)) {
	sessionContext(context.Background(), p, owner, chooseFolder)
}

func sessionContext(ctx context.Context, p locations, owner uintptr, chooseFolder func(string, uintptr) (string, error)) {
	// One writer orders catalog replies, playback requests and per-batch deltas.
	// A broken output pipe must take the same shutdown path as stdin EOF:
	// stop the workers, seal the current recording and release the lock.
	disconnected := false
	send := func(v view) {
		if !disconnected && writeMessage(os.Stdout, v) != nil {
			disconnected = true
		}
	}
	commands := make(chan request)
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		defer close(commands)
		for {
			req, err := readMessage(os.Stdin)
			if err != nil {
				return
			}
			select {
			case commands <- req:
			case <-closed:
				return
			}
		}
	}()
	bridge := newBrowserBridge()
	client := context.WithValue(ctx, biliSessionKey{}, biliPlay(bridge.play))
	client = context.WithValue(client, douyinSessionKey{}, douyinPlay(bridge.douyin))
	// 检索和已保存列表的解析共用探测名额，不占下载名额。
	probes := newSlots(5)
	client = context.WithValue(client, probeBudgetKey{}, probes)
	batches := newBatchManager(p, client, send)
	batches.pool.coalesce = true
	batches.pool.setMode("balanced")
	defer batches.shutdown()
	local := newHistoryActions(client, p.history())
	defer local.close()
	var catalog videoCatalog
	defer catalog.close()
	live := liveManager{catalog: &catalog}
	defer live.close()
	follow := newFollowHub(client, p, &live, send)
	defer follow.close()
	defer follow.cancelReview()
	pulse := time.NewTicker(time.Second)
	defer pulse.Stop()
	// 预览仅读取快照，慢磁盘上的历史核对不占用进度、暂停或播放消息通道。
	previews := newPreviews()
	defer close(previews.stop)
	knownVideos := newWorkIndex()
	stopLive := func() int {
		follow.stopping = true
		follow.cancelReview()
		follow.close()
		live.stopAll()
		return len(live.jobs)
	}
	search := newSearchQueue(client, p, &catalog, &knownVideos, send, stopLive)
	defer search.close()
	var checkingEpisodes <-chan view
	var nextEpisodes request
	startEpisodeCheck := func(req request) <-chan view {
		if req.ID != catalog.id || req.Ticket <= 0 || len(catalog.rows) == 0 || req.Mode != "" && req.Mode != "audio" && req.Mode != "extras" {
			return nil
		}
		snapshot := catalog
		snapshot.rows = slices.Clone(catalog.rows)
		snapshot.groups = nil
		active := batches.activeEpisodes(req)
		results := make(chan view, 1)
		go func() { results <- p.history().episodeView(snapshot, req, active) }()
		return results
	}
	var checkingSpace <-chan view
	var nextSpace request
	var opening folderRequest
	var picker <-chan folderResult
	var pickerCatalog string
	var pickerDraft bool
	var applying int
	var pickerLive request
	var draft folderDraft
	root, customRoot, prefErr := p.rootPreference()
	recent := p.loadRecentFolders()
	preferences := func(status, reply string) view {
		v := view{Status: status, Reply: reply, Folder: root, CanChoose: true, CanChooseBatch: true,
			CanSearch: true, CanPlan: true, CanBili: true, Custom: customRoot, RecentFolders: recent}
		if prefErr != nil {
			v.Warning = "无法读取保存位置，当前使用默认目录。请重新选择文件夹。"
		}
		return v
	}
	diagnostics := newDiagnosticRunner()
	defer diagnostics.stop()
	var starting <-chan startReview
	send(preferences("idle", ""))
	if disconnected {
		return
	}
	search.restore()
	if warning := batches.restore(); warning != "" {
		send(view{Status: "note", Message: warning})
	}
	for !disconnected {
		follow.root = root
		select {
		case <-ctx.Done():
			return
		case now := <-pulse.C:
			search.flushProgress()
			follow.tick(now.Unix())
		case rooms := <-follow.lookup:
			follow.observe(rooms, time.Now().Unix())
		case rooms := <-follow.checked:
			follow.finishReview(rooms)
		case update := <-live.updates:
			follow.finished(update)
			live.receive(update, send)
		case reply := <-local.done:
			send(reply)
		case local := <-checkingEpisodes:
			checkingEpisodes = nil
			if nextEpisodes.Ticket > 0 {
				checkingEpisodes = startEpisodeCheck(nextEpisodes)
				nextEpisodes = request{}
			} else if local.ID == catalog.id {
				send(local)
			}
		case result := <-checkingSpace:
			checkingSpace = nil
			if nextSpace.Ticket > 0 {
				checkingSpace = p.history().coverView(nextSpace, knownVideos, batches.activeMedia(""))
				nextSpace = request{}
			} else {
				send(result)
			}
		case reply := <-diagnostics.done:
			if v, ok := diagnostics.receive(reply); ok {
				send(v)
			}
		case result := <-starting:
			starting = nil
			req, plan, t := result.req, result.plan, result.task
			if req.Action == "startSelected" && (catalog.id != req.ID || catalog.cancel != nil) {
				plan.Block = "检索结果已变化，请重新确认。"
			}
			if plan.Confirm || plan.Block != "" {
				response := req.reply(plan)
				response.Running = batches.running
				send(response)
				continue
			}
			batches.pool.resize(t.Concurrency)
			if err := batches.start(t, req.Action); err != nil {
				send(view{Status: "note", ID: req.ID, Reply: req.Action, Running: batches.running, Message: "新建失败，请检查下载目录权限和剩余空间。", Issue: storageReason(err)})
				continue
			}
			var recentErr error
			recent, recentErr = p.rememberFolder(recent, t.Root)
			catalog.afterStart(recent)
			var warning string
			if recentErr != nil {
				warning = "本次位置已加入列表，但未能保存到下次启动。"
			}
			if req.Action == "startSelected" && req.RememberFolder && (!customRoot || !strings.EqualFold(t.Root, root)) {
				if err := p.storeReviewedRoot(t.Root); err != nil {
					warning += "本批已使用所选目录，但未能保存为默认位置。"
				} else {
					root, customRoot, prefErr = t.Root, true, nil
				}
			}
			v := preferences("preferences", "rememberFolder")
			v.Warning += warning
			send(v)
			if plan.Warning != "" {
				send(view{Status: "note", Reply: "history", Message: plan.Warning, Running: batches.running})
			}
		case preview := <-previews.done:
			if preview.ID == catalog.id {
				preview.Running = batches.running
				send(preview)
			}
		case query := <-bridge.requests:
			send(query)
		case update, ok := <-search.updates:
			search.receive(update, ok)
		case result := <-search.ioDone:
			search.finishIO(result, recent)
		case update := <-catalog.updates:
			catalog.receive(update, send)
			if catalog.phase == "results" {
				knownVideos.observe(catalog.rows)
			}
		case ev := <-batches.events:
			batches.receive(ev)
		case result := <-batches.cleared:
			batches.finishCleanup(result)
		case result := <-opening.done:
			delete(opening.pending, result.folder)
			if result.err != nil {
				send(view{Status: "folderError", Message: "打开文件夹失败，请检查下载目录是否仍可用。"})
			} else {
				send(view{Status: "folderOpened", Folder: result.folder})
			}
		case choice := <-picker:
			picker = nil
			if applying != 0 {
				ticket := applying
				applying = 0
				saved, err := "", choice.err
				if err == nil {
					saved, err = draft.apply(p, ticket)
				}
				if err != nil {
					send(view{Status: "note", Reply: "applyFolder", Ticket: ticket, Running: batches.running, Message: err.Error()})
					continue
				}
				root, customRoot, prefErr = saved, !draft.reset, nil
				send(preferences("preferences", "applyFolder"))
				continue
			}
			if pickerLive.Action == "followChoose" {
				send(follow.folderChoice(pickerLive, choice))
				pickerLive = request{}
				continue
			}
			if pickerLive.Action == "liveChoose" {
				v := view{Status: "liveFolder", Reply: "liveChoose", ID: pickerLive.ID, Link: pickerLive.Link}
				if choice.err != nil {
					v.Message = "无法使用此文件夹，请重新选择。"
				} else {
					v = live.choose(pickerLive.ID, pickerLive.Link, choice.folder)
				}
				pickerLive = request{}
				send(v)
				continue
			}
			if pickerCatalog != "" {
				send(p.batchFolderChoice(&catalog, pickerCatalog, choice))
				pickerCatalog = ""
				continue
			}
			if pickerDraft {
				pickerDraft = false
				send(draft.preview(p, "choose", choice))
				continue
			}
			v := preferences("preferences", "choose")
			switch {
			case choice.err == errFolderUnavailable:
				v.Warning = choice.err.Error()
			case choice.err != nil:
				v.Warning = "无法打开文件夹选择窗口，请重试。"
			case choice.folder == "":
			case p.storeReviewedRoot(choice.folder) != nil:
				v.Warning = "无法保存此位置，请选择其他文件夹或检查目录权限。"
			default:
				root, customRoot, prefErr = choice.folder, true, nil
				v = preferences("preferences", "choose")
			}
			send(v)
		case req, ok := <-commands:
			if !ok {
				return
			}
			action := req.Action
			notify := func(msg string) {
				send(view{Status: "note", ID: req.ID, Reply: action, Running: batches.running, Message: msg})
			}
			switch {
			case search.handle(req, recent):
				continue
			case req.invalidCommand:
				send(req.rejection(batches.running, len(live.jobs)))
			case action == "followExit" || action == "followAccount" || action == "followPage" || action == "followView" || action == "followEdit" || action == "followStart":
				follow.handle(req)
			case action == "liveStart":
				live.start(client, p, root, req, send)
			case action == "liveStop":
				follow.stopped(req.ID)
				live.requestStop(req.ID)
			case action == "liveStopAll":
				stopLive()
			case action == "liveOpen":
				if path := live.outputs[req.ID]; path != "" {
					opening.start(p, path, owner, openFolder)
				}
			case isHistoryAction(action):
				local.submit(req, send)
			case action == "episodeStatus":
				if checkingEpisodes == nil {
					checkingEpisodes = startEpisodeCheck(req)
				} else if req.ID == catalog.id && req.Ticket > 0 {
					nextEpisodes = req
				}
			case action == "spaceSaved":
				// Only the newest visible page needs a reply. A slow disk must
				// not stall playback, navigation, or the download queue.
				if req.Ticket > 0 {
					if checkingSpace == nil {
						checkingSpace = p.history().coverView(req, knownVideos, batches.activeMedia(""))
					} else {
						nextSpace = req
					}
				}
			case action == "biliResult" || action == "douyinResult":
				bridge.receive(req)
			case action == "diagnose":
				target := batches.diagnosticTarget(req, root)
				diagnostics.start(client, req, target.run)
			case action == "diagnosticCancel":
				diagnostics.cancel(req.Ticket)
			case action == "windowState":
				batches.pool.background.Store(req.Mode == "background")
			case action == "environmentChanged":
				for _, b := range batches.jobs {
					if b.cancel != nil && b.stop == "" {
						select {
						case b.task.controls <- itemControl{Wake: true}:
						default:
						}
					}
				}
			case action == "limit":
				batches.pool.setPolicy(req.Concurrency, req.RateKiB, req.PerformanceMode)
				probes.resize(req.Concurrency)
			case action == "open":
				folder := root
				if req.ID != "" {
					b := batches.jobs[req.ID]
					if b == nil {
						send(view{Status: "folderError", Message: "该批次已结束。"})
						continue
					}
					folder = b.state.Folder
				}
				opening.start(p, folder, owner, openFolder)
			case catalog.handle(client, p, req, send, notify):
				if action == "search" {
					catalog.recentFolders = recent
				}
				continue
			case action == "choose" || action == "chooseBatch" || action == "liveChoose" || action == "followChoose":
				if picker != nil {
					notify("请先完成文件夹选择。")
					continue
				}
				initial := root
				if action == "followChoose" {
					initial = follow.pickFolder(req)
					if initial == "" {
						send(view{Status: "followFolder", Reply: action, ID: req.ID, Record: req.Record, Message: "关注列表已变化，请刷新。"})
						continue
					}
					pickerLive = req
				}
				if action == "liveChoose" {
					initial = live.folder(req.ID, req.Link, req.Ticket, root)
					if live.row(req.ID, req.Link) == nil || initial == "" {
						send(view{Status: "liveFolder", Reply: action, ID: req.ID, Link: req.Link, Message: "直播间已变化，请重新检索。"})
						continue
					}
					pickerLive = req
				}
				pickerDraft = action == "choose" && req.DraftFolder
				if pickerDraft && req.Ticket == draft.ticket && draft.folder != "" {
					initial = draft.folder
				}
				if action == "chooseBatch" {
					if req.ID == "" || req.ID != catalog.id {
						notify("检索结果已变化，请重新选择下载位置。")
						continue
					}
					var valid bool
					initial, valid = catalog.destination(req, root)
					if !valid {
						notify("下载位置已失效，请重新选择文件夹。")
						continue
					}
					pickerCatalog = req.ID
				}
				ch := make(chan folderResult, 1)
				picker = ch
				go func(initial string, draft bool) {
					folder, err := chooseFolder(initial, owner)
					choice := folderResult{folder, err}
					if !draft {
						choice = p.validateChoice(ctx, choice)
					}
					ch <- choice
				}(initial, pickerDraft)
			case action == "discardFolder":
				if req.Ticket == draft.ticket {
					draft.folder = ""
				}
			case (action == "applyFolder" || action == "defaultFolder") && picker != nil:
				notify("请先完成文件夹选择。")
			case action == "applyFolder":
				if req.Ticket <= 0 || req.Ticket != draft.ticket || draft.folder == "" {
					notify("保存位置已变化，请重新选择文件夹。")
					continue
				}
				ch := make(chan folderResult, 1)
				picker, applying = ch, req.Ticket
				go func(d folderDraft) {
					choice := folderResult{folder: d.folder}
					if !d.reset {
						choice = p.validateChoice(ctx, choice)
					}
					ch <- choice
				}(draft)
			case action == "defaultFolder" && req.DraftFolder:
				send(draft.preview(p, action, folderResult{folder: p.root}))
			case action == "defaultFolder":
				if p.storeFolder(p.root, true) != nil {
					notify("无法恢复默认保存位置，请检查目录权限。")
					continue
				}
				root, customRoot, prefErr = p.root, false, nil
				send(preferences("preferences", action))
			case action == "plan":
				previews.submit(previewRequest{p, catalog, req, root, batches.reservations()})
			case action == "start" || action == "startSelected":
				if starting != nil {
					notify("正在核对上一次提交，请稍后重试。")
					continue
				}
				if action == "start" && (catalog.id != "" || !validLinks(req.URLs)) {
					notify("请输入 1–50 个有效的 http 或 https 链接。")
					continue
				}
				if !validOptions(req.Concurrency, req.Quality) {
					notify("请检查并发数和画质设置。")
					continue
				}
				starting = reviewStart(previewRequest{p, catalog, req, root, batches.reservations()})
			default:
				batches.command(req)
			}
		}
	}
}
