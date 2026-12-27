package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

var errProbeBusy = errors.New("本机正在检查其他共享目录，请稍后重试。")

type probePriority int

const (
	normalProbe probePriority = iota
	liveProbe
	probeLimit = 4
)

// A timed-out redirector call may continue inside Windows. Never replace
// it with a growing queue of goroutines. The last waiter doesn't own or
// close the channel, and a completed result is never cached.
type pathProbe[T any] struct {
	done    chan struct{}
	value   T
	err     error
	expired bool
}
type probeSet[T any] struct {
	mu      sync.Mutex
	running map[string]*pathProbe[T]
	space   chan struct{}
}

func (s *probeSet[T]) get(ctx context.Context, key string, probe func() (T, error)) (T, error) {
	return s.getFor(ctx, normalProbe, key, probe)
}

func (s *probeSet[T]) getFor(ctx context.Context, priority probePriority, key string, probe func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	s.mu.Lock()
	// Reserve one additional slot for recordings. Concurrent recorders
	// share it within their original timeout and still join same-path calls.
	for priority == liveProbe && s.running[key] == nil && len(s.running) >= probeLimit+1 {
		if s.space == nil {
			s.space = make(chan struct{})
		}
		ready := s.space
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return zero, errProbeBusy
		case <-ready:
		}
		if ctx.Err() != nil {
			return zero, errProbeBusy
		}
		s.mu.Lock()
	}
	q := s.running[key]
	if q == nil {
		if priority != liveProbe && len(s.running) >= probeLimit {
			s.mu.Unlock()
			return zero, errProbeBusy
		}
		if s.running == nil {
			s.running = make(map[string]*pathProbe[T])
		}
		q = &pathProbe[T]{done: make(chan struct{})}
		s.running[key] = q
		go func() {
			q.value, q.err = probe()
			s.mu.Lock()
			delete(s.running, key)
			close(q.done)
			if s.space != nil {
				close(s.space)
				s.space = nil
			}
			s.mu.Unlock()
		}()
	} else if q.expired {
		s.mu.Unlock()
		// This path was actually probed and timed out.
		return zero, context.DeadlineExceeded
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		s.mu.Lock()
		q.expired = true
		s.mu.Unlock()
		return zero, ctx.Err()
	case <-q.done:
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		return q.value, q.err
	}
}

func networkFolder(path string) bool {
	path = normalizeFolder(path)
	if strings.HasPrefix(path, `\\`) {
		return true
	}
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	root, err := windows.UTF16PtrFromString(path[:2] + `\`)
	if err != nil {
		return false
	}
	kind := windows.GetDriveType(root)
	// A remembered mapping may temporarily have no root.
	return kind == windows.DRIVE_REMOTE || kind == windows.DRIVE_NO_ROOT_DIR || kind == windows.DRIVE_UNKNOWN
}

const shareTimeout = 4 * time.Second

var diskProbes probeSet[volumeSpace]
var folderProbes probeSet[string]

func readSpace(path string, allowParent bool) (volumeSpace, error) {
	return normalProbe.readSpace(path, allowParent)
}

func (priority probePriority) readSpace(path string, allowParent bool) (volumeSpace, error) {
	if !networkFolder(path) {
		return spaceAt(path, allowParent)
	}
	ctx, cancel := context.WithTimeout(context.Background(), shareTimeout)
	defer cancel()
	key := strings.ToLower(path)
	if allowParent {
		key += "\x00parent"
	}
	return diskProbes.getFor(ctx, priority, key, func() (volumeSpace, error) { return spaceAt(path, allowParent) })
}

func folderIdentity(path string) (string, error) {
	return normalProbe.folderIdentity(path)
}

func (priority probePriority) folderIdentity(path string) (string, error) {
	if !networkFolder(path) {
		return inspectFolder(path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), shareTimeout)
	defer cancel()
	return folderProbes.getFor(ctx, priority, "identity:"+strings.ToLower(path), func() (string, error) { return inspectFolder(path) })
}

func fileSystemName(path string) string {
	probe := func() (string, error) {
		for {
			h, err := folderHandle(path)
			if err != nil {
				if os.IsNotExist(err) && path != filepath.Dir(path) {
					path = filepath.Dir(path)
					continue
				}
				return "", err
			}
			defer windows.CloseHandle(h)
			var name [64]uint16
			if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
				return "", err
			}
			return windows.UTF16ToString(name[:]), nil
		}
	}
	if !networkFolder(path) {
		name, _ := probe()
		return name
	}
	ctx, cancel := context.WithTimeout(context.Background(), shareTimeout)
	defer cancel()
	name, _ := folderProbes.get(ctx, "filesystem:"+strings.ToLower(path), probe)
	return name
}

const fatLimitMessage = "此位置的 FAT 文件系统不能保存达到 4 GiB 的单个文件。请更换保存位置。"

func fileLimit(fs string, items []sizeEstimate) (block, warning string) {
	switch strings.ToUpper(fs) {
	case "FAT", "FAT32", "FAT16":
	default:
		return "", ""
	}
	for _, item := range items {
		if item.Bytes < 4<<30 {
			continue
		}
		if !item.Estimated {
			return fatLimitMessage, ""
		}
		warning = "预计单个文件可能达到 4 GiB，当前 FAT 文件系统可能无法保存。建议更换目录。"
	}
	return "", warning
}

func fileSystemLimits(path string, t task) (string, string) {
	var large []sizeEstimate
	for i, e := range t.Estimates {
		if e.Bytes >= 4<<30 && t.unfinished(i) && (i >= len(t.Paused) || !t.Paused[i]) {
			if i < len(t.AudioBytes) && t.AudioBytes[i] > 0 && e.Bytes > t.AudioBytes[i] {
				e.Bytes = max(t.AudioBytes[i], e.Bytes-t.AudioBytes[i])
			}
			large = append(large, e)
		}
	}
	if len(large) == 0 {
		return "", ""
	}
	return fileLimit(fileSystemName(path), large)
}

func pathUnits(name string) int {
	n := 0
	for _, r := range name {
		n += utf16.RuneLen(r)
	}
	return n
}

func extendedName(path string) string {
	if len(path) < 248 || strings.HasPrefix(path, `\\?\`) || !filepath.IsAbs(path) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}
