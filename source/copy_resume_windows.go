package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"golang.org/x/sys/windows"
)

// A copy can outlive the process or a disconnected share. Never infer
// ownership from a matching name or from the existence of a .tmp file.
type copyProof struct {
	Name     string `json:"name"`
	Identity string `json:"identity"`
}

var copyName = regexp.MustCompile(`^\.yq-copy-[0-9]{1,20}\.tmp$`)

func (c *copyProof) valid() bool {
	return c == nil || copyName.MatchString(c.Name) && validTrackDigest(c.Identity)
}

func (s pendingSave) copyIdentity(f *os.File) string {
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil ||
		info.NumberOfLinks != 1 || info.FileIndexHigh == 0 && info.FileIndexLow == 0 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return ""
	}
	key := fmt.Sprintf("%s|%d|%s|%s|%s|%08x|%08x%08x|%d", s.Batch, s.Link, s.Destination, s.File.Hash, filepath.Base(f.Name()),
		info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds())
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

// Only clean up a temporary file from this invocation, and only if its
// directory and file identities have not changed. Never remove a replacement.
func (p locations) discardCopy(t task, path string, original os.FileInfo) {
	if original == nil || p.checkDestination(t) != nil {
		return
	}
	current, err := os.Lstat(path)
	if err == nil && !storageLink(current) && os.SameFile(original, current) {
		_ = os.Remove(path)
	}
}

func (p locations) createCopy(t task, s *pendingSave) (*os.File, error) {
	if err := p.checkDestination(t); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(p.out(t), ".yq-copy-*.tmp")
	if err != nil {
		return nil, err
	}
	if !privateTransferHandle(tmp) {
		tmp.Close()
		return nil, errOutputConflict
	}
	name := filepath.Base(tmp.Name())
	id := s.copyIdentity(tmp)
	if id == "" || !copyName.MatchString(name) {
		// Some storage providers omit file IDs. A new copy may still
		// finish, but it must never be reopened for append after a crash.
		s.Copy = nil
		return tmp, nil
	}
	s.Copy = &copyProof{Name: name, Identity: id}
	if saveBoundedJSON(p.pending(s.Link-1), s, maxOutputBytes) != nil {
		before, _ := tmp.Stat()
		tmp.Close()
		p.discardCopy(t, tmp.Name(), before)
		return nil, errProgressWrite
	}
	return tmp, nil
}

// When writing, hold the original file open without write/delete sharing
// throughout comparison and append. The source is never modified.
func (p locations) reopenCopy(t task, s pendingSave, write bool) (*os.File, int64, error) {
	if s.Copy == nil {
		return nil, 0, nil
	}
	if !s.Copy.valid() || t.Destination != s.Destination || t.ID != s.Batch {
		return nil, 0, errOutputConflict
	}
	if err := p.checkDestination(t); err != nil {
		return nil, 0, err
	}
	path := filepath.Join(p.out(t), s.Copy.Name)
	name, err := windows.UTF16PtrFromString(extendedName(path))
	if err != nil {
		return nil, 0, errOutputConflict
	}
	access, share := uint32(windows.GENERIC_READ), uint32(windows.FILE_SHARE_READ)
	if write {
		access |= windows.GENERIC_WRITE
	} else {
		share |= windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	}
	h, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if os.IsNotExist(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	f := os.NewFile(uintptr(h), path)
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > s.File.Size || s.copyIdentity(f) != s.Copy.Identity {
		f.Close()
		return nil, 0, errOutputConflict
	}
	return f, st.Size(), nil
}

func verifyCopyPrefix(ctx context.Context, src, part *os.File, n int64) error {
	if n == 0 {
		return nil
	}
	// Compare each byte before extending a previous copy. Both handles
	// finish at n, so the caller only writes the outstanding suffix.
	left, right := localBuffers.Get().(*[512 << 10]byte), localBuffers.Get().(*[512 << 10]byte)
	defer localBuffers.Put(left)
	defer localBuffers.Put(right)
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := min(n, int64(len(left)))
		if _, err := io.ReadFull(src, left[:size]); err != nil {
			return err
		}
		if _, err := io.ReadFull(part, right[:size]); err != nil {
			return err
		}
		if !bytes.Equal(left[:size], right[:size]) {
			return errOutputConflict
		}
		n -= size
	}
	return nil
}

// Check an interrupted copy on demand. A successful prefix comparison
// is informational only. Resumption repeats it under an exclusive writer.
func (p locations) copyStatus(ctx context.Context, t task, s pendingSave, src string) string {
	part, n, err := p.reopenCopy(t, s, false)
	if err != nil {
		return storageReason(err)
	}
	if part == nil {
		return "staged"
	}
	defer part.Close()
	input, err := os.Open(src)
	if err != nil {
		return "output-conflict"
	}
	defer input.Close()
	if !privateTransferHandle(input) || verifyCopyPrefix(ctx, input, part, n) != nil {
		return "output-conflict"
	}
	if n == s.File.Size {
		return "copy-ready"
	}
	return "copy-partial"
}
