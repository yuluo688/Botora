package store

import "testing"

func TestSharedWebsiteLoginsLifecycle(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	const page, origin, name = "https://example.test/login", "https://example.test", "登录凭据"
	other, err := db.CreateBot("another-bot", "其他 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := db.SaveWebsiteLogin(ctx, SealedWebsiteLogin{
		WebsiteLogin: WebsiteLogin{ID: ID(), Name: name, LoginURL: page, Origin: origin},
		Ciphertext:   []byte("shared ciphertext"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if logins, err := db.WebsiteLogins(ctx); err != nil || len(logins) != 1 || !db.HasWebsiteLogin(ctx) {
		t.Fatal("unexpected logins", logins, err)
	}
	if logins, err := db.WebsiteLoginsForPage(ctx, "b1", page, saved.ID); err != nil || len(logins) != 1 || logins[0].ID != saved.ID {
		t.Fatal("login unavailable to b1", logins, err)
	}
	if logins, err := db.WebsiteLoginsForPage(ctx, other.ID, page, saved.ID); err != nil || len(logins) != 1 || logins[0].ID != saved.ID {
		t.Fatal("shared login unavailable to another Bot", logins, err)
	}
	if err := db.DeleteWebsiteLogin(ctx, saved.ID, saved.Revision); err != nil {
		t.Fatal("failed to delete credential", err)
	}
	if db.HasWebsiteLogin(ctx) {
		t.Fatal("deleted credential still reported as active")
	}
}
