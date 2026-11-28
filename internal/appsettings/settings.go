// Package appsettings stores Web-managed settings without exposing credentials
// through a settings read. The local key and SQLite backup must be kept private.
package appsettings

import (
	"context"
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
	"slices"
	"strings"
	"sync"

	"botora/internal/store"
	"botora/internal/updater"
)

type ProviderModel struct {
	ID            string `json:"id"`
	ContextTokens int    `json:"context_tokens,omitempty"`
	Effort        string `json:"reasoning_effort,omitempty"`
}

type ModelProvider struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Protocol string          `json:"protocol"`
	Endpoint string          `json:"endpoint"`
	Key      string          `json:"api_key,omitempty"`
	HasKey   bool            `json:"has_key,omitempty"`
	Models   []ProviderModel `json:"models,omitempty"`
}

type MCPServer struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Enabled          bool              `json:"enabled"`
	Transport        string            `json:"transport"`
	Command          string            `json:"command,omitempty"`
	Args             []string          `json:"args,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	HasEnv           bool              `json:"has_env,omitempty"`
	URL              string            `json:"url,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
	HasHeaders       bool              `json:"has_headers,omitempty"`
	SkipConfirmation bool              `json:"skip_confirmation,omitempty"`
}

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
	Revision           int             `json:"revision"`
	Providers          []ModelProvider `json:"providers,omitempty"`
	MCPServers         []MCPServer     `json:"mcp_servers,omitempty"`
	DefaultProvider    string          `json:"default_provider_id,omitempty"`
	DefaultModel       string          `json:"default_model_id,omitempty"`
	UseDefaultModel    *bool           `json:"use_default_for_unspecified,omitempty"`
	Diagnostic         *Model          `json:"fixture_model"`
	GitHubLogin        bool            `json:"github_login"`
	Patches            bool            `json:"workspace_patches"`
	DesktopImage       string          `json:"desktop_image"`
	XAccount           string          `json:"x_account_id"`
	XToken             string          `json:"x_user_token,omitempty"`
	GitHubRepo         string          `json:"github_event_repository"`
	GitHubBot          string          `json:"github_event_bot"`
	GitHubSecret       string          `json:"github_event_secret,omitempty"`
	UpdateAutoCheck    *bool           `json:"update_auto_check,omitempty"`
	UpdateAutoDownload *bool           `json:"update_auto_download,omitempty"`
	UpdateChannel      string          `json:"update_channel,omitempty"`
	UpdateMirrorURL    string          `json:"update_mirror_url,omitempty"`
}

// UpdatePrefs returns normalized updater preferences with safe defaults.
func (s Settings) UpdatePrefs() updater.Preferences {
	autoCheck := s.UpdateAutoCheck == nil || *s.UpdateAutoCheck
	autoDownload := s.UpdateAutoDownload == nil || *s.UpdateAutoDownload
	channel := strings.TrimSpace(s.UpdateChannel)
	if channel != updater.ChannelBeta {
		channel = updater.ChannelStable
	}
	return updater.Preferences{
		AutoCheck:    autoCheck,
		AutoDownload: autoDownload,
		Channel:      channel,
		MirrorURL:    strings.TrimSpace(s.UpdateMirrorURL),
	}
}

func (s Settings) UseDefaultEnabled() bool {
	return s.UseDefaultModel == nil || *s.UseDefaultModel
}

func (s Settings) FindModel(providerID, modelID string) *Model {
	if providerID == "" || modelID == "" {
		return nil
	}
	for _, p := range s.Providers {
		if p.ID != providerID {
			continue
		}
		for _, m := range p.Models {
			if m.ID != modelID {
				continue
			}
			return &Model{
				Endpoint:      p.Endpoint,
				Name:          m.ID,
				Protocol:      p.Protocol,
				Effort:        m.Effort,
				Key:           p.Key,
				ContextTokens: m.ContextTokens,
			}
		}
		return nil
	}
	return nil
}

func (s Settings) Public() Settings {
	if len(s.Providers) > 0 {
		ps := make([]ModelProvider, len(s.Providers))
		for i, p := range s.Providers {
			p.HasKey = p.Key != ""
			p.Key = ""
			p.Models = slices.Clone(p.Models)
			ps[i] = p
		}
		s.Providers = ps
	}
	if len(s.MCPServers) > 0 {
		ms := make([]MCPServer, len(s.MCPServers))
		for i, srv := range s.MCPServers {
			srv.Args = slices.Clone(srv.Args)
			srv.Env, srv.HasEnv = redactStringMap(srv.Env)
			srv.Headers, srv.HasHeaders = redactStringMap(srv.Headers)
			ms[i] = srv
		}
		s.MCPServers = ms
	}
	if s.Diagnostic != nil {
		m := *s.Diagnostic
		m.Key = ""
		m.Models = slices.Clone(m.Models)
		s.Diagnostic = &m
	}
	s.XToken, s.GitHubSecret = "", ""
	return s
}

type Vault struct {
	db    *store.Store
	path  string
	keyMu *sync.Mutex
}

var ErrSettingsAuthentication = errors.New("已保存的应用设置未通过加密校验")

func NewVault(db *store.Store, dir string) Vault {
	return Vault{db: db, path: filepath.Join(dir, ".application-key"), keyMu: &sync.Mutex{}}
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
	cleartext, err := gcm.Open(nil, nil, data, []byte("botora/application_v1"))
	if err != nil {
		return s, false, ErrSettingsAuthentication
	}
	defer clear(cleartext)
	err = json.Unmarshal(cleartext, &s)
	return s, err == nil, err
}

func redactStringMap(in map[string]string) (map[string]string, bool) {
	if len(in) == 0 {
		return nil, false
	}
	out := make(map[string]string, len(in))
	hasSecret := false
	for k, v := range in {
		if v != "" {
			hasSecret = true
		}
		out[k] = ""
	}
	return out, hasSecret
}

func (v Vault) Save(s Settings, revokeX bool) error {
	sealed, err := v.seal(s)
	if err != nil {
		return err
	}
	return v.db.SaveAppSettings(sealed, revokeX)
}

func (v Vault) SaveMCPInstallation(ctx context.Context, s Settings, task store.Task, id string) error {
	sealed, err := v.seal(s)
	if err != nil {
		return err
	}
	return v.db.SaveAppSettingsWithBotMCP(ctx, task, id, sealed)
}

func (v Vault) seal(s Settings) (string, error) {
	for i := range s.Providers {
		s.Providers[i].HasKey = false
	}
	for i := range s.MCPServers {
		s.MCPServers[i].HasEnv = false
		s.MCPServers[i].HasHeaders = false
	}
	gcm, err := v.cipher(true)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	defer clear(data)
	sealed := gcm.Seal(nil, nil, data, []byte("botora/application_v1"))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (v Vault) cipher(create bool) (cipher.AEAD, error) {
	v.keyMu.Lock()
	defer v.keyMu.Unlock()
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
