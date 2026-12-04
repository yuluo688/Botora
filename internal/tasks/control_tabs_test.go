package tasks

import (
	"testing"

	"botora/internal/browser"
)

func TestWorkspaceTabsChangedLocked(t *testing.T) {
	p1 := &browser.Page{}
	p2 := &browser.Page{}
	session := &browser.ProfileSession{Page: p1}
	r := &run{
		focus: "t1",
		pages: []controlPage{
			{
				WorkspacePage: WorkspacePage{ID: "t1", Title: "One", URL: "https://example.com/a"},
				page:          p1,
			},
		},
	}

	same := []browser.WorkspaceTab{{ID: "t1", Title: "One (1)", URL: "https://example.com/a", Page: p1}}
	if workspaceTabsChangedLocked(r, session, same) {
		t.Fatal("title counter update alone should not trigger checkpoint")
	}

	navigated := []browser.WorkspaceTab{{ID: "t1", Title: "One", URL: "https://example.com/b", Page: p1}}
	if !workspaceTabsChangedLocked(r, session, navigated) {
		t.Fatal("URL navigation should trigger checkpoint")
	}

	added := []browser.WorkspaceTab{
		{ID: "t1", Title: "One", URL: "https://example.com/a", Page: p1},
		{ID: "t2", Title: "Two", URL: "https://example.com/c", Page: p2},
	}
	if !workspaceTabsChangedLocked(r, session, added) {
		t.Fatal("adding a tab should trigger checkpoint")
	}

	r.pages = append(r.pages, controlPage{
		WorkspacePage: WorkspacePage{ID: "t2", Title: "Two", URL: "https://example.com/c"},
		page:          p2,
	})
	session.Page = p2
	if !workspaceTabsChangedLocked(r, session, added) {
		t.Fatal("changing active session page without matching focus should trigger checkpoint")
	}
}
