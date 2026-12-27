package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// 大小来自本机检索结果，不能由界面直接给出。旧任务可以没有估算值。
type sizeEstimate struct {
	Bytes     int64 `json:"bytes,omitempty"`
	Estimated bool  `json:"estimated,omitempty"`
	Merge     bool  `json:"merge,omitempty"`
}

func estimateItem(item itemView, choice int) sizeEstimate {
	if choice == 0 {
		choice = item.Preferred
	}
	if choice > 0 && choice <= len(item.Options) {
		f := item.Options[choice-1]
		return sizeEstimate{f.Size, f.Estimated, strings.Contains(f.selector, "+") || f.split}
	}
	// 未解析的目标可能需要合并，按可能同时存在源轨道和成品估算。
	return sizeEstimate{item.Size, item.Estimated, !item.direct}
}

type volumeSpace struct {
	id   string
	free uint64
}

// 查询当前用户可用的空间。默认目录和临时目录在首次使用前可以不存在，
// 此时只向上寻找已存在的父目录。离线的自选目录不能退回其父目录。
func spaceAt(path string, allowParent bool) (volumeSpace, error) {
	if err := storagePath(path); err != nil {
		return volumeSpace{}, err
	}
	for {
		info, err := os.Stat(path)
		if os.IsNotExist(err) && allowParent && path != filepath.Dir(path) {
			path = filepath.Dir(path)
			continue
		}
		if err != nil {
			return volumeSpace{}, err
		}
		if !info.IsDir() {
			return volumeSpace{}, errors.New("not a directory")
		}
		break
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return volumeSpace{}, err
	}
	dir, err := windows.UTF16PtrFromString(strings.TrimRight(real, `\/`) + `\`)
	if err != nil {
		return volumeSpace{}, err
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(dir, &free, nil, nil); err != nil {
		return volumeSpace{}, err
	}
	// 优先比较卷 GUID，能正确处理同一卷的多个挂载路径。网络共享无 GUID 时按卷名比较。
	id := filepath.VolumeName(real)
	if networkFolder(real) {
		h, err := folderHandle(real)
		if err != nil {
			return volumeSpace{}, err
		}
		defer windows.CloseHandle(h)
		canonical, err := resolvedFolder(real, h)
		if err != nil || !strings.HasPrefix(canonical, "\\\\") {
			return volumeSpace{}, errDestinationUncertain
		}
		return volumeSpace{strings.ToLower(filepath.VolumeName(canonical)), free}, nil
	}
	mount := make([]uint16, 32768)
	if windows.GetVolumePathName(dir, &mount[0], uint32(len(mount))) == nil {
		var name [64]uint16
		if windows.GetVolumeNameForVolumeMountPoint(&mount[0], &name[0], uint32(len(name))) == nil {
			id = windows.UTF16ToString(name[:])
		}
	}
	if id == "" {
		return volumeSpace{}, errors.New("unknown volume")
	}
	return volumeSpace{strings.ToLower(id), free}, nil
}

type spacePlan struct {
	outputVolume, tempVolume string
	fileWarning              string
	OutputNeed               uint64 `json:"outputNeed"`
	OutputFree               uint64 `json:"outputFree"`
	OutputUnavailable        bool   `json:"outputUnavailable,omitempty"`
	TempNeed                 uint64 `json:"tempNeed"`
	TempFree                 uint64 `json:"tempFree"`
	TempFolder               string `json:"tempFolder"`
	SharedNeed               uint64 `json:"sharedNeed"`
	Same                     bool   `json:"same"`
	Estimated                bool   `json:"estimated"`
	Unknown                  int    `json:"unknown"`
	Block                    string `json:"block,omitempty"`
}

// 总数可能有上千项。异常大的来源数据只会使预算饱和，不能溢出成一个很小的正数。
func addBytes(a, b uint64) uint64 {
	if a+b < a {
		return ^uint64(0)
	}
	return a + b
}

func peakBytes(items []uint64, n int) uint64 {
	slices.Sort(items)
	var total uint64
	for _, v := range items[max(0, len(items)-n):] {
		total = addBytes(total, v)
	}
	return total
}

func (p locations) measureSpace(t task, probe func(string, bool) (volumeSpace, error)) spacePlan {
	return p.spaceBudget(t, probe, nil)
}

// 仅在恢复已验证过归属的批次时估算可复用分片。换线可能留下同一文件的多个断点，
// 每项至多抵扣最大的一个 .part，不累计不同线路，异盘成品预算始终按完整文件计算。
func (p locations) resumeSpace(t task, probe func(string, bool) (volumeSpace, error)) spacePlan {
	return p.resumeBudget(t, probe, 0)
}

// 单项继续时只读取自己的回执，其他活动项可能正在交付或替换回执。
func (p locations) resumeBudget(t task, probe func(string, bool) (volumeSpace, error), link int) spacePlan {
	if len(t.Estimates) == 0 || p.ownedParts(t.ID) != nil {
		return p.measureSpace(t, probe)
	}
	// Use private, bound journals for a provisional space reservation only.
	// The full digest check remains mandatory before any move or receipt.
	// Index the fixed journal names during the existing walk. Avoid probing
	// thousands of missing per-item files when reopening a large queue.
	records := make(map[string]bool)
	credit := scanPartials(p.parts(), len(t.URLs), records)
	t.Estimates = slices.Clone(t.Estimates)
	t.Finished = slices.Clone(t.Finished)
	for i := range t.Estimates {
		if link != 0 && i+1 != link || !t.unfinished(i) {
			continue
		}
		item := t.forItem(i)
		// 封装、复制已经进入最后移交时，旧的原片回执仍可能存在。
		// 优先按移交记录抵扣已复制的字节，不能再按原片重算一轮。
		if t.Destination != "" && records[p.pending(i)] {
			s, err := p.readPendingSave(item, i)
			if err != nil {
				continue
			}
			if left, ok := p.pendingBytes(item, i, s); ok {
				var need sizeEstimate
				if !s.ExtraAudio {
					need = p.afterPrimary(item, i, s.File)
				}
				need.Bytes += min(left, math.MaxInt64-need.Bytes)
				t.Finished[i] = need.Bytes == 0
				t.Estimates[i], credit[i] = need, uint64(left)
			}
			continue
		}
		if item.Mode != "extras" && records[p.receipt(i)] {
			if item.album(i) {
				if item.wantsExtras() && p.verifiedCount(item, i) == 1 {
					t.Estimates[i] = sizeEstimate{}
				}
				continue
			}
			if files := p.verifiedMedia(item, i); len(files) == 1 {
				delete(credit, i)
				if len(item.Selection) > 0 {
					need := p.afterPrimary(item, i, files[0])
					t.Estimates[i] = need
					t.Finished[i] = need.Bytes == 0 && !item.wantsExtras() && !item.ExtraAudio
				}
				continue
			}
		}
		if i < len(item.Direct) && item.Direct[i] {
			if n := p.readyDirectBytes(item, i, records); n > 0 {
				credit[i] = n
				t.Estimates[i].Merge = item.processVideo(i)
			}
		}
	}
	return p.spaceBudget(t, probe, credit)
}

// 已有原片不必再下载，仍要为尚未封装的成品和未导出的音频各留一份。
func (p locations) afterPrimary(t task, i int, f savedOutput) sizeEstimate {
	var audio, left int64
	if t.ExtraAudio && i < len(t.AudioBytes) {
		audio = t.AudioBytes[i]
	}
	if t.processVideo(i) && (f.Staged || !f.Processed) {
		left = max(f.Size, t.Estimates[i].Bytes-audio)
	}
	if audio > 0 {
		if a, err := p.readExtraAudio(t, i); err != nil || a.Name == "" && !a.Unavailable {
			left += min(audio, math.MaxInt64-left)
		}
	}
	return sizeEstimate{Bytes: left, Estimated: left > 0}
}

func (p locations) pendingBytes(t task, i int, s pendingSave) (int64, bool) {
	src, err := p.pendingSource(t, i, s.Source)
	if err != nil {
		return 0, false
	}
	f := s.File
	if dst, err := outputInfo(p.out(t), f.Name); err == nil && dst.Size == f.Size {
		return 0, true
	}
	tmp, err := regularFileInfo(filepath.Dir(src), filepath.Base(src))
	if err != nil || tmp.Size != f.Size || tmp.Modified != f.Modified {
		return 0, false
	}
	left := f.Size
	if part, n, _ := p.reopenCopy(t, s, false); part != nil {
		part.Close()
		left -= n
	}
	return left, true
}

// transfer.part 改名后不再被分片扫描统计。只对本项已写满、带来源证明的
// 暂存成品抵扣临时空间。正式移交前仍由 directPrefix 核验完整内容。
func (p locations) readyDirectBytes(t task, i int, records map[string]bool) uint64 {
	part, proof := p.directParts(t, i)
	name := t.directName(i)
	if name == "" || !records[proof] || storagePath(filepath.Dir(proof)) != nil {
		return 0
	}
	if _, err := os.Lstat(part); !os.IsNotExist(err) {
		return 0
	}
	raw, err := readStateBytes(proof, 4096, nil)
	var saved directProof
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Source != t.newDirectProof(i).Source ||
		saved.Written != t.Estimates[i].Bytes || !validTrackDigest(saved.Digest) || saved.Validator != "" && !validTrackDigest(saved.Validator) {
		return 0
	}
	dir := filepath.Dir(proof)
	file, err := outputInfo(dir, name)
	if err != nil || file.Size != saved.Written || checkTransferFile(filepath.Join(dir, name)) != nil {
		return 0
	}
	return uint64(file.Size)
}

// 新取得的媒体信息只检查当前项，备用线路不能抵扣另一条线路留下的分片。
func (p locations) transferBlock(t task, i int, dir string, e sizeEstimate) string {
	if e.Bytes <= 0 {
		return ""
	}
	if i < len(t.Estimates) && (t.processVideo(i) || t.customAudio() || t.ExtraAudio) {
		e.Bytes = max(e.Bytes, t.Estimates[i].Bytes)
		e.Merge = true
	}
	current := task{MediaOptions: t.MediaOptions, Mode: t.Mode, Cover: t.Cover, Subtitles: t.Subtitles, Root: t.Root, URLs: []string{t.URLs[i]}, Finished: []bool{false}, Estimates: []sizeEstimate{e}, Naming: t.Naming}
	return p.spaceBudget(current, readSpace, partialCredits(dir, 1)).Block
}

func partialCredits(parts string, count int) map[int]uint64 {
	return scanPartials(parts, count, nil)
}
func scanPartials(parts string, count int, records map[string]bool) map[int]uint64 {
	credit := map[int]uint64{}
	err := filepath.WalkDir(parts, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !strings.HasSuffix(strings.ToLower(d.Name()), ".part") {
			if records != nil && (d.Name() == "transfer.json" || filepath.Dir(path) == parts && strings.HasSuffix(d.Name(), ".json")) {
				records[path] = true
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if storageLink(info) {
			return errors.New("redirected partial")
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 {
			return nil
		}
		i := 0
		if count > 1 {
			rel, err := filepath.Rel(parts, path)
			if err != nil {
				return err
			}
			first, _, ok := strings.Cut(rel, string(filepath.Separator))
			n, err := strconv.Atoi(first)
			if !ok || err != nil || n < 1 || n > count {
				return nil
			}
			i = n - 1
		}
		credit[i] = max(credit[i], uint64(info.Size()))
		return nil
	})
	if err != nil {
		clear(credit)
	}
	return credit
}

// 成品需要本批次总量，临时盘按并发上限取可能同时工作的最大几项。
// 同卷时把移动到成品目录的文件只计一次，另算合并时尚未释放的源轨道。
func (p locations) spaceBudget(t task, probe func(string, bool) (volumeSpace, error), credit map[int]uint64) spacePlan {
	s := spacePlan{TempFolder: p.parts()}
	var retained uint64
	var temporary, extra []uint64
	for i, u := range t.URLs {
		if !t.unfinished(i) || i < len(t.Paused) && t.Paused[i] {
			continue
		}
		if i >= len(t.Estimates) || t.Estimates[i].Bytes <= 0 {
			s.Unknown++
			continue
		}
		e := t.Estimates[i]
		size := uint64(e.Bytes)
		remaining := size - min(credit[i], size)
		s.OutputNeed = addBytes(s.OutputNeed, size)
		s.SharedNeed = addBytes(s.SharedNeed, remaining)
		s.Estimated = s.Estimated || e.Estimated
		// 抖音分轨会保留到批次结束。跨盘复制的抖音单轨和自定义命名的暂存成品也留在临时目录。
		item := t.forItem(i)
		if kind, _ := douyinTarget(u); kind != "" || item.stageMedia(i) {
			retained = addBytes(retained, remaining)
			if e.Merge {
				temporary = append(temporary, size)
				if kind != "" || item.processVideo(i) || item.customAudio() || item.ExtraAudio {
					s.SharedNeed = addBytes(s.SharedNeed, size)
				} else {
					extra = append(extra, size)
				}
			}
		} else if e.Merge {
			temporary = append(temporary, size+remaining)
			extra = append(extra, size)
		} else {
			temporary = append(temporary, remaining)
		}
	}
	s.TempNeed = addBytes(retained, peakBytes(temporary, parallelism(t)))
	s.SharedNeed = addBytes(s.SharedNeed, peakBytes(extra, parallelism(t)))
	root := p.taskRoot(t)
	if !p.safeRoot(root) || p.checkWork() != nil || storagePath(p.parts()) != nil {
		s.Block = "请检查成品和临时目录是否可用。"
		return s
	}
	if pathUnits(filepath.Join(root, t.ID))+257 >= 32767 {
		s.Block = "保存路径过长，请选择较短的目录。"
		return s
	}
	if s.Block, s.fileWarning = fileSystemLimits(root, t); s.Block != "" {
		return s
	}
	output, x := probe(root, root == p.root)
	temp, y := probe(p.parts(), true)
	s.OutputFree, s.TempFree = output.free, temp.free
	s.outputVolume, s.tempVolume = output.id, temp.id
	s.Same = x == nil && y == nil && strings.EqualFold(output.id, temp.id)
	switch {
	case x != nil:
		s.OutputUnavailable = true
		s.Block = "无法检测成品盘空间，请检查保存位置。"
		if errors.Is(x, errStorageRedirect) {
			s.Block = "保存位置包含目录联接或链接，请直接选择实际文件夹。"
		}
	case y != nil:
		s.Block = "无法检测临时盘空间，请检查临时目录。"
	case s.Same:
		if min(output.free, temp.free) == 0 || min(output.free, temp.free) < s.SharedNeed {
			s.Block = "成品与临时文件共用的磁盘空间不足，请释放空间或更改保存位置。"
		}
	case output.free == 0 || output.free < s.OutputNeed:
		s.Block = "成品盘空间不足，请释放空间或更改保存位置。"
	case temp.free == 0 || temp.free < s.TempNeed:
		s.Block = "临时盘空间不足，请释放空间或降低并发数。"
	}
	return s
}

type reservationKey struct{}

type itemReservation struct {
	serial  uint64
	others  []task
	current task
}

// 只在用户恢复运行批次中的一项时冻结本批状态。其他失败和暂停项不参与预算。
func (t task) resumeSnapshot(waiting []view) task {
	t.Finished, t.Removed, t.Paused = slices.Clone(t.Finished), slices.Clone(t.Removed), slices.Clone(t.Paused)
	for _, w := range waiting {
		if w.Status == "failed" || w.Status == "paused" {
			t.Paused[w.Link-1] = true
		}
	}
	return t
}

// 活动批次也会继续占用空间。只复制不可变的估算和地址，完成、移除、暂停和失败状态
// 取自主循环收到的进度快照，避免跨协程读取调度器仍在改动的切片。
func (m *batchManager) reservations() []task {
	return m.otherReservations(nil)
}

func (m *batchManager) otherReservations(skip *batchJob) []task {
	var result []task
	for _, job := range m.jobs {
		t := job.task
		if job == skip || job.cancel == nil || len(t.Estimates) == 0 {
			continue
		}
		t.Finished = make([]bool, len(t.URLs))
		if job.state.queue == nil && len(job.state.Items) == 0 {
			// 单项恢复或只重试失败项刚启动，还没有第一帧队列。
			t.Paused = slices.Clone(t.Paused)
			for i := range job.pendingResumes {
				if i < len(t.Paused) {
					t.Paused[i] = false
				}
			}
		} else {
			t.Paused = nil
		}
		if len(job.state.removedItems) == len(t.URLs) {
			t.Removed = slices.Clone(job.state.removedItems)
		} else {
			t.Removed = slices.Clone(t.Removed)
		}
		for _, n := range job.state.Finished {
			if n > 0 && n <= len(t.URLs) {
				t.Finished[n-1] = true
			}
		}
		for _, row := range job.state.knownItems() {
			if (row.Status == "paused" || row.Status == "failed") && row.Link > 0 && row.Link <= len(t.URLs) && job.pendingResumes[row.Link-1] == 0 {
				t.Finished[row.Link-1] = true
			}
		}
		result = append(result, t)
	}
	return result
}

// 空间是估计值，其他批次的未完成内容按完整剩余项保守计算。相同卷只扣一次。
func (p locations) measureReserved(t task, probe func(string, bool) (volumeSpace, error), active []task) spacePlan {
	return p.addReservations(p.measureSpace(t, probe), probe, active)
}

func (p locations) addReservations(s spacePlan, probe func(string, bool) (volumeSpace, error), active []task) spacePlan {
	if s.Block != "" || len(active) == 0 {
		return s
	}
	reserve := map[string]uint64{}
	for _, other := range active {
		plan := p.measureSpace(other, probe)
		if plan.Same {
			reserve[plan.tempVolume] = addBytes(reserve[plan.tempVolume], plan.SharedNeed)
		} else {
			reserve[plan.outputVolume] = addBytes(reserve[plan.outputVolume], plan.OutputNeed)
			reserve[plan.tempVolume] = addBytes(reserve[plan.tempVolume], plan.TempNeed)
		}
	}
	// 保留系统实际可用空间用于展示，同时把其他批次需求计入合计。
	s.OutputNeed = addBytes(s.OutputNeed, reserve[s.outputVolume])
	s.TempNeed = addBytes(s.TempNeed, reserve[s.tempVolume])
	s.SharedNeed = addBytes(s.SharedNeed, reserve[s.tempVolume])
	if reserve[s.outputVolume] > 0 || reserve[s.tempVolume] > 0 {
		s.Estimated = true
	}
	switch {
	case s.Same && s.SharedNeed > min(s.OutputFree, s.TempFree):
		s.Block = "计入其他运行中的批次后，共用磁盘空间不足。请稍后重试。"
	case !s.Same && s.OutputNeed > s.OutputFree:
		s.Block = "计入其他运行中的批次后，成品盘空间不足。请更改保存位置。"
	case !s.Same && s.TempNeed > s.TempFree:
		s.Block = "计入其他运行中的批次后，临时盘空间不足。请降低并发数或稍后重试。"
	}
	return s
}
