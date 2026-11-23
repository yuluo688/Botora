package sites

import (
	"net/netip"
	"testing"
)

func TestPublicDestinations(t *testing.T) {
	for _, host := range []string{"www.zhihu.com", "pbs.twimg.com", "avatars.githubusercontent.com", "github.com"} {
		if !PublicHostname(host) {
			t.Errorf("rejected %s", host)
		}
	}
	for _, host := range []string{"localhost", "github.com.localhost", "foo..x.com", "foo@bar.x.com", "127.0.0.1"} {
		if PublicHostname(host) {
			t.Errorf("allowed %s", host)
		}
	}
	for _, ip := range []string{"127.0.0.1", "::1", "169.254.169.254", "10.0.0.1", "198.18.0.53", "100.64.0.1", "::ffff:192.168.1.1", "fd00::1", "64:ff9b::a9fe:a9fe"} {
		if PublicIP(netip.MustParseAddr(ip)) {
			t.Errorf("allowed nonpublic %s", ip)
		}
	}
	if !PublicIP(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public v4 rejected")
	}
}

func TestExplicitLinksCollectsOnlySafeLiteralAuthorization(t *testing.T) {
	links := ExplicitLinks("请比较 https://IANA.org/domains/reserved，和 (https://example.org/)。不要发 https://127.0.0.1/admin 或 https://example.org/?token=123；也不传 https://example.org/%6Cogin")
	if len(links) != 2 || links[0].URL != "https://iana.org/domains/reserved" || links[1].URL != "https://example.org/" {
		t.Fatal(links)
	}
}

func TestScopedLoginDirectoryLimits(t *testing.T) {
	const host = "example.org"
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/read/article-1", true},
		{"/read/%E4%B8%AD", true},
		{"/read/", false},
		{"/reader/article-1", false},
		{"/read/verify", false},
		{"/read/logout", false},
		{"/read/..%3b/other", false},
		{"/read/..%2fother", false},
		{"/read/article?token=abc", false},
	} {
		if got := InLoginReadPrefix(Site{Name: host, URL: "https://" + host + tc.path}, "/read/"); got != tc.want {
			t.Errorf("%q: in directory=%v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestGeneralWebSiteOnlyAllowsSameHostPublicDocuments(t *testing.T) {
	site, ok := PublicWeb("https://www.iana.org/domains/reserved")
	if !ok {
		t.Fatal("invalid fixture")
	}
	if _, ok := site.BrowseURL("https://www.iana.org/domains/example"); !ok {
		t.Fatal("same-host public document rejected")
	}
	for _, address := range []string{"https://iana.org/", "https://www.iana.org/logout", "https://www.iana.org/article?draft=true", "https://www.iana.org/api#token", "file:///a", "https://www.iana.org/%2ffoo"} {
		if _, ok := site.BrowseURL(address); ok {
			t.Errorf("accepted %s", address)
		}
	}
}
