package browser

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"botora/internal/sites"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// WorkspaceRestore is a deliberately lossy set of navigation candidates, not
// a saved session. Reopening it makes network requests and requires an explicit
// user action; it cannot restore form contents, history, scroll or page state.
type WorkspaceRestore struct {
	Origins  []string `json:"origins"`
	Selected int      `json:"selected"` // -1 if the selected tab was omitted
	Omitted  int      `json:"omitted"`
}

// restoreOrigin only accepts a tab already at an HTTP(S) origin root. Never
// strip query, fragment or path and silently reopen a different URL: those can
// contain credentials, change application meaning, or represent a one-shot URL.
func restoreOrigin(raw string) (string, bool) {
	if len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\t") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return "", false
	}
	if _, ok := workspaceAddress(raw); !ok {
		return "", false
	}
	return u.Scheme + "://" + u.Host + "/", true
}

// ValidWorkspaceRestore validates untrusted persisted candidates before use.
func ValidWorkspaceRestore(saved WorkspaceRestore) bool {
	if len(saved.Origins) > 32 || saved.Selected < -1 || saved.Selected >= len(saved.Origins) || saved.Omitted < 0 || saved.Omitted > 32 {
		return false
	}
	for _, address := range saved.Origins {
		clean, ok := restoreOrigin(address)
		if !ok || clean != address {
			return false
		}
	}
	return true
}

// WorkspaceRestoreCandidates must be called with the workspace action gate
// held. It uses actual target URLs rather than redacted display URLs.
func (s *ProfileSession) WorkspaceRestoreCandidates(ctx context.Context) (WorkspaceRestore, error) {
	out := WorkspaceRestore{Selected: -1}
	tabs, err := s.WorkspaceTabs(ctx)
	if err != nil {
		return out, err
	}
	infos, err := workspaceTargets(ctx, s.workspaceGroup.root)
	if err != nil {
		return out, err
	}
	urls := make(map[string]string, len(infos))
	for _, info := range infos {
		urls[string(info.TargetID)] = info.URL
	}
	for _, tab := range tabs {
		address, ok := restoreOrigin(urls[tab.ID])
		if !ok {
			out.Omitted++
			continue
		}
		if tab.Page == s.Page {
			out.Selected = len(out.Origins)
		}
		out.Origins = append(out.Origins, address)
	}
	return out, nil
}

// RestoreWorkspace explicitly reopens candidates in the same Bot profile.
// Validation happens before opening anything. It does not delete or alter the
// checkpoint and does not promise that the resulting pages remain at the same
// URL after redirects. The caller must show the user the risks before calling.
func (p *Profiles) RestoreWorkspace(ctx context.Context, bot string, saved WorkspaceRestore) (*ProfileSession, error) {
	if len(saved.Origins) == 0 || !ValidWorkspaceRestore(saved) {
		return nil, errors.New("没有可恢复的浏览器标签")
	}
	session, _, err := p.reopenWorkspaceTabs(ctx, bot, saved.Origins, saved.Selected, false)
	return session, err
}

// ReopenSavedWorkspace opens the exact URLs from a legacy public checkpoint
// in one Bot workspace. All pages must be verified before review opens.
func (p *Profiles) ReopenSavedWorkspace(ctx context.Context, bot string, addresses []string, selected int) (*ProfileSession, []WorkspaceTab, error) {
	if len(addresses) < 1 || len(addresses) > 3 || selected < 0 || selected >= len(addresses) {
		return nil, nil, errors.New("没有有效的已保存页面")
	}
	var host string
	for _, address := range addresses {
		site, ok := sites.PublicWeb(address)
		if !ok || address != site.URL || sites.IsAccessPage("", address) || (host != "" && host != site.Name) {
			return nil, nil, errors.New("已保存页面地址不在原站点范围内")
		}
		host = site.Name
	}
	return p.reopenWorkspaceTabs(ctx, bot, addresses, selected, true)
}

func (p *Profiles) reopenWorkspaceTabs(ctx context.Context, bot string, addresses []string, selected int, exact bool) (*ProfileSession, []WorkspaceTab, error) {
	session, err := p.OpenWorkspace(ctx, bot, addresses[0])
	if err != nil {
		return nil, nil, err
	}
	pages := []*Page{session.Page}
	for _, address := range addresses[1:] {
		page, err := session.workspaceGroup.newTab(ctx, PublicWidth, PublicHeight)
		if err != nil {
			_ = session.Finish()
			return nil, nil, err
		}
		page.trackWorkspaceNavigation()
		if err = page.configureWorkspace(ctx); err == nil {
			err = page.WorkspaceNavigate(ctx, address)
		}
		if err != nil {
			_ = session.Finish()
			return nil, nil, err
		}
		id := chromedp.FromContext(page.ctx).Target.TargetID
		session.workspacePages[target.ID(id)] = page
		pages = append(pages, page)
	}
	if selected >= 0 {
		session.Page = pages[selected]
	}
	if !exact {
		return session, nil, nil
	}
	tabs := make([]WorkspaceTab, 0, len(pages))
	for i, page := range pages {
		tab, err := verifySavedWorkspaceTab(ctx, page, addresses[i])
		if err != nil {
			_ = session.Finish()
			return nil, nil, err
		}
		tabs = append(tabs, tab)
	}
	return session, tabs, nil
}

func verifySavedWorkspaceTab(ctx context.Context, page *Page, expected string) (WorkspaceTab, error) {
	// Workspace views redact query strings and fragments. Compare the actual
	// URL here so a redirect to the same path with extra data still fails.
	view, err := pageRun(ctx, page, 5*time.Second, evaluateIsolated[WorkspaceView]("botora-saved-workspace-review", nil,
		`({url: location.href, title: document.title.slice(0, 200)})`))
	if err != nil {
		return WorkspaceTab{}, err
	}
	status := page.httpStatus.Load()
	if view.URL != expected || status < 200 || status >= 300 || strings.TrimSpace(view.Title) == "" || sites.IsAccessPage(view.Title, view.URL) {
		return WorkspaceTab{}, errors.New("重新打开的页面与已保存记录不符")
	}
	return WorkspaceTab{ID: string(chromedp.FromContext(page.ctx).Target.TargetID), Title: view.Title, URL: view.URL, Page: page}, nil
}
