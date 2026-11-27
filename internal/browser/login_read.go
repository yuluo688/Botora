package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"botora/internal/sites"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
)

// ReadAfterLogin moves only matching, first-party HTTPS HttpOnly cookies into
// a new disposable context. The human browser (including scripts, storage and
// other pages) is closed before the exact read. Neither cookies nor a browser
// handle leave this package, and the read context closes before model execution.
func (s *ProfileSession) ReadAfterLogin(ctx context.Context, m *Manager, site sites.Site, selector string) (PublicView, error) {
	defer s.Close()
	validated, ok := sites.PublicWeb(site.URL)
	if !ok || validated != site || site.Name != s.host || !sites.LoginReadSelector(selector) {
		return PublicView{}, errors.New("登录交还的页面不在授权范围内")
	}
	var cookies []*network.CookieParam
	var bytes int
	err := s.run(ctx, 4*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		got, err := cdp.Call(c, t, network.GetCookies, network.GetCookiesParams{URLs: []string{site.URL}})
		if err != nil {
			return err
		}
		for _, cookie := range got.Cookies {
			if !cookie.Secure || !cookie.HTTPOnly || cookie.Domain != site.Name || cookie.PartitionKey != nil || cookie.PartitionKeyOpaque || cookie.Value == "" {
				continue
			}
			bytes += len(cookie.Name) + len(cookie.Value) + len(cookie.Path)
			if len(cookies) >= 24 || bytes > 16<<10 {
				return errors.New("登录资料超出本次读取限额")
			}
			param := &network.CookieParam{URL: site.URL, Name: cookie.Name, Value: cookie.Value,
				Path: cookie.Path, Secure: true, HTTPOnly: true, SameSite: cookie.SameSite}
			if !cookie.Session {
				param.Expires = cdp.TimeSinceEpoch(int64(cookie.Expires))
			}
			cookies = append(cookies, param)
		}
		return nil
	}))
	if err != nil || len(cookies) == 0 || s.Finish() != nil {
		return PublicView{}, errors.New("没有可用于指定页面的临时登录会话")
	}
	g, err := m.NewWebGroup(ctx, site)
	if err != nil {
		return PublicView{}, err
	}
	defer g.Close()
	p, tab, err := g.newDocumentPage(ctx, site, selector, "", nil)
	if err != nil {
		return PublicView{}, err
	}
	defer p.Close()
	if err = p.run(ctx, 4*time.Second, cdpDo(network.SetCookies, network.SetCookiesParams{Cookies: cookies})); err != nil {
		return PublicView{}, err
	}
	view, err := tab.Open(ctx, site.URL)
	if err != nil {
		return PublicView{}, err
	}
	for _, cookie := range cookies {
		if strings.Contains(view.Text, cookie.Value) {
			return PublicView{}, errors.New("指定内容含有会话数据，未提供给模型")
		}
	}
	return view, nil
}

type authorizedRender struct {
	host, entry, jsonPrefix string
	cookies                 []*http.Cookie
}

func (a *authorizedRender) addCookies(req *http.Request) bool {
	if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Host != a.host || req.URL.User != nil {
		return false
	}
	for _, c := range a.cookies {
		path, prefix := req.URL.EscapedPath(), c.Path
		if (c.Expires.IsZero() || time.Now().Before(c.Expires)) && (path == prefix || strings.HasPrefix(path, strings.TrimSuffix(prefix, "/")+"/")) {
			req.AddCookie(c)
		}
	}
	return req.Header.Get("Cookie") != ""
}

// RenderAfterLogin closes the human tab before creating a fresh renderer.
// Only HTTPS HttpOnly cookies can be used by the internal HTTP client, on
// the exact document and explicitly configured first-party JSON routes. The
// renderer never gets cookies, human storage, inputs or navigation history.
func (s *ProfileSession) RenderAfterLogin(ctx context.Context, m *Manager, entry string, site sites.Site, prefix, selector, jsonPrefix string) (PublicView, error) {
	defer s.Close()
	validated, ok := sites.LoginRead(entry, site.URL)
	if !ok || validated != site || site.Name != s.host || !sites.InLoginReadPrefix(site, prefix) || !sites.LoginReadSelector(selector) || (jsonPrefix != "" && !sites.LoginReadPrefix(jsonPrefix)) {
		return PublicView{}, errors.New("登录交还的页面不在授权范围内")
	}
	a := &authorizedRender{host: site.Name, entry: entry, jsonPrefix: jsonPrefix}
	err := s.run(ctx, 4*time.Second, chromedp.Func(func(c context.Context, _ *chromedp.Target) error {
		got, err := cdp.Call(c, chromedp.FromContext(c).Browser, storage.GetCookies, storage.GetCookiesParams{})
		if err != nil {
			return err
		}
		var bytes int
		for _, cookie := range got.Cookies {
			domain := strings.TrimPrefix(cookie.Domain, ".")
			matches := cookie.Domain == site.Name || strings.HasPrefix(cookie.Domain, ".") && (domain == site.Name || strings.HasSuffix(site.Name, "."+domain)) && firstParty(site.Name, domain)
			if !matches || !cookie.Secure || !cookie.HTTPOnly || cookie.PartitionKey != nil || cookie.PartitionKeyOpaque || cookie.Value == "" || !strings.HasPrefix(cookie.Path, "/") {
				continue
			}
			param := &http.Cookie{Name: cookie.Name, Value: cookie.Value, Path: cookie.Path}
			if !cookie.Session {
				param.Expires = time.Unix(int64(cookie.Expires), 0)
			}
			if param.Valid() != nil {
				continue
			}
			bytes += len(cookie.Name) + len(cookie.Value) + len(cookie.Path)
			if len(a.cookies) >= 24 || bytes > 16<<10 {
				return errors.New("登录资料超出本次读取限额")
			}
			a.cookies = append(a.cookies, param)
		}
		return nil
	}))
	sort.SliceStable(a.cookies, func(i, j int) bool { return len(a.cookies[i].Path) > len(a.cookies[j].Path) })
	address, _ := url.Parse(site.URL)
	if err != nil || s.Finish() != nil || !a.addCookies(&http.Request{Method: http.MethodGet, URL: address, Header: make(http.Header)}) {
		return PublicView{}, errors.New("没有可用于指定页面的临时登录会话")
	}
	g, err := m.newWebGroup(ctx, site, true)
	if err != nil {
		return PublicView{}, err
	}
	defer g.Close()
	p, tab, err := g.newDocumentPage(ctx, site, selector, "", a)
	if err != nil {
		return PublicView{}, err
	}
	defer p.Close()
	view, err := tab.OpenExact(ctx, site.URL)
	if err != nil {
		return PublicView{}, err
	}
	for _, cookie := range a.cookies {
		if strings.Contains(view.Text, cookie.Value) {
			return PublicView{}, errors.New("指定内容含有会话数据，未提供给模型")
		}
	}
	return view, nil
}

func (v *PublicPage) inspectLoginRead(ctx context.Context) (PublicView, error) {
	selector, _ := json.Marshal(v.readSelector)
	staticOnly := "true"
	if v.authorized != nil {
		staticOnly = "false"
	}
	view, err := evalPublic[PublicView](v, ctx, 3*time.Second, `(() => {
	 const meta = {url:location.href,title:document.title.slice(0,140)};
	 const matches = document.querySelectorAll(`+string(selector)+`);
	 if (matches.length !== 1) return meta;
	 const root = matches[0];
	 if (`+staticOnly+` && root.querySelector('form,input,textarea,select,[contenteditable],iframe')) return meta;
	 const visible = el => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0 && r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth && el.checkVisibility({visibilityProperty:true,opacityProperty:true}); };
	 const blocked = '[hidden],[aria-hidden="true"],form,[contenteditable],nav,aside,footer,[aria-busy="true"],[role="dialog"],dialog,input,textarea,select,button,iframe,script,style,template,noscript';
	 if (!visible(root) || root.closest(blocked) || document.querySelector('dialog:modal')) return meta;
	 const markers = '[aria-busy="true"],[class*="skeleton" i],[class*="shimmer" i]';
	 if (!`+staticOnly+` && [...root.querySelectorAll(markers)].slice(0,80).some(visible)) return meta;
	 const parts = [], body = [];
	 let budget = 1800;
	 for (const el of [...root.querySelectorAll('h1,h2,h3,p,li,blockquote,td')].slice(0,160)) {
	  if (!visible(el) || el.closest(blocked)) continue;
	  const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
	  let text = '';
	  for (let n; budget > 0 && text.length < 400 && (n = walk.nextNode()); budget--) {
	   const parent = n.parentElement;
	   if (!parent || parent.closest(blocked) || !parent.checkVisibility({visibilityProperty:true,opacityProperty:true})) continue;
	   text += n.data.slice(0,400);
	  }
	  text = text.trim().replace(/\s+/g,' ').slice(0,400);
	  if (text && !parts.includes(text)) {
	   parts.push(text);
	   if (!/^H[1-3]$/.test(el.tagName) && text.length>=8) body.push(text);
	  }
	  if (parts.join('\n').length >= 2000) break;
	  if (budget <= 0) break;
	 }
	 const text = parts.join('\n').slice(0,2200);
	 const lines = body.filter(line=>text.includes(line));
	 return {...meta,text,body_lines:lines};
	})()`)
	r := v.response.Load()
	if err == nil && view.URL == v.site.URL && sites.IsAccessPage(view.Title, view.URL) {
		return PublicView{}, ErrPublicAccessGate
	}
	if err != nil || view.URL != v.site.URL || r == nil || r.url != view.URL || r.status < 200 || r.status >= 300 || !r.html || view.Text == "" {
		return PublicView{}, errors.New("指定区域未提供可核对的只读正文")
	}
	if len(view.BodyLines) == 0 {
		return PublicView{}, errors.New("授权区域还没有可核对的正文")
	}
	view.Title = "" // Only the selector's text is released, never the title.
	return view, nil
}
