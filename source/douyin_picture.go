package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Keep the attachment client's redirect and address checks. Each candidate
// owns its temporary file; a failed transfer cannot prefix the next image.
func (s attachmentSource) saveDouyinPicture(ctx context.Context, p locations, t task, dir string, client *http.Client, stem string, urls []string) (name, message string) {
	if s.site != "douyin" || stem == "" || stem == "." || stem == ".." {
		return "", "图片请求或文件名无效。"
	}
	// The extension is selected from the content below. Validate the local
	// stem and resolve the original history directory before any I/O.
	dir, message = attachmentDestination(ctx, p, t, dir, stem+".jpg")
	if message != "" {
		return "", message
	}
	for _, raw := range urls {
		if ctx.Err() != nil {
			return "", "图片下载已停止。"
		}
		if !s.allowed(raw) {
			continue
		}
		name, message = s.douyinPictureURL(ctx, p, t, dir, client, stem, raw)
		if name != "" || message != "" {
			return name, message
		}
	}
	return "", "图片读取失败或格式不受支持。"
}

const dyPictureIdle = 35 * time.Second

// 在格式探测器之前观察响应体。解码器会把短读包装成格式错误，
// 而图片内部截断、写盘超限等错误本身不是网络中断。
type pictureResponse struct {
	body io.Reader
	err  error
	read int64
}

func (r *pictureResponse) Read(b []byte) (int, error) {
	n, err := r.body.Read(b)
	r.read += int64(n)
	if err != nil && r.err == nil {
		r.err = err
	}
	return n, err
}

// The decoder and the remainder of the transfer pass through the same
// bounded writer. Never allocate from Content-Length or decode pixels.
type dyPictureSink struct {
	ctx         context.Context
	file        *os.File
	idle        *time.Timer
	size, limit int64
	writeErr    bool
}

func (w *dyPictureSink) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(b)) > w.limit-w.size {
		return 0, io.ErrUnexpectedEOF
	}
	w.idle.Reset(dyPictureIdle)
	n, err := w.file.Write(b)
	w.size += int64(n)
	w.writeErr = err != nil
	return n, err
}

// Empty name and message permit another CDN. Local storage errors stop the
// attempt immediately and never expose a temporary URL to the desktop.
func (s attachmentSource) douyinPictureURL(ctx context.Context, p locations, t task, dir string, client *http.Client, stem, raw string) (string, string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(dyPictureIdle, cancel)
	defer idle.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", ""
	}
	s.headers(req)
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		noteConnection(ctx, err)
		if ctx.Err() != nil {
			noteConnection(ctx, issueTimeout)
		}
		return "", ""
	}
	defer res.Body.Close()
	enc := res.Header.Values("Content-Encoding")
	if res.StatusCode != http.StatusOK {
		noteConnection(ctx, httpIssue(res.StatusCode))
		return "", ""
	}
	// 只用于内嵌的封面可在传输前明确提示转换限制。另存和图集保留原有上限。
	embedOnly := t.materialDir != "" && t.internalAsset("cover") && strings.HasSuffix(stem, ".cover")
	if embedOnly && res.ContentLength > coverConvertLimit {
		return "", errExportCoverLimit.Error()
	}
	if res.ContentLength > dyMaxBytes || len(res.Header.Values("Content-Range")) != 0 ||
		res.Uncompressed || len(enc) > 1 || len(enc) == 1 && !strings.EqualFold(enc[0], "identity") ||
		strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html") {
		return "", ""
	}
	if p.checkDestination(t) != nil || storagePath(dir) != nil || ctx.Err() != nil {
		return "", attachmentWriteFailure
	}
	f, err := os.CreateTemp(dir, ".yq-attachment-*.tmp")
	if err != nil {
		return "", attachmentWriteFailure
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if !privateTransferHandle(f) {
		return "", attachmentWriteFailure
	}
	out := dyPictureSink{ctx: ctx, file: f, idle: idle, limit: dyMaxBytes}
	if embedOnly {
		out.limit = coverConvertLimit
	}
	if res.ContentLength >= 0 {
		out.limit = res.ContentLength
	}
	body := &pictureResponse{body: res.Body}
	input := bufio.NewReaderSize(io.TeeReader(body, &out), 128<<10)
	ext := dyPictureFormat(input)
	if ext != "" {
		_, err = io.Copy(io.Discard, io.LimitReader(input, dyMaxBytes+1))
	}
	idle.Stop()
	if out.writeErr {
		return "", attachmentWriteFailure
	}
	if embedOnly && body.read > coverConvertLimit {
		return "", errExportCoverLimit.Error()
	}
	if body.err == io.EOF && res.ContentLength >= 0 && body.read < res.ContentLength {
		body.err = io.ErrUnexpectedEOF
	}
	noteConnection(ctx, body.err)
	if ctx.Err() != nil {
		noteConnection(ctx, issueTimeout)
	}
	if ext == "" || err != nil || body.err != nil && body.err != io.EOF || ctx.Err() != nil || res.ContentLength >= 0 && out.size != res.ContentLength ||
		!dyPictureComplete(ctx, f, ext, out.size) {
		return "", ""
	}
	name := stem + "." + ext
	if !validSidecar("cover", name) || !privateTransferHandle(f) || f.Sync() != nil || f.Close() != nil {
		return "", attachmentWriteFailure
	}
	// A history item may have disappeared or changed while its cover loaded.
	if current, msg := attachmentDestination(ctx, p, t, dir, name); msg != "" {
		return "", msg
	} else if current != dir {
		return "", attachmentWriteFailure
	}
	if msg := publishAttachment(ctx, f.Name(), filepath.Join(dir, name)); msg != "" {
		return "", msg
	}
	return name, ""
}

func dyPictureFormat(input *bufio.Reader) string {
	head, err := input.Peek(12)
	if err != nil {
		return ""
	}
	switch {
	case string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "webp"
	case string(head[4:8]) == "ftyp":
		if dyAVIFBrand(input) {
			return "avif"
		}
		return ""
	case string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a":
		if dyGIFFrames(input) {
			return "gif"
		}
		return ""
	}
	if cfg, format, err := image.DecodeConfig(input); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		switch format {
		case "jpeg":
			return "jpg"
		case "png":
			return format
		}
	}
	return ""
}

// Skip colour tables, extensions and compressed sub-blocks without expanding
// any frame. A valid logical screen alone is not proof of image data.
func dyGIFFrames(input *bufio.Reader) bool {
	var b [768]byte
	read := func(n int) bool {
		_, err := io.ReadFull(input, b[:n])
		return err == nil
	}
	palette := func(flags byte) bool { return flags&0x80 == 0 || read(6<<(flags&7)) }
	if !read(13) || binary.LittleEndian.Uint16(b[6:8]) == 0 || binary.LittleEndian.Uint16(b[8:10]) == 0 || !palette(b[10]) {
		return false
	}
	frame := false
	for read(1) {
		imageBlock := b[0] == 0x2c
		switch b[0] {
		case 0x3b:
			_, err := input.Peek(1)
			return frame && err == io.EOF
		case 0x21:
			if !read(1) {
				return false
			}
		case 0x2c:
			if !read(9) || binary.LittleEndian.Uint16(b[4:6]) == 0 || binary.LittleEndian.Uint16(b[6:8]) == 0 ||
				!palette(b[8]) || !read(1) || b[0] < 2 || b[0] > 8 {
				return false
			}
		default:
			return false
		}
		if !read(1) || imageBlock && b[0] == 0 {
			return false
		}
		for b[0] > 0 {
			if !read(int(b[0])) || !read(1) {
				return false
			}
		}
		frame = frame || imageBlock
	}
	return false
}

func dyPictureComplete(ctx context.Context, f *os.File, ext string, size int64) bool {
	var end string
	switch ext {
	case "jpg":
		if !dyJPEGScan(ctx, f, size) {
			return false
		}
		end = "\xff\xd9"
	case "gif":
		end = "\x3b"
	case "png":
		end = "\x00\x00\x00\x00IEND\xae\x42\x60\x82"
		if !dyPNGChunks(ctx, f, size) {
			return false
		}
	case "webp":
		return dyWebPChunks(ctx, f, 0, size)
	case "avif":
		return completeMediaBoxes(ctx, f, size, true)
	default:
		return false
	}
	var tail [12]byte
	_, err := f.ReadAt(tail[:len(end)], size-int64(len(end)))
	return err == nil && string(tail[:len(end)]) == end
}

// IDAT chunks share one zlib stream. Its two header bytes can straddle
// chunks. Check the compression method, window and flags without inflating.
func dyPNGChunks(ctx context.Context, f *os.File, size int64) bool {
	var z [2]byte
	var data int64
	for pos := int64(8); pos < size; {
		var h [8]byte
		if _, err := f.ReadAt(h[:], pos); err != nil || ctx.Err() != nil {
			return false
		}
		n := int64(binary.BigEndian.Uint32(h[:4]))
		if pos+n+12 > size {
			return false
		}
		switch string(h[4:]) {
		case "IDAT":
			if data < 2 && n > 0 {
				if _, err := f.ReadAt(z[data:min(data+n, 2)], pos+8); err != nil {
					return false
				}
			}
			data += n
		case "IEND":
			return n == 0 && pos+12 == size && data >= 8 && z[0]&15 == 8 && z[0]>>4 <= 7 &&
				z[1]&0x20 == 0 && binary.BigEndian.Uint16(z[:])%31 == 0
		}
		pos += n + 12
	}
	return false
}

// DecodeConfig can stop at the frame header. Skip length-prefixed segments
// (including EXIF thumbnails) to find the first scan before the final EOI.
func dyJPEGScan(ctx context.Context, f *os.File, size int64) bool {
	var h [4]byte
	for pos := int64(2); pos < size-2; {
		if _, err := f.ReadAt(h[:], pos); err != nil || ctx.Err() != nil || h[0] != 0xff {
			return false
		}
		switch {
		case h[1] == 0xff: // marker fill
			pos++
			continue
		case h[1] == 0x01 || h[1] >= 0xd0 && h[1] <= 0xd7:
			pos += 2
			continue
		case h[1] == 0xd9 || h[1] == 0:
			return false
		}
		n := int64(binary.BigEndian.Uint16(h[2:]))
		if n < 2 {
			return false
		}
		pos += 2 + n
		if h[1] == 0xda {
			return n >= 8 && pos < size-2
		}
	}
	return false
}

// An animated WebP stores its VP8/VP8L chunks inside ANMF frames. Only
// descend one level, and honour the padding byte on odd-length chunks.
func dyWebPChunks(ctx context.Context, f *os.File, pos, end int64) bool {
	var h [12]byte
	root := pos == 0
	if root {
		if _, err := f.ReadAt(h[:], 0); err != nil || int64(binary.LittleEndian.Uint32(h[4:8]))+8 != end {
			return false
		}
		pos = 12
	}
	media := false
	for pos < end {
		if _, err := f.ReadAt(h[:8], pos); err != nil || ctx.Err() != nil {
			return false
		}
		n := int64(binary.LittleEndian.Uint32(h[4:8]))
		key := string(h[:4])
		if pos == 12 && key != "VP8 " && key != "VP8L" && key != "VP8X" || pos+8+n+n%2 > end {
			return false
		}
		pos += 8
		switch key {
		case "VP8 ":
			if _, err := f.ReadAt(h[:10], pos); err != nil || n <= 10 || h[0]&1 != 0 || string(h[3:6]) != "\x9d\x01\x2a" ||
				binary.LittleEndian.Uint16(h[6:])&0x3fff == 0 || binary.LittleEndian.Uint16(h[8:])&0x3fff == 0 {
				return false
			}
			media = true
		case "VP8L":
			if _, err := f.ReadAt(h[:5], pos); err != nil || n <= 5 || h[0] != 0x2f || h[4]&0xe0 != 0 {
				return false
			}
			media = true
		case "ANMF":
			if !root || n <= 16 || !dyWebPChunks(ctx, f, pos+16, pos+n) {
				return false
			}
			media = true
		}
		pos += n + n%2
	}
	return media
}

// AVIF may use a generic major brand such as mif1. Check the aligned
// compatible brands inside ftyp, skipping the minor version field.
func dyAVIFBrand(input *bufio.Reader) bool {
	var h [8]byte
	if _, err := io.ReadFull(input, h[:]); err != nil {
		return false
	}
	n, header := uint64(binary.BigEndian.Uint32(h[:4])), uint64(8)
	if n == 1 {
		if _, err := io.ReadFull(input, h[:]); err != nil {
			return false
		}
		n, header = binary.BigEndian.Uint64(h[:]), 16
	}
	if n < header+8 || n > uint64(dyMaxBytes) || n%4 != 0 {
		return false
	}
	for pos := header; pos < n; pos += 4 {
		if _, err := io.ReadFull(input, h[:4]); err != nil {
			return false
		}
		if pos != header+4 && (string(h[:4]) == "avif" || string(h[:4]) == "avis") {
			return true
		}
	}
	return false
}
