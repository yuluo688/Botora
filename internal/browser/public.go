package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"botora/internal/sites"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

type PublicPage struct {
	page      *Page
	site      sites.Site
	main      cdp.FrameID
	requested atomic.Pointer[string]
	response  atomic.Pointer[publicResponse]
	redirect  atomic.Pointer[error]
	exact     atomic.Bool
	assets    *assetClient
	assetLoad atomic.Pointer[assetLoad]
	// The Fetch handler goroutine owns the navigation chain.
	redirects     int
	activeURL     *string
	activeRequest fetch.RequestID
	readSelector  string // nonempty only for one exact post-login read
	loginEntry    string // exact redirect that the anonymous task must not follow
	authorized    *authorizedRender
}

var ErrPublicAccessGate = errors.New("站点要求登录或访客验证；未读取正文，也未尝试绕过验证")

type publicLoginRedirect struct{ destination string }

func (e publicLoginRedirect) Error() string {
	return "站点跳转到登录或访客验证页；未读取正文，也未尝试绕过验证"
}
func (e publicLoginRedirect) Unwrap() error { return ErrPublicAccessGate }

// Only an explicit HTTP 401 or a redirect to the configured login entry is
// eligible. Rate limits, generic forbidden responses and challenges are not.
func MayRequestLogin(err error, entry string) bool {
	var redirect publicLoginRedirect
	return errors.Is(err, errPublicUnauthorized) || errors.As(err, &redirect) && redirect.destination == entry
}

var (
	errPublicUnauthorized = publicAccessError("站点返回 HTTP 401，限制了匿名访问；未读取正文")
	errPublicForbidden    = publicAccessError("站点返回 HTTP 403，限制了匿名访问；未读取正文")
)

// This only offers a human choice after deployment has already authorized a
// dynamic read scope. A 403 does not establish that the site requires login.
func MayOfferScopedLogin(err error, entry string) bool {
	return MayRequestLogin(err, entry) || errors.Is(err, errPublicForbidden)
}

type publicAccessError string

func (e publicAccessError) Error() string { return string(e) }
func (e publicAccessError) Unwrap() error { return ErrPublicAccessGate }

type publicResponse struct {
	loader cdp.LoaderID
	url    string
	status int64
	html   bool
}

type PublicLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type PublicView struct {
	URL       string       `json:"url"`
	Title     string       `json:"title"`
	Text      string       `json:"text"`
	Headings  []string     `json:"headings,omitempty"`
	BodyLines []string     `json:"body_lines,omitempty"`
	ItemPage  bool         `json:"item_page,omitempty"`
	Links     []PublicLink `json:"links"`
	ScrollY   int          `json:"scroll_y"`
}

func (v *PublicPage) Close() { v.page.Close() }

// NewPublicPage renders public HTML and site scripts. Script resources and
// anonymous reads are bounded; only the task can open a new main document.
func (g *Group) NewPublicPage(ctx context.Context, site sites.Site) (*Page, *PublicPage, error) {
	return g.newDocumentPage(ctx, site, "", "", nil)
}

func (g *Group) NewLoginAwarePublicPage(ctx context.Context, site sites.Site, entry string) (*Page, *PublicPage, error) {
	if login, ok := sites.LoginEntry(entry); !ok || login.Name != site.Name {
		return nil, nil, errors.New("指定登录入口不在公开浏览页面的站点范围内")
	}
	return g.newDocumentPage(ctx, site, "", entry, nil)
}

func (g *Group) newDocumentPage(ctx context.Context, site sites.Site, selector, entry string, authorized *authorizedRender) (*Page, *PublicPage, error) {
	guard, done := context.WithTimeout(ctx, 4*time.Second)
	_, err := cdp.Call(guard, chromedp.FromContext(g.root).Browser, cdpbrowser.SetDownloadBehavior, cdpbrowser.SetDownloadBehaviorParams{
		Behavior:         cdpbrowser.SetDownloadBehaviorBehaviorDeny,
		BrowserContextID: g.isolation,
	})
	done()
	if err != nil {
		return nil, nil, err
	}
	width, height := Width, Height
	if selector == "" || authorized != nil {
		width, height = PublicWidth, PublicHeight
	}
	p, err := g.newTab(ctx, width, height)
	if err != nil {
		return nil, nil, err
	}
	v := &PublicPage{page: p, site: site, readSelector: selector, loginEntry: entry, authorized: authorized}
	if selector == "" || authorized != nil {
		v.assets = g.assets
	}
	if err := p.run(ctx, 5*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		root, err := cdp.Call(c, t, page.GetFrameTree, cdp.Empty{})
		if err != nil {
			return err
		}
		v.main = root.FrameTree.Frame.ID
		return nil
	})); err != nil {
		p.Close()
		return nil, nil, err
	}
	paused := make(chan *fetch.EventRequestPaused, 256)
	overloaded := make(chan struct{}, 1)
	_ = chromedp.Listen(p.ctx, func(e any) {
		switch e := e.(type) {
		case *fetch.EventRequestPaused:
			select {
			case paused <- e:
			default:
				select {
				case overloaded <- struct{}{}:
				default:
				}
			}
		case *network.EventResponseReceived:
			if e.Type == network.ResourceTypeDocument && e.FrameID == v.main && e.Response != nil {
				v.response.Store(&publicResponse{e.LoaderID, e.Response.URL, e.Response.Status, e.Response.MimeType == "text/html"})
			}
		}
		if v.assets != nil {
			if _, ok := e.(*page.EventJavascriptDialogOpening); ok {
				go func() {
					_ = p.run(p.ctx, time.Second, cdpDo(page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: false}))
				}()
			}
		}
	})
	go func() {
		session := chromedp.FromContext(p.ctx).Target
		for {
			select {
			case <-p.ctx.Done():
				return
			case <-overloaded:
				return // Leave excess requests paused; never bypass the rule.
			case r := <-paused:
				if r.ResourceType != network.ResourceTypeDocument && v.serveAsset(p.ctx, session, r) {
					continue
				}
				allowed := v.allowRequest(r)
				if allowed && v.assets != nil {
					v.serveDocument(p.ctx, session, r)
					continue
				}
				c, done := context.WithTimeout(p.ctx, 2*time.Second)
				if allowed {
					_, _ = cdp.Call(c, session, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: r.RequestID}) // exact, authorized private GET only
				} else {
					_, _ = cdp.Call(c, session, fetch.FailRequest, fetch.FailRequestParams{RequestID: r.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
				}
				done()
			}
		}
	}()
	if err := p.run(ctx, 5*time.Second,
		cdpDo(emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: v.assets == nil}),
		cdpDo(network.SetBypassServiceWorker, network.SetBypassServiceWorkerParams{Bypass: true}),
		cdpDo(network.SetCacheDisabled, network.SetCacheDisabledParams{CacheDisabled: true}),
		cdpDo(network.SetBlockedURLs, network.SetBlockedURLsParams{
			URLPatterns: []*network.BlockPattern{
				{URLPattern: "ws://*/*", Block: true},
				{URLPattern: "wss://*/*", Block: true},
			},
		}),
		cdpDo(fetch.Enable, fetch.EnableParams{}),
	); err != nil {
		p.Close()
		return nil, nil, err
	}
	return p, v, nil
}

// Use a separate JS world so the page cannot replace the built-ins used by
// Botora's fixed observation expressions (which still read the shared DOM).
func evalPublic[T any](v *PublicPage, ctx context.Context, timeout time.Duration, expression string) (T, error) {
	return pageRun(ctx, v.page, timeout, evaluateIsolated[T]("botora-observation", &v.main, expression))
}

func (v *PublicPage) readOnlyGET(r *fetch.EventRequestPaused) bool {
	return r.FrameID == v.main && r.Request != nil && r.Request.Method == "GET" && !r.Request.HasPostData
}

func (v *PublicPage) allowRequest(r *fetch.EventRequestPaused) bool {
	if !v.readOnlyGET(r) {
		return false
	}
	switch r.ResourceType {
	case network.ResourceTypeDocument:
		address, ok := v.site.BrowseURL(r.Request.URL)
		requested := v.requested.Load()
		if requested == nil {
			return false
		}
		if v.readSelector != "" {
			if r.RedirectedRequestID != "" {
				err := errors.New("只读页面要求跳转，未继续访问")
				v.redirect.Store(&err)
				return false
			}
			if r.Request.URL != v.site.URL || v.activeURL == requested {
				return false
			}
			v.activeURL = requested
			return true
		}
		if r.RedirectedRequestID != "" {
			if v.activeURL != requested || r.RedirectedRequestID != v.activeRequest {
				return false
			}
			if v.loginEntry != "" && r.Request.URL == v.loginEntry {
				var err error = publicLoginRedirect{destination: v.loginEntry}
				v.redirect.Store(&err)
				return false
			}
			if !v.exact.Load() && ok && !sites.IsAccessPage("", address) && v.redirects < 3 && v.requested.CompareAndSwap(requested, &address) {
				v.redirects++
				v.activeURL, v.activeRequest = &address, r.RequestID
				return true
			}
			// Don't navigate to an unapproved redirect or keep its query.
			err := blockedRedirect(r.Request.URL)
			v.redirect.Store(&err)
			return false
		}
		if !ok || *requested != address || v.activeURL == requested {
			return false
		}
		v.activeURL, v.activeRequest, v.redirects = requested, r.RequestID, 0
		return true
	}
	return false
}

// OpenExact is for an already verified checkpoint. Even a same-host redirect
// is not a substitute for reopening that exact page.
func (v *PublicPage) OpenExact(ctx context.Context, address string) (PublicView, error) {
	v.exact.Store(true)
	defer v.exact.Store(false)
	return v.Open(ctx, address)
}

func (v *PublicPage) Open(ctx context.Context, raw string) (PublicView, error) {
	address, ok := v.site.BrowseURL(raw)
	if !ok || (v.readSelector != "" && address != v.site.URL) {
		return PublicView{}, errors.New("目标不在当前站点的公开页面范围内")
	}
	if sites.IsAccessPage("", address) {
		return PublicView{}, ErrPublicAccessGate
	}
	if v.loginEntry != "" && address == v.loginEntry {
		return PublicView{}, ErrPublicAccessGate
	}
	v.response.Store(nil)
	v.redirect.Store(nil)
	var load *assetLoad
	var endAuthorizedLoad func() bool
	if v.assets != nil {
		assetCtx, cancel := context.WithCancel(v.page.ctx)
		if v.authorized != nil {
			endAuthorizedLoad = context.AfterFunc(ctx, cancel)
		}
		load = &assetLoad{ctx: assetCtx, cancel: cancel}
		if prior := v.assetLoad.Swap(load); prior != nil {
			prior.cancel()
		}
	}
	v.requested.Store(&address)
	// A canceled CDP command does not necessarily stop the underlying load.
	// Stop it before returning to the task's takeover gate on any failure.
	complete := false
	defer func() {
		v.requested.Store(nil)
		if endAuthorizedLoad != nil {
			load.cancel()
			endAuthorizedLoad()
		}
		if !complete {
			if load != nil {
				load.cancel()
			}
			_ = v.page.run(v.page.ctx, 2*time.Second, cdpDo(page.StopLoading, cdp.Empty{}))
		}
	}()
	var navErr = errors.New("导航未完成")
	loader, err := pageRun(ctx, v.page, 12*time.Second, func(c context.Context, t *chromedp.Target) (cdp.LoaderID, error) {
		nav, err := cdp.Call(c, t, page.Navigate, page.NavigateParams{URL: address})
		if err != nil {
			return nav.LoaderID, err
		}
		if nav.IsDownload {
			return nav.LoaderID, errors.New("不允许下载文件")
		}
		if nav.ErrorText != "" {
			return nav.LoaderID, fmt.Errorf("导航失败：%s", nav.ErrorText)
		}
		return nav.LoaderID, nil
	})
	if err != nil {
		if target := v.redirect.Load(); target != nil {
			return PublicView{}, *target
		}
		if r := v.response.Load(); r != nil && r.loader == loader && r.status >= 400 {
			return PublicView{}, publicHTTPError(r.status)
		}
		return PublicView{}, fmt.Errorf("公开页面无法打开：%w", err)
	}
	ready, done := context.WithTimeout(ctx, 14*time.Second)
	defer done()
	settled := false
	for {
		if target := v.redirect.Load(); target != nil {
			return PublicView{}, *target
		}
		var status int64
		final := v.requested.Load()
		r := v.response.Load()
		if final != nil && r != nil && r.loader == loader && r.url == *final {
			status = r.status
		}
		if status >= 400 {
			return PublicView{}, publicHTTPError(status)
		}
		if status >= 200 && status < 300 {
			if !r.html {
				return PublicView{}, errors.New("站点未返回公开 HTML 页面")
			}
			if !settled && load != nil {
				v.waitPresentation(ready, 850*time.Millisecond)
				settled = true
			}
			view, err := v.Inspect(ready)
			if errors.Is(err, ErrPublicAccessGate) {
				return PublicView{}, err
			}
			if err == nil && view.URL == *final {
				complete = true
				return view, nil
			}
			if err == nil {
				err = errors.New("当前页面与目标不符")
			}
			navErr = err
		}
		select {
		case <-ready.Done():
			return PublicView{}, fmt.Errorf("网页未提供可读的公开内容（HTTP %d）：%w", status, navErr)
		case <-time.After(180 * time.Millisecond):
		}
	}
}

func publicHTTPError(status int64) error {
	if status == 401 {
		return errPublicUnauthorized
	}
	if status == 403 {
		return errPublicForbidden
	}
	if status == 429 {
		return publicAccessError(fmt.Sprintf("站点返回 HTTP %d，限制了匿名访问；未读取正文", status))
	}
	return fmt.Errorf("站点返回 HTTP %d", status)
}

func blockedRedirect(raw string) error {
	u, err := url.Parse(raw)
	if err == nil {
		where := strings.ToLower(u.Hostname() + "/" + u.Path)
		for _, indicator := range []string{"passport", "visitor", "login", "signin", "verify", "captcha", "challenge", "oauth"} {
			if strings.Contains(where, indicator) {
				return publicAccessError("站点跳转到登录或访客验证页；未读取正文，也未尝试绕过验证")
			}
		}
	}
	return errors.New("原地址返回了重定向；本次没有访问跳转后的页面或读取正文")
}

// Inspect executes only this fixed observation, never JavaScript supplied by a
// model or returned by the site. Read one viewport plus a bounded link list.
func (v *PublicPage) Inspect(ctx context.Context) (PublicView, error) {
	if v.readSelector != "" {
		return v.inspectLoginRead(ctx)
	}
	raw, err := evalPublic[PublicView](v, ctx, 3*time.Second, `(() => {
	 const y = Math.round(scrollY), end = innerHeight + 280;
	 const onscreen = el => {const r=el.getBoundingClientRect();return r.width>0&&r.height>0&&r.bottom>=0&&r.top<=end&&r.right>0&&r.left<innerWidth&&getComputedStyle(el).visibility==='visible'};
	 const visibleText = el => (el.innerText || '').trim().replace(/\s+/g,' ');
	 const label = el => (visibleText(el) || el.getAttribute('aria-label') || '').slice(0,120);
	 const root = document.querySelector('main,[role=main]') || document.body;
	 if (!root) return {};
	 const parts = Array.from(root.querySelectorAll('h1,h2,h3,h4,p,a,li')).slice(0,1800).filter(onscreen).slice(0,100).map(label).filter(Boolean);
	 const headings = Array.from(root.querySelectorAll('h1,h2,[role=heading]')).slice(0,30).filter(onscreen).map(el=>visibleText(el).slice(0,160)).filter(Boolean);
	 const articles = root.querySelectorAll('article,[role=article]');
	 const primary = articles.length===1 ? articles[0] : root;
	 const declared = /^(article|news|blog|post)(\.|$)/i.test(document.querySelector('meta[property="og:type"]')?.content || '');
	 const itemPage = declared || articles.length===1 || Boolean(root.querySelector('[itemprop=articleBody]'));
	 const body = itemPage ? Array.from(primary.querySelectorAll('p,blockquote,[itemprop=articleBody]')).slice(0,1800).filter(el=>!el.closest('nav,header,footer,aside,form,[role=navigation]')&&onscreen(el)).slice(0,18).map(el=>visibleText(el).slice(0,400)).filter(Boolean) : [];
	 const links = Array.from(document.querySelectorAll('a[href]:not([download])')).slice(0,1600).filter(onscreen).map(a=>({label:label(a),url:a.href})).filter(x=>x.label&&x.url).slice(0,96);
	 return {url:location.href,title:document.title.trim().slice(0,140),
	  text:parts.length?[...new Set(parts)].join('\n').slice(0,2400):(root.innerText||'').trim().slice(0,1100), headings, body_lines:[...new Set(body)], item_page:itemPage, links, scroll_y:y};
	})()`)
	if err != nil {
		return PublicView{}, err
	}
	u, ok := v.site.BrowseURL(raw.URL)
	if !ok {
		return PublicView{}, errors.New("当前不是受支持的公开页面")
	}
	r := v.response.Load()
	if r == nil || r.url != u || r.status < 200 || r.status >= 300 || !r.html {
		return PublicView{}, errors.New("当前页面未获得有效的 HTTP 响应")
	}
	if sites.IsAccessPage(raw.Title, u) {
		return PublicView{}, ErrPublicAccessGate
	}
	if v.loginEntry != "" && u == v.loginEntry {
		return PublicView{}, ErrPublicAccessGate
	}
	if raw.Title == "" || strings.TrimSpace(raw.Text) == "" {
		return PublicView{}, errors.New("页面还没有可读正文")
	}
	view := raw
	view.URL = u
	view.Links = nil
	seen := map[string]bool{u: true}
	for _, link := range raw.Links {
		address, ok := v.site.BrowseURL(link.URL)
		if ok && !seen[address] && !sites.IsAccessPage("", address) {
			seen[address] = true
			view.Links = append(view.Links, PublicLink{link.Label, address})
			if len(view.Links) == 24 {
				break
			}
		}
	}
	return view, nil
}

func (v *PublicPage) Scroll(ctx context.Context, down bool) (PublicView, error) {
	command := `scrollBy({top: -Math.round(innerHeight * .82), behavior: 'instant'})`
	if down {
		command = `scrollBy({top: Math.round(innerHeight * .82), behavior: 'instant'})`
	}
	if _, err := evalPublic[chromedp.Void](v, ctx, 3*time.Second, command); err != nil {
		return PublicView{}, err
	}
	return v.Inspect(ctx)
}

// Screenshot accepts only an anonymous target whose validated document and
// viewport remain the same across capture. Callers hold the task gate.
func (v *PublicPage) Screenshot(ctx context.Context, expected string) ([]byte, error) {
	if v.readSelector != "" || expected == "" {
		return nil, errors.New("仅可截取本轮已核对的匿名公开页面")
	}
	response := v.response.Load()
	v.waitPresentation(ctx, 1600*time.Millisecond)
	before, err := v.Inspect(ctx)
	if err != nil {
		return nil, err
	}
	if before.URL != expected {
		return nil, errors.New("截图页面与已核对的来源不同")
	}
	image, err := v.page.capture(ctx, 2*time.Second, 84)
	if errors.Is(err, errFrameTooLarge) {
		image, err = v.page.capture(ctx, 2*time.Second, 66)
	}
	if err != nil {
		return nil, err
	}
	after, err := v.Inspect(ctx)
	if err != nil {
		return nil, err
	}
	if v.response.Load() != response || before.URL != after.URL || before.Title != after.Title || before.Text != after.Text || before.ScrollY != after.ScrollY {
		return nil, errors.New("捕获时页面发生变化，未保存截图")
	}
	return image, nil
}

// WaitScrollLayout waits for room in the recorded direction, not for every
// asset to load. A public page can be readable before its layout settles.
// It does not perform or repeat the recorded action.
func (v *PublicPage) WaitScrollLayout(ctx context.Context, down bool) error {
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	room := `scrollY > 0`
	if down {
		room = `(document.scrollingElement?.scrollHeight ?? 0) - innerHeight - scrollY > 1`
	}
	for {
		ready, err := evalPublic[bool](v, ctx, 3*time.Second, room)
		if err != nil {
			return err
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// ResetLesson starts from the recorded address and an observed scroll origin. Reopening
// an unchanged URL can preserve scroll position in Chromium, so reset it explicitly.
func (v *PublicPage) ResetLesson(ctx context.Context) (PublicView, error) {
	start := v.site.URL
	view, err := v.Inspect(ctx)
	if err != nil || view.URL != start {
		view, err = v.Open(ctx, start)
		if err != nil {
			return PublicView{}, err
		}
	}
	if view.ScrollY == 0 {
		return view, nil
	}
	if _, err = evalPublic[chromedp.Void](v, ctx, 3*time.Second, `scrollTo({top: 0, behavior: 'instant'})`); err != nil {
		return PublicView{}, err
	}
	return v.Inspect(ctx)
}
