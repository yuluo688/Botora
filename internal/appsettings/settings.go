// Package appsettings stores Web-managed settings without exposing credentials
// through a settings read. The local key and SQLite backup must be kept private.
package appsettings

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"bothub/internal/store"
)

type Model struct {
	Endpoint      string   `json:"endpoint"`
	Name          string   `json:"model"`
	Models        []string `json:"models,omitempty"`
	Protocol      string   `json:"protocol,omitempty"`
	Effort        string   `json:"reasoning_effort,omitempty"`
	Key           string   `json:"api_key,omitempty"`
	Reason        bool     `json:"include_encrypted_reasoning"`
	ContextTokens int      `json:"context_tokens,omitempty"`
}

type Settings struct {
	Revision     int    `json:"revision"`
	Model        *Model `json:"production_model"`
	Diagnostic   *Model `json:"fixture_model"`
	Browse       bool   `json:"public_browsing,omitempty"` // retained for backup/rollback only
	PreviewProxy string `json:"preview_proxy,omitempty"`   // retained for backup/rollback only
	GitHubLogin  bool   `json:"github_login"`
	Patches      bool   `json:"workspace_patches"`
	DesktopImage string `json:"desktop_image"`
	XAccount     string `json:"x_account_id"`
	XToken       string `json:"x_user_token,omitempty"`
	GitHubRepo   string `json:"github_event_repository"`
	GitHubBot    string `json:"github_event_bot"`
	GitHubSecret string `json:"github_event_secret,omitempty"`
}

func (s Settings) Public() Settings {
	if s.Model != nil {
		m := *s.Model
		m.Key = ""
		s.Model = &m
	}
	if s.Diagnostic != nil {
		m := *s.Diagnostic
		m.Key = ""
		s.Diagnostic = &m
	}
	s.XToken, s.GitHubSecret, s.PreviewProxy = "", "", ""
	s.Browse = false
	return s
}

type Vault struct {
	db   *store.Store
	path string
}

func NewVault(db *store.Store, dir string) Vault {
	return Vault{db: db, path: filepath.Join(dir, ".application-key")}
}

func (v Vault) Load() (Settings, bool, error) {
	var s Settings
	sealed, err := v.db.AppSettings()
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	gcm, err := v.cipher(false)
	if err != nil {
		return s, false, err
	}
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return s, false, err
	}
	cleartext, err := gcm.Open(nil, nil, data, []byte("bothub/application_v1"))
	if err != nil {
		return s, false, err
	}
	defer clear(cleartext)
	err = json.Unmarshal(cleartext, &s)
	return s, err == nil, err
}

func (v Vault) Save(s Settings, revokeX bool) error {
	gcm, err := v.cipher(true)
	if err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	defer clear(data)
	sealed := gcm.Seal(nil, nil, data, []byte("bothub/application_v1"))
	return v.db.SaveAppSettings(base64.StdEncoding.EncodeToString(sealed), revokeX)
}

// Called by the serialized settings writer; the data directory has one owner.
func (v Vault) cipher(create bool) (cipher.AEAD, error) {
	var key [32]byte
	defer clear(key[:])
	if create {
		f, err := os.OpenFile(v.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			rand.Read(key[:])
			_, writeErr := f.Write(key[:])
			err = errors.Join(writeErr, f.Sync(), f.Close())
			if err != nil {
				_ = os.Remove(v.path) // Only the file created in this call.
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	f, err := os.Open(v.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(key)) || (os.PathSeparator == '/' && info.Mode().Perm()&0077 != 0) {
		return nil, errors.New("无有效的应用设置本地密钥")
	}
	if _, err := io.ReadFull(f, key[:]); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
