package store

import "testing"

func TestBotScopedWebsiteLoginRemainsIsolated(t *testing.T) {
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
	other, err := db.CreateBot("another-bot", "其他 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	if logins, err := db.WebsiteLogins(ctx); err != nil || len(logins) != 1 || logins[0].BotID != "b1" || !db.HasWebsiteLogin(ctx, "b1") || db.HasWebsiteLogin(ctx, other.ID) {
		t.Fatal("unexpected Bot scope", logins, err)
	}
	if logins, err := db.WebsiteLoginsForPage(ctx, "b1", page, id); err != nil || len(logins) != 1 || logins[0].ID != id {
		t.Fatal("Bot-scoped login was unavailable to its Bot", logins, err)
	}
	if logins, err := db.WebsiteLoginsForPage(ctx, other.ID, page, id); err != nil || len(logins) != 0 {
		t.Fatal("another Bot received a scoped login", logins, err)
	}
	if _, err := db.SaveWebsiteLogin(ctx, SealedWebsiteLogin{
		WebsiteLogin: WebsiteLogin{ID: ID(), Name: name, LoginURL: page, Origin: origin},
		Ciphertext:   []byte("shared ciphertext"),
	}); err != nil {
		t.Fatal("Bot-scoped login blocked saving a shared login", err)
	}
	if err := db.DeleteWebsiteLogin(ctx, id, 1); err != nil {
		t.Fatal("administrator could not manage restored credential", err)
	}
}
