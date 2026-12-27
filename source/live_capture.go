package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const liveWriteFailure = "无法写入录制文件，请检查保存位置和磁盘空间。"
const liveCheckFailure = "分段未通过画面校验，临时文件已保留。"

var errLiveDeadline = errors.New("recording deadline reached")

type liveCapture struct {
	paths   locations
	job     task
	room    liveRoom
	session string
	opts    liveOptions
	state   view
	updates chan<- view
	opened  time.Time
	until   time.Time
	saved   time.Duration
	parts   int
	warning string
	empty   map[string]int // header-only connections per quality since the last saved segment
}

// A buffered stream can reach the requested media duration before the
// wall-clock timer fires. Count only segments that were actually published.
func (s *liveCapture) remaining() time.Duration {
	return min(time.Until(s.until), s.until.Sub(s.opened)-s.saved)
}

// Duration stops use the monotonic timestamp from opened.Add. A specified
// local time uses the wall clock and must be rechecked after a clock change
// or waking from sleep. Record the cause before signalling the capture.
func stopLiveAt(ctx context.Context, stop context.CancelCauseFunc, until time.Time) {
	timer := time.NewTimer(min(time.Until(until), time.Second))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			left := time.Until(until)
			if left <= 0 {
				stop(errLiveDeadline)
				return
			}
			timer.Reset(min(left, time.Second))
		}
	}
}

func (s *liveCapture) publish(phase, message string) {
	s.state.Phase, s.state.Message = phase, message
	if !s.opened.IsZero() {
		s.state.Elapsed = int(time.Since(s.opened).Seconds())
	}
	s.updates <- s.state
}

// Try the remaining allowed qualities only on a delivery failure. Explicit
// home selections have no fallback list. A follow plan keeps its own order.
func (s *liveCapture) connect(ctx context.Context, info liveInfo, attempts int) (*liveInput, liveVariant, string) {
	choices := slices.Clone(info.variants)
	var deferred []liveVariant
	problem := "quality"
	for ctx.Err() == nil {
		q := chooseLiveVariant(choices, s.opts.Quality, s.opts.priority)
		if len(q.urls) == 0 {
			if len(deferred) > 0 {
				// Still retry a fixed grade or the only available grade.
				choices, deferred = deferred, nil
				clear(s.empty)
				continue
			}
			break
		}
		if s.empty[q.ID] >= len(q.urls) {
			// All routes for this grade have returned headers without frames.
			// Give another allowed grade a chance before repeating them.
			deferred = append(deferred, q)
		} else {
			urls := q.urls
			if attempts > 0 && len(urls) > 1 {
				n := cmp.Or(s.empty[q.ID], attempts) % len(urls)
				urls = append(urls[n:len(urls):len(urls)], urls[:n]...)
			}
			src, status := openLiveInput(ctx, s.room, urls)
			if src != nil || ctx.Err() != nil || status != "network" && status != "delivery" && status != "unsupported" {
				return src, q, status
			}
			if problem != "network" {
				problem = status
			}
		}
		// A best-only Bilibili lookup initially fetches just the top tier.
		// Confirm lower tiers lazily, against that exact room and broadcast.
		if len(info.otherQualities) > 0 {
			info.confirmBiliQualities(ctx)
			if info.problem != "" {
				return nil, liveVariant{}, info.problem
			}
			choices = slices.Clone(info.variants)
		}
		choices = slices.DeleteFunc(choices, func(other liveVariant) bool { return other.ID == q.ID })
	}
	return nil, liveVariant{}, problem
}

// Only the input is cancelled on a normal stop. The local muxer receives
// EOF and has time to write its index before the last file is verified.
func (s *liveCapture) run(parent, input context.Context) {
	ctx, stop := context.WithCancelCause(input)
	defer stop(nil)
	setDeadline := func(until time.Time) {
		s.until = until
		s.state.StopAt = until.UnixMilli()
		go stopLiveAt(ctx, stop, until)
	}
	if s.opts.StopAt != 0 {
		setDeadline(time.UnixMilli(s.opts.StopAt))
	}
	attempts := 0
	var failure, reason string
	for ctx.Err() == nil {
		quality := s.opts.Quality
		if s.opts.mid != "" {
			// Verify the current variants, including after a reconnect.
			quality = ""
		}
		info := s.room.lookup(ctx, quality)
		if ctx.Err() != nil {
			break
		}
		problem := info.problem
		if problem == "" && (info.liveRoom != s.room || info.session != s.session || s.opts.mid != "" && info.mid != s.opts.mid) {
			problem = "changed"
		}
		if problem == "" {
			src, selected, status := s.connect(ctx, info, attempts)
			if status == "quality" {
				failure = liveSourceMessage("quality")
				if s.opts.mid != "" {
					s.state.LiveState = "quality"
					failure = "本场没有符合设置的可用画质，已跳过。"
					if s.state.Completed > 0 {
						failure = "重连后没有符合设置的可用画质，已停止录制。"
					}
				}
				break
			}
			problem = status
			if src != nil {
				if ctx.Err() != nil {
					src.close()
					break
				}
				s.state.Quality = selected.Label
				if first := cmp.Or(s.opts.Quality, s.opts.priority.first()); s.opts.mid != "" && first != "best" && selected.ID != first {
					s.state.Quality += "（首选不可用）"
				}
				s.state.Title = cmp.Or(cleanTitle(info.title), s.state.Title)
				s.state.Author = cmp.Or(cleanTitle(info.author), s.state.Author)
				if s.state.Thumbnail == "" && validThumbnail(info.cover) {
					s.state.Thumbnail = info.cover
				}
				if s.state.Avatar == "" && validThumbnail(info.avatar) {
					s.state.Avatar = info.avatar
				}
				if s.opened.IsZero() {
					dir := s.paths.out(s.job)
					if s.paths.prepareRoot(s.job.Root) != nil || storagePath(s.job.Root) != nil || os.Mkdir(dir, 0755) != nil || storagePath(dir) != nil {
						src.close()
						failure = liveWriteFailure
						break
					}
					s.state.Folder = dir
					identity, err := liveProbe.folderIdentity(dir)
					if err != nil {
						src.close()
						s.state.Issue = storageReason(err)
						failure = storageAdvice(s.state.Issue)
						break
					}
					s.job.Destination = identity
					s.opened = time.Now()
					if s.opts.StopAfter > 0 {
						setDeadline(s.opened.Add(time.Duration(s.opts.StopAfter) * time.Second))
					}
				}
				s.state.Issue = ""
				s.publish("recording", "正在录制")
				started := time.Now()
				before := s.state.Completed
				failure = s.mux(parent, ctx, src)
				src.close()
				if ctx.Err() == nil && (s.state.Issue != "" || s.storageStatus() != "") {
					if s.resumeStorage(ctx) {
						failure = ""
						continue
					}
					if ctx.Err() != nil {
						failure = ""
						s.warning = " 存储中断期间的画面可能缺失。"
					} else {
						failure = storageAdvice(s.state.Issue) + " 录制已停止，断开期间的画面可能缺失。"
					}
					break
				}
				if failure != "" || ctx.Err() != nil {
					break
				}
				if !s.until.IsZero() && s.remaining() <= 0 {
					// Buffered packets can fill the media budget early. Do not
					// reconnect or announce the clock deadline before it fires.
					// The user can still stop the task or exit while waiting.
					s.publish("recording", "已录满指定时长，等待停止时间。")
					<-ctx.Done()
					break
				}
				if s.state.Completed == before {
					if s.empty == nil {
						s.empty = make(map[string]int)
					}
					s.empty[selected.ID]++
				} else {
					clear(s.empty)
					if time.Since(started) > 30*time.Second {
						attempts = 0
					}
				}
				problem = "network"
			}
		}
		if ctx.Err() != nil {
			break
		}
		if problem == "offline" {
			s.state.LiveState = problem
			if s.opened.IsZero() {
				failure = liveSourceMessage(problem)
			} else {
				reason = "主播已下播"
			}
			break
		}
		// An incomplete room response during a reconnect is not a confirmed
		// end. Never use cached URLs: each retry must identify the same show.
		recoverable := problem == "network" || problem == "unavailable" && !s.opened.IsZero()
		if !recoverable || attempts >= 5 {
			// A delivery failure can be specific to the selected quality.
			if !recoverable && problem != "quality" && problem != "delivery" && (problem != "unsupported" || s.opts.mid != "") {
				s.state.LiveState = problem
			}
			failure = liveSourceMessage(problem)
			break
		}
		delay := time.Second << attempts
		attempts++
		s.publish("reconnecting", fmt.Sprintf("连接中断，%d 秒后重试（%d/5）", int(delay.Seconds()), attempts))
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
	if ctx.Err() != nil {
		reason = "已手动停止"
		if context.Cause(ctx) == errLiveDeadline {
			reason = "已到停止时间"
		}
	}
	if failure != "" {
		if s.state.Completed > 0 {
			failure += fmt.Sprintf(" 已保留 %d 段。", s.state.Completed)
		}
		s.publish("failed", failure+s.warning)
	} else {
		if s.state.Completed == 0 {
			reason += "，尚未录到有效画面"
		} else {
			reason += fmt.Sprintf("，已保存 %d 段。", s.state.Completed)
		}
		s.publish("done", reason+s.warning)
	}
}

type liveInput struct {
	reader *bufio.Reader
	body   io.ReadCloser
	cancel context.CancelFunc
}

func (in *liveInput) close() { in.cancel(); in.body.Close() }

func openLiveInput(ctx context.Context, room liveRoom, urls []string) (*liveInput, string) {
	problem := "delivery"
	retryable := false
	for _, raw := range urls {
		deliveryNode := false
		for redirects := 0; redirects < 4 && ctx.Err() == nil; redirects++ {
			if !deliveryNode && !liveMediaURL(room.platform, raw) {
				break
			}
			attempt, cancel := context.WithCancel(ctx)
			timeout := time.AfterFunc(15*time.Second, cancel)
			req, err := http.NewRequestWithContext(attempt, http.MethodGet, raw, nil)
			if err != nil {
				timeout.Stop()
				cancel()
				break
			}
			req.Header.Set("User-Agent", liveAgent)
			req.Header.Set("Referer", room.page())
			req.Header.Set("Accept-Encoding", "identity")
			res, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				retryable = true
				timeout.Stop()
				cancel()
				break
			}
			if res.StatusCode >= 300 && res.StatusCode < 400 {
				timeout.Stop()
				res.Body.Close()
				cancel()
				if deliveryNode {
					break
				}
				next, err := req.URL.Parse(res.Header.Get("Location"))
				if err != nil || res.Header.Get("Location") == "" {
					break
				}
				deliveryNode = room.platform == liveDouyin && dyDeliveryNode(req.URL, next) ||
					room.platform == liveBili && biliDeliveryNode(req.URL, next)
				if next.Scheme == "http" {
					next.Scheme = "https"
				}
				raw = next.String()
				continue
			}
			if res.StatusCode == http.StatusOK {
				reader := bufio.NewReaderSize(res.Body, 64<<10)
				h, err := reader.Peek(9)
				if err != nil || !timeout.Stop() {
					retryable = true
				} else if validLiveHeader(h) {
					return &liveInput{reader, res.Body, cancel}, ""
				} else {
					problem = "unsupported"
				}
			} else if res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode == 412 || res.StatusCode == 429 {
				timeout.Stop()
				res.Body.Close()
				cancel()
				return nil, "verify"
			} else {
				retryable = true
			}
			timeout.Stop()
			res.Body.Close()
			cancel()
			break
		}
	}
	// Preserve retries for a trusted route even when other routes are unknown.
	if retryable || ctx.Err() != nil {
		return nil, "network"
	}
	return nil, problem
}

func validLiveHeader(h []byte) bool {
	if len(h) < 9 || string(h[:3]) != "FLV" || h[3] != 1 || h[4]&1 == 0 {
		return false
	}
	offset := binary.BigEndian.Uint32(h[5:])
	return offset >= 9 && offset <= 4096
}

const liveVideoIdle = 25 * time.Second

type liveCounter struct {
	total atomic.Int64
	idle  *time.Timer
	video bool // read after the copy goroutine has finished
}

// A tag consists of an 11-byte header, the payload and a 4-byte trailer.
// Sequence headers and end markers do not carry coded frames.
func liveVideoPayload(tag []byte) bool {
	if len(tag) <= 16 || tag[0] != 9 {
		return false
	}
	flags := tag[11]
	if flags&0x80 != 0 { // Enhanced FLV
		kind := flags & 15
		data := tag[12 : len(tag)-4]
		// Optional modifiers precede the actual packet type and FourCC.
		for kind == 7 && len(data) > 0 {
			n := int(data[0]) + 1
			data = data[1:]
			if n == 256 {
				if len(data) < 2 {
					return false
				}
				n = int(binary.BigEndian.Uint16(data)) + 1
				data = data[2:]
			}
			if len(data) <= n {
				return false
			}
			kind, data = data[n]&15, data[n+1:]
		}
		if kind == 6 { // Multitrack also has a type byte and track ID.
			if len(data) <= 6 {
				return false
			}
			kind = data[0] & 15
		}
		return len(data) > 4 && (kind == 1 || kind == 3)
	}
	switch flags & 15 {
	case 7, 12: // AVC and legacy HEVC use the next byte as the packet type.
		return len(tag) > 20 && tag[12] == 1
	}
	return true
}

func (c *liveCounter) Write(data []byte) (int, error) {
	c.total.Add(int64(len(data)))
	// copyLiveTags emits one complete tag per write. Audio, metadata and
	// partial reads cannot keep a stalled picture alive indefinitely.
	if liveVideoPayload(data) {
		c.video = true
		c.idle.Reset(liveVideoIdle)
	}
	return len(data), nil
}

// An HTTP read may end halfway through a video NAL unit. Passing the partial
// FLV tag to a copy muxer would publish a corrupt last frame on manual stop.
// Keep at most one tag in memory, and write its header, payload and trailer
// together only after the complete tag has arrived.
func copyLiveTags(dst io.Writer, src io.Reader) error {
	var header [9]byte
	if _, err := io.ReadFull(src, header[:]); err != nil {
		return err
	}
	offset := binary.BigEndian.Uint32(header[5:])
	if !validLiveHeader(header[:]) {
		return errors.New("invalid FLV header")
	}
	buf := make([]byte, 64<<10)
	copy(buf, header[:])
	if _, err := io.ReadFull(src, buf[9:offset+4]); err != nil {
		return err
	}
	if _, err := dst.Write(buf[:offset+4]); err != nil {
		return err
	}
	for {
		if _, err := io.ReadFull(src, buf[:11]); err != nil {
			return err
		}
		length := int(buf[1])<<16 | int(buf[2])<<8 | int(buf[3])
		total := 11 + length + 4
		if total > len(buf) {
			next := make([]byte, total)
			copy(next, buf[:11])
			buf = next
		}
		if _, err := io.ReadFull(src, buf[11:total]); err != nil {
			return err
		}
		if _, err := dst.Write(buf[:total]); err != nil {
			return err
		}
	}
}

// Feed only the verified FLV body into stdin. FFmpeg has no network input,
// browser credentials, or expiring playback URL in its command line. Segments
// start on video keyframes. A successor file proves its predecessor is closed.
func (s *liveCapture) mux(parent, input context.Context, src *liveInput) string {
	if s.state.Issue = s.storageStatus(); s.state.Issue != "" || storagePath(s.state.Folder) != nil {
		return liveWriteFailure
	}
	pattern := filepath.Join(strings.ReplaceAll(s.state.Folder, "%", "%%"), ".yq-live-%06d.mkv.part")
	proc, kill := context.WithCancel(parent)
	defer kill()
	args := []string{"-nostdin", "-hide_banner", "-v", "error", "-n",
		"-protocol_whitelist", "pipe", "-fflags", "+genpts", "-analyzeduration", "2000000", "-probesize", "3000000", "-f", "flv", "-i", "pipe:0",
		"-map", "0:v:0", "-map", "0:a:0?", "-map_metadata", "-1", "-c", "copy"}
	// A CDN may deliver several buffered frames ahead of wall time. Limit the
	// media timeline as well, so a timed stop on a segment boundary cannot
	// publish an extra sliver of the next segment.
	if !s.until.IsZero() {
		remaining := s.remaining()
		if remaining <= 0 {
			return ""
		}
		args = append(args, "-t", fmt.Sprintf("%.6f", remaining.Seconds()))
	}
	args = append(args, "-f", "segment",
		"-segment_format", "matroska", "-segment_time", fmt.Sprint(s.opts.Segment), "-reset_timestamps", "1",
		"-segment_start_number", fmt.Sprint(s.parts+1), pattern)
	cmd := dyTool(proc, s.paths, "ffmpeg", args...)
	dst, err := cmd.StdinPipe()
	if err != nil || cmd.Start() != nil {
		return "无法启动直播封装工具，请检查安装目录。"
	}
	count := &liveCounter{idle: time.NewTimer(liveVideoIdle)}
	defer count.idle.Stop()
	copied := make(chan struct{})
	var copyErr error
	go func() {
		defer close(copied)
		copyErr = copyLiveTags(io.MultiWriter(dst, count), src.reader)
		dst.Close()
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var failure string
	previous := s.state.Bytes
	initial := s.parts
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	stopped := input.Done()
	flushed := (<-chan struct{})(copied)
	idle := count.idle.C
	var force <-chan time.Time
	for {
		select {
		case <-idle:
			idle = nil
			src.cancel()
			force = time.After(15 * time.Second)
		case <-stopped:
			stopped = nil
			idle = nil
			src.cancel()
			force = time.After(15 * time.Second)
			s.publish("saving", "正在停止并保存最后一段…")
		case <-flushed:
			flushed = nil
			idle = nil
			force = time.After(15 * time.Second)
		case <-force:
			force = nil
			kill()
		case err := <-exited:
			src.cancel()
			src.body.Close()
			<-copied
			s.state.Bytes = previous + count.total.Load()
			if input.Err() != nil && s.state.Phase != "saving" {
				s.publish("saving", "正在校验最后一段…")
			}
			if failure != "" {
				return failure
			}
			// Only a clean muxer exit proves that the last part was closed.
			// Preceding segments still have a successor and can be verified.
			if msg := s.finalizeClosed(parent, err == nil); msg != "" {
				if s.state.Issue == "share-busy" {
					return "存储检查繁忙，未能核对保存位置，已保留原始 .mkv.part 文件。"
				}
				return msg
			}
			if err != nil {
				if _, stat := os.Lstat(s.partPath(s.parts + 1)); stat == nil {
					return liveTailFailure
				} else if !errors.Is(stat, os.ErrNotExist) {
					return liveWriteFailure
				}
			}
			if err != nil && s.parts == initial && input.Err() == nil {
				// The muxer may give up on an audio-only lead-in before
				// the network closes. Refresh the source just as for EOF.
				var network net.Error
				if !count.video && count.total.Load() > 0 ||
					errors.Is(copyErr, io.EOF) || errors.Is(copyErr, io.ErrUnexpectedEOF) ||
					errors.Is(copyErr, context.Canceled) || errors.As(copyErr, &network) {
					return ""
				}
				return "直播流无法封装，请重新检索或更换画质。"
			}
			return ""
		case <-tick.C:
			s.state.Bytes = previous + count.total.Load()
			if failure == "" {
				if s.state.Issue = s.storageStatus(); s.state.Issue != "" {
					failure = liveWriteFailure
				} else {
					failure = s.finalizeClosed(parent, false)
				}
				// A full local probe queue says nothing about this drive.
				// Keep the muxer running, but do not publish unchecked parts.
				if s.state.Issue == "share-busy" {
					failure = ""
					if s.state.Phase == "recording" {
						s.publish("recording", "存储检查繁忙，正在录制，复核后再保存分段。")
					}
					s.state.Issue = ""
					continue
				}
				if failure != "" {
					src.cancel()
					kill()
				}
			}
			if s.state.Phase == "recording" {
				s.publish("recording", "正在录制")
			}
		}
	}
}
func (s *liveCapture) partPath(n int) string {
	return filepath.Join(s.state.Folder, fmt.Sprintf(".yq-live-%06d.mkv.part", n))
}
func (s *liveCapture) finalizeClosed(parent context.Context, all bool) string {
	for {
		n := s.parts + 1
		if !all {
			n++
		}
		info, err := os.Lstat(s.partPath(n))
		if errors.Is(err, os.ErrNotExist) {
			return ""
		}
		if err != nil || !info.Mode().IsRegular() || storageLink(info) {
			return liveWriteFailure
		}
		s.parts++
		if msg := s.seal(parent, s.partPath(s.parts)); msg != "" {
			if s.state.Issue != "" || s.storageStatus() != "" {
				s.parts--
			}
			return msg
		}
	}
}
