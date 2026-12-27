package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
)

func (e historyEntry) restoreVariant(item *itemView) {
	if e.Track == "" || item.Status != "resolved" {
		return
	}
	if e.Mode == "audio" {
		for j, a := range item.AudioTracks {
			if a.standalone().trackSpec().Digest == e.Track {
				item.OriginalAudio = j + 1
				return
			}
		}
		return
	}
	for i, f := range item.Options {
		if f.trackSpec().Digest == e.Track {
			item.OriginalFormat = i + 1
			if f.Video != nil && len(item.AudioTracks) > 0 {
				item.OriginalAudio = 1
			}
			return
		}
		if f.Video == nil {
			continue
		}
		for j, a := range item.AudioTracks {
			if combineAudio(f, a).trackSpec().Digest == e.Track {
				item.OriginalFormat, item.OriginalAudio = i+1, j+1
				return
			}
		}
	}
}

func (e historyEntry) attachmentStem() string {
	if e.Mode == "note" {
		return "作品"
	}
	return strings.TrimSuffix(e.File.Name, filepath.Ext(e.File.Name))
}

func attachmentSuffix(kind, name string) string {
	switch {
	case kind == "cover":
		return ".cover" + filepath.Ext(name)
	case kind == "caption":
		return ".txt"
	case isDanmaku(kind):
		return ".danmaku." + strings.TrimPrefix(kind, "danmaku-")
	default:
		return "." + kind + ".srt"
	}
}

// A relink changes the main file only. An old receipt can still serve as
// a local source but cannot stand in for a companion of the new filename.
func (e historyEntry) attachmentCurrent(kind, name string) bool {
	return e.Directory == "" || e.Mode == "extras" || e.Mode == "note" ||
		strings.EqualFold(name, e.attachmentStem()+attachmentSuffix(kind, name))
}

func (h downloadHistory) attach(ctx context.Context, e historyEntry, req request) error {
	if e.Mode == "live" {
		return errors.New("直播分段不提供作品附件。")
	}
	if e.Details.Page == "" {
		return errNoPage
	}
	if len(req.Danmaku) > 0 && (len(req.Danmaku) != 1 || !req.MediaOptions.valid("extras") || biliTarget(e.Details.Page) == "" || req.Cover || req.Caption || len(req.Subtitles) > 0) {
		return errors.New("请为哔哩哔哩点播作品选择一种弹幕格式。")
	}
	if e.Mode == "extras" || !validOutputOptions("extras", "", req.Cover || req.Caption || len(req.Danmaku) > 0, req.Subtitles) || len(req.Subtitles) > 1 || (req.Cover || req.Caption) && len(req.Subtitles) != 0 || req.Caption && (req.Cover || e.Details.Platform != "抖音") {
		return errors.New("请逐项选择要补下的封面、文案、字幕或弹幕。")
	}
	if state, why := e.fileState(); state != "saved" {
		return errors.New(why)
	}
	kind := "cover"
	if len(req.Danmaku) == 1 {
		kind = "danmaku-" + req.Danmaku[0]
	} else if req.Caption {
		kind = "caption"
	} else if !req.Cover {
		kind = req.Subtitles[0]
		if e.Details.Platform == "抖音" {
			return errors.New("抖音暂不支持字幕下载。")
		}
	}
	// The UI can only select the record and the kind. Neither the target
	// directory nor the basename ever comes from a web message.
	job := task{ID: e.ID, URLs: []string{e.Details.Page}, Selection: []int{e.Details.Index}, CIDs: []int64{e.Details.CID}, attachmentFor: &e}
	stem := e.attachmentStem()
	recorded := false
	record := func(category, name string) error {
		if category != kind || !strings.EqualFold(name, stem+attachmentSuffix(kind, name)) {
			return errRecordGone
		}
		file, err := sidecarInfo(e.dir(), kind, name)
		if err != nil {
			return err
		}
		err = h.revise(e, func(row *historyEntry) {
			if row.Extras == nil {
				row.Extras = make(sidecarFiles)
			}
			row.Extras[kind] = file
		})
		recorded = err == nil
		return err
	}
	if old, ok := e.Extras[kind]; ok {
		current := e.attachmentCurrent(kind, old.Name)
		missing, err := e.Extras.missing(e.dir(), []string{kind})
		if current && err != nil {
			return errors.New("同名附件已变化，已保留原文件。")
		}
		if err == nil && len(missing) == 0 {
			if current {
				return nil
			}
			// Only reuse the original, unchanged sidecar in its original
			// batch directory, and only after an explicit attachment request.
			suffix := attachmentSuffix(kind, old.Name)
			if strings.EqualFold(e.dir(), filepath.Join(e.Root, e.ID)) && old.Size <= attachmentImageLimit &&
				strings.HasSuffix(strings.ToLower(old.Name), strings.ToLower(suffix)) {
				data, readErr := readStateBytes(filepath.Join(e.dir(), old.Name), attachmentImageLimit, nil)
				after, statErr := sidecarInfo(e.dir(), kind, old.Name)
				if readErr != nil || statErr != nil || !old.matches(after) || int64(len(data)) != old.Size {
					return errors.New("无法核对原附件，已保留原文件。")
				}
				if msg := saveAttachmentIn(ctx, h.locations, job, e.dir(), stem+suffix, data); msg != "" {
					return errors.New(msg)
				}
				return record(kind, stem+suffix)
			}
		}
	}
	if msg := fetchExportAssets(ctx, h.locations, job, 0, stem, []string{kind}, record); msg != "" {
		return errors.New(msg)
	}
	if !recorded {
		return errors.New("未能确认新附件已保存，请核对后重试。")
	}
	return nil
}

func isHistoryAction(action string) bool {
	switch action {
	case "historyList", "historyForget", "historyPlay", "historyLocate", "historyCopy", "historyAttach", "historyRelink":
		return true
	}
	return false
}

func (h downloadHistory) perform(ctx context.Context, req request) view {
	result := view{Status: "historyResult", Reply: req.Action, Ticket: req.Ticket, Record: req.Record}
	var err error
	switch req.Action {
	case "historyList":
		result.History, err = h.listContext(ctx, req.Filter, req.Page)
	case "historyForget":
		err = h.forget(req)
	case "historyRelink":
		err = h.relink(ctx, req.Record, req.PickedFile)
	default:
		var e historyEntry
		e, err = h.find(req.Record)
		if err != nil {
			break
		}
		switch req.Action {
		case "historyCopy":
			if e.Details.Page == "" {
				err = errNoPage
			} else {
				result.NativeValue = e.Details.Page
			}
		case "historyPlay", "historyLocate":
			if e.Mode == "note" && req.Action == "historyPlay" {
				err = errors.New("图文请打开所在文件夹查看。")
				break
			}
			if state, why := e.fileState(); state != "saved" {
				err = errors.New(why)
				break
			}
			if req.Action == "historyPlay" && e.Mode != "extras" && e.File.Hash != "" {
				sum, verifyErr := mediaDigest(ctx, e.dir(), e.File)
				if verifyErr != nil || sum != e.File.Hash {
					err = errors.New("媒体内容已变化或暂时无法核验。请检查原文件，或重新关联后播放。")
					break
				}
			}
			if e.Mode == "extras" {
				if req.Action == "historyPlay" {
					err = errors.New("此记录仅有附件，没有可播放的视频或音频。")
					break
				}
				for _, f := range e.Extras {
					result.NativeValue = filepath.Join(e.dir(), f.Name)
					break
				}
			} else {
				result.NativeValue = filepath.Join(e.dir(), e.File.Name)
			}
		case "historyAttach":
			err = h.attach(ctx, e, req)
		default:
			err = errRecordGone
		}
	}
	if err != nil {
		result.Message = err.Error()
		// Do not expose raw filesystem errors (which may include paths)
		// or the way a per-user profile is laid out.
		if errors.Unwrap(err) != nil || len(result.Message) > 512 {
			result.Message = "历史记录操作失败，请检查文件位置和数据目录。"
		}
	}
	return result
}

type historyActions struct {
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	reads, writes chan request
	done          chan view
}

// Slow media reads run away from the engine's command loop. Serializing
// edits keeps a second attachment/relink from overtaking the first.
func newHistoryActions(parent context.Context, h downloadHistory) *historyActions {
	ctx, cancel := context.WithCancel(parent)
	a := &historyActions{cancel: cancel, reads: make(chan request, 1), writes: make(chan request, 8), done: make(chan view, 4)}
	for _, requests := range []chan request{a.reads, a.writes} {
		a.wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case req := <-requests:
					if ctx.Err() != nil {
						return
					}
					result := h.perform(ctx, req)
					select {
					case a.done <- result:
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	return a
}
func (a *historyActions) submit(req request, send func(view)) {
	if req.Action == "historyList" {
		select {
		case <-a.reads:
		default:
		}
		a.reads <- req
		return
	}
	select {
	case a.writes <- req:
	default:
		send(view{Status: "historyResult", Reply: req.Action, Record: req.Record, Ticket: req.Ticket, Message: "请等待正在处理的历史记录操作完成。"})
	}
}
func (a *historyActions) close() { a.cancel(); a.wg.Wait() }
