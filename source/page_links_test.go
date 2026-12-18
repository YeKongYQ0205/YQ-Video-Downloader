package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

const anchorIndex = `<html><head><title>视频列表</title></head><body>
    <a href="/ads">推广</a><a href="/list?page=5">下一页</a>
    <a href="/list?page=4#top">返回顶部</a>
    <a href="/first.mp4?x=1&amp;y=2"><img data-src="https://poster.test/a.jpg" alt="封面"></a>
    <a href="/first.mp4?x=1&amp;y=2">第一期</a>
    <a href="./second.webm#fragment" title="第二期">第二个</a>
    <a href="javascript:alert(1)">ignored</a>
    <a href="https://other.test/other.mp4">跨站</a>
    <a href="/watch?v=three">第三期</a>
    <a href="/song.mp3">音频</a>
    <script>const fake='<a href="/fake.mp4">script</a>'</script>
</body></html>`

func TestReadPageLinks(t *testing.T) {
	page, _ := url.Parse("https://host.test/list?page=4")
	found := readPageLinks(strings.NewReader(anchorIndex), page)
	if len(found.rows) != 3 || found.rows[0].target.url != "https://host.test/first.mp4?x=1&y=2" ||
		found.rows[0].item.Title != "第一期" || found.rows[0].item.Thumbnail != "https://poster.test/a.jpg" ||
		found.rows[1].item.Title != "第二期" || found.rows[1].target.url != "https://host.test/second.webm" ||
		found.rows[2].item.Title != "第三期" {
		t.Fatalf("bad results: %+v", found)
	}
}
func TestLocalAnchorIndex(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN to exercise a link-only index")
	}
	t.Setenv("NO_PROXY", "*")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/list?page=4" {
			t.Errorf("followed a link during search: %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, anchorIndex)
	}))
	defer server.Close()
	source := server.URL + "/list?page=4"
	result := inspect(t.Context(), locations{bin: bin}, videoTarget{url: source}, true, "best")
	if len(result.rows) != 3 || result.rows[0].item.Title != "第一期" {
		t.Fatal(result)
	}
	orig := inspection{rows: []candidate{{target: videoTarget{url: server.URL + "/watch?v=three"}, item: itemView{Title: "视频 three"}}}}
	merged := pageLinks(t.Context(), source, orig)
	if len(merged.rows) != 1 || merged.rows[0].item.Title != "第三期" {
		t.Fatal("incorrect enrichment", merged)
	}
}
