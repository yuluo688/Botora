package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"bothub/internal/sites"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// ManualBrowser is separate from all model and persistent-login contexts.
// The lease owns it, so reconnects keep the same tabs but handback cannot
// transfer cookies, form inputs, history or site state to an agent.
type ManualBrowser struct {
	group *Group
	tabs  map[string]*Page // serialized by the task gate
}

type ManualState struct {
	URL     string `json:"url"`
	Dialog  string `json:"dialog,omitempty"`
	Message string `json:"message,omitempty"`
}

func (m *Manager) NewManualBrowser(ctx context.Context) (*ManualBrowser, error) {
	proxy, stop, err := m.config.ManualGateway()
	if err != nil {
		return nil, fmt.Errorf("manual gateway: %w", err)
	}
	g, err := m.newGroup(ctx, proxy)
	if err != nil {
		stop()
		return nil, fmt.Errorf("manual browser context: %w", err)
	}
	setup, done := context.WithTimeout(ctx, 4*time.Second)
	_, err = cdp.Call(setup, chromedp.FromContext(g.root).Browser, cdpbrowser.SetDownloadBehavior, cdpbrowser.SetDownloadBehaviorParams{
		Behavior:         cdpbrowser.SetDownloadBehaviorBehaviorDeny,
		BrowserContextID: g.isolation,
	})
	done()
	if err != nil {
		stop()
		g.Close()
		return nil, fmt.Errorf("manual download configuration: %w", err)
	}
	closeGroup := g.Close
	g.Close = sync.OnceFunc(func() { stop(); closeGroup() })
	return &ManualBrowser{group: g, tabs: make(map[string]*Page)}, nil
}

func (b *ManualBrowser) Close() {
	b.group.Close()
	for _, p := range b.tabs {
		p.Close()
	}
}

func (b *ManualBrowser) Tab(ctx context.Context, id, address string) (*Page, error) {
	if p := b.tabs[id]; p != nil {
		select {
		case <-p.Done():
			p.Close()
		default:
			return p, nil
		}
	}
	p, err := b.group.newTab(ctx, PublicWidth, PublicHeight)
	if err != nil {
		return nil, fmt.Errorf("manual target: %w", err)
	}
	// Do not let a site open a file picker on the BotHub host.
	// External links that request a new window can instead open in this tab.
	var main cdp.FrameID
	if err = p.run(ctx, 3*time.Second,
		cdpDo(page.SetInterceptFileChooserDialog, page.SetInterceptFileChooserDialogParams{Enabled: true, Cancel: new(true)}),
		chromedp.Func(func(c context.Context, t *chromedp.Target) error {
			root, err := cdp.Call(c, t, page.GetFrameTree, cdp.Empty{})
			if err != nil {
				return err
			}
			main = root.FrameTree.Frame.ID
			_, err = cdp.Call(c, t, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
				Source: `addEventListener('click', e => {
		 const a = e.target instanceof Element ? e.target.closest('a[target]') : null;
		 if (a?.target?.toLowerCase() === '_blank' && /^https:\/\//i.test(a.href)) a.target = '_self';
		}, true);`,
				WorldName: "bothub-manual-navigation",
			})
			return err
		}),
	); err != nil {
		p.Close()
		return nil, fmt.Errorf("manual page configuration: %w", err)
	}
	_ = chromedp.Listen(p.ctx, func(ev any) {
		switch event := ev.(type) {
		case *page.EventFrameNavigated:
			if event.Frame.ParentID == "" {
				main = event.Frame.ID
				address, _ := manualAddress(event.Frame.URL)
				p.manual.Store(&ManualState{URL: address})
			}
		case *page.EventNavigatedWithinDocument:
			if event.FrameID == main {
				address, _ := manualAddress(event.URL)
				p.manual.Store(&ManualState{URL: address})
			}
		case *page.EventJavascriptDialogOpening:
			state := p.ManualState()
			message := []rune(event.Message)
			state.Dialog, state.Message = string(event.Type), string(message[:min(len(message), 400)])
			p.manual.Store(&state)
		case *page.EventJavascriptDialogClosed:
			p.manual.Store(&ManualState{URL: p.ManualState().URL})
		}
	})
	if err := p.ManualNavigate(ctx, address); err != nil {
		p.Close()
		return nil, err
	}
	// Committing the first cross-process navigation replaces the blank
	// surface. Starting the cast before commit can attach to the old one.
	ready, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	for p.ManualState().URL == "" && p.ManualState().Dialog == "" {
		select {
		case <-ready.Done():
			p.Close()
			return nil, errors.New("未取得人工浏览器的网页画面")
		case <-time.After(40 * time.Millisecond):
		}
	}
	b.tabs[id] = p
	return p, nil
}

func manualAddress(address string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || len(address) > 2048 || strings.ContainsAny(address, "\\\r\n\t") || u.Scheme != "https" || u.User != nil || !sites.PublicHostname(strings.ToLower(u.Hostname())) || (u.Port() != "" && u.Port() != "443") {
		return "", false
	}
	return u.String(), true
}

func (p *Page) ManualNavigate(ctx context.Context, address string) error {
	address, ok := manualAddress(address)
	if !ok {
		return errors.New("请输入公网 HTTPS 地址")
	}
	return p.run(ctx, 8*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		nav, err := cdp.Call(c, t, page.Navigate, page.NavigateParams{URL: address})
		if err != nil || nav.ErrorText != "" || nav.IsDownload {
			return errors.New("网页无法打开；请检查网址或网络")
		}
		return nil
	}))
}

func (p *Page) ManualState() ManualState {
	if state := p.manual.Load(); state != nil {
		return *state
	}
	return ManualState{}
}

// ObserveManualPage reads the live DOM in a separate world. It deliberately
// excludes input values, form contents and hidden nodes; the page itself and
// its session are unchanged. The caller must fence this against human control.
func (p *Page) ObserveManualPage(ctx context.Context) (PublicView, error) {
	view, err := pageRun(ctx, p, 4*time.Second, evaluateIsolated[PublicView]("bothub-live-observation", nil, `(() => {
		 const blocked = 'form,input,textarea,select,button,[contenteditable],[hidden],[aria-hidden="true"],script,style,template,noscript,nav,footer,dialog,[role="dialog"]';
		 const visible = el => {const r=el.getBoundingClientRect();return r.width>0 && r.height>0 && r.bottom>0 && r.top<innerHeight && el.checkVisibility({visibilityProperty:true,opacityProperty:true})};
		 const root=document.querySelector('main,[role="main"]') || document.body;
		 if (!root) return {};
		 const lines=[]; let budget=2000;
		 for (const el of Array.from(root.querySelectorAll('h1,h2,h3,p,blockquote,[itemprop="articleBody"]')).slice(0,400)) {
		  if (!visible(el) || el.closest(blocked)) continue;
		  const walk=document.createTreeWalker(el,NodeFilter.SHOW_TEXT); let text='';
		  for(let n;budget>0 && text.length<400 && (n=walk.nextNode());budget--) {
		   const p=n.parentElement; if(p && !p.closest(blocked) && p.checkVisibility({visibilityProperty:true,opacityProperty:true})) text+=n.data.slice(0,400);
		  }
		  text=text.trim().replace(/\s+/g,' ').slice(0,400);
		  if(text && !lines.includes(text)) lines.push(text);
		  if(lines.join('\n').length>=2000 || budget<=0) break;
		 }
		 return {url:location.href,title:document.title.slice(0,140),text:lines.join('\n').slice(0,2200),body_lines:lines,scroll_y:Math.round(scrollY)};
		})()`))
	if err != nil {
		return PublicView{}, err
	}
	site, ok := sites.PublicWeb(view.URL)
	if !ok || sites.IsAccessPage(view.Title, view.URL) {
		return PublicView{}, ErrPublicAccessGate
	}
	if view.Text == "" {
		return PublicView{}, errors.New("当前页面尚无可读取的正文")
	}
	view.URL = site.URL
	return view, nil
}

// ScrollLive moves the actual Chromium viewport, then observes the resulting
// page. The caller is responsible for task/lease fencing.
func (p *Page) ScrollLive(ctx context.Context, down bool) (PublicView, error) {
	distance := `-Math.round(innerHeight*.82)`
	if down {
		distance = `Math.round(innerHeight*.82)`
	}
	if err := p.run(ctx, 3*time.Second, chromedp.Evaluate[chromedp.Void](`scrollBy({top:`+distance+`,behavior:'instant'})`)); err != nil {
		return PublicView{}, err
	}
	return p.ObserveManualPage(ctx)
}

func (p *Page) ManualHistory(ctx context.Context, direction int64) error {
	return p.run(ctx, 5*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		hist, err := cdp.Call(c, t, page.GetNavigationHistory, cdp.Empty{})
		if err != nil {
			return err
		}
		index := hist.CurrentIndex + direction
		if index < 0 || index >= int64(len(hist.Entries)) {
			return nil
		}
		_, err = cdp.Call(c, t, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{EntryID: hist.Entries[index].ID})
		return err
	}))
}

func (p *Page) ManualReload(ctx context.Context) error {
	return p.run(ctx, 5*time.Second, cdpDo(page.Reload, page.ReloadParams{}))
}

func (p *Page) ManualDialog(ctx context.Context, accept bool, text string) error {
	if len(text) > 512 {
		return errors.New("输入超出范围")
	}
	return p.run(ctx, 2*time.Second, cdpDo(page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept, PromptText: text}))
}
