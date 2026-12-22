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

func (h downloadHistory) attach(ctx context.Context, e historyEntry, req request) error {
	if e.Mode == "live" {
		return errors.New("直播分段不提供作品附件。")
	}
	if e.Details.Page == "" {
		return errNoPage
	}
	if e.Mode == "extras" || !validOutputOptions("extras", "", req.Cover || req.Caption, req.Subtitles) || len(req.Subtitles) > 1 || (req.Cover || req.Caption) && len(req.Subtitles) != 0 || req.Caption && (req.Cover || e.Details.Platform != "抖音") {
		return errors.New("请逐项选择要补下的封面、文案或字幕。")
	}
	if state, why := e.fileState(); state != "saved" {
		return errors.New(why)
	}
	kind := "cover"
	if req.Caption {
		kind = "caption"
	} else if !req.Cover {
		kind = req.Subtitles[0]
		if e.Details.Platform == "抖音" {
			return errors.New("抖音暂不支持字幕下载。")
		}
	}
	if missing, err := e.Extras.missing(e.dir(), []string{kind}); err != nil {
		return errors.New("同名附件已变化，已保留原文件。")
	} else if len(missing) == 0 {
		return nil
	}
	// The UI can only select the record and the kind. Neither the target
	// directory nor the basename ever comes from a web message.
	job := task{ID: e.ID, URLs: []string{e.Details.Page}, Selection: []int{e.Details.Index}, CIDs: []int64{e.Details.CID}, attachmentFor: &e}
	stem := strings.TrimSuffix(e.File.Name, filepath.Ext(e.File.Name))
	if e.Mode == "note" {
		stem = "作品"
	}
	record := func(category, name string) error {
		if category != kind {
			return errRecordGone
		}
		file, err := sidecarInfo(e.dir(), kind, name)
		if err != nil {
			return err
		}
		return h.revise(e, func(row *historyEntry) {
			if row.Extras == nil {
				row.Extras = make(sidecarFiles)
			}
			row.Extras[kind] = file
		})
	}
	if msg := fetchAttachments(ctx, h.locations, job, 0, stem, []string{kind}, record); msg != "" {
		return errors.New(msg)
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
		result.History, err = h.list(req.Filter, req.Page)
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
