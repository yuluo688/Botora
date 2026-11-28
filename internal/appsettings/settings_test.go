package appsettings

import (
	"encoding/base64"
	"errors"
	"testing"

	"botora/internal/store"
)

func TestVaultRejectsOldApplicationCiphertext(t *testing.T) {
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
	sealed := gcm.Seal(nil, nil, []byte(`{"revision":1}`), []byte("bothub/application_v1"))
	if err := db.SaveAppSettings(base64.StdEncoding.EncodeToString(sealed), false); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := vault.Load(); !errors.Is(err, ErrSettingsAuthentication) || ok {
		t.Fatalf("old ciphertext was read: ok=%v, err=%v", ok, err)
	}
}
