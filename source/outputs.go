package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 每项有独立的文件清单，和下载器的 .ids 同存同清理。这里只记录批次目录中的
// 文件名和本地属性。不保存完整路径、临时播放地址或下载器提供的其他元数据。
type savedOutput struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Height   int    `json:"height,omitempty"`
	Codec    string `json:"codec,omitempty"`
}

// 画质和编码来自写入回执时的本机核验。查重时只需再比对文件属性。
func (f savedOutput) matches(actual savedOutput) bool {
	return f.Name == actual.Name && f.Size == actual.Size && f.Modified == actual.Modified
}

func (f savedOutput) validSpec() bool {
	return f.Height >= 0 && f.Height < 100000 && codecLabel(f.Codec) == f.Codec
}

const outputMissing = "未能核对本项成品。请检查保存位置后重试。"
const outputConflict = "同名文件已变化、为空或无法核对来源。请先移走或改名，再重试。"

var errOutputConflict = errors.New(outputConflict)

func savedMedia(ext string) bool {
	return videoFile(ext) || ext == ".ts" || ext == ".m4a" || ext == ".mp3"
}

// 下载器的“不覆盖”也会报告被跳过的原有同名文件。启动前只扫描一次目录，
// 已存在而又没有本项清单的文件不能被认作这一轮刚写入的成品。
func (p locations) existingMedia(t task) (map[string]bool, error) {
	entries, err := os.ReadDir(p.out(t))
	if err != nil {
		return nil, err
	}
	files := make(map[string]bool)
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if savedMedia(filepath.Ext(name)) {
			files[name] = true
		}
	}
	return files, nil
}

func (p locations) receipt(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.files.json", i+1))
}

// 仅允许普通、非空的单层媒体文件。磁盘记录与工具输出都要走同一校验。
func validOutputName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\:\x00") &&
		savedMedia(strings.ToLower(filepath.Ext(name)))
}

func outputInfo(dir, name string) (savedOutput, error) {
	if !validOutputName(name) {
		return savedOutput{}, errors.New(outputMissing)
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return savedOutput{}, err
	}
	if !info.Mode().IsRegular() || storageLink(info) || info.Size() == 0 {
		return savedOutput{}, errOutputConflict
	}
	return savedOutput{Name: name, Size: info.Size(), Modified: info.ModTime().UnixNano()}, nil
}

func (p locations) readOutputs(t task, i int) ([]savedOutput, error) {
	path := p.receipt(i)
	if err := stateFile(path); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []savedOutput
	if json.Unmarshal(raw, &out) != nil || len(out) == 0 || len(out) > maxExpandedLinks ||
		(len(t.Selection) != 0 && len(out) != 1) {
		return nil, errors.New(outputMissing)
	}
	for _, file := range out {
		if !file.validSpec() {
			return nil, errors.New(outputMissing)
		}
	}
	return out, nil
}

// 只接收下载器最终移动后的实际文件路径。旧版整批输入可能对应多个文件。
func (p locations) recordOutput(t task, i int, path string) error {
	return p.recordMedia(t, i, path, 0, "")
}

func (p locations) recordMedia(t task, i int, path string, height int, codec string) error {
	dir := p.out(t)
	if i < 0 || i >= len(t.URLs) || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Dir(path), dir) ||
		p.ownedParts(t.ID) != nil || p.prepareRoot(dir) != nil {
		return errors.New(outputMissing)
	}
	file, err := outputInfo(dir, filepath.Base(path))
	if err != nil {
		return err
	}
	file.Height, file.Codec = height, codecLabel(codec)
	files, err := p.readOutputs(t, i)
	if err != nil {
		return err
	}
	for _, old := range files {
		if strings.EqualFold(old.Name, file.Name) {
			if !old.matches(file) {
				return errOutputConflict
			}
			return nil
		}
	}
	if t.existing[strings.ToLower(file.Name)] {
		return errOutputConflict
	}
	if len(files) >= maxExpandedLinks || (len(t.Selection) != 0 && len(files) != 0) {
		return errors.New(outputMissing)
	}
	return saveJSON(p.receipt(i), append(files, file))
}

// 显式勾选的一项只对应一个文件。最终移动回执可能比 .ids 先落盘；
// 此时已有独立的成品证据。旧版整表输入可能一对多，仍需核对归档数量。
func matchesArchive(t task, files, entries int) bool {
	return files == entries || (len(t.Selection) > 0 && files == 1 && entries == 0)
}

// 文件名、长度、修改时间必须逐项一致。目录中的其他文件不能补足本项。
func (p locations) verifiedCount(t task, i int) int {
	archive := p.archive(i)
	if stateFile(archive) != nil {
		return 0
	}
	files, err := p.readOutputs(t, i)
	if err != nil || len(files) == 0 || !matchesArchive(t, len(files), archiveCount(archive)) {
		return 0
	}
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		key := strings.ToLower(file.Name)
		actual, err := outputInfo(p.out(t), file.Name)
		if err != nil || !file.matches(actual) || seen[key] {
			return 0
		}
		seen[key] = true
	}
	return len(files)
}

// 过期归档会令下载器直接跳过链接。只隔离归属已核验的本项索引，不动成品、
// 分片或其他项目。缺失成品可以重新传输，同名内容被改动时先提示用户处理。
func (p locations) prepareOutput(t task, i int) error {
	if p.ownedParts(t.ID) != nil {
		return errors.New(outputMissing)
	}
	archive := p.archive(i)
	if err := stateFile(archive); err != nil {
		return err
	}
	files, err := p.readOutputs(t, i)
	if err != nil {
		return err
	}
	count := archiveCount(archive)
	if count == 0 && len(files) == 0 {
		return nil
	}
	valid := matchesArchive(t, len(files), count)
	for _, file := range files {
		got, err := outputInfo(p.out(t), file.Name)
		if os.IsNotExist(err) {
			valid = false
			continue
		}
		if err != nil || !file.matches(got) {
			return errOutputConflict
		}
	}
	if valid {
		return nil
	}
	for _, path := range []string{archive, p.receipt(i)} {
		if err := stateFile(path); err != nil {
			return err
		}
		backup := fmt.Sprintf("%s.stale-%d", path, time.Now().UnixNano())
		if _, err := os.Lstat(backup); !os.IsNotExist(err) {
			return errors.New(outputMissing)
		}
		if err := os.Rename(path, backup); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// 早期桌面任务只有完成标记和归档。多项任务还须匹配原始序号，单项任务沿用原目录。
// 只用于恢复旧进度，不伪造回执，也不把旧文件纳入跨批次查重。
func (p locations) legacyCounts(t task) []int {
	counts := make([]int, len(t.URLs))
	dir := p.out(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return counts
	}
	for _, entry := range entries {
		i := 0
		if len(t.URLs) > 1 {
			prefix, _, found := strings.Cut(entry.Name(), " - ")
			link, err := strconv.Atoi(prefix)
			if !found || err != nil || link < 1 || link > len(t.URLs) || fmt.Sprintf("%02d", link) != prefix {
				continue
			}
			i = link - 1
		}
		if !t.Finished[i] {
			continue
		}
		if _, err := outputInfo(dir, entry.Name()); err == nil {
			counts[i]++
		}
	}
	return counts
}

// 恢复前与结算前都复核一次。成品丢失时必须同步撤销完成标记，才能真正补下。
func (p locations) verifyFinished(t *task) (count int, changed bool) {
	if !slices.Contains(t.Finished, true) {
		return 0, false
	}
	ready := p.ownedParts(t.ID) == nil && p.prepareRoot(p.out(*t)) == nil
	var legacy []int
	for i, done := range t.Finished {
		if !done {
			continue
		}
		n := 0
		if ready {
			n = p.completeCount(*t, i)
			if n == 0 && t.Legacy && stateFile(p.archive(i)) == nil {
				if _, err := os.Lstat(p.receipt(i)); os.IsNotExist(err) {
					if legacy == nil {
						legacy = p.legacyCounts(*t)
					}
					if a := archiveCount(p.archive(i)); a == legacy[i] && (len(t.Selection) == 0 || a == 1) {
						n = a
					}
				}
			}
		}
		if n == 0 {
			t.Finished[i] = false
			t.setFailure(i, outputMissing)
			changed = true
		}
		count += n
	}
	return count, changed
}
