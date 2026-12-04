package appsettings

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"

	"botora/internal/appsecret"
)

// ChatGPTOAuthStore persists encrypted ChatGPT OAuth registrations and tokens in
// the dedicated settings row ("chatgpt_oauth_v1") encrypted with the local
// .application-key, preventing background token refreshes from mutating
// application_v1 revisions.
type ChatGPTOAuthStore struct {
	vault Vault
}

func (v Vault) ChatGPTOAuthStore() *ChatGPTOAuthStore {
	return &ChatGPTOAuthStore{vault: v}
}

func (s *ChatGPTOAuthStore) LoadRaw(_ context.Context) ([]byte, error) {
	if s == nil || s.vault.db == nil {
		return nil, nil
	}
	sealed, err := s.vault.db.ChatGPTOAuthVault()
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if sealed == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, errors.New("ChatGPT OAuth 凭据数据已损坏")
	}
	gcm, err := s.vault.cipher(false)
	if err != nil {
		return nil, err
	}
	plaintext, err := gcm.Open(nil, nil, raw, []byte(appsecret.ChatGPTOAuthAAD))
	if err != nil {
		return nil, errors.New("无法解密 ChatGPT OAuth 凭据")
	}
	return plaintext, nil
}

func (s *ChatGPTOAuthStore) SaveRaw(_ context.Context, plaintext []byte) error {
	if s == nil || s.vault.db == nil {
		return errors.New("缺少应用设置存储")
	}
	gcm, err := s.vault.cipher(true)
	if err != nil {
		return err
	}
	sealed := gcm.Seal(nil, nil, plaintext, []byte(appsecret.ChatGPTOAuthAAD))
	return s.vault.db.SaveChatGPTOAuthVault(base64.StdEncoding.EncodeToString(sealed))
}
