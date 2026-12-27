package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

var (
	errDirectChanged = errors.New("来源文件或续传范围已变化。未拼接新旧内容，请重新解析后确认。")
	errNoRange       = errors.New("来源不支持可靠续传。已保留进度，点击重试将从头接收并核对原片段。")
	errDirectPart    = errors.New("暂存片段与记录不符。已停止写入，请保留原任务并重新检索。")
	errUseExtractor  = errors.New("requires extractor")
)

// Only an explicit single-file result confirmed by the engine's header
// probe qualifies. Never infer a route from a file extension or a UI flag.
func (t task) directName(i int) string {
	if i < 0 || i >= len(t.Direct) || !t.Direct[i] || i >= len(t.URLs) || i >= len(t.Selection) || t.Selection[i] != 0 || i >= len(t.Estimates) || t.Mode != "" || t.album(i) ||
		t.Estimates[i].Bytes <= 0 || t.Estimates[i].Estimated || i < len(t.FormatIDs) && t.FormatIDs[i] != "" || t.audioID(i) != "" || biliTarget(t.URLs[i]) != "" {
		return ""
	}
	if kind, _ := douyinTarget(t.URLs[i]); kind != "" {
		return ""
	}
	u := webURL(t.URLs[i])
	if u == nil || strings.ContainsAny(u.Path, "\\\x00") || path.Clean(u.Path) != u.Path {
		return ""
	}
	name := path.Base(u.Path)
	ext := strings.ToLower(path.Ext(name))
	if !videoFile(ext) && !audioFile(ext) {
		return ""
	}
	if t.Naming != "" {
		return "media" + ext
	}
	if len(t.URLs) > 1 {
		name = fmt.Sprintf("%02d - %s", i+1, name)
	}
	if !validOutputName(name) || len([]rune(name)) > 90 {
		return ""
	}
	return name
}

type spaceBlock string

func (e spaceBlock) Error() string { return string(e) }

func (t task) newDirectProof(i int) directProof {
	key := fmt.Sprintf("%s/%d/%d/%s", t.ID, i, t.Estimates[i].Bytes, t.URLs[i])
	return directProof{Source: fmt.Sprintf("%x", sha256.Sum256([]byte(key)))}
}

type directProof struct {
	local     os.FileInfo // verified handle identity, never serialized
	Source    string      `json:"source"`
	Validator string      `json:"validator,omitempty"`
	Digest    string      `json:"digest"`
	Written   int64       `json:"written"`
	Restart   bool        `json:"restart,omitempty"`
}

func (p locations) directParts(t task, i int) (string, string) {
	d := p.readyDir(t, i)
	return filepath.Join(d, "transfer.part"), filepath.Join(d, "transfer.json")
}
func directValidator(h http.Header) string {
	etag := h.Get("ETag")
	if len(h.Values("ETag")) != 1 || len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		return ""
	}
	// Reject lists, whitespace, control characters and embedded quotes.
	for i := 1; i < len(etag)-1; i++ {
		if etag[i] <= ' ' || etag[i] == '"' || etag[i] == 0x7f {
			return ""
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(etag)))
}

func directPrefix(ctx context.Context, part, ready, proof string, record *directProof, sum hash.Hash, total int64) (bool, error) {
	missing, complete := true, false
	for _, file := range []string{part, ready} {
		if _, e := os.Lstat(file); os.IsNotExist(e) {
			continue
		}
		if !missing || checkTransferFile(file) != nil {
			return false, errDirectPart
		}
		missing, complete = false, file == ready
		var prev directProof
		raw, e := readStateBytes(proof, 4096, nil)
		if e != nil || json.Unmarshal(raw, &prev) != nil || prev.Source != record.Source || prev.Written < 0 || prev.Written > total ||
			prev.Validator != "" && !validTrackDigest(prev.Validator) || file == ready && prev.Written != total {
			return false, errDirectPart
		}
		f, e := os.Open(file)
		if e != nil {
			return false, e
		}
		defer f.Close()
		if !privateTransferHandle(f) {
			return false, errDirectPart
		}
		info, e := f.Stat()
		if e != nil || info.Size() < prev.Written || info.Size() > total {
			return false, errDirectPart
		}
		// A crash can leave unjournaled bytes in transfer.part. The saved
		// digest covers only the confirmed prefix. Diagnostics stay read-only.
		if info.Size() == prev.Written {
			e = copyLocalMedia(ctx, sum, f)
		} else {
			_, e = io.CopyN(sum, localMediaReader{ctx, f}, prev.Written)
		}
		if e != nil {
			return false, e
		}
		if prev.Digest != hex.EncodeToString(sum.Sum(nil)) {
			return false, errDirectPart
		}
		prev.local = info
		*record = prev
	}
	return complete, nil
}
func checkpointDirect(f *os.File, proof string, record directProof, sum hash.Hash) error {
	record.Digest = hex.EncodeToString(sum.Sum(nil))
	if f.Sync() != nil || saveBoundedJSON(proof, record, 4096) != nil {
		return errProgressWrite
	}
	return nil
}
func (p locations) receiveDirect(ctx context.Context, t task, i int, progress func(int64)) (string, error) {
	name := t.directName(i)
	if name == "" {
		return "", errUseExtractor
	}
	dir := p.readyDir(t, i)
	if p.ownedParts(t.ID) != nil || storagePath(dir) != nil || os.MkdirAll(dir, 0700) != nil || storagePath(dir) != nil {
		return "", errProgressWrite
	}
	part, proof := p.directParts(t, i)
	ready := filepath.Join(dir, name)
	total := t.Estimates[i].Bytes
	record := t.newDirectProof(i)
	sum := sha256.New()
	saved, err := directPrefix(ctx, part, ready, proof, &record, sum, total)
	if err != nil {
		return "", err
	}
	if saved {
		return ready, nil
	}
	if record.Written < total {
		if reason := p.transferBlock(t, i, dir, t.Estimates[i]); reason != "" {
			return "", spaceBlock(reason)
		}
		if err = fetchDirect(ctx, t, i, part, proof, record, sum, progress); err != nil {
			return "", err
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if checkTransferFile(part) != nil || storagePath(dir) != nil {
		return "", errDirectPart
	}
	if err = moveNew(part, ready); err != nil {
		return "", err
	}
	return ready, nil
}

// Append only to the same private file we verified before the request.
// Deny concurrent replacement or writes during comparison and append.
func (r directProof) openPart(part string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(extendedName(part))
	if err != nil {
		return nil, err
	}
	mode := uint32(windows.OPEN_EXISTING)
	if r.local == nil {
		mode = windows.CREATE_NEW
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ,
		nil, mode, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), part)
	info, err := f.Stat()
	if err != nil || !privateTransferHandle(f) || r.local != nil &&
		(!os.SameFile(r.local, info) || info.Size() != r.local.Size() || !info.ModTime().Equal(r.local.ModTime())) {
		f.Close()
		return nil, errDirectPart
	}
	if _, err = f.Seek(r.Written, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func fetchDirect(parent context.Context, t task, i int, part, proof string, record directProof, sum hash.Hash, progress func(int64)) error {
	raw := t.URLs[i]
	total := t.Estimates[i].Bytes
	offset := record.Written
	warnRestart := func() error {
		record.Restart = true
		if saveBoundedJSON(proof, record, 4096) != nil {
			return errProgressWrite
		}
		return errNoRange
	}
	if offset > 0 && record.Validator == "" && !record.Restart {
		return warnRestart()
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if t.pool != nil {
		ctx = context.WithValue(ctx, mediaRateKey{}, &t.pool.bandwidth)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return errDirectChanged
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 && !record.Restart {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	const timeout = 30 * time.Second
	timer := time.AfterFunc(timeout, cancel)
	defer timer.Stop()
	// Use the same transport as the confirming probe. No credentials, cookies
	// or implicit redirects. A fresh redirected URL still uses the extractor.
	resp, err := http.DefaultTransport.RoundTrip(req)
	timer.Stop()
	if err != nil {
		if parent.Err() != nil {
			return parent.Err()
		}
		noteConnection(parent, err)
		if ctx.Err() != nil {
			return errDisconnected
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return errDisconnected
		}
		return issueNetwork
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 && offset == 0 {
		return errUseExtractor
	}
	if resp.StatusCode == 416 && offset > 0 && !record.Restart {
		return warnRestart()
	}
	if reason := httpIssue(resp.StatusCode); reason != "" {
		if reason.temporary() && resp.Header.Get("Retry-After") != "" {
			reason = issueLater
		}
		// A 408 or 504 is a reply from the server. Use the bounded retry
		// budget, keeping the offline queue for transport failures.
		if reason == issueTimeout {
			noteConnection(parent, issueServer)
			return errors.Join(reason, errTemporaryDownload)
		}
		noteConnection(parent, reason)
		return reason
	}
	content := strings.ToLower(resp.Header.Get("Content-Type"))
	enc := resp.Header.Values("Content-Encoding")
	if resp.Uncompressed || len(enc) > 1 || len(enc) == 1 && !strings.EqualFold(enc[0], "identity") ||
		!strings.HasPrefix(content, "video/") && !strings.HasPrefix(content, "audio/") && !strings.HasPrefix(content, "application/octet-stream") {
		return errDirectChanged
	}
	tag := directValidator(resp.Header)
	if offset > 0 && record.Validator != "" && tag != record.Validator {
		return errDirectChanged
	}
	ranges := resp.Header.Values("Content-Range")
	switch {
	case offset > 0 && !record.Restart:
		if resp.StatusCode == http.StatusOK {
			return warnRestart()
		}
		if resp.StatusCode != http.StatusPartialContent || len(ranges) != 1 || ranges[0] != fmt.Sprintf("bytes %d-%d/%d", offset, total-1, total) ||
			resp.ContentLength != total-offset {
			return errDirectChanged
		}
	case resp.StatusCode != http.StatusOK || len(ranges) != 0 || resp.ContentLength != total:
		return errDirectChanged
	}
	input := pacedMedia(ctx, &mediaIdleReader{resp.Body, timer, timeout})
	if record.Restart && offset > 0 {
		// A manual retry explicitly allows a fresh GET. Verify every old byte
		// before appending. Preserve the only good partial if anything differs.
		prefix := sha256.New()
		if _, e := io.CopyN(prefix, input, offset); e != nil {
			return errDisconnected
		}
		if record.Digest != hex.EncodeToString(prefix.Sum(nil)) {
			return errDirectChanged
		}
	}
	if storagePath(filepath.Dir(part)) != nil || checkTransferFile(part) != nil {
		return errDirectPart
	}
	f, err := record.openPart(part)
	if err != nil {
		return err
	}
	defer f.Close()
	var tail int64
	var compare *[512 << 10]byte
	if record.local != nil && record.local.Size() > offset {
		tail = record.local.Size() - offset
		compare = localBuffers.Get().(*[512 << 10]byte)
		defer localBuffers.Put(compare)
	}
	record.Validator, record.Restart = tag, false
	if err = checkpointDirect(f, proof, record, sum); err != nil {
		return err
	}
	buf := localBuffers.Get().(*[512 << 10]byte)
	defer localBuffers.Put(buf)
	last := offset
	progress(offset)
	for {
		n, readErr := input.Read(buf[:])
		if parent.Err() != nil {
			readErr = parent.Err()
			n = 0
		}
		if n > 0 {
			end := record.Written + int64(n)
			if end > total {
				return errDirectChanged
			}
			// Do not journal a full length until EOF is confirmed. A reader
			// may return its last bytes together with a non-EOF error.
			if end == total {
				if readErr == nil {
					var more [1]byte
					if k, e := io.ReadFull(input, more[:]); k > 0 {
						return errDirectChanged
					} else {
						readErr = e
					}
				}
				if readErr != io.EOF {
					n, readErr = 0, errDisconnected
				}
			}
			// Reread any unconfirmed overlap from the source. It counts
			// only on an exact match and is never truncated or overwritten.
			overlap := int(min(int64(n), tail))
			if overlap > 0 {
				if _, e := io.ReadFull(f, compare[:overlap]); e != nil || !bytes.Equal(compare[:overlap], buf[:overlap]) {
					return errDirectPart
				}
				tail -= int64(overlap)
			}
			count, werr := f.Write(buf[overlap:n])
			count += overlap
			if count > 0 {
				sum.Write(buf[:count])
				record.Written += int64(count)
				progress(record.Written)
			}
			if werr != nil || n != count {
				if e := checkpointDirect(f, proof, record, sum); e != nil {
					return e
				}
				if werr != nil {
					return werr
				}
				return errProgressWrite
			}
		}
		if readErr != nil || record.Written-last >= 16<<20 {
			if err = checkpointDirect(f, proof, record, sum); err != nil {
				return err
			}
			last = record.Written
		}
		if readErr != nil {
			if parent.Err() != nil {
				return parent.Err()
			}
			if readErr != io.EOF || record.Written != total {
				return errDisconnected
			}
			return f.Close()
		}
	}
}
func (p locations) directAttempt(ctx context.Context, t task, i int, v *view, emit func(view)) error {
	v.Status, v.Title, v.Size, v.Total = "downloading", fallbackItem(t.target(i)).Title, t.Estimates[i].Bytes, 1
	v.Format = strings.ToUpper(strings.TrimPrefix(filepath.Ext(t.directName(i)), "."))
	var last time.Time
	file, err := p.receiveDirect(ctx, t, i, func(bytes int64) {
		v.Bytes = bytes
		if time.Since(last) >= 200*time.Millisecond || bytes == v.Size {
			last = time.Now()
			emit(*v)
		}
	})
	if err != nil && ctx.Err() == nil {
		switch storageReason(err) {
		case "output-full":
			v.Issue = "temp-full"
		case "output-denied":
			v.Issue = "temp-denied"
		}
		if v.Issue == "temp-full" || v.Issue == "temp-denied" {
			v.Message = storageAdvice(v.Issue)
			return err
		}
	}
	if err == nil {
		v.Status, v.Bytes = "merging", v.Size
		emit(*v)
		err = p.finishNamed(ctx, t, i, file, false, 0)
	}
	if err == nil || errors.Is(err, errUseExtractor) || ctx.Err() != nil {
		return err
	}
	var problem resolveIssue
	var block spaceBlock
	switch {
	case errors.As(err, &block):
		v.Message = block.Error()
	case errors.Is(err, errDisconnected):
		v.Message = issueNetwork.Error()
	case errors.As(err, &problem):
		v.Message = problem.Error()
	case mediaProbeError(err):
		v.Message = err.Error()
	case storageReason(err) == "output-unknown":
		v.Message = outputMissing
		for _, known := range []error{errDirectChanged, errNoRange, errDirectPart, errMediaInvalid, errAudioMissing, errAudioVideoOptions, errCodecChanged, errExportMux} {
			if errors.Is(err, known) {
				v.Message = known.Error()
				break
			}
		}
	default:
		v.storageFailure(err)
	}
	return err
}
