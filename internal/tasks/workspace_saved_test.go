package tasks

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/store"
)

func TestSavedWorkspaceFailedRestoreReleasesReservation(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const url = "https://example.org/"
	if _, err := db.SubmitMessage("b1", "public", url, false, url); err != nil {
		t.Fatal(err)
	}
	job, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	page := store.BrowserPage{ID: store.ID(), Title: "Example", URL: url}
	if _, err := db.CompleteBrowse(job.ID, job.Version, "已核对", url, &store.BrowserWorkspace{Pages: []store.BrowserPage{page}, Selected: page.ID}); err != nil {
		t.Fatal(err)
	}
	const owner = "test-owner"
	if err := db.AddSession(owner, "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	br := browser.New(t.Context(), filepath.Join(dir, "missing-chromium.exe"), "", time.Second)
	defer br.Close()
	s := New(t.Context(), db, br, Options{})
	defer s.Close()
	saved, err := db.BrowserWorkspace("b1")
	if err != nil {
		t.Fatal(err)
	}
	for range cap(s.browserSlots) {
		s.browserSlots <- struct{}{}
	}
	if token, err := s.TakeoverSavedWorkspace(t.Context(), "b1", saved.Revision, owner); token != "" || !errors.Is(err, ErrBrowserCapacity) || s.Usage().Manual {
		t.Fatal("capacity should reject without claiming control", token, err, s.Usage())
	}
	for range cap(s.browserSlots) {
		<-s.browserSlots
	}
	if token, err := s.TakeoverSavedWorkspace(t.Context(), "b1", saved.Revision, owner); token != "" || !errors.Is(err, ErrWorkspaceUnavailable) {
		t.Fatal("failed review must not issue a control token", token, err)
	}
	if u := s.Usage(); u.BrowserSessions != 0 || u.ActiveTasks != 0 || u.Manual {
		t.Fatal("failed review leaked a reservation", u)
	}
	if w, err := s.Workspace("b1", owner); err != nil || w.Task != nil || w.SavedRevision != saved.Revision || w.SavedState != "saved" || w.Selected != page.ID || !w.Takeover {
		t.Fatal("failure must preserve a retryable checkpoint", w, err)
	}
}
