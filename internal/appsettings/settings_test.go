package appsettings

import (
	"encoding/base64"
	"errors"
	"testing"

	"botora/internal/store"
	"botora/internal/tailscale"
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
	sealed := gcm.Seal(nil, nil, []byte(`{"revision":1}`), []byte("wrong/application_v1"))
	if err := db.SaveAppSettings(base64.StdEncoding.EncodeToString(sealed)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := vault.Load(); !errors.Is(err, ErrSettingsAuthentication) || ok {
		t.Fatalf("old ciphertext was read: ok=%v, err=%v", ok, err)
	}
}

func TestVaultSealsAndRedactsTailscaleAuthKey(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	vault := NewVault(db, dir)
	in := Settings{
		Revision: 2,
		Tailscale: &tailscale.Config{
			Mode:       tailscale.ModeTSNet,
			Hostname:   "botora-home",
			AuthKey:    "tskey-auth-secret-123",
			HasAuthKey: true,
		},
	}
	if err := vault.Save(in); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, ok, err := vault.Load()
	if err != nil || !ok || got.Tailscale == nil {
		t.Fatalf("Load = (%+v, ok=%v, err=%v)", got, ok, err)
	}
	if got.Tailscale.AuthKey != "tskey-auth-secret-123" || got.Tailscale.HasAuthKey {
		t.Fatalf("loaded Tailscale secret state = %+v", got.Tailscale)
	}

	pub := got.Public()
	if pub.Tailscale == nil || pub.Tailscale.AuthKey != "" || !pub.Tailscale.HasAuthKey {
		t.Fatalf("Public() leaked or missed HasAuthKey: %+v", pub.Tailscale)
	}
}
