package main

import (
	"os"
	"path/filepath"
	"strings"
)

// 仅由同一轮、同一组 DASH 音视频的各条线路顺序使用。重新核验播放权限
// 后另建新对象，不能从上轮遗留文件推断某条轨道已经完整下载。
type biliRouteVideo struct {
	suffix string
	size   int64
	dir    string
	file   savedOutput
}

func (v *biliRouteVideo) observe(p locations, t task, dir string, report func(view)) func(view) {
	if p.ownedParts(t.ID) != nil || storagePath(dir) != nil {
		return report
	}
	if v.file.Name != "" {
		v.link(p.parts(), dir)
		return report
	}
	// 起始目录中已有文件时沿用下载器的原有续传判断，不向另一条线路复用它们。
	if entries, err := os.ReadDir(dir); len(entries) != 0 || (err != nil && !os.IsNotExist(err)) {
		return report
	}
	return func(s view) {
		if s.Status == "merging" && v.file.Name == "" && s.Bytes > 0 && s.Bytes == s.Size &&
			(v.size == 0 || s.Bytes == v.size) && storagePath(dir) == nil {
			// 下载器已报告单轨完成，且其字节数和磁盘上带正确格式标识的成品一致。
			// .part 文件及其他画质、编码的成品不会匹配。
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				if !strings.HasSuffix(entry.Name(), v.suffix) {
					continue
				}
				if file, err := outputInfo(dir, entry.Name()); err == nil && file.Size == s.Bytes {
					v.dir, v.file = dir, file
					break
				}
			}
		}
		report(s)
	}
}

// 音频失败后在另一线路的独立临时目录创建硬链接。文件系统不支持时，
// 保留正常下载路径。既不复制大文件，也不覆盖下一条线路已有的内容。
func (v *biliRouteVideo) link(parts, dst string) {
	if storagePath(v.dir) != nil {
		return
	}
	if file, err := outputInfo(v.dir, v.file.Name); err != nil || file != v.file {
		return
	}
	from, err := filepath.Rel(parts, v.dir)
	if err != nil || !filepath.IsLocal(from) {
		return
	}
	to, err := filepath.Rel(parts, dst)
	if err != nil || !filepath.IsLocal(to) || from == to {
		return
	}
	root, err := os.OpenRoot(parts)
	if err != nil {
		return
	}
	defer root.Close()
	if root.MkdirAll(to, 0700) == nil {
		_ = root.Link(filepath.Join(from, v.file.Name), filepath.Join(to, v.file.Name))
	}
}
