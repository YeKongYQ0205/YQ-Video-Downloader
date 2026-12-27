package main

import "strings"

// 旧版本把当时的提示写进未完成任务。只转换失败提示，保留存档和视频原名。
var legacyFailureNames = strings.NewReplacer("B 站", "bilibili ", "B站", "bilibili ")

// 失败原因与原始下标一一对应。允许旧记录没有这一字段，失败原因不会从原始错误或 URL 生成。
func (t task) failure(i int) string {
	if i < 0 || i >= len(t.Failures) || t.Failures[i] == "" {
		return ""
	}
	message := t.Failures[i]
	// 旧版的下载按钮状态不能说明当前作品能否查看。保留已保存的主文件提示。
	if prefix, old := strings.CutSuffix(message, "作者或平台未允许保存这部作品。"); old && i < len(t.URLs) {
		switch prefix {
		case "", "图片已保存，", "视频已保存，", "音频已保存，":
			if kind, _ := douyinTarget(t.URLs[i]); kind == "video" || kind == "note" {
				return prefix + "上次未能读取这部抖音作品，请重试。"
			}
		}
	}
	return legacyFailureNames.Replace(message)
}

func (t *task) setFailure(i int, message string) {
	if i < 0 || i >= len(t.URLs) {
		return
	}
	if len(t.Failures) == 0 {
		if message == "" {
			return
		}
		t.Failures = make([]string, len(t.URLs))
	}
	t.Failures[i] = cleanTitle(message)
}

func (t task) validFailures() bool {
	if len(t.Failures) != 0 && len(t.Failures) != len(t.URLs) {
		return false
	}
	for i, reason := range t.Failures {
		if reason != "" && (!t.unfinished(i) || cleanTitle(reason) != reason) {
			return false
		}
	}
	return true
}

// link 为 0 时只重试失败项。其他未完成项保持停止，逐项继续也走同一入口。
func (t *task) resumeOnly(link int) {
	t.Paused = make([]bool, len(t.URLs))
	for i := range t.Paused {
		resume := link == i+1 || (link == 0 && t.failure(i) != "")
		t.Paused[i] = t.unfinished(i) && !resume
		if resume {
			t.retryMissingAssets(i)
		}
	}
}

func (t *task) retryMissingAssets(i int) {
	if t.failure(i) == "" || t.forItem(i).Mode != "extras" {
		return
	}
	if t.retryAssets == nil {
		t.retryAssets = make(map[int]bool)
	}
	t.retryAssets[i] = true
}
