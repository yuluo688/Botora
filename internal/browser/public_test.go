package browser

import (
	"testing"

	"botora/internal/sites"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
)

func TestPublicPageRequestScope(t *testing.T) {
	site, _ := sites.PublicWeb("https://github.com/topics")
	const main cdp.FrameID = "main"
	v := PublicPage{site: site, main: main}
	start := site.URL
	v.requested.Store(&start)
	for _, tc := range []struct {
		name, method, url string
		kind              network.ResourceType
		frame             cdp.FrameID
		post, want        bool
	}{
		{"selected document", "GET", start, network.ResourceTypeDocument, main, false, true},
		{"not selected", "GET", start + "/go", network.ResourceTypeDocument, main, false, false},
		{"user action", "GET", "https://github.com/logout", network.ResourceTypeDocument, main, false, false},
		{"query", "GET", start + "?x=1", network.ResourceTypeDocument, main, false, false},
		{"submit", "POST", start, network.ResourceTypeDocument, main, true, false},
		{"GET with body", "GET", start, network.ResourceTypeDocument, main, true, false},
		{"subframe", "GET", start, network.ResourceTypeDocument, "sub", false, false},
		{"stylesheet", "GET", "https://github.com/a.css", network.ResourceTypeStylesheet, main, false, false},
		{"document host used as image", "GET", "https://github.com/logout", network.ResourceTypeImage, main, false, false},
		{"cross-site image", "GET", "https://www.zhihu.com/a.png", network.ResourceTypeImage, main, false, false},
		{"script", "GET", "https://github.githubassets.com/a.js", network.ResourceTypeScript, main, false, false},
		{"fetch", "GET", start, network.ResourceTypeFetch, main, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &fetch.EventRequestPaused{FrameID: tc.frame, ResourceType: tc.kind, Request: &network.Request{URL: tc.url, Method: tc.method, HasPostData: tc.post}}
			if v.allowRequest(req) != tc.want {
				t.Fatal("incorrect request policy")
			}
		})
	}
	v.requested.Store(nil)
	if v.allowRequest(&fetch.EventRequestPaused{FrameID: main, ResourceType: network.ResourceTypeDocument, Request: &network.Request{URL: start, Method: "GET"}}) {
		t.Fatal("unsolicited document allowed")
	}
}

func TestGeneralWebRedirectsRemainInScope(t *testing.T) {
	site, ok := sites.PublicWeb("https://www.iana.org/start")
	if !ok {
		t.Fatal("invalid test site")
	}
	const main cdp.FrameID = "main"
	request := func(address string, redirected bool) *fetch.EventRequestPaused {
		r := &fetch.EventRequestPaused{RequestID: "prior", FrameID: main, ResourceType: network.ResourceTypeDocument, Request: &network.Request{URL: address, Method: "GET"}}
		if redirected {
			r.RequestID = "next"
			r.RedirectedRequestID = "prior"
		}
		return r
	}
	for _, tc := range []struct {
		name, to, message string
		allowed           bool
	}{
		{"same host", "https://www.iana.org/next", "", true},
		{"different host", "https://iana.org/next", "原地址返回了重定向；本次没有访问跳转后的页面或读取正文", false},
		{"query", "https://www.iana.org/next?q=private", "原地址返回了重定向；本次没有访问跳转后的页面或读取正文", false},
		{"login", "https://www.iana.org/login?token=private", "站点跳转到登录或访客验证页；未读取正文，也未尝试绕过验证", false},
		{"same-host verification", "https://www.iana.org/verify.html", "站点跳转到登录或访客验证页；未读取正文，也未尝试绕过验证", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := PublicPage{site: site, main: main}
			start := site.URL
			v.requested.Store(&start)
			if !v.allowRequest(request(start, false)) {
				t.Fatal("did not allow explicit first navigation")
			}
			stale := request(tc.to, true)
			stale.RedirectedRequestID = "stale"
			if v.allowRequest(stale) || v.redirect.Load() != nil {
				t.Fatal("accepted or reported an unrelated navigation")
			}
			if v.allowRequest(request(tc.to, true)) != tc.allowed {
				t.Fatal("incorrect redirect scope")
			}
			if tc.allowed {
				if *v.requested.Load() != tc.to || v.redirect.Load() != nil {
					t.Fatal("allowed redirect did not update observed destination")
				}
			} else if *v.requested.Load() != start || v.redirect.Load() == nil || (*v.redirect.Load()).Error() != tc.message {
				t.Fatal("blocked redirect did not preserve the approved URL and emit a safe diagnostic")
			}
		})
	}
}

func TestLoginReadAllowsOnlyOneExactMainDocument(t *testing.T) {
	site, _ := sites.PublicWeb("https://example.org/report")
	const entry = "https://example.org/login"
	if !MayRequestLogin(publicHTTPError(401), entry) || MayRequestLogin(publicHTTPError(403), entry) || MayRequestLogin(publicHTTPError(429), entry) || MayRequestLogin(blockedRedirect("https://example.org/verify"), entry) {
		t.Fatal("non-login gate was eligible for handoff")
	}
	if !MayOfferScopedLogin(publicHTTPError(403), entry) || MayOfferScopedLogin(publicHTTPError(429), entry) || MayOfferScopedLogin(blockedRedirect("https://example.org/verify"), entry) {
		t.Fatal("invalid dynamic-scope sign-in option")
	}
	const main cdp.FrameID = "main"
	v := PublicPage{site: site, main: main, readSelector: "#report"}
	v.requested.Store(&site.URL)
	request := func(method, address string, resource network.ResourceType, frame cdp.FrameID) *fetch.EventRequestPaused {
		return &fetch.EventRequestPaused{RequestID: "one", FrameID: frame, ResourceType: resource, Request: &network.Request{Method: method, URL: address}}
	}
	for _, r := range []*fetch.EventRequestPaused{
		request("POST", site.URL, network.ResourceTypeDocument, main),
		request("GET", site.URL, network.ResourceTypeDocument, "subframe"),
		request("GET", site.URL+"?extra=1", network.ResourceTypeDocument, main),
		request("GET", entry, network.ResourceTypeDocument, main),
		request("GET", site.URL, network.ResourceTypeImage, main),
	} {
		if v.allowRequest(r) {
			t.Fatal("out-of-scope request allowed", r.Request.Method, r.Request.URL, r.ResourceType)
		}
	}
	first := request("GET", site.URL, network.ResourceTypeDocument, main)
	if !v.allowRequest(first) || v.allowRequest(first) {
		t.Fatal("expected exactly one document request")
	}
	repeat := request("GET", site.URL, network.ResourceTypeDocument, main)
	repeat.RequestID, repeat.RedirectedRequestID = "two", first.RequestID
	if v.allowRequest(repeat) || v.redirect.Load() == nil {
		t.Fatal("redirect was not blocked")
	}
}

func TestPresentationAssetScope(t *testing.T) {
	for _, tc := range []struct {
		page, asset string
		kind        network.ResourceType
		want        bool
	}{
		{"www.chinadaily.com.cn", "https://www.chinadaily.com.cn/assets/main.css", network.ResourceTypeStylesheet, true},
		{"www.chinadaily.com.cn", "https://img2.chinadaily.com.cn/picture.jpeg", network.ResourceTypeImage, true},
		{"www.chinadaily.com.cn", "https://img2.chinadaily.com.cn/style.css", network.ResourceTypeStylesheet, false},
		{"www.chinadaily.com.cn", "https://img2.chinadaily.com.cn/font.woff2", network.ResourceTypeFont, false},
		{"www.chinadaily.com.cn", "https://www.chinadaily.com.cn/font.woff2", network.ResourceTypeFont, true},
		{"news.example.org", "https://news.example.org/picture.png", network.ResourceTypeScript, false},
		{"news.example.org", "https://static.example.net/site.js?v=4", network.ResourceTypeScript, true},
		{"news.example.org", "https://news.example.org/api/feed?q=4", network.ResourceTypeFetch, true},
		{"news.example.org", "https://api.example.net/api/feed?q=4", network.ResourceTypeFetch, false},
		{"news.example.org", "https://news.example.org/logout/script.js", network.ResourceTypeScript, false},
		{"news.example.org", "https://127.0.0.1/app.js", network.ResourceTypeScript, false},
		{"news.example.org", "https://news.example.org/picture.svg", network.ResourceTypeImage, false},
		{"news.example.org", "https://news.example.org/picture.png?v=1", network.ResourceTypeImage, false},
		{"news.example.org", "https://news.example.org/picture.png#one", network.ResourceTypeImage, false},
		{"news.example.org", "https://news.example.org:444/picture.png", network.ResourceTypeImage, false},
		{"news.example.org", "https://img.example.org/logout/picture.png", network.ResourceTypeImage, false},
		{"news.example.org", "https://tracker.example.com/picture.png", network.ResourceTypeImage, false},
		{"news.example.org", "https://img.example.org.bad.com/picture.png", network.ResourceTypeImage, false},
		{"a.github.io", "https://b.github.io/picture.png", network.ResourceTypeImage, false},
	} {
		if _, _, ok := publicAsset(tc.page, tc.asset, tc.kind); ok != tc.want {
			t.Errorf("page %s resource %s %s: allow=%v", tc.page, tc.kind, tc.asset, ok)
		}
	}
}
