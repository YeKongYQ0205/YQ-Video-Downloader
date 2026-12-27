package main

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 旧任务继续使用 active/，新任务从创建开始就只使用 batches/<引擎生成的 ID>/。
// 目录枚举只在启动时进行。运行时命令只查找已登记的批次，不将用户输入拼成路径。
type savedBatch struct {
	paths locations
	task  task
}

func (p locations) stateRoot() string {
	parent := filepath.Dir(p.work)
	if filepath.Base(parent) == "batches" {
		return filepath.Dir(parent)
	}
	return parent
}

func (p locations) owns(id string) bool {
	return idPattern.MatchString(id) && (filepath.Base(p.work) == "active" || filepath.Base(p.work) == id)
}

func (p locations) validLayout() bool {
	root := p.stateRoot()
	return filepath.Base(root) == stateDirectory && filepath.Base(filepath.Dir(root)) == "DSH-Go" && p.safeRoot(p.root)
}

func (p locations) checkStateRoot() error {
	if !p.validLayout() {
		return errors.New("unexpected desktop data directory")
	}
	return storagePath(p.stateRoot())
}

func (p locations) checkWork() error {
	name := filepath.Base(p.work)
	if !p.validLayout() ||
		(name != "active" && (!idPattern.MatchString(name) || filepath.Base(filepath.Dir(p.work)) != "batches")) ||
		(name == "active" && filepath.Dir(p.work) != p.stateRoot()) {
		return errors.New("unexpected state directory")
	}
	return storagePath(p.work)
}

func (p locations) createBatch(t task) (locations, error) {
	return p.createBoundBatch(&t)
}

func (p locations) createBoundBatch(job *task) (locations, error) {
	t := *job
	if !idPattern.MatchString(t.ID) {
		return locations{}, errors.New("invalid batch id")
	}
	base := filepath.Join(p.stateRoot(), "batches")
	p.work = filepath.Join(base, t.ID)
	if err := p.checkWork(); err != nil {
		return locations{}, err
	}
	if t.ParentIdentity == "" {
		if err := p.prepareRoot(p.taskRoot(t)); err != nil {
			return locations{}, err
		}
	} else if !p.safeRoot(p.taskRoot(t)) || !validTrackDigest(t.ParentIdentity) || t.Destination != "" {
		return locations{}, errDestinationUncertain
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return locations{}, err
	}
	if err := os.Mkdir(p.work, 0700); err != nil {
		return locations{}, err
	}
	if t.ParentIdentity != "" {
		// Reserve the local checkpoint now. Only the worker may create the
		// remote batch directory after rechecking the selected parent.
		if err := p.save(t); err != nil {
			return locations{}, err
		}
		return p, nil
	}
	// Roll back only empty directories created by this attempt. In
	// particular, an existing destination never belongs to this job.
	if err := os.Mkdir(p.out(t), 0755); err != nil {
		_ = os.Remove(p.work)
		return locations{}, err
	}
	identity, err := folderIdentity(p.out(t))
	if err != nil {
		return locations{}, err
	}
	t.Destination = identity
	if err := p.save(t); err != nil {
		p.removeEmptyDestination(t)
		_ = os.Remove(p.work)
		return locations{}, err
	}
	*job = t
	return p, nil
}

// 一条损坏的记录只影响自身。保留无法识别的目录及其分片，由用户检查。
func (p locations) restoreBatches() ([]savedBatch, string) {
	var saved []savedBatch
	warning := ""
	const skipped = "有未完成的批次无法读取。已保留原始数据，请检查桌面版的任务目录。"
	seen := make(map[string]bool)
	load := func(dir locations) {
		t, err := dir.load()
		if os.IsNotExist(err) {
			dir.clearFinalMarker()
			return
		}
		if err != nil || seen[t.ID] {
			warning = skipped
			return
		}
		seen[t.ID] = true
		saved = append(saved, savedBatch{dir, t})
	}
	load(p)
	base := filepath.Join(p.stateRoot(), "batches")
	if storagePath(base) != nil {
		return saved, skipped
	}
	entries, err := os.ReadDir(base)
	if err != nil && !os.IsNotExist(err) {
		return saved, skipped
	}
	for _, entry := range entries {
		if !idPattern.MatchString(entry.Name()) {
			continue
		}
		dir := p
		dir.work = filepath.Join(base, entry.Name())
		load(dir)
	}
	sort.SliceStable(saved, func(i, j int) bool {
		a, b := saved[i].task, saved[j].task
		if a.Batch != b.Batch {
			return a.Batch < b.Batch
		}
		return strings.Compare(a.ID, b.ID) < 0
	})
	return saved, warning
}
