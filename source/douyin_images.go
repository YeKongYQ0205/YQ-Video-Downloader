package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Every downloadable picture needs at least a key and a valid address.
// Bound allocations from corrupted tasks by the minimum possible wire size.
const dyMaxImages = (maxGalleryFrame - 256) / len(`{"key":"x","urls":["https://a.byteimg.com/x"]},`)

type douyinImage struct {
	Key  string
	URLs []string
}

func dyImagePlan(r douyinResult, download bool) (douyinPlan, string) {
	if r.ImageCount < 1 || r.ImageCount > dyMaxImages || r.ImageCount != len(r.Images) || len(r.Tracks) != 0 {
		return douyinPlan{}, dyMissing
	}
	digest := sha256.New()
	images := make([]douyinImage, len(r.Images))
	for i, x := range r.Images {
		if x.Key == "" || len(x.Key) > 1024 || strings.ContainsAny(x.Key, "?#\x00\n\r") {
			return douyinPlan{}, dyMissing
		}
		fmt.Fprintf(digest, "%d:%s", len(x.Key), x.Key)
		images[i].Key = x.Key
		if !download {
			continue
		}
		for _, raw := range x.URLs {
			if dyTrustedURL(raw, "douyinpic.com", "douyinpic.cn", "byteimg.com") {
				images[i].URLs = append(images[i].URLs, raw)
				if len(images[i].URLs) == 3 {
					break
				}
			}
		}
		if len(images[i].URLs) == 0 {
			return douyinPlan{}, dyMissing
		}
	}
	row := itemView{Status: "resolved", Source: "抖音", Format: "图文", Title: cmp.Or(cleanTitle(r.Title), "抖音图文 "+r.ID),
		Author: cleanTitle(r.Author), Published: r.Published.date(), HasCaption: strings.TrimSpace(r.Caption) != "",
		ImageCount: r.ImageCount, albumDigest: fmt.Sprintf("%x", digest.Sum(nil)), direct: true}
	cover := dyWorkCover(&row, r.Cover)
	return douyinPlan{id: r.ID, item: row, images: images, caption: r.Caption, cover: cover}, ""
}

func (t task) album(i int) bool {
	return t.images(t.Mode) && t.details(i).ImageCount > 0
}

func (p locations) itemDir(t task, i int) string {
	if !t.album(i) {
		return p.out(t)
	}
	_, id := douyinTarget(t.URLs[i])
	stem := "抖音图文 - " + t.details(i).Title
	if t.Naming != "" {
		stem = t.stem(i, 0, "")
	} else if len(t.URLs) > 1 {
		stem = fmt.Sprintf("%02d - %s", i+1, t.details(i).Title)
	}
	name := []rune(strings.Map(filenameRune, stem))
	return filepath.Join(p.out(t), strings.TrimSpace(string(name[:min(60, len(name))]))+" ["+id+"]")
}

// Only numbered regular files in the work's own directory count. Empty
// receipt slots identify missing images and never shift later numbers.
func validPicture(f savedOutput, index int) bool {
	ext := filepath.Ext(f.Name)
	return f.Name == fmt.Sprintf("%03d", index)+ext && validSidecar("cover", f.Name) && f.Size > 0 && f.Size <= dyMaxBytes
}

// A numbered receipt has one slot per picture, including any missing ones.
// Keep the old budget for existing tasks. For larger albums allow space for
// the actual slots without reading an arbitrarily large file into memory.
func readPictureReceipt(path string, count int) ([]savedOutput, error) {
	limit := max(128<<10, count*128)
	raw, err := readAssetReceipt(path, int64(limit))
	if os.IsNotExist(err) {
		return make([]savedOutput, count), nil
	}
	if err != nil {
		return nil, err
	}
	files, err := decodeStateList[savedOutput](raw, count)
	if err != nil || len(files) != count {
		return nil, errAssetReceipt
	}
	return files, nil
}

func (p locations) albumFiles(t task, i int) ([]savedOutput, []int, error) {
	d := t.details(i)
	if d.ImageCount < 1 || d.ImageCount > dyMaxImages || p.ownedParts(t.ID) != nil {
		return nil, nil, errOutputConflict
	}
	dir := p.itemDir(t, i)
	if err := storagePath(dir); err != nil {
		return nil, nil, err
	}
	files, err := readPictureReceipt(p.receipt(i), d.ImageCount)
	if err != nil {
		return nil, nil, err
	}
	var missing []int
	for k, f := range files {
		if f != (savedOutput{}) {
			if !validPicture(f, k+1) {
				return nil, nil, errAssetReceipt
			}
			actual, err := sidecarInfo(dir, "cover", f.Name)
			if err == nil {
				if !f.matches(actual) {
					return nil, nil, errOutputConflict
				}
				continue
			}
			if !os.IsNotExist(err) {
				return nil, nil, err
			}
			files[k] = savedOutput{}
		}
		missing = append(missing, k+1)
	}
	return files, missing, nil
}

func (p locations) albumState(t task, i int, row *itemView) {
	if !t.album(i) {
		return
	}
	row.Title, row.Format, row.ImageCount = t.details(i).Title, "图文", t.details(i).ImageCount
	if _, missing, err := p.albumFiles(t, i); err == nil {
		row.ImageDone = row.ImageCount - len(missing)
		if row.Status == "failed" {
			row.Missing = missing
		}
	}
}

// A per-image result goes through one owner, so even out-of-order network
// completions cannot race over the receipt, UI counts or the retry set.
type imageResult struct {
	offline bool
	number  int
	file    savedOutput
	message string
}

func (s attachmentSource) savePicture(ctx context.Context, p locations, t task, dir string, client *http.Client, number int, photo douyinImage) imageResult {
	r := imageResult{number: number}
	picture, w := watchConnection(ctx)
	name, msg := s.saveDouyinPicture(picture, p, t, dir, client, fmt.Sprintf("%03d", number), photo.URLs)
	if msg != "" {
		r.offline = w.lost() && msg != attachmentWriteFailure
		r.message = msg
		return r
	}
	info, err := sidecarInfo(dir, "cover", name)
	if err != nil || !validPicture(info, number) {
		r.message = outputMissing
		return r
	}
	r.file = info
	return r
}

func downloadAlbum(ctx context.Context, p locations, t task, i int, v *view, report func(view)) error {
	fail := func(message string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		v.Message = message
		return errors.New(message)
	}
	kind, id := douyinTarget(t.URLs[i])
	d := t.details(i)
	if kind != "note" || d.Page != t.URLs[i] || !t.album(i) || p.ownedParts(t.ID) != nil {
		return fail(dyChanged)
	}
	v.Title, v.Format, v.Total, v.ImageCount, v.Missing = d.Title, "图文", 1, d.ImageCount, nil
	files, missing, err := p.albumFiles(t, i)
	if err != nil {
		return fail(outputConflict)
	}
	v.ImageDone = d.ImageCount - len(missing)
	if len(missing) == 0 {
		return nil
	}
	plan, msg := dyResolveWork(ctx, "note", id, "best", "", true, "", "")
	if msg != "" {
		noteConnection(ctx, plan.issue)
		if plan.temporary {
			v.Message = msg
			return errTemporaryDownload
		}
		return fail(msg)
	}
	if plan.item.ImageCount != d.ImageCount || plan.item.albumDigest != d.AlbumDigest {
		return fail("图文数量或顺序已变化，已保留原图，请重新检索。")
	}
	dir := p.itemDir(t, i)
	if p.checkDestination(t) != nil || storagePath(dir) != nil || os.MkdirAll(dir, 0755) != nil || storagePath(dir) != nil {
		return fail("无法创建图文目录，请检查保存位置。")
	}
	v.Status, v.Thumbnail, v.Message = "downloading", plan.item.Thumbnail, ""
	v.Bytes, v.Size, v.Speed, v.ETA = 0, 0, 0, 0
	report(*v)
	clientSource := attachmentSource{site: "douyin", page: webURL(t.URLs[i])}
	client := clientSource.clientFor(ctx)
	defer client.CloseIdleConnections()
	jobs := make(chan int, len(missing))
	for _, n := range missing {
		if v.picture == 0 || v.picture == n {
			jobs <- n
		}
	}
	close(jobs)
	results := make(chan imageResult, 3)
	var wg sync.WaitGroup
	for k := 0; k < min(3, len(missing)); k++ {
		wg.Go(func() {
			for n := range jobs {
				if ctx.Err() != nil {
					return
				}
				results <- clientSource.savePicture(ctx, p, t, dir, client, n, plan.images[n-1])
			}
		})
	}
	go func() { wg.Wait(); close(results) }()
	first := ""
	onlyNetwork := true
	for r := range results {
		if r.message != "" {
			onlyNetwork = onlyNetwork && r.offline
			first = cmp.Or(first, r.message)
			continue
		}
		if r.file.Name == "" {
			continue
		}
		files[r.number-1] = r.file
		if p.ownedParts(t.ID) != nil || stateFile(p.receipt(i)) != nil || saveJSON(p.receipt(i), files) != nil {
			onlyNetwork = false
			first = "图片已保存，但未能写入进度。"
			continue
		}
		v.Bytes += r.file.Size
		v.ImageDone++
		report(*v)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, missing, err = p.albumFiles(t, i)
	if err != nil {
		return fail(outputConflict)
	}
	v.Missing = slices.Clone(missing)
	v.ImageDone = d.ImageCount - len(missing)
	if len(missing) > 0 {
		if first != "" && onlyNetwork {
			noteConnection(ctx, issueNetwork)
		}
		return fail(fmt.Sprintf("已保存 %d/%d 张，缺少 %d 张。%s", v.ImageDone, d.ImageCount, len(missing), first))
	}
	return nil
}
