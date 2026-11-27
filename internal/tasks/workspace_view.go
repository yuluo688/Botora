package tasks

import (
	"database/sql"
	"errors"

	"botora/internal/browser"
	"botora/internal/desktop"
	"botora/internal/host"
	"botora/internal/store"
)

// Workspace shows the active run or the saved public pages of an idle Bot.
// It never enumerates Chromium targets.
type Workspace struct {
	Task          *store.Task             `json:"task,omitempty"`
	Pages         []WorkspacePage         `json:"pages"`
	Selected      string                  `json:"selected_page,omitempty"`
	Takeover      bool                    `json:"can_takeover"`
	Release       bool                    `json:"can_release"`
	SavedRevision string                  `json:"saved_revision,omitempty"`
	SavedState    string                  `json:"saved_state,omitempty"`
	CanClear      bool                    `json:"can_clear"`
	LoginRead     string                  `json:"login_read_url,omitempty"`
	Restore       *store.WorkspaceRestore `json:"restore_candidates,omitempty"`
}

type WorkspacePage struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	URL            string `json:"url,omitempty"`
	ReadOnly       bool   `json:"read_only"`
	PublicFrame    bool   `json:"public_frame,omitempty"`
	InteractiveWeb bool   `json:"interactive_web,omitempty"`
	SharedBrowser  bool   `json:"shared_browser,omitempty"`
	HostDesktop    bool   `json:"host_desktop,omitempty"`
}

type controlPage struct {
	WorkspacePage
	page        *browser.Page
	public      *browser.PublicPage
	editor      *desktop.Session
	hostDesktop bool
}

func livePages(r *run) []controlPage {
	var pages []controlPage
	if r.assistantWeb {
		pages = append(pages, r.pages...)
	} else if r.editor != nil {
		pages = []controlPage{{WorkspacePage: WorkspacePage{ID: "editor", Title: "隔离文本编辑器"}, editor: r.editor}}
	} else if r.page != nil {
		p := WorkspacePage{ID: "page", Title: "浏览器页面"}
		switch r.t.Kind {
		case store.KindChatBrowse, store.KindLesson:
			p.Title, p.ReadOnly, p.PublicFrame = "公开页面", true, true
			if r.t.Kind == store.KindChatBrowse && r.webURL != "" {
				p.URL, p.InteractiveWeb = r.webURL, true
			}
		case store.KindProfile:
			p.Title = "私人浏览器会话"
		}
		if r.login != nil {
			p.Title = "本任务的临时登录会话"
		}
		pages = []controlPage{{WorkspacePage: p, page: r.page}}
	}
	if r.hostScreenActive && r.login == nil && r.editor == nil {
		pages = append(pages, controlPage{
			WorkspacePage: WorkspacePage{ID: host.HostScreenTarget, Title: "电脑桌面", HostDesktop: true},
			hostDesktop:   true,
		})
	}
	out := make([]controlPage, 0, len(pages))
	for _, p := range pages {
		if p.editor != nil {
			select {
			case <-p.editor.Done():
				continue
			default:
			}
		}
		if p.page != nil {
			select {
			case <-p.page.Done():
				continue
			default:
			}
		}
		out = append(out, p)
	}
	return out
}

func findPage(pages []controlPage, id string) (controlPage, bool) {
	for _, p := range pages {
		if p.ID == id {
			return p, true
		}
	}
	return controlPage{}, false
}

func focusPage(r *run, pages []controlPage) string {
	if _, ok := findPage(pages, r.focus); ok {
		return r.focus
	}
	if len(pages) != 0 {
		return pages[0].ID
	}
	return ""
}

func (s *Service) Workspace(bot, owner string) (Workspace, error) {
	out := Workspace{Pages: []WorkspacePage{}}
	if s == nil {
		return out, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.activeBot(bot)
	if r != nil && r.ctx.Err() == nil {
		switch r.t.State {
		case "running", "waiting_user", "manual", "pausing":
			task := r.t
			out.Task = &task
			pages := livePages(r)
			out.setPages(pages, focusPage(r, pages))
			leased := s.lease != nil && s.lease.r == r
			owned := leased && s.lease.owner == owner
			out.Takeover = len(pages) > 0 && r.t.State != "pausing" && !s.closing && (s.lease == nil || (owned && s.lease.conn == nil))
			out.Release = r.t.State == "manual" && (!leased || owned)
			if r.login != nil && len(pages) != 0 {
				out.LoginRead = r.login.site.URL
				out.Takeover = out.Takeover && (r.login.owner == "" || r.login.owner == owner)
				out.Release = out.Release && owned && s.lease.conn != nil && s.lease.ready && s.validControl(s.lease.conn)
			}
			return out, nil
		default:
		}
	}
	if session := s.idleBrowsers[bot]; session != nil {
		select {
		case <-session.Done():
		default:
			out.SavedRevision, out.SavedState = liveWorkspaceRevision, "saved"
			out.Pages = []WorkspacePage{{ID: "live", Title: "Bot 浏览器", InteractiveWeb: true, SharedBrowser: true}}
			out.Selected = "live"
			out.Takeover = !s.closing && s.lease == nil && s.idleControl == nil && r == nil
			return out, nil
		}
	}
	if idle := s.idleControl; idle != nil && idle.t.BotID == bot && idle.savedRevision == liveWorkspaceRevision {
		out.SavedRevision, out.SavedState = liveWorkspaceRevision, idle.t.State
		out.setPages(livePages(idle), idle.focus)
		if l := s.lease; l != nil && l.r == idle {
			out.Takeover = l.owner == owner && l.conn == nil && !s.closing
			out.Release = l.owner == owner
		}
		return out, nil
	}
	if idle := s.idleControl; idle != nil && idle.t.BotID == bot && idle.t.State == "opening" {
		return out, nil
	}
	if restore, err := s.db.WorkspaceRestore(bot); err == nil {
		out.Restore = &restore
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	saved, err := s.db.BrowserWorkspace(bot)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.SavedRevision, out.SavedState = saved.Revision, "saved"
	if idle := s.idleControl; idle != nil && idle.t.BotID == bot {
		out.SavedState = idle.t.State
		if l := s.lease; l != nil && l.r == idle && idle.t.State == "manual" {
			out.setPages(livePages(idle), idle.focus)
			out.Takeover = l.owner == owner && l.conn == nil && !s.closing && len(out.Pages) != 0
			out.Release = l.owner == owner
			return out, nil
		}
		if idle.ctx.Err() != nil {
			out.SavedState = "closing"
		}
	} else {
		// A terminal task may still be closing its old targets; the claim
		// endpoint waits for that cleanup before reopening a checkpoint.
		out.CanClear = !s.closing && r == nil
		out.Takeover = !s.closing && s.browser != nil && s.lease == nil && s.idleControl == nil
	}
	for _, p := range saved.Pages {
		out.Pages = append(out.Pages, WorkspacePage{ID: p.ID, Title: p.Title, URL: p.URL, ReadOnly: true, InteractiveWeb: true})
	}
	out.Selected = saved.Selected
	return out, nil
}

func (out *Workspace) setPages(pages []controlPage, selected string) {
	for _, p := range pages {
		out.Pages = append(out.Pages, p.WorkspacePage)
	}
	out.Selected = selected
}

func saveablePages(r *run, receipt string) *store.BrowserWorkspace {
	pages := livePages(r)
	w := &store.BrowserWorkspace{Selected: focusPage(r, pages)}
	found := false
	for _, p := range pages {
		if !p.ReadOnly || p.public == nil {
			return nil
		}
		w.Pages = append(w.Pages, store.BrowserPage{ID: p.ID, Title: p.Title, URL: p.URL})
		found = found || p.URL == receipt
	}
	if !found {
		return nil
	}
	return w
}
