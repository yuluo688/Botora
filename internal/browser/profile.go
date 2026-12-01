package browser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"botora/internal/botid"
	"botora/internal/sites"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	cdppage "github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// Profiles are never shared with the model, diagnostics, or the administrator's
// desktop Chrome. Each uses the same single screencast slot as other tasks.
type Profiles struct {
	mu              sync.Mutex
	byBot           map[string]*Manager // reserved for the entire open/close lifetime
	ctx             context.Context
	dir, exe, proxy string
	host            string // empty only for the legacy profile family
	workspace       bool
	direct          bool
	identityMu      sync.Mutex
	shared          *Manager
	identity        *workspaceIdentity
	identitySource  string
	closed          bool
}

// NewDirectWorkspaceProfiles enables direct network access only for Bot workspaces.
func NewDirectWorkspaceProfiles(ctx context.Context, dir, exe, proxy string, shared *Manager) (*Profiles, error) {
	p, err := NewWorkspaceProfiles(ctx, dir, exe, proxy, shared)
	if err == nil {
		p.direct = true
	}
	return p, err
}

// NewWorkspaceProfiles maintains a separate, persistent Chromium profile per Bot.
// It never opens the administrator's own browser profile.
func NewWorkspaceProfiles(ctx context.Context, dir, exe, proxy string, shared *Manager) (*Profiles, error) {
	p, err := NewProfiles(ctx, dir, exe, proxy, shared)
	if err == nil {
		p.workspace = true
	}
	return p, err
}

func NewProfiles(ctx context.Context, dir, exe, proxy string, shared *Manager) (*Profiles, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	root.Close()
	if shared == nil || proxy == "" {
		return nil, fmt.Errorf("人工浏览器需要独立出口及共享的接管限额")
	}
	return &Profiles{byBot: make(map[string]*Manager), ctx: ctx, dir: dir, exe: exe, proxy: proxy, shared: shared}, nil
}

// NewLoginProfiles gives a deployment-approved host its own profile family,
// separate from both legacy sessions and previously configured hosts.
func NewLoginProfiles(ctx context.Context, dir, exe, proxy, host string, shared *Manager) (*Profiles, error) {
	if !sites.PublicHostname(host) {
		return nil, fmt.Errorf("无效的人工登录主机")
	}
	p, err := NewProfiles(ctx, dir, exe, proxy, shared)
	if err == nil {
		p.host = host
	}
	return p, err
}

func (p *Profiles) reserve(ctx context.Context, bot string) (*Manager, error) {
	if !botid.Valid(bot) {
		return nil, fmt.Errorf("未知浏览器资料")
	}
	config := ManagerConfig{AcquireProcess: p.shared.config.AcquireProcess}
	var identity *workspaceIdentity
	if p.workspace {
		config = p.shared.config
		config.DirectWorkspace = p.direct
		config.NativeWorkspace = p.direct && nativeWorkspaceAvailable()
		if !config.NativeWorkspace {
			var err error
			identity, err = p.profileIdentity(ctx, config)
			if err != nil {
				return nil, err
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, fmt.Errorf("未知浏览器资料")
	}
	if p.byBot[bot] != nil {
		return nil, fmt.Errorf("该 Bot 的浏览器资料已被占用")
	}
	dir := p.dir
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, prefix := range []string{"bots", filepath.Join("bots", bot)} {
		info, err := root.Lstat(prefix)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("浏览器资料的上层必须为实际目录")
		}
	}
	base := filepath.Join("bots", bot)
	private := []string{filepath.Join(base, "browser-profile")}
	if p.workspace {
		private = []string{filepath.Join(base, "browser-workspace")}
	}
	if p.host != "" {
		family := filepath.Join(base, "browser-login")
		private = []string{family, filepath.Join(family, fmt.Sprintf("%x", sha256.Sum256([]byte(p.host))))}
	}
	for _, rel := range private {
		if err := root.Mkdir(rel, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		info, err := root.Lstat(rel)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 && os.PathSeparator == '/' {
			return nil, fmt.Errorf("%s 的 Chromium 资料目录应为私有目录", bot)
		}
	}
	m := NewWithConfig(p.ctx, p.exe, p.proxy, time.Minute, config)
	m.identity = identity
	m.profile, m.stream = filepath.Join(dir, private[len(private)-1]), p.shared.stream
	p.byBot[bot] = m
	return m, nil
}

func (p *Profiles) profileIdentity(ctx context.Context, config ManagerConfig) (*workspaceIdentity, error) {
	// Waiting for resources can trigger idle profile reclamation, which needs
	// p.mu. Keep the browser probe outside that lock.
	p.identityMu.Lock()
	defer p.identityMu.Unlock()
	source, err := workspaceIdentitySource(p.exe)
	if err != nil {
		return nil, err
	}
	if p.identity == nil || p.identitySource != source {
		p.identity, err = readWorkspaceIdentity(ctx, p.exe, p.proxy, config)
		if err != nil {
			return nil, err
		}
		p.identitySource = source
	}
	return p.identity, nil
}

// OpenWorkspace opens a single page in the Bot's persistent default browser
// context. Call Close before opening that Bot's profile again.
func (p *Profiles) OpenWorkspace(ctx context.Context, bot, address string) (*ProfileSession, error) {
	if !p.workspace {
		return nil, fmt.Errorf("非工作区浏览器资料")
	}
	address, ok := workspaceAddress(address)
	if !ok {
		return nil, fmt.Errorf("请输入有效的 HTTP 或 HTTPS 地址")
	}
	m, err := p.reserve(ctx, bot)
	if err != nil {
		return nil, err
	}
	root, err := m.rootContext(ctx)
	if err != nil {
		p.release(bot)
		return nil, err
	}
	downloads := filepath.Join(p.dir, "bots", bot, "browser-downloads")
	if err := os.Mkdir(downloads, 0700); err != nil && !os.IsExist(err) {
		m.Close()
		m.drop()
		p.release(bot)
		return nil, err
	}
	info, err := os.Lstat(downloads)
	if err != nil || !info.IsDir() {
		m.Close()
		m.drop()
		p.release(bot)
		return nil, fmt.Errorf("浏览器下载目录必须是实际目录")
	}
	tracker := &downloadTracker{items: make(map[string]*downloadRecord)}
	if err := chromedp.ListenBrowser(root, tracker.event); err != nil {
		m.Close()
		m.drop()
		p.release(bot)
		return nil, err
	}
	guard, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err = cdp.Call(guard, chromedp.FromContext(root).Browser, cdpbrowser.SetDownloadBehavior, cdpbrowser.SetDownloadBehaviorParams{
		Behavior:      cdpbrowser.SetDownloadBehaviorBehaviorAllow,
		DownloadPath:  downloads,
		EventsEnabled: new(true),
	})
	cancel()
	if err != nil {
		m.Close()
		m.drop()
		p.release(bot)
		return nil, err
	}
	group := Group{root: root, stream: m.stream, native: m.config.NativeWorkspace}
	before, err := workspaceTargets(ctx, root)
	if err != nil {
		m.Close()
		m.drop()
		p.release(bot)
		return nil, err
	}
	page, err := group.newTab(ctx, PublicWidth, PublicHeight)
	if err != nil {
		m.Close()
		m.drop()
		p.release(bot)
		return nil, err
	}
	finish := sync.OnceValue(func() error {
		err := m.shutdown()
		m.drop()
		p.release(bot)
		return err
	})
	page.trackWorkspaceNavigation()
	if err := page.configureWorkspace(ctx); err != nil {
		_ = finish()
		return nil, err
	}
	if err := page.WorkspaceNavigate(ctx, address); err != nil {
		_ = finish()
		return nil, err
	}
	ignored := make(map[target.ID]bool, len(before))
	for _, info := range before {
		ignored[info.TargetID] = true
	}
	id := chromedp.FromContext(page.ctx).Target.TargetID
	return &ProfileSession{Page: page, Finish: finish, Downloads: downloads, downloads: tracker, workspaceGroup: &group, workspaceIgnored: ignored, workspacePages: map[target.ID]*Page{id: page}}, nil
}

// CloseWorkspaceTab closes only a known tab and never the final tab or the
// entire profile. The caller must switch away from a selected tab first.
func (s *ProfileSession) CloseWorkspaceTab(ctx context.Context, id string) error {
	if s.workspaceGroup == nil {
		return fmt.Errorf("非工作区浏览器")
	}
	tabs, err := s.WorkspaceTabs(ctx)
	if err != nil {
		return err
	}
	if len(tabs) <= 1 {
		return fmt.Errorf("不能关闭最后一个标签页")
	}
	var page *Page
	for _, tab := range tabs {
		if tab.ID == id {
			page = tab.Page
			break
		}
	}
	if page == nil {
		return fmt.Errorf("标签页不存在或已关闭")
	}
	if page == s.Page {
		return fmt.Errorf("请先切换到其他标签页")
	}
	guard, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := cdp.Call(guard, chromedp.FromContext(s.workspaceGroup.root).Browser, target.CloseTarget, target.CloseTargetParams{TargetID: target.ID(id)}); err != nil {
		return err
	}
	delete(s.workspacePages, target.ID(id))
	return nil
}

func (p *Profiles) release(bot string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.byBot, bot)
}

func (p *Profiles) Close() {
	p.mu.Lock()
	p.closed = true
	managers := make([]*Manager, 0, len(p.byBot))
	for _, m := range p.byBot {
		managers = append(managers, m)
	}
	p.mu.Unlock()
	for _, m := range managers {
		m.Close()
	}
}

type ProfileSession struct {
	*Page
	Finish           func() error
	Downloads        string
	downloads        *downloadTracker
	host             string // set only for a task-scoped temporary login
	workspaceGroup   *Group
	workspaceIgnored map[target.ID]bool
	workspacePages   map[target.ID]*Page
}

func (s *ProfileSession) Close() {
	if s.Finish != nil {
		_ = s.Finish()
	}
}

type WorkspaceTab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
	Page  *Page  `json:"-"`
}

func workspaceTargets(ctx context.Context, root context.Context) ([]*target.Info, error) {
	guard, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := cdp.Call(guard, chromedp.FromContext(root).Browser, target.GetTargets, target.GetTargetsParams{})
	return res.TargetInfos, err
}

// WorkspaceTabs discovers pages in this Bot's dedicated Chromium process.
// Callers serialize discovery and selection with their workspace action gate.
func (s *ProfileSession) WorkspaceTabs(ctx context.Context) ([]WorkspaceTab, error) {
	if s.workspaceGroup == nil {
		return nil, fmt.Errorf("非工作区浏览器")
	}
	infos, err := workspaceTargets(ctx, s.workspaceGroup.root)
	if err != nil {
		return nil, err
	}
	alive := make(map[target.ID]bool, len(infos))
	for _, info := range infos {
		alive[info.TargetID] = true
	}
	for id, page := range s.workspacePages {
		if !alive[id] && page != s.Page {
			delete(s.workspacePages, id)
		}
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].TargetID < infos[j].TargetID })
	var tabs []WorkspaceTab
	for _, info := range infos {
		if info.Type != "page" || info.Subtype != "" || s.workspaceIgnored[info.TargetID] {
			continue
		}
		p := s.workspacePages[info.TargetID]
		if p == nil {
			if len(s.workspacePages) >= 32 {
				continue
			}
			p, err = s.workspaceGroup.attachTab(ctx, info.TargetID, PublicWidth, PublicHeight)
			if err != nil {
				continue
			} // A popup may close while it is discovered.
			if err := p.configureWorkspace(ctx); err != nil {
				p.Close()
				continue
			}
			p.trackWorkspaceNavigation()
			if address, ok := workspaceAddress(info.URL); ok {
				p.manual.Store(&ManualState{URL: address})
			}
			s.workspacePages[info.TargetID] = p
		}
		title := []rune(info.Title)
		if len(title) > 200 {
			title = title[:200]
		}
		tabs = append(tabs, WorkspaceTab{ID: string(info.TargetID), Title: string(title), URL: workspaceDisplayURL(info.URL), Page: p})
	}
	return tabs, nil
}

func (p *Profiles) open(ctx context.Context, bot, address string) (*Page, error) {
	session, err := p.OpenAt(ctx, bot, address)
	if err != nil {
		return nil, err
	}
	return session.Page, nil
}

// OpenAt is called only with the deployment's approved entry, never with an
// address supplied by the model or the HTTP caller. The proxy scopes egress.
func (p *Profiles) OpenAt(ctx context.Context, bot, address string) (*ProfileSession, error) {
	entry, err := url.Parse(address)
	if err != nil || entry.Host == "" || (p.host != "" && (entry.Scheme != "https" || entry.Host != p.host || entry.User != nil)) {
		return nil, fmt.Errorf("登录入口不在此资料的站点范围内")
	}
	m, err := p.reserve(ctx, bot)
	if err != nil {
		return nil, err
	}
	return openProfile(ctx, m, entry, p.host != "", func() { p.release(bot) })
}

// OpenTemporaryLogin deliberately does not reserve or open a saved Bot profile.
// The human authentication starts empty and Chromium deletes its temporary data on close.
func (p *Profiles) OpenTemporaryLogin(ctx context.Context, address string) (*ProfileSession, error) {
	entry, ok := sites.LoginEntry(address)
	if !ok || entry.Name != p.host {
		return nil, fmt.Errorf("登录入口不在此资料的站点范围内")
	}
	u, _ := url.Parse(entry.URL)
	m := NewWithConfig(p.ctx, p.exe, p.proxy, time.Minute, p.shared.config)
	m.stream = p.shared.stream
	session, err := openProfile(ctx, m, u, true, func() {})
	if session != nil {
		session.host = entry.Name
	}
	return session, err
}

func openProfile(ctx context.Context, m *Manager, entry *url.URL, scoped bool, release func()) (*ProfileSession, error) {
	root, err := m.rootContext(ctx)
	if err != nil {
		release()
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			m.Close()
			m.drop()
			release()
		}
	}()
	guard, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	if _, err := cdp.Call(guard, chromedp.FromContext(root).Browser, cdpbrowser.SetDownloadBehavior, cdpbrowser.SetDownloadBehaviorParams{Behavior: cdpbrowser.SetDownloadBehaviorBehaviorDeny}); err != nil {
		return nil, err
	}
	g := Group{root: root, stream: m.stream}
	page, err := g.NewTab(ctx)
	if err != nil {
		return nil, err
	}
	// The proxy fences network egress. A main-frame navigation outside the
	// approved origin also ends control, including non-network destinations.
	if scoped {
		if err := page.run(ctx, 3*time.Second, cdpDo(cdppage.SetInterceptFileChooserDialog, cdppage.SetInterceptFileChooserDialogParams{Enabled: true, Cancel: new(true)})); err != nil {
			page.Close()
			return nil, fmt.Errorf("无法限制登录浏览器的文件访问")
		}
		closeTab := page.close
		_ = chromedp.Listen(page.ctx, func(event any) {
			if nav, ok := event.(*cdppage.EventFrameNavigated); ok && nav.Frame.ParentID == "" && !sameOrigin(entry, nav.Frame.URL) {
				go closeTab()
			}
		})
	}
	response, err := pageRun(ctx, page, 18*time.Second, chromedp.NavigateResponse(entry.String()))
	if err != nil || response == nil || response.Status < 200 || response.Status >= 300 {
		page.Close()
		return nil, fmt.Errorf("获准的登录入口没有返回可用页面")
	}
	if observed, err := pageRun(ctx, page, 4*time.Second, chromedp.Location()); err != nil || !sameOrigin(entry, observed) {
		page.Close()
		return nil, fmt.Errorf("未打开获准站点")
	}
	closeTab := page.close
	finish := sync.OnceValue(func() error {
		closeTab()
		err := m.shutdown()
		m.drop()
		release()
		return err
	})
	page.close = func() { _ = finish() }
	keep = true
	return &ProfileSession{Page: page, Finish: finish}, nil
}

func sameOrigin(entry *url.URL, observed string) bool {
	actual, err := url.Parse(observed)
	return err == nil && actual.Scheme == entry.Scheme && actual.Host == entry.Host && actual.User == nil
}
