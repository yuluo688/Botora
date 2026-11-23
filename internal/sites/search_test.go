package sites

import (
	"strings"
	"testing"
)

func TestSearchResultsUseOnlySafeObservedLinks(t *testing.T) {
	results, err := parseResults(strings.NewReader(`<rss><channel>
<item><title>示例站介绍</title><link>https://other.org/wiki/Example</link><description>https://ignored.org/</description></item>
<item><title>登录 - 示例站</title><link>https://pass.example.org/</link></item>
<item><title>示例站 - 欢迎</title><link>https://www.example.org/</link></item>
<item><title>重复</title><link>https://www.example.org/</link></item>
<item><title>示例站访客页面</title><link>https://www.example.org/login.php/</link></item>
<item><title>真实文章</title><link>https://example.org/stories/10</link></item>
<item><title>外站文章</title><link>https://example.org.other.org/stories/10</link></item>
<item><title>不安全</title><link>https://example.org/?q=secret</link></item>
<item><title>不安全</title><link>https://127.0.0.1/</link></item>
</channel></rss>`))
	if err != nil || len(results) != 4 {
		t.Fatal(results, err)
	}
	for i, addr := range []string{"https://other.org/wiki/Example", "https://www.example.org/", "https://example.org/stories/10", "https://example.org.other.org/stories/10"} {
		if results[i].Site.URL != addr {
			t.Fatal(results)
		}
	}
}

func TestSecondarySearchKeepsDirectLinksButNotTrackingOrSnippets(t *testing.T) {
	results, err := parseSecondary(strings.NewReader(`<ul class="result">
<li><h3 class="res-title"><a href="https://www.so.com/link?m=tracking" data-mdurl="https://www.example.org/user/one">曲<em>奇</em>菌的主页</a></h3><p>https://example.net/</p></li>
<li><h3 class="res-title"><a href="https://www.so.com/link?m=tracking">不能跟踪</a></h3></li>
<li><h3 class="res-title"><a data-mdurl="https://127.0.0.1/private">不安全</a></h3></li>
<li><h3 class="res-title"><a href="https://www.example.org/user/two">曲奇菌的主页</a></h3></li>
</ul>`))
	if err != nil || len(results) != 2 || results[0].Title != "曲奇菌的主页" || results[0].Site.URL != "https://www.example.org/user/one" || results[1].Site.URL != "https://www.example.org/user/two" {
		t.Fatal(results, err)
	}
}

func TestSearchResponseWithoutUsableRSS(t *testing.T) {
	for _, raw := range []string{`<html><title>Verify</title></html>`, `<rss/>`, `<rss><channel>`, strings.Repeat(" ", searchLimit+1)} {
		if _, err := parseResults(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted an invalid or oversized search response")
		}
	}
	if results, err := parseResults(strings.NewReader(`<rss><channel></channel></rss>`)); err != nil || len(results) != 0 {
		t.Fatal(results, err)
	}
}
