package appsettings

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"botora/internal/appsecret"
	"botora/internal/store"
)

func TestOpeningV30RetainsEncryptedModelsAndBotCredentials(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	owner, err := db.CreateBot("owner", "拥有凭据的 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateBot("other", "其他 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	vault := NewVault(db, dir)
	gcm, err := vault.cipher(true)
	if err != nil {
		t.Fatal(err)
	}
	const page = "https://example.test/login"
	settings := []byte(`{"revision":7,"production_model":{"endpoint":"https://models.example/v1/responses","model":"saved-model","models":["second-model","saved-model"],"api_key":"old-test-key","context_tokens":65536,"reasoning_effort":"medium","include_encrypted_reasoning":true},"github_login":true}`)
	sealed := gcm.Seal(nil, nil, settings, []byte("bothub/application_v1"))
	if err := db.SaveAppSettings(base64.StdEncoding.EncodeToString(sealed), false); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	legacyDB, err := sql.Open("sqlite", filepath.Join(dir, "botora.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer legacyDB.Close()
	if _, err := legacyDB.Exec("DROP TABLE routine_runs; PRAGMA user_version=30"); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"bothub", "botora"} {
		id := prefix + "-credential"
		aad := []byte(prefix + "/website-login/v1\x00" + id + "\x00" + owner.ID + "\x00" + page)
		credential := gcm.Seal(nil, nil, []byte(`{"Username":"original-user","Password":"original-test-password"}`), aad)
		if _, err := legacyDB.Exec(`INSERT INTO website_logins(id,name,login_url,origin,ciphertext,revision,legacy_bot_id)
 VALUES(?,?,?,?,?,3,?)`, id, prefix, page, "https://example.test", credential, owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	vault = NewVault(db, dir)
	current, ok, err := vault.Load()
	if err != nil || !ok || !current.GitHubLogin || current.Revision != 7 {
		t.Fatalf("failed to use migrated settings: %v", err)
	}
	model := current.FindModel(current.DefaultProvider, current.DefaultModel)
	if model == nil || model.Name != "saved-model" || model.Key != "old-test-key" || model.ContextTokens != 65536 || model.Effort != "medium" || model.Protocol != "responses" || !model.Reason {
		t.Fatal("migrated model settings are incomplete")
	}
	if current.FindModel(current.DefaultProvider, "second-model") == nil {
		t.Fatal("alternate model list was lost")
	}
	website := vault.WebsiteVault()
	assertCredential := func(bot, id string) error {
		return website.Use(t.Context(), bot, page, id, func(gotPage, user, password string) error {
			if gotPage != page || user != "original-user" || password != "original-test-password" {
				t.Error("selected credential contents changed")
			}
			return nil
		})
	}
	for _, prefix := range []string{"bothub", "botora"} {
		id := prefix + "-credential"
		if err := assertCredential(owner.ID, id); err != nil {
			t.Fatal(err)
		}
		if err := assertCredential(other.ID, id); !errors.Is(err, ErrNoWebsiteLogin) {
			t.Fatalf("unexpected credential visibility for other Bot: %v", err)
		}
	}
	item, err := website.Save(t.Context(), store.WebsiteLogin{ID: "bothub-credential", Name: "已改名", LoginURL: page, Revision: 3}, nil, "")
	if err != nil || item.BotID != owner.ID || item.Revision != 4 {
		t.Fatalf("could not manage restored credential: %v", err)
	}
	if err := assertCredential(owner.ID, item.ID); err != nil {
		t.Fatal(err)
	}

	backups, err := os.ReadDir(filepath.Join(dir, "migration-backups"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one completed backup: %v", err)
	}
	key, err := appsecret.ReadKey(filepath.Join(dir, appsecret.KeyFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key[:])
	backupKey, err := appsecret.ReadKey(filepath.Join(dir, "migration-backups", backups[0].Name(), appsecret.KeyFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(backupKey[:])
	if !bytes.Equal(key[:], backupKey[:]) {
		t.Fatal("migration backup does not have the original application key")
	}
}
