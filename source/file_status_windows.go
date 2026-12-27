package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

// A drive letter alone is not proof that the original disk is online.
func diskNumber(dir string) (uint32, error) {
	root := filepath.VolumeName(dir)
	if root == "" {
		return 0, os.ErrInvalid
	}
	path, err := windows.UTF16PtrFromString(root + "\\")
	if err != nil {
		return 0, err
	}
	var serial uint32
	err = windows.GetVolumeInformation(path, nil, 0, &serial, nil, nil, nil, 0)
	return serial, err
}

func (e historyEntry) dir() string {
	if e.Directory != "" {
		return e.Directory
	}
	return filepath.Join(e.Root, e.ID)
}

func (e historyEntry) fileState() (string, string) {
	dir := e.dir()
	volume, err := diskNumber(dir)
	if err != nil || e.Volume != 0 && e.Volume != volume {
		return "unverified", "原磁盘离线或盘符已变更。请连接原磁盘后刷新。"
	}
	if storagePath(dir) != nil {
		return "unverified", "无法安全访问保存目录，请检查权限和目录位置。"
	}
	state, reason := e.fileStateIn(dir)
	if state == "missing" {
		if now, err := diskNumber(dir); err != nil || now != volume {
			return "unverified", "保存磁盘不可用，请重新连接后刷新。"
		}
	}
	return state, reason
}

func (e historyEntry) fileStateIn(dir string) (string, string) {
	if e.Mode == "note" {
		for _, f := range e.Pictures {
			got, err := sidecarInfo(dir, "cover", f.Name)
			if os.IsNotExist(err) {
				return "missing", "有图片缺失，请重新核对图文目录。"
			}
			if err != nil || !f.matches(got) {
				return "unverified", "原序图片已变化或暂时无法核对。"
			}
		}
		return "saved", "图片已逐张核对。"
	}
	if e.Mode == "extras" {
		for kind, stored := range e.Extras {
			got, err := sidecarInfo(dir, kind, stored.Name)
			if os.IsNotExist(err) {
				return "missing", "找不到已保存的附件。"
			}
			if err != nil || !stored.matches(got) {
				return "unverified", "附件已变化或暂时无法读取。"
			}
		}
		return "saved", "附件已核对。"
	}
	actual, err := outputInfo(dir, e.File.Name)
	if os.IsNotExist(err) {
		return "missing", "原路径下找不到成品。文件可能已移动、改名或删除。"
	}
	if err != nil {
		return "unverified", "文件暂时不可读或不是普通媒体文件，请检查权限。"
	}
	if !e.File.matches(actual) {
		return "unverified", "文件的大小或修改时间已变化，请重新关联并核对内容。"
	}
	return "saved", "本地文件已核对。"
}

type localMediaReader struct {
	ctx context.Context
	src *os.File
}

func (r localMediaReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(b)
}

var localBuffers = sync.Pool{New: func() any { return new([512 << 10]byte) }}

// 跨盘复制和摘要复用缓冲区。只暴露 Read/Write，避免文件的快速复制路径绕过逐块取消检查。
func copyLocalMedia(ctx context.Context, dst io.Writer, src *os.File) error {
	buf := localBuffers.Get().(*[512 << 10]byte)
	defer localBuffers.Put(buf)
	_, err := io.CopyBuffer(struct{ io.Writer }{dst}, localMediaReader{ctx, src}, buf[:])
	return err
}

// Read through a single file handle. Refuse a changing file, reparse
// point, or a path that no longer names the same file after the read.
func mediaDigest(ctx context.Context, dir string, file savedOutput) (string, error) {
	if !validOutputName(file.Name) {
		return "", errOutputConflict
	}
	return regularDigest(ctx, dir, file)
}

func regularDigest(ctx context.Context, dir string, file savedOutput) (string, error) {
	if !singleFileName(file.Name) || storagePath(dir) != nil {
		return "", errOutputConflict
	}
	before, err := regularFileInfo(dir, file.Name)
	if err != nil || !file.matches(before) {
		return "", errOutputConflict
	}
	path := filepath.Join(dir, file.Name)
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != before.Size || info.ModTime().UnixNano() != before.Modified {
		return "", errOutputConflict
	}
	hash := sha256.New()
	if err := copyLocalMedia(ctx, hash, f); err != nil {
		return "", err
	}
	current, err := os.Lstat(path)
	if err != nil || storageLink(current) || !os.SameFile(info, current) || current.Size() != before.Size || current.ModTime().UnixNano() != before.Modified || storagePath(dir) != nil {
		return "", errOutputConflict
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Hash once while the worker owns the completed file, never when opening
// a page of results. A missing digest only disables automatic relinking.
func (p locations) sealMedia(ctx context.Context, t task, i int, choice formatOption) {
	if len(t.Details) == 0 || t.Mode == "extras" || ctx.Err() != nil {
		return
	}
	files, err := p.readOutputs(t, i)
	if err != nil || len(files) != 1 {
		return
	}
	f := &files[0]
	if f.Staged || (f.Hash != "" && choice.selector == "") {
		return
	}
	path := filepath.Join(p.out(t), f.Name)
	observedAudio := f.Audio
	if (f.Height == 0 || f.Codec == "") && t.Mode == "" {
		sample := sampleMedia(ctx, p, path, mediaDemuxer(path))
		height, codec, _ := sample.tracks()
		if observedAudio == "" {
			observedAudio = sample.audioSummary()
		}
		f.Height, f.Codec = cmp.Or(height, f.Height), cmp.Or(codec, f.Codec)
	}
	if choice.selector != "" {
		f.Stream = choice.trackSpec().Digest
		f.AudioID = audioSelector(choice.selector, t.Mode)
		f.Audio = audioDescription(choice)
	}
	if t.Mode == "audio" || f.Audio == "" && t.details(i).Audio == "" {
		if observedAudio == "" {
			observedAudio = probeAudioSummary(ctx, p, path)
		}
		f.Audio = cmp.Or(observedAudio, f.Audio)
	}
	if f.Hash == "" {
		f.Hash, err = mediaDigest(ctx, p.out(t), *f)
	}
	if err == nil && f.validSpec() {
		_ = saveBoundedJSON(p.receipt(i), files, maxOutputBytes)
	}
}
