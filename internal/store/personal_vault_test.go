package store

import (
	"bytes"
	"testing"
)

func TestPersonalVaultMigrationPreservesWebsiteLogins(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	otherBot, err := db.CreateBot("vault-migration-bot", "旧 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`
DROP TABLE personal_vault_entries;
DROP TABLE website_logins;
CREATE TABLE website_logins(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 bot_id TEXT NOT NULL REFERENCES bots(id),
 login_url TEXT NOT NULL,
 origin TEXT NOT NULL,
 ciphertext BLOB NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 UNIQUE(bot_id,login_url)
);
PRAGMA user_version=28;`); err != nil {
		t.Fatal(err)
	}
	const page, origin = "https://example.test/login", "https://example.test"
	legacyIDs := map[string]string{"b1": ID(), otherBot.ID: ID()}
	for botID, id := range legacyIDs {
		if _, err := db.db.Exec(`INSERT INTO website_logins(id,name,bot_id,login_url,origin,ciphertext,revision) VALUES(?,?,?,?,?,?,2)`,
			id, "旧凭据", botID, page, origin, []byte("existing ciphertext "+botID)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	if items, err := upgraded.PersonalVaultEntries(t.Context()); err != nil || len(items) != 0 {
		t.Fatal("migration failed to initialize the personal vault", err)
	}
	newBot, err := upgraded.CreateBot("new-bot-after-vault-migration", "新 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := upgraded.WebsiteLoginsForPage(t.Context(), newBot.ID, page, "")
	if err != nil || len(entries) != len(legacyIDs) {
		t.Fatal("new Bot cannot select from all migrated credentials", err)
	}
	for _, entry := range entries {
		if entry.ID != legacyIDs[entry.LegacyBotID] || entry.Revision != 2 || entry.Name != "旧凭据" ||
			entry.Origin != origin || !bytes.Equal(entry.Ciphertext, []byte("existing ciphertext "+entry.LegacyBotID)) {
			t.Fatal("migration changed an existing website credential")
		}
		if _, err := upgraded.SaveWebsiteLogin(t.Context(), entry); err != nil {
			t.Fatal("an existing duplicate name prevents editing a migrated credential", err)
		}
	}
}
