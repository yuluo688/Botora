package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"botora/internal/sites"
)

// BrowserWorkspace is a checkpoint, not a Chromium profile. Never persist
// cookies, page content, frames, targets or control tokens here.
type BrowserWorkspace struct {
	Revision string
	Pages    []BrowserPage
	Selected string
}

type BrowserPage struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

func validBrowserWorkspace(w BrowserWorkspace, receipt string) bool {
	if len(w.Pages) < 1 || len(w.Pages) > 3 {
		return false
	}
	ids, urls := map[string]bool{}, map[string]bool{}
	var host string
	for _, p := range w.Pages {
		site, ok := sites.PublicWeb(p.URL)
		if !ok || site.URL != p.URL || ids[p.ID] || urls[p.URL] || len(p.ID) != 48 ||
			len(p.Title) > 600 || strings.TrimSpace(p.Title) == "" || sites.IsAccessPage(p.Title, p.URL) || (host != "" && host != site.Name) {
			return false
		}
		ids[p.ID], urls[p.URL], host = true, true, site.Name
	}
	return ids[w.Selected] && (receipt == "" || urls[receipt])
}

func saveBrowserWorkspace(tx *sql.Tx, bot string, w BrowserWorkspace, receipt string) error {
	if receipt == "" || !validBrowserWorkspace(w, receipt) {
		return ErrConflict
	}
	pages, err := json.Marshal(w.Pages)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO bot_browser_workspaces(bot_id,revision,pages,selected_page) VALUES(?,?,?,?)
ON CONFLICT(bot_id) DO UPDATE SET revision=excluded.revision,pages=excluded.pages,selected_page=excluded.selected_page`, bot, ID(), string(pages), w.Selected)
	return err
}

func (s *Store) BrowserWorkspace(bot string) (BrowserWorkspace, error) {
	var w BrowserWorkspace
	var pages string
	err := s.db.QueryRow(`SELECT revision,pages,selected_page FROM bot_browser_workspaces WHERE bot_id=?`, bot).Scan(&w.Revision, &pages, &w.Selected)
	if err != nil {
		return w, err
	}
	if err := json.Unmarshal([]byte(pages), &w.Pages); err != nil {
		return BrowserWorkspace{}, err
	}
	if !validBrowserWorkspace(w, "") {
		return BrowserWorkspace{}, ErrConflict
	}
	return w, nil
}

// SelectBrowserPage records a selection from the still-current checkpoint.
func (s *Store) SelectBrowserPage(bot, revision, page string) error {
	w, err := s.BrowserWorkspace(bot)
	if err != nil {
		return err
	}
	w.Selected = page
	if revision != w.Revision || !validBrowserWorkspace(w, "") {
		return ErrConflict
	}
	res, err := s.db.Exec(`UPDATE bot_browser_workspaces SET selected_page=? WHERE bot_id=? AND revision=?`, page, bot, revision)
	return browserWorkspaceChanged(res, err)
}

func (s *Store) ClearBrowserWorkspace(bot, revision string) error {
	res, err := s.db.Exec(`DELETE FROM bot_browser_workspaces WHERE bot_id=? AND revision=?`, bot, revision)
	return browserWorkspaceChanged(res, err)
}

func browserWorkspaceChanged(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrConflict
	}
	return nil
}
