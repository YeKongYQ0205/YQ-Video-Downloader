package main

import (
	"regexp"
	"strconv"
	"strings"
)

// Only allowlisted signals can cause retries. The downloader's raw errors can
// contain account data, paths and signed URLs. Never forward them to the UI.
type resolveIssue string

const (
	issueNetwork   resolveIssue = "network"
	issueTimeout   resolveIssue = "timeout"
	issueServer    resolveIssue = "server"
	issueLimited   resolveIssue = "limited"
	issueLater     resolveIssue = "later"
	issueLogin     resolveIssue = "login"
	issueDenied    resolveIssue = "denied"
	issueMissing   resolveIssue = "missing"
	issueProtected resolveIssue = "protected"
)

func (i resolveIssue) temporary() bool {
	return i == issueNetwork || i == issueTimeout || i == issueServer
}

func (i resolveIssue) Error() string {
	switch i {
	case issueNetwork:
		return "网络连接中断或响应不完整，请检查网络后重试。"
	case issueTimeout:
		return "解析请求超时，请稍后重试。"
	case issueServer:
		return "网站服务暂时不可用，请稍后重试。"
	case issueLimited:
		return "站点请求过于频繁，请稍后再试。"
	case issueLater:
		return "网站要求稍后再试，已停止自动重试。"
	case issueLogin:
		return "网站要求登录或验证，请先确认登录状态。"
	case issueDenied:
		return "网站拒绝访问，请检查账号权限和观看限制。"
	case issueMissing:
		return "视频不存在或已下架，请检查原链接。"
	case issueProtected:
		return "视频受保护，无法保存。"
	}
	return resolveWarning
}

func httpIssue(status int) resolveIssue {
	switch status {
	case 401:
		return issueLogin
	case 403:
		return issueDenied
	case 404, 410:
		return issueMissing
	case 408, 504:
		return issueTimeout
	case 429:
		return issueLimited
	case 500, 502, 503:
		return issueServer
	}
	return ""
}

var errorURL = regexp.MustCompile(`https?://[^\s'"<>]+`)

// Require an explicit HTTP status or a recognizable transport failure.
// A generic extractor error alone is not enough evidence to repeat a request.
func websiteFailure(line, fallback string) (string, resolveIssue) {
	s := errorURL.ReplaceAllString(strings.ToLower(line), "")
	has := func(fragment string) bool { return strings.Contains(s, fragment) }
	var issue resolveIssue
	if m := downloadHTTPStatus.FindStringSubmatch(s); m != nil {
		status, _ := strconv.Atoi(m[1])
		issue = httpIssue(status)
		if issue == "" {
			return reason(s, fallback), ""
		}
	}
	switch {
	case issue == issueLimited || has("too many requests") || has("rate limit"):
		issue = issueLimited
	case issue != "" && !issue.temporary():
		return issue.Error(), issue
	case has("retry-after"):
		issue = issueLater
	case has("unsupported url"), has("not a valid url"), has("requested format is not available"):
		return reason(s, fallback), ""
	case has("drm"):
		issue = issueProtected
	case has("sign in"), has("log in"), has("login"), has("unauthorized"), has("captcha"):
		issue = issueLogin
	case has("private video"), has("forbidden"), has("permission denied"), has("access denied"), has("geo-restricted"):
		issue = issueDenied
	case has("video has been removed"), has("video has been deleted"):
		issue = issueMissing
	case issue != "":
		return issue.Error(), issue
	case has("timed out"), has("timeout"):
		issue = issueTimeout
	case transportFailure(s):
		issue = issueNetwork
	default:
		return reason(s, fallback), ""
	}
	return issue.Error(), issue
}

func transportFailure(s string) bool {
	for _, part := range []string{"connection reset", "connection refused", "connection aborted", "connection closed",
		"remote end closed", "remote disconnected", "network is unreachable", "network error", "network unreachable",
		"unable to connect to proxy", "failed to establish a new connection", "network is down", "internet disconnected",
		"getaddrinfo", "failed to resolve", "name resolution", "name or service not known",
		"incomplete read", "incompleteread", "unexpected eof", "bytes read,", "winerror 10054", "winerror 10060", "winerror 10061"} {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}
