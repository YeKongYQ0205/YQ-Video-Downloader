package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errDestinationChanged = errors.New("保存位置已被替换或无法确认原目录。请接回原设备或恢复原共享后再继续。")
var errDestinationUncertain = errors.New("无法确认保存位置的身份。请检查共享映射、目录权限或改用可核验的位置。")

// GetFinalPathNameByHandle resolves a mapped drive to its share. Keep only
// the digest in the checkpoint. Never send the share name to diagnostics.
func canonicalFolder(handle windows.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 8) // FILE_NAME_OPENED also works without list access to share parents
		if err != nil {
			return "", err
		}
		if n == 0 || n > 32768 {
			return "", errDestinationUncertain
		}
		if int(n) >= len(buf) {
			buf = make([]uint16, n+1)
			continue
		}
		return normalizeFolder(windows.UTF16ToString(buf[:n])), nil
	}
}

func normalizeFolder(s string) string {
	s = strings.ToLower(s)
	if strings.HasPrefix(s, `\\?\unc\`) {
		return `\\` + s[8:]
	}
	return strings.TrimPrefix(s, `\\?\`)
}

func folderHandle(path string) (windows.Handle, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return 0, errDestinationUncertain
	}
	name, err := windows.UTF16PtrFromString(extendedName(path))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

var mappedConnection = windows.NewLazySystemDLL("mpr.dll").NewProc("WNetGetConnectionW")

// A drive may refer to a subdirectory of a share. Preserve that suffix
// when comparing directory identities. Space reservation uses only the share.
func mappedShareName(path, share string) (string, error) {
	path = normalizeFolder(path)
	share = strings.TrimRight(strings.ToLower(share), `\`)
	pieces := strings.Split(strings.TrimPrefix(share, `\\`), `\`)
	if len(filepath.VolumeName(path)) != 2 || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		!strings.HasPrefix(share, `\\`) || len(pieces) < 2 || !filepath.IsAbs(share) || filepath.Clean(share) != share {
		return "", errDestinationUncertain
	}
	for _, piece := range pieces {
		if piece == "" || piece == "." || piece == ".." || strings.ContainsAny(piece, `:/*?"<>|`) {
			return "", errDestinationUncertain
		}
	}
	return strings.TrimSuffix(filepath.Join(share, path[3:]), `\`), nil
}

func resolvedFolder(path string, h windows.Handle) (string, error) {
	real, err := canonicalFolder(h)
	if !networkFolder(path) || err == nil && strings.HasPrefix(real, `\\`) {
		return real, err
	}
	// Some providers return the mapped letter even for FILE_NAME_OPENED.
	// Resolve it under the current logon, then prove both open handles refer
	// to the same folder. A remembered, disconnected drive is not a match.
	candidate := normalizeFolder(path)
	if !strings.HasPrefix(candidate, `\\`) {
		volume := filepath.VolumeName(path)
		if len(volume) != 2 || mappedConnection.Find() != nil {
			return "", errDestinationUncertain
		}
		device, e := windows.UTF16PtrFromString(volume)
		if e != nil {
			return "", errDestinationUncertain
		}
		dest := make([]uint16, 32768)
		size := uint32(len(dest))
		code, _, _ := mappedConnection.Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&dest[0])), uintptr(unsafe.Pointer(&size)))
		if code != 0 {
			return "", windows.Errno(code)
		}
		candidate, err = mappedShareName(path, windows.UTF16ToString(dest))
		if err != nil {
			return "", err
		}
	}
	remote, e := folderHandle(candidate)
	if e != nil {
		return "", e
	}
	defer windows.CloseHandle(remote)
	var localInfo, remoteInfo windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &localInfo) != nil || windows.GetFileInformationByHandle(remote, &remoteInfo) != nil ||
		localInfo.FileIndexHigh == 0 && localInfo.FileIndexLow == 0 || localInfo.VolumeSerialNumber != remoteInfo.VolumeSerialNumber ||
		localInfo.FileIndexHigh != remoteInfo.FileIndexHigh || localInfo.FileIndexLow != remoteInfo.FileIndexLow || localInfo.CreationTime != remoteInfo.CreationTime ||
		remoteInfo.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", errDestinationUncertain
	}
	return candidate, nil
}

func inspectFolder(path string) (string, error) {
	if err := storagePath(path); err != nil {
		return "", err
	}
	h, err := folderHandle(path)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return openedFolderIdentity(path, h)
}

func openedFolderIdentity(path string, h windows.Handle) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY ||
		info.FileIndexHigh == 0 && info.FileIndexLow == 0 && info.CreationTime.Nanoseconds() <= 0 {
		return "", errDestinationUncertain
	}
	real, err := resolvedFolder(path, h)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(real) {
		return "", errDestinationUncertain
	}
	root, _ := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if windows.GetDriveType(root) == windows.DRIVE_REMOTE && !strings.HasPrefix(real, `\\`) {
		return "", errDestinationUncertain
	}
	key := fmt.Sprintf("%s|%08x|%08x%08x|%d", real, info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds())
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key))), nil
}

func (p locations) checkDestination(t task) error {
	return normalProbe.checkDestination(p, t)
}

func (priority probePriority) checkDestination(p locations, t task) error {
	if t.Destination == "" {
		return p.prepareRoot(p.out(t))
	}
	identity, err := priority.folderIdentity(p.out(t))
	if err != nil {
		return err
	}
	if identity != t.Destination {
		return errDestinationChanged
	}
	return nil
}

// 共享目录首次创建后可能暂时无法替换 task.json。先把父目录和新目录的
// 身份同步到本批次的分片目录，重启只认原目录，绝不接管同名目录。
type pendingDestination struct {
	ID          string `json:"id"`
	Parent      string `json:"parent"`
	Destination string `json:"destination"`
	Creating    bool   `json:"creating,omitempty"`
}

func (p locations) openDeferredDestination(t task) (string, error) {
	parent, dir := p.taskRoot(t), p.out(t)
	id, err := folderIdentity(parent)
	if err != nil {
		return "", err
	}
	if id != t.ParentIdentity {
		return "", errDestinationChanged
	}
	if p.ownedParts(t.ID) != nil || os.MkdirAll(p.parts(), 0700) != nil || p.ownedParts(t.ID) != nil {
		return "", errProgressWrite
	}
	const limit = 512
	path := filepath.Join(p.parts(), "destination.pending.json")
	var proof pendingDestination
	raw, err := readStateBytes(path, limit, nil)
	switch {
	case err == nil:
		if json.Unmarshal(raw, &proof) != nil || proof.ID != t.ID || proof.Parent != id ||
			proof.Creating && proof.Destination != "" || !proof.Creating && !validTrackDigest(proof.Destination) {
			return "", errDestinationUncertain
		}
	case os.IsNotExist(err):
		proof = pendingDestination{ID: t.ID, Parent: id, Creating: true}
	default:
		return "", errProgressWrite
	}
	if proof.Creating {
		// 先确认本地可保存中间记录。预备记录本身不能证明现有目录归属。
		if saveBoundedJSON(path, proof, limit) != nil {
			return "", errProgressWrite
		}
		if err := os.Mkdir(dir, 0755); err != nil {
			if os.IsExist(err) {
				return "", errOutputConflict
			}
			return "", err
		}
	}
	if current, err := folderIdentity(parent); err != nil || current != id {
		return "", errDestinationChanged
	}
	child, err := folderIdentity(dir)
	if err != nil {
		return "", err
	}
	if proof.Destination != "" {
		if proof.Destination != child {
			return "", errDestinationChanged
		}
	} else if p.ownedParts(t.ID) != nil || saveBoundedJSON(path, pendingDestination{ID: t.ID, Parent: id, Destination: child}, limit) != nil {
		return "", errProgressWrite
	}
	return child, nil
}

// Bind an unversioned job only on an explicit start. Never recreate a
// previously bound destination, even if the drive letter is available.
func (p locations) openDestination(t *task) error {
	if t.Destination != "" {
		return p.checkDestination(*t)
	}
	var id string
	var err error
	if t.ParentIdentity != "" {
		id, err = p.openDeferredDestination(*t)
	} else {
		if err := p.prepareRoot(p.taskRoot(*t)); err != nil {
			return err
		}
		dir := p.out(*t)
		if t.Batch == 0 && !t.Legacy {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		id, err = folderIdentity(dir)
	}
	if err != nil {
		return err
	}
	next := *t
	next.Destination, next.ParentIdentity = id, ""
	if p.save(next) != nil {
		return errProgressWrite
	}
	*t = next
	return nil
}

func storageReason(err error) string {
	switch {
	case errors.Is(err, errFileTooLarge):
		return "file-limit"
	case errors.Is(err, errProgressWrite):
		return "progress-write"
	case err == nil:
		return ""
	case errors.Is(err, errDestinationChanged), errors.Is(err, errDestinationUncertain):
		return "destination-changed"
	case errors.Is(err, errOutputConflict):
		return "output-conflict"
	case errors.Is(err, windows.ERROR_DISK_FULL), errors.Is(err, windows.ERROR_HANDLE_DISK_FULL), errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED):
		return "output-full"
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION), errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return "output-busy"
	case errors.Is(err, os.ErrPermission), errors.Is(err, windows.ERROR_WRITE_PROTECT), errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return "output-denied"
	case errors.Is(err, errProbeBusy):
		return "share-busy"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, windows.ERROR_BAD_NETPATH), errors.Is(err, windows.ERROR_BAD_NET_NAME), errors.Is(err, windows.ERROR_NETNAME_DELETED),
		errors.Is(err, windows.ERROR_NETWORK_UNREACHABLE), errors.Is(err, windows.ERROR_CONNECTION_UNAVAIL), errors.Is(err, windows.ERROR_SEM_TIMEOUT):
		return "share-offline"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, windows.ERROR_DEVICE_NOT_CONNECTED), errors.Is(err, windows.ERROR_NOT_READY),
		errors.Is(err, windows.ERROR_INVALID_DRIVE), errors.Is(err, windows.ERROR_DEV_NOT_EXIST):
		return "output-offline"
	}
	return "output-unknown"
}

func storageAdvice(code string) string {
	switch code {
	case "file-limit":
		return fatLimitMessage
	case "progress-write":
		return errProgressWrite.Error()
	case "destination-changed":
		return errDestinationChanged.Error()
	case "output-conflict":
		return outputConflict
	case "output-full":
		return "保存盘空间或配额不足。请释放空间，保留本批暂存文件。"
	case "temp-denied":
		return "无法写入临时目录。请检查应用资料目录权限，保留已有进度。"
	case "temp-full":
		return "临时盘空间或配额不足。请释放空间后再继续。"
	case "output-busy":
		return "文件正在使用中。请关闭占用文件的程序后重试。"
	case "output-denied":
		return "保存位置只读或没有写入权限。请检查目录权限后重试。"
	case "share-busy":
		return errProbeBusy.Error()
	case "share-offline":
		return "暂时无法访问网络存储。请恢复原共享连接，随后将核对进度。"
	case "output-offline":
		return "暂时无法访问原保存目录。请接回原设备或恢复目录，随后将核对进度。"
	}
	return "暂时无法核对保存位置和进度。请检查目录后重试。"
}

func transientStorage(code string) bool {
	switch code {
	case "share-busy", "share-offline", "output-offline", "temp-full", "output-full", "output-busy":
		return true
	}
	return false
}

func (s *view) storageFailure(err error) {
	s.Issue = storageReason(err)
	s.Message = storageAdvice(s.Issue)
}

// Older checkpoints only have a local, translated explanation. Only
// recognize known signals; raw text is never a report field.
func failureCode(message string) string {
	if message == "" {
		return ""
	}
	for _, code := range []string{"file-limit", "progress-write", "output-conflict", "destination-changed", "output-busy", "output-denied", "share-busy", "share-offline", "output-offline", "temp-full", "temp-denied", "output-full"} {
		if strings.Contains(message, storageAdvice(code)) {
			return code
		}
	}
	for _, issue := range []resolveIssue{issueLogin, issueDenied, issueLimited, issueMissing, issueNetwork, issueTimeout, issueServer, issueLater, issueProtected} {
		if strings.Contains(message, issue.Error()) {
			return string(issue)
		}
	}
	switch {
	case strings.Contains(message, errDirectChanged.Error()):
		return "source-changed"
	case strings.Contains(message, errNoRange.Error()):
		return "resume-unsupported"
	case strings.Contains(message, errDirectPart.Error()):
		return "fragment-conflict"
	case strings.Contains(message, "临时盘空间不足"):
		return "temp-full"
	case strings.Contains(message, "成品盘空间不足"), strings.Contains(message, "共用的磁盘空间不足"), strings.Contains(message, "共用磁盘空间不足"):
		return "output-full"
	case strings.Contains(message, "部分完成"):
		return "partial"
	case strings.Contains(message, "规格"), strings.Contains(message, "画质"), strings.Contains(message, "编码"):
		return "format-changed"
	case strings.Contains(message, "封装"), strings.Contains(message, "音轨"):
		return "media-invalid"
	case strings.Contains(message, "登录"):
		return "login"
	case strings.Contains(message, "限流"), strings.Contains(message, "过于频繁"):
		return "limited"
	case strings.Contains(message, "网络连接中断"):
		return "network"
	}
	return "unknown"
}
