package appsettings

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"botora/internal/store"
)

func TestVaultDecryptsLegacyBothubCiphertexts(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	vault := NewVault(db, dir)
	gcm, err := vault.cipher(true)
	if err != nil {
		t.Fatal(err)
	}
	rawSettings, err := json.Marshal(Settings{
		Model: &Model{
			Endpoint: "https://models.example/v1/responses",
			Name:     "legacy-model",
			Protocol: "responses",
			Key:      "legacy-api-key",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sealedSettings := gcm.Seal(nil, nil, rawSettings, []byte("bothub/application_v1"))
	if err := db.SaveAppSettings(base64.StdEncoding.EncodeToString(sealedSettings), false); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := vault.Load()
	if err != nil || !ok || loaded.Model == nil || loaded.Model.Key != "legacy-api-key" {
		t.Fatalf("failed to load legacy settings: ok=%v err=%v model=%+v", ok, err, loaded.Model)
	}

	rawLogin, err := json.Marshal(websiteSecret{Username: "legacy-user", Password: "legacy-password"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := db.CreateBot("legacy-vault-another-bot", "共享凭据测试 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	wvault := vault.WebsiteVault()
	for name, aad := range map[string]func(store.SealedWebsiteLogin) []byte{
		"bothub": legacyWebsiteLoginAAD,
		"botora": websiteLoginAAD,
	} {
		t.Run(name, func(t *testing.T) {
			record := store.SealedWebsiteLogin{
				WebsiteLogin: store.WebsiteLogin{ID: store.ID(), Name: "Legacy Vault", LoginURL: "https://example.test/" + name, Origin: "https://example.test"},
				LegacyBotID:  "b1",
			}
			record.Ciphertext = gcm.Seal(nil, nil, rawLogin, aad(record))
			info, err := db.SaveWebsiteLogin(t.Context(), record)
			if err != nil {
				t.Fatal(err)
			}
			info.Name = "Renamed Legacy Vault"
			info, err = wvault.Save(t.Context(), info, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			assertLegacyLogin := func(password string) {
				t.Helper()
				called := false
				err := wvault.Use(t.Context(), bot.ID, info.LoginURL, "", func(_, user, pass string) error {
					called = true
					if user != "legacy-user" || pass != password {
						t.Error("incorrect shared credential")
					}
					return nil
				})
				if err != nil || !called {
					t.Fatal("failed to decrypt the shared legacy credential", err)
				}
			}
			assertLegacyLogin("legacy-password")
			if _, err := wvault.Save(t.Context(), info, nil, "rotated-legacy-password"); err != nil {
				t.Fatal(err)
			}
			assertLegacyLogin("rotated-legacy-password")
		})
	}
}
