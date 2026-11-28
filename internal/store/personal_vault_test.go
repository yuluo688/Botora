package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestBotScopedWebsiteLoginIsExcludedFromSharedVault(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	const page, origin, name = "https://example.test/login", "https://example.test", "登录凭据"
	id := ID()
	if _, err := db.db.Exec(`INSERT INTO website_logins(id,name,login_url,origin,ciphertext,revision,legacy_bot_id)
		VALUES(?,?,?,?,?,1,'b1')`, id, name, page, origin, []byte("old ciphertext")); err != nil {
		t.Fatal(err)
	}
	if logins, err := db.WebsiteLogins(ctx); err != nil || len(logins) != 0 || db.HasWebsiteLogin(ctx) {
		t.Fatal("Bot-scoped login was listed", logins, err)
	}
	if _, err := db.WebsiteLoginByID(ctx, id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("Bot-scoped login was read by ID", err)
	}
	if logins, err := db.WebsiteLoginsForPage(ctx, "b1", page, id); err != nil || len(logins) != 0 {
		t.Fatal("Bot-scoped login was selected for use", logins, err)
	}
	if err := db.DeleteWebsiteLogin(ctx, id, 1); !errors.Is(err, ErrConflict) {
		t.Fatal("Bot-scoped login was affected by shared vault delete", err)
	}
	if _, err := db.SaveWebsiteLogin(ctx, SealedWebsiteLogin{
		WebsiteLogin: WebsiteLogin{ID: ID(), Name: name, LoginURL: page, Origin: origin},
		Ciphertext:   []byte("shared ciphertext"),
	}); err != nil {
		t.Fatal("Bot-scoped login blocked saving a shared login", err)
	}
}
