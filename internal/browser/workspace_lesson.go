package browser

import (
	"context"
	"errors"
	"strings"
	"time"

	"botora/internal/sites"
	"github.com/chromedp/chromedp"
)

// InspectWorkspaceSite reads the same bounded page data used by saved site
// workflows from a real workspace tab. A recorded scope still controls which
// page and links can be used to advance or complete the workflow.
func (p *Page) InspectWorkspaceSite(ctx context.Context, site sites.Site) (PublicView, error) {
	if p.ManualState().Dialog != "" {
		return PublicView{}, ErrPublicAccessGate
	}
	if status := p.httpStatus.Load(); status >= 400 {
		return PublicView{}, &WorkspaceNavigationError{Code: "net::ERR_HTTP_RESPONSE_CODE_FAILURE", HTTPStatus: status}
	}
	view, err := pageRun(ctx, p, 4*time.Second, evaluateIsolated[PublicView]("botora-workspace-site", nil, `(() => {
		 const root = document.querySelector('main,[role=main]') || document.body;
		 if (!root) return {};
		 const blocked = 'form,input,textarea,select,button,[contenteditable],[hidden],[aria-hidden="true"],script,style,template,noscript,dialog,[role=dialog]';
		 const visible = el => {
		  const r=el.getBoundingClientRect();
		  return r.width>0 && r.height>0 && r.bottom>=0 && r.top<=innerHeight+280 && r.right>0 && r.left<innerWidth && el.checkVisibility({visibilityProperty:true,opacityProperty:true});
		 };
		 const label = el => (el.innerText || el.getAttribute('aria-label') || '').trim().replace(/\s+/g,' ').slice(0,120);
		 const lines=[]; let n, seen=0;
		 const walker=document.createTreeWalker(root,NodeFilter.SHOW_TEXT);
		 while ((n=walker.nextNode()) && seen++<3000 && lines.join(' ').length<2400) {
		  const el=n.parentElement;
		  if (el && !el.closest(blocked) && visible(el) && n.data.trim()) lines.push(n.data.trim().slice(0,400));
		 }
		 const links=Array.from(document.querySelectorAll('a[href]:not([download])')).slice(0,1600).filter(visible).filter(el=>!el.closest(blocked)).map(el=>({label:label(el),url:el.href})).filter(link=>link.label).slice(0,96);
		 return {url:location.href,title:document.title.trim().slice(0,140),text:[...new Set(lines)].join('\n').slice(0,2400),links,scroll_y:Math.round(scrollY)};
	})()`))
	if err != nil {
		return PublicView{}, err
	}
	address, ok := site.BrowseURL(view.URL)
	if !ok || sites.IsAccessPage(view.Title, address) {
		return PublicView{}, ErrPublicAccessGate
	}
	if view.Title == "" || strings.TrimSpace(view.Text) == "" {
		return PublicView{}, errors.New("页面还没有可读正文")
	}
	view.URL = address
	visibleLinks := view.Links
	view.Links = nil
	seen := map[string]bool{address: true}
	for _, link := range visibleLinks {
		target, ok := site.BrowseURL(link.URL)
		if ok && !seen[target] && !sites.IsAccessPage("", target) {
			seen[target] = true
			view.Links = append(view.Links, PublicLink{link.Label, target})
			if len(view.Links) == 24 {
				break
			}
		}
	}
	return view, nil
}

func (p *Page) ScrollWorkspaceSite(ctx context.Context, down bool) error {
	distance := `-Math.round(innerHeight*.82)`
	if down {
		distance = `Math.round(innerHeight*.82)`
	}
	_, err := pageRun(ctx, p, 4*time.Second, evaluateIsolated[chromedp.Void]("botora-workspace-site", nil, `scrollBy({top:`+distance+`,behavior:'instant'})`))
	return err
}

func (p *Page) ResetWorkspaceSiteScroll(ctx context.Context) error {
	_, err := pageRun(ctx, p, 4*time.Second, evaluateIsolated[chromedp.Void]("botora-workspace-site", nil, `scrollTo({top:0,behavior:'instant'})`))
	return err
}

func (p *Page) WaitWorkspaceSiteScroll(ctx context.Context, down bool) error {
	room := `scrollY > 0`
	if down {
		room = `(document.scrollingElement?.scrollHeight ?? 0) - innerHeight - scrollY > 1`
	}
	check := evaluateIsolated[bool]("botora-workspace-site", nil, room)
	return p.run(ctx, 5*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			ready, err := check(c, t)
			if err != nil || ready {
				return err
			}
			select {
			case <-c.Done():
				return c.Err()
			case <-ticker.C:
			}
		}
	}))
}
