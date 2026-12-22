package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A 1x1 GIF with a long, legal comment extension. Each 64 KiB reader shares
// one block. Neither the fixture nor its verifier needs a full-image buffer.
const dyGIFHeader = "GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff"
const dyGIFPixels = "\x2c\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02\x44\x01\x00\x3b"
const dyLargeGIFSize = 17<<20 + len(dyGIFHeader) + 3 + len(dyGIFPixels)

func dyLargeGIF() io.Reader {
	block := bytes.Repeat([]byte("\xff"+strings.Repeat("a", 255)), 256)
	parts := []io.Reader{strings.NewReader(dyGIFHeader + "\x21\xfe")}
	for range (17 << 20) / len(block) {
		parts = append(parts, bytes.NewReader(block))
	}
	return io.MultiReader(append(parts, strings.NewReader("\x00"+dyGIFPixels))...)
}

type dyImageReader struct{ io.Reader }

func (r dyImageReader) Read(p []byte) (int, error) {
	if len(p) > 256<<10 {
		return 0, io.ErrShortBuffer
	}
	return r.Reader.Read(p)
}

func TestDouyinLargePictureAndCover(t *testing.T) {
	ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return dyAlbumSample() })
	p, b := dyAlbumFixture(t, ctx)
	dir := p.itemDir(b, 0)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := attachmentSource{site: "douyin", page: webURL(b.URLs[0]), cover: dyPicRoot + "cover.jpg"}
	client := src.clientFor(ctx)
	if client.Timeout != 0 || (attachmentSource{site: "bili"}).clientFor(ctx).Timeout == 0 {
		t.Fatal("only Douyin images should switch to an idle timeout")
	}
	client.Transport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "https://www.douyin.com/" {
			t.Error("unexpected headers")
		}
		length := int64(dyLargeGIFSize)
		if req.URL.Path == "/cover.jpg" {
			length = -1
		}
		return &http.Response{StatusCode: 200, ContentLength: length, Body: io.NopCloser(dyImageReader{dyLargeGIF()})}, nil
	})
	result := src.savePicture(ctx, p, b, dir, client, 1, douyinImage{URLs: []string{dyPicRoot + "original"}})
	if result.message != "" || result.file.Name != "001.gif" || result.file.Size != int64(dyLargeGIFSize) {
		t.Error("large picture", result.message, result.file)
	}
	recorded := ""
	msg := src.save(ctx, p, b, "作品", []string{"cover"}, func(kind, name string) error {
		recorded = name
		return nil
	}, client)
	if msg != "" || recorded != "作品.cover.gif" {
		t.Error("large cover", msg, recorded)
	}
	for _, name := range []string{"001.gif", "作品.cover.gif"} {
		file, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		want := dyLargeGIF()
		a, b := make([]byte, 64<<10), make([]byte, 64<<10)
		for left := dyLargeGIFSize; left > 0; {
			n := min(left, len(a))
			_, ea := io.ReadFull(want, a[:n])
			_, eb := io.ReadFull(file, b[:n])
			if ea != nil || eb != nil || !bytes.Equal(a[:n], b[:n]) {
				file.Close()
				t.Fatal("image bytes changed", name, left)
			}
			left -= n
		}
		if n, err := file.Read(a); n != 0 || err != io.EOF {
			t.Error("extra bytes", name)
		}
		file.Close()
	}
	// A published picture must also survive the normal task and history checks.
	files := make([]savedOutput, 4)
	files[0] = result.file
	for i, name := range []string{"002.png", "003.png", "004.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), attachmentPNG(t), 0600); err != nil {
			t.Fatal(err)
		}
		file, err := sidecarInfo(dir, "cover", name)
		if err != nil {
			t.Fatal(err)
		}
		files[i+1] = file
	}
	cover, err := sidecarInfo(dir, "cover", recorded)
	if err != nil || saveJSON(p.receipt(0), files) != nil || saveJSON(p.sidecarPath(0), sidecarFiles{"cover": cover}) != nil {
		t.Fatal("writing picture receipts", err)
	}
	b.Cover, b.Finished[0] = true, true
	history := p.history()
	if p.completeCount(b, 0) != 1 || history.recordFinished(&b, 0) != nil {
		t.Fatal("large image receipts rejected")
	}
	rows, err := history.read()
	if err != nil || len(rows) != 1 || rows[0].File != result.file || rows[0].Extras["cover"] != cover {
		t.Fatal("incomplete large image history", err)
	}
}

func dyPictureFixture(t *testing.T) (locations, task, string, attachmentSource, *http.Client) {
	t.Helper()
	ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult { return dyAlbumSample() })
	p, b := dyAlbumFixture(t, ctx)
	dir := p.itemDir(b, 0)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := attachmentSource{site: "douyin", page: webURL(b.URLs[0])}
	return p, b, dir, s, s.clientFor(ctx)
}

type dyPictureResponse struct {
	io.Reader
	onClose func()
}

func (r dyPictureResponse) Close() error {
	r.onClose()
	return nil
}

type dyPictureRead func([]byte) (int, error)

func (r dyPictureRead) Read(p []byte) (int, error) { return r(p) }

func TestDouyinPictureRejectsInvalidAndTruncatedResponses(t *testing.T) {
	png := attachmentPNG(t)
	noLength := func(r *http.Response) { r.ContentLength = -1 }
	for _, tc := range []struct {
		name string
		data []byte
		edit func(*http.Response)
	}{
		{"HTML", []byte("<html>please log in</html>"), nil},
		{"HTML response", png, func(r *http.Response) { r.Header.Set("Content-Type", "text/html;charset=utf-8") }},
		{"error page", png, func(r *http.Response) { r.StatusCode = 403 }},
		{"partial", png, func(r *http.Response) { r.StatusCode = 206 }},
		{"range", png, func(r *http.Response) { r.Header.Set("Content-Range", "bytes 0-23/88") }},
		{"encoded", png, func(r *http.Response) { r.Header.Set("Content-Encoding", "gzip") }},
		{"huge", png, func(r *http.Response) { r.ContentLength = dyMaxBytes + 1 }},
		{"short", png, func(r *http.Response) { r.ContentLength++ }},
		{"long", png, func(r *http.Response) { r.ContentLength-- }},
		{"PNG tail", png[:len(png)-4], noLength},
		{"PNG missing data", append(bytes.Clone(png[:33]), png[len(png)-12:]...), noLength},
		{"GIF missing frame", []byte(dyGIFHeader + ";"), noLength},
		{"GIF tail", []byte(dyGIFHeader + dyGIFPixels[:len(dyGIFPixels)-1]), noLength},
		{"JPEG header", []byte("\xff\xd8not a jpeg\xff\xd9"), noLength},
		{"WebP tail", []byte("RIFF\x1a\x00\x00\x00WEBPVP8L\x0d\x00\x00\x00\x2fmissing"), noLength},
		{"AVIF tail", []byte("\x00\x00\x00\x10ftypavif\x00\x00\x00\x00\x00\x00\x00\x20mdatmissing"), noLength},
		{"AVIF fake media", []byte("\x00\x00\x00\x10ftypavif\x00\x00\x00\x00\x00\x00\x00\x0cfreemdat"), noLength},
		{"read failure with image bytes", png, func(r *http.Response) {
			sent := false
			r.ContentLength = -1
			r.Body = io.NopCloser(dyPictureRead(func(out []byte) (int, error) {
				if sent {
					return 0, io.EOF
				}
				sent = true
				return copy(out, png), io.ErrUnexpectedEOF
			}))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, b, dir, s, client := dyPictureFixture(t)
			client.Transport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
				response := dyHTTPBody(200, tc.data)
				if tc.edit != nil {
					tc.edit(response)
				}
				return response, nil
			})
			name, msg := s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{dyPicRoot + "broken?temporary=test"})
			if name != "" || msg == "" || strings.Contains(msg, "temporary") {
				t.Errorf("accepted invalid media: %q %q", name, msg)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("unexpected image or temporary file: %v %v", entries, err)
			}
		})
	}
}

func TestDouyinPictureFallbackAndPublish(t *testing.T) {
	p, b, dir, s, client := dyPictureFixture(t)
	png := attachmentPNG(t)
	closed, calls := 0, 0
	client.Transport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "p3.douyinpic.com" || req.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("unsafe request")
		}
		response := dyHTTPBody(200, png)
		switch req.URL.Path {
		case "/first":
			response.StatusCode = 302
			response.Header.Set("Location", "https://p3.douyinpic.com.invalid/foreign")
		case "/broken":
			response = dyHTTPBody(200, png[:len(png)-3])
		}
		response.Body = dyPictureResponse{response.Body, func() { closed++ }}
		return response, nil
	})
	one := dyPicRoot + "valid"
	name, msg := s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{"https://bad.invalid/remote", dyPicRoot + "first", dyPicRoot + "broken", one})
	if msg != "" || name != "001.png" || calls != 3 || closed != calls {
		t.Fatalf("bad fallback name=%q message=%q calls=%d closed=%d", name, msg, calls, closed)
	}
	before, err := sidecarInfo(dir, "cover", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, msg = s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{one}); msg != "" {
		t.Fatal("identical file should recover its receipt", msg)
	}
	if after, err := sidecarInfo(dir, "cover", name); err != nil || before != after {
		t.Fatal("existing identical file replaced")
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, msg = s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{one, one}); !strings.Contains(msg, "同名文件") || calls != 5 {
		t.Fatal("collision must not retry the network", msg, calls)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "mine" {
		t.Fatal("modified local file")
	}
	if _, msg = s.saveDouyinPicture(t.Context(), p, b, dir, client, "../outside", []string{one}); msg == "" || calls != 5 {
		t.Fatal("accepted path escape")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("staging files left behind", err, entries)
	}
}

func TestDouyinPictureCancelAndHistoryChange(t *testing.T) {
	p, b, dir, s, client := dyPictureFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	png := attachmentPNG(t)
	calls, closed := 0, 0
	client.Transport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		calls++
		response := dyHTTPBody(200, png)
		response.ContentLength = -1
		stop := dyPictureRead(func(out []byte) (int, error) {
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".tmp") {
				t.Fatal("not staged in target directory", entries, err)
			}
			// Windows may cache a directory entry's size while the handle is open.
			if first, err := os.ReadFile(filepath.Join(dir, entries[0].Name())); err != nil || !bytes.Equal(first, png) {
				t.Fatal("download not streamed directly to disk", err)
			}
			cancel()
			return 0, req.Context().Err()
		})
		response.Body = dyPictureResponse{io.MultiReader(bytes.NewReader(png), stop), func() { closed++ }}
		return response, nil
	})
	if name, msg := s.saveDouyinPicture(ctx, p, b, dir, client, "001", []string{dyPicRoot + "a", dyPicRoot + "b"}); name != "" || msg == "" || calls != 1 || closed != 1 {
		t.Fatal("cancelled stream", name, msg, calls, closed)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("cancelled stream left files", entries, err)
	}
	original := filepath.Join(dir, "001.png")
	if err := os.WriteFile(original, png, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := sidecarInfo(dir, "cover", "001.png")
	if err != nil {
		t.Fatal(err)
	}
	b.attachmentFor = &historyEntry{ID: b.ID, Mode: "note", File: info, Pictures: []savedOutput{info}, Directory: dir}
	client.Transport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		if err := os.WriteFile(original, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		return dyHTTPBody(200, png), nil
	})
	name, msg := s.saveDouyinPicture(t.Context(), p, b, p.out(b), client, "作品.cover", []string{dyPicRoot + "a"})
	if name != "" || !strings.Contains(msg, "原成品") {
		t.Error("history change during download", name, msg)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("history guard left files", entries, err)
	}
}

func dyPictureSamples(t *testing.T) map[string][]byte {
	t.Helper()
	// Locally generated 64x64 solid blue FFmpeg samples. Keep these tiny
	// fixtures here so the image tests also run without media tools.
	fixtures := map[string]string{
		"jpg": "ffd8ffe000104a46494600010200000100010000fffe00104c61766336322e32382e31303400ffdb0043000804040404" +
			"040505050505050606060606060606060606060607070708080807070706060707080808080909090808080809090a0a" +
			"0a0c0c0b0b0e0e0e111114ffc4004d000101000000000000000000000000000000070101010100000000000000000000" +
			"000000000507100100000000000000000000000000000000110100000000000000000000000000000000ffc000110800" +
			"40004003012200021100031100ffda000c03010002110311003f008e00dfd28000000000000000000000000000000000" +
			"000000000001ffd9",
		"webp": "52494646500000005745425056503820440000009003009d012a400040003e9148a04c25a42322220800b01209690000" +
			"10685716c42e300a2000fef558bffffb9c0fffd9c0fffd9c0fe3afff5ea96b93a3f9696c1c000000",
		"avif": "00000020667479706176696600000000617669666d6966316d6961664d413142000000f96d657461000000000000002f" +
			"68646c720000000000000000706963740000000000000000000000005069637475726548616e646c6572000000000e70" +
			"69746d0000000000010000001e696c6f63000000004400000100010000000100000121000000220000002869696e6600" +
			"00000000010000001a696e6665020000000001000061763031436f6c6f72000000006a697072700000004b6970636f00" +
			"00001469737065000000000000004000000040000000107069786900000000030808080000000c6176314381000c0000" +
			"000013636f6c726e636c78000200020002000000001769706d610000000000000001000104010283040000002a6d6461" +
			"740a0a00000002afff9f5f300832141000c00000028000000a0576a4d62f1ffa1e3cd8",
	}
	samples := map[string][]byte{"png": attachmentPNG(t), "gif": []byte(dyGIFHeader + dyGIFPixels)}
	for ext, fixture := range fixtures {
		data, err := hex.DecodeString(fixture)
		if err != nil {
			t.Fatal(err)
		}
		samples[ext] = data
	}
	return samples
}

func TestDouyinPictureFormats(t *testing.T) {
	for ext, data := range dyPictureSamples(t) {
		t.Run(ext, func(t *testing.T) {
			p, b, dir, s, client := dyPictureFixture(t)
			if attachmentImageExt(data) != ext {
				t.Fatal("unsupported fixture")
			}
			client.Transport = dyTestHTTP(func(req *http.Request) (*http.Response, error) {
				response := dyHTTPBody(200, data)
				response.ContentLength = -1
				return response, nil
			})
			name, msg := s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{dyPicRoot + "original"})
			if name != "001."+ext || msg != "" {
				t.Fatalf("valid %s rejected: %s", ext, msg)
			}
			if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(data, got) {
				t.Error("picture bytes changed", err)
			}
			data = data[:len(data)-1]
			if name, msg := s.saveDouyinPicture(t.Context(), p, b, dir, client, "002", []string{dyPicRoot + "truncated"}); name != "" || msg == "" {
				t.Errorf("accepted truncated %s", ext)
			}
		})
	}
}

func TestDouyinPictureContainerVariants(t *testing.T) {
	samples := dyPictureSamples(t)
	jpg, webp, avif := samples["jpg"], samples["webp"], samples["avif"]
	sos := bytes.Index(jpg, []byte("\xff\xda"))
	noScan := append(bytes.Clone(jpg[:sos]), "\xff\xd9"...)
	emptyScan := append(bytes.Clone(jpg[:sos+14]), "\xff\xd9"...)
	fakeScan := append(bytes.Clone(jpg[:sos]), "\xff\xe1\x00\x06\xff\xda\x00\x08\xff\xd9"...)
	withFill := append(append(bytes.Clone(jpg[:sos]), 0xff), jpg[sos:]...)
	blank := bytes.Clone(webp)
	clear(blank[20:])
	noMeta := append(bytes.Clone(avif[:32]), avif[bytes.Index(avif, []byte("mdat"))-4:]...)
	compatible := bytes.Clone(avif)
	copy(compatible[8:12], "mif1")
	minor := bytes.Clone(compatible)
	copy(minor[12:20], "avifmif1")
	// A valid 1x1 grayscale image, with one byte of the zlib header in each IDAT.
	split, err := hex.DecodeString("89504e470d0a1a0a0000000d49484452000000010000000108000000003a7e9b550000000149444154" +
		"7876e684e60000000c4944415401010200fdff00000002000196b90ace0000000049454e44ae426082")
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Clone(samples["png"])
	corrupt[bytes.Index(corrupt, []byte("IDAT"))+4] = 0
	for _, tc := range []struct {
		label string
		data  []byte
		ext   string
	}{
		{"JPEG scan absent", noScan, ""},
		{"JPEG scan empty", emptyScan, ""},
		{"JPEG fake marker in metadata", fakeScan, ""},
		{"JPEG marker fill", withFill, "jpg"},
		{"WebP no frame header", blank, ""},
		{"AVIF missing metadata", noMeta, ""},
		{"AVIF compatible brand", compatible, "avif"},
		{"AVIF minor version is not a brand", minor, ""},
		{"PNG split header", split, "png"},
		{"PNG corrupt compression header", corrupt, ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			p, b, dir, s, client := dyPictureFixture(t)
			client.Transport = dyTestHTTP(func(*http.Request) (*http.Response, error) {
				return dyHTTPBody(200, tc.data), nil
			})
			name, msg := s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{dyPicRoot + "image"})
			if tc.ext == "" && (name != "" || msg == "") || tc.ext != "" && (name != "001."+tc.ext || msg != "") {
				t.Errorf("name=%q message=%q, expected format %q", name, msg, tc.ext)
			}
		})
	}
}

func TestDouyinPictureAnimated(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("VB_BIN required for local animation samples")
	}
	for _, tc := range []struct {
		ext, marker string
	}{
		{"webp", "VP8L"}, {"webp", "ANMF"}, {"avif", "moov"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			p, b, dir, s, client := dyPictureFixture(t)
			p.bin = bin
			sample := filepath.Join(t.TempDir(), "local."+tc.ext)
			args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=2:duration=1", "-threads", "1"}
			if tc.marker == "VP8L" {
				args = append(args, "-frames:v", "1", "-lossless", "1")
			}
			if out, err := dyTool(t.Context(), p, "ffmpeg", append(args, sample)...).CombinedOutput(); err != nil {
				t.Fatalf("cannot generate sample: %v %s", err, out)
			}
			data, err := os.ReadFile(sample)
			if err != nil || !bytes.Contains(data, []byte(tc.marker)) {
				t.Fatalf("missing %s in sample: %v", tc.marker, err)
			}
			client.Transport = dyTestHTTP(func(*http.Request) (*http.Response, error) {
				return dyHTTPBody(200, data), nil
			})
			name, msg := s.saveDouyinPicture(t.Context(), p, b, dir, client, "001", []string{dyPicRoot + "image"})
			if name != "001."+tc.ext || msg != "" {
				t.Errorf("name=%q message=%q, rejected %s", name, msg, tc.marker)
			}
		})
	}
}
