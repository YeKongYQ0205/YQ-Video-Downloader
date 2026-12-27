package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	dyNetwork    = errors.New("抖音视频传输中断，请检查网络或在「抖音网页」播放后重试。")
	dyMoreRanges = errors.New("more media ranges available")
	dyStorage    = errors.New("无法写入抖音视频，请检查磁盘空间和文件夹权限。")
	dyIncomplete = errors.New("视频分辨率、音轨或时长不完整，请重新检索或选择其他画质。")
)

// dyPiece 只在内存中携带本次可用的播放地址。签名刷新后有相同文件标识才允许续传。
// 没有文件标识时仅复用同一个地址的分片，不通过尺寸猜测两个流能否拼接。
type dyPiece struct {
	size   int64
	fileID string
	urls   []string
}

func (s dyPiece) path(dir, id, part string) string {
	key := s.fileID
	if key == "" {
		key = s.urls[0]
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%s", id, part, s.size, key)))
	return filepath.Join(dir, fmt.Sprintf("dy-%x.part", hash[:16]))
}

// dyFetch 从同一条轨道的备用线路继续。网络错误只返回固定提示，
// 防止 net/http 报错时把整条临时网址传给界面或写进日志。
func dyFetch(ctx context.Context, rt http.RoundTripper, s dyPiece, path string, progress func(int64)) error {
	client := &http.Client{Transport: rt, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || !dyMedia(req.URL.String()) {
			return http.ErrUseLastResponse
		}
		req.Header.Set("Referer", "https://www.douyin.com/")
		return nil
	}}
	var lost bool
	for _, src := range dySources(s.urls) {
		// 有些线路会主动缩短开放区间。只有完整收齐当前区间才继续请求下一段，
		// 保留本轮确认的总长度，并限制异常服务器连续返回极小区间的次数。
		for ranges := 0; ranges < 4096; ranges++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			route, watch := watchConnection(ctx)
			err := dyFetchURL(route, client, src, &s.size, path, progress)
			if err == dyNetwork {
				lost = watch.lost()
				break
			}
			if err != dyMoreRanges {
				return err
			}
		}
	}
	if lost {
		noteConnection(ctx, issueNetwork)
	}
	return dyNetwork
}

// 检查 MP4 的文件类型盒。即使服务器用 200 状态返回了验证页，也不能把 HTML 当视频。
func dyMP4(head []byte) bool {
	return len(head) >= 12 && string(head[4:8]) == "ftyp"
}

func dyOffset(path string, want int64) (int64, error) {
	if storagePath(filepath.Dir(path)) != nil || stateFile(path) != nil {
		return 0, dyStorage
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, dyStorage
	}
	defer file.Close()
	if !privateTransferHandle(file) {
		return 0, dyStorage
	}
	stat, err := file.Stat()
	if err != nil {
		return 0, dyStorage
	}
	var head [12]byte
	if stat.Size() > dyMaxBytes || (want > 0 && stat.Size() > want) {
		return 0, dyIncomplete
	}
	if _, err := io.ReadFull(file, head[:]); err != nil || !dyMP4(head[:]) {
		return 0, nil
	}
	return stat.Size(), nil
}

// 续传只接受从已存偏移开始、总长度一致的 206。若服务器忽略 Range 并返回 200，
// 先在同目录收齐新响应，再替换旧分片。中途断开仍可从原进度切换到备用线路。
func dyFetchURL(ctx context.Context, client *http.Client, src string, size *int64, path string, progress func(int64)) error {
	want := *size
	offset, err := dyOffset(path, want)
	if err != nil {
		return err
	}
	if want > 0 && offset == want {
		progress(offset)
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const timeout = 35 * time.Second
	timer := time.AfterFunc(timeout, cancel)
	defer timer.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return dyNetwork
	}
	req.Header.Set("Referer", "https://www.douyin.com/")
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := client.Do(req)
	if err != nil {
		noteConnection(ctx, err)
		if ctx.Err() != nil {
			noteConnection(ctx, issueTimeout)
		}
		return dyNetwork
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("抖音媒体地址已失效或访问受限，请在「抖音网页」确认后重试。")
	case http.StatusTooManyRequests:
		return errors.New("抖音请求过于频繁，请稍后再试。")
	}
	ranges := resp.Header.Values("Content-Range")
	encodings := resp.Header.Values("Content-Encoding")
	if resp.Uncompressed || len(encodings) > 1 || len(encodings) == 1 && !strings.EqualFold(encodings[0], "identity") || len(ranges) > 1 {
		return dyNetwork
	}
	// 上一次可能已收完未知大小的文件。仅认可与现有分片完全匹配的长度，
	// 仍需通过 dyFinish 的分辨率、时长和音轨校验才能登记成功。
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && want == 0 && offset > 0 &&
		resp.Header.Get("Content-Range") == fmt.Sprintf("bytes */%d", offset) {
		progress(offset)
		return nil
	}
	if typ := strings.ToLower(resp.Header.Get("Content-Type")); strings.HasPrefix(typ, "text/") || strings.Contains(typ, "json") {
		return dyNetwork
	}
	var end int64 // 当前响应的结束偏移（不包含），与整条轨道的总长度分开核对。
	var restart int64
	switch resp.StatusCode {
	case http.StatusPartialContent:
		var from, to, total int64
		raw := resp.Header.Get("Content-Range")
		if n, err := fmt.Sscanf(raw, "bytes %d-%d/%d", &from, &to, &total); n != 3 || err != nil ||
			raw != fmt.Sprintf("bytes %d-%d/%d", from, to, total) || from != offset || to < from || total <= to || total > dyMaxBytes ||
			want > 0 && want != total || resp.ContentLength >= 0 && resp.ContentLength != to-from+1 {
			return dyNetwork
		}
		want = total
		end = to + 1
	case http.StatusOK:
		restart = offset
		offset = 0
		if len(ranges) != 0 || resp.ContentLength > dyMaxBytes ||
			resp.ContentLength >= 0 && (resp.ContentLength < restart || want > 0 && resp.ContentLength != want) {
			return dyNetwork
		}
		if want == 0 && resp.ContentLength > 0 {
			want = resp.ContentLength
		}
		end = want
	default:
		return dyNetwork
	}
	// Idle time is measured at the socket, excluding a deliberate wait for bandwidth.
	timer.Stop()
	body := &mediaIdleReader{resp.Body, timer, timeout}
	input := bufio.NewReaderSize(pacedMedia(ctx, body), 128<<10)
	flags := os.O_WRONLY | os.O_APPEND
	if offset == 0 {
		head, err := input.Peek(12)
		if err != nil || !dyMP4(head) {
			noteConnection(ctx, err)
			return dyNetwork
		}
		flags = os.O_WRONLY | os.O_CREATE
	}
	// A discarded replacement must not change the expected length of the
	// original prefix when the next mirror resumes it.
	if restart == 0 {
		*size = want
	}
	if storagePath(filepath.Dir(path)) != nil || stateFile(path) != nil {
		return dyStorage
	}
	var file *os.File
	if restart > 0 {
		file, err = os.CreateTemp(filepath.Dir(path), "dy-restart-*.part")
	} else {
		file, err = os.OpenFile(path, flags, 0600)
	}
	if err != nil {
		return dyStorage
	}
	if restart > 0 {
		defer os.Remove(file.Name())
	}
	defer file.Close()
	if !privateTransferHandle(file) || offset == 0 && file.Truncate(0) != nil {
		return dyStorage
	}
	if stat, err := file.Stat(); err != nil || stat.Size() != offset {
		return dyStorage
	}
	buf := make([]byte, 128<<10)
	progress(max(offset, restart))
	for {
		n, readErr := input.Read(buf)
		if ctx.Err() != nil {
			noteConnection(ctx, issueTimeout)
			return dyNetwork
		}
		if n > 0 {
			offset += int64(n)
			if offset > dyMaxBytes || end > 0 && offset > end {
				return dyNetwork
			}
			// 分块传输可能没有 Content-Length。确认区间末尾后才写入最后一块，
			// 以免下一轮仅凭分片长度把超长响应误认作完整文件。
			if end > 0 && offset == end {
				// Read 也可能同时返回末尾数据和传输错误。此时保留上次确认的偏移。
				if readErr == nil {
					_, readErr = input.Peek(1)
				}
				if readErr != io.EOF {
					noteConnection(ctx, readErr)
					return dyNetwork
				}
			}
			if _, err := file.Write(buf[:n]); err != nil {
				return dyStorage
			}
			progress(max(offset, restart))
		}
		if readErr != nil {
			if readErr != io.EOF || offset == 0 || end > 0 && offset != end {
				if readErr == io.EOF && offset < end {
					readErr = io.ErrUnexpectedEOF
				}
				noteConnection(ctx, readErr)
				return dyNetwork
			}
			if offset < restart {
				return dyNetwork
			}
			if file.Sync() != nil || file.Close() != nil {
				return dyStorage
			}
			if restart > 0 {
				// The original may have changed while the full response was in flight.
				if old, err := dyOffset(path, 0); err != nil || old != restart || checkTransferFile(file.Name()) != nil {
					return dyStorage
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if os.Rename(file.Name(), path) != nil {
					return dyStorage
				}
				*size = want
				progress(offset)
			}
			if offset < want {
				return dyMoreRanges
			}
			return nil
		}
	}
}

// douyinAttempt 纳入原有队列的暂停、重试、合并和归档流程。每次进入都按作品号重新取址，
// 整个传输过程中不把媒体参数交给命令行、任务记录或桌面界面。
func douyinAttempt(ctx context.Context, p locations, t task, i int, v *view, report func(view), rt http.RoundTripper) error {
	if t.album(i) {
		return downloadAlbum(ctx, p, t, i, v, report)
	}
	fail := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var path *os.PathError
		var link *os.LinkError
		switch {
		case errors.As(err, &path), errors.As(err, &link):
			v.storageFailure(err)
		default:
			v.Message = err.Error()
		}
		return err
	}
	v.Total = 1
	if p.checkWork() != nil || storagePath(p.parts()) != nil || storagePath(p.out(t)) != nil || stateFile(p.archive(i)) != nil {
		return fail(dyStorage)
	}
	if p.verifiedCount(t, i) == 1 {
		return nil
	}
	plan, msg := douyinPrepare(ctx, t, i)
	if msg != "" {
		noteConnection(ctx, plan.issue)
		if plan.temporary {
			v.Message = msg
			return errTemporaryDownload
		}
		return fail(errors.New(msg))
	}
	track := plan.track
	if n := plan.item.Preferred; n > 0 && n <= len(plan.item.Options) && t.Mode == "" {
		v.actualFormat = plan.item.Options[n-1]
	}
	v.Title, v.Duration, v.Thumbnail, v.Format = plan.item.Title, plan.item.Duration, plan.item.Thumbnail, plan.item.Format
	v.Status, v.Message = "downloading", ""
	v.Bytes, v.Size, v.Speed, v.ETA = 0, plan.item.Size, 0, 0
	report(*v)
	dir := p.parts()
	if len(t.URLs) > 1 && t.Concurrency != 0 {
		dir = filepath.Join(dir, fmt.Sprintf("%02d", i+1))
	}
	if storagePath(dir) != nil || os.MkdirAll(dir, 0700) != nil {
		return fail(dyStorage)
	}
	if reason := p.transferBlock(t, i, dir, outputEstimate(plan.item, plan.item.Preferred, t.Mode)); reason != "" {
		return fail(errors.New(reason))
	}
	parts := []dyPiece{{track.Size, track.FileID, track.URLs}}
	if track.Split {
		parts = append(parts, dyPiece{track.Audio.Size, track.Audio.FileID, track.Audio.URLs})
	}
	if t.pool != nil {
		ctx = context.WithValue(ctx, mediaRateKey{}, &t.pool.bandwidth)
	}
	var paths []string
	for j, part := range parts {
		if t.Mode == "audio" && track.Split && j == 0 {
			continue
		}
		path := part.path(dir, plan.id, fmt.Sprintf("%s-%s-%d", track.selector(), track.Codec, j))
		paths = append(paths, path)
		base := v.Bytes
		last := time.Now()
		previous := base
		progress := func(done int64) {
			v.Bytes = base + done
			now := time.Now()
			if done == 0 || now.Sub(last) < 400*time.Millisecond {
				return
			}
			v.Speed = max(0, int64(float64(v.Bytes-previous)/now.Sub(last).Seconds()))
			v.ETA = 0
			if v.Speed > 0 && v.Size > v.Bytes {
				v.ETA = (v.Size - v.Bytes) / v.Speed
			}
			previous, last = v.Bytes, now
			report(*v)
		}
		if err := dyFetch(ctx, rt, part, path, progress); err != nil {
			if err == dyIncomplete && isolateInvalidMedia(ctx, path) != nil {
				return fail(dyStorage)
			}
			return fail(err)
		}
		// 在合并或提取音频前单独检查源轨道，坏轨不能拖累已收齐的配对轨道。
		if err := checkMovie(ctx, path); err != nil {
			if err != errMediaInvalid {
				return fail(err)
			}
			if isolateInvalidMedia(ctx, path) != nil {
				return fail(dyStorage)
			}
			return fail(dyIncomplete)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	v.Status, v.Size, v.Speed, v.ETA = "merging", v.Bytes, 0, 0
	report(*v)
	if err := dyFinish(ctx, p, t, i, plan, paths); err != nil {
		// 已收齐的文件仍可能与本轮作品信息不符。让下次重试重新取得数据，
		// 避免仅靠相同长度重复使用未通过校验的分片。
		if err == dyIncomplete || err == errAudioMissing {
			for _, path := range paths {
				if isolateInvalidMedia(ctx, path) != nil {
					return fail(dyStorage)
				}
			}
		}
		return fail(err)
	}
	return nil
}
