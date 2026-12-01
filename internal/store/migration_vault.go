package store

import (
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"botora/internal/appsecret"
)

func migrateVault(tx *sql.Tx, keyPath string) error {
	var settings string
	err := tx.QueryRow("SELECT value FROM settings WHERE key='application_v1'").Scan(&settings)
	hasSettings := err == nil
	if !hasSettings && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var hasLegacyLogins bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM website_logins WHERE legacy_bot_id<>'')").Scan(&hasLegacyLogins); err != nil {
		return err
	}
	if !hasSettings && !hasLegacyLogins {
		return nil
	}
	gcm, err := appsecret.ReadCipher(keyPath)
	if err != nil {
		return err
	}
	if hasSettings {
		if err := migrateModelSettings(tx, gcm, settings); err != nil {
			return err
		}
	}
	if hasLegacyLogins {
		return migrateWebsiteCredentials(tx, gcm)
	}
	return nil
}

func migrateModelSettings(tx *sql.Tx, gcm cipher.AEAD, settings string) error {
	data, err := base64.StdEncoding.DecodeString(settings)
	if err != nil {
		return err
	}
	aad := []byte(appsecret.ApplicationAAD)
	cleartext, err := gcm.Open(nil, nil, data, aad)
	legacyCipher := err != nil
	if legacyCipher {
		cleartext, err = gcm.Open(nil, nil, data, []byte("bothub/application_v1"))
		if err != nil {
			return errors.New("历史应用设置未通过加密校验")
		}
	}
	defer clear(cleartext)
	upgraded, err := migrateSingleModel(cleartext)
	if err != nil {
		return err
	}
	if upgraded == nil && !legacyCipher {
		return nil
	}
	if upgraded != nil {
		defer clear(upgraded)
		cleartext = upgraded
	}
	sealed := base64.StdEncoding.EncodeToString(gcm.Seal(nil, nil, cleartext, aad))
	_, err = tx.Exec("UPDATE settings SET value=? WHERE key='application_v1'", sealed)
	return err
}

func migrateSingleModel(cleartext []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(cleartext, &fields); err != nil {
		return nil, err
	}
	defer func() {
		for _, field := range fields {
			clear(field)
		}
	}()
	if fields == nil {
		return nil, errors.New("历史应用设置不是 JSON 对象")
	}
	if len(fields["production_model"]) == 0 {
		return nil, nil
	}
	var model struct {
		Endpoint string   `json:"endpoint"`
		Name     string   `json:"model"`
		Models   []string `json:"models"`
		Protocol string   `json:"protocol"`
		Effort   string   `json:"reasoning_effort"`
		Key      string   `json:"api_key"`
		Context  int      `json:"context_tokens"`
		Reason   bool     `json:"include_encrypted_reasoning"`
	}
	if err := json.Unmarshal(fields["production_model"], &model); err != nil {
		return nil, err
	}
	model.Endpoint = strings.TrimSpace(model.Endpoint)
	if model.Endpoint == "" {
		return nil, nil
	}
	protocol := strings.TrimSpace(model.Protocol)
	if protocol == "" {
		protocol = "responses"
	}
	var providers []json.RawMessage
	if raw := fields["providers"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &providers); err != nil {
			return nil, err
		}
	}
	defer func() {
		for _, provider := range providers {
			clear(provider)
		}
	}()
	if len(providers) > 0 {
		if model.Reason {
			return migrateCatalogReason(fields, providers, model.Name, model.Endpoint, protocol)
		}
		return nil, nil
	}
	type catalogModel struct {
		ID            string `json:"id"`
		ContextTokens int    `json:"context_tokens,omitempty"`
		Effort        string `json:"reasoning_effort,omitempty"`
		Reason        bool   `json:"include_encrypted_reasoning,omitempty"`
	}
	var models []catalogModel
	seen := make(map[string]bool)
	defaultModel := strings.TrimSpace(model.Name)
	for _, id := range append(model.Models, model.Name) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if defaultModel == "" {
			defaultModel = id
		}
		models = append(models, catalogModel{id, model.Context, strings.TrimSpace(model.Effort), id == defaultModel && model.Reason})
	}
	name := "默认提供商"
	if u, err := url.Parse(model.Endpoint); err == nil && u.Hostname() != "" {
		name = u.Hostname()
	}
	var err error
	fields["providers"], err = json.Marshal([]map[string]any{{
		"id": "default", "name": name, "endpoint": model.Endpoint, "protocol": protocol, "api_key": model.Key, "models": models,
	}})
	if err != nil {
		return nil, err
	}
	fields["default_provider_id"] = json.RawMessage(`"default"`)
	fields["default_model_id"], err = json.Marshal(defaultModel)
	if err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// Old multi-provider versions retained this setting in their default model copy.
func migrateCatalogReason(fields map[string]json.RawMessage, providers []json.RawMessage, modelID, endpoint, protocol string) ([]byte, error) {
	var selected, providerID string
	if json.Unmarshal(fields["default_model_id"], &selected) != nil || selected != modelID ||
		json.Unmarshal(fields["default_provider_id"], &providerID) != nil || providerID == "" {
		return nil, nil
	}
	for i, raw := range providers {
		var provider struct {
			ID       string                       `json:"id"`
			Endpoint string                       `json:"endpoint"`
			Protocol string                       `json:"protocol"`
			Models   []map[string]json.RawMessage `json:"models"`
		}
		if err := json.Unmarshal(raw, &provider); err != nil {
			return nil, err
		}
		if provider.Protocol == "" {
			provider.Protocol = "responses"
		}
		if provider.ID != providerID || provider.Endpoint != endpoint || provider.Protocol != protocol {
			continue
		}
		for _, model := range provider.Models {
			var id string
			if json.Unmarshal(model["id"], &id) != nil || id != modelID || len(model["include_encrypted_reasoning"]) > 0 {
				continue
			}
			model["include_encrypted_reasoning"] = json.RawMessage("true")
			clear(providers[i])
			var fieldsOfProvider map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fieldsOfProvider); err != nil {
				return nil, err
			}
			var err error
			fieldsOfProvider["models"], err = json.Marshal(provider.Models)
			if err != nil {
				return nil, err
			}
			providers[i], err = json.Marshal(fieldsOfProvider)
			if err != nil {
				return nil, err
			}
			fields["providers"], err = json.Marshal(providers)
			if err != nil {
				return nil, err
			}
			return json.Marshal(fields)
		}
	}
	return nil, nil
}

func migrateWebsiteCredentials(tx *sql.Tx, gcm cipher.AEAD) error {
	type credential struct {
		id, bot, page string
		ciphertext    []byte
	}
	rows, err := tx.Query("SELECT id,legacy_bot_id,login_url,ciphertext FROM website_logins WHERE legacy_bot_id<>''")
	if err != nil {
		return err
	}
	defer rows.Close()
	var credentials []credential
	for rows.Next() {
		var entry credential
		if err := rows.Scan(&entry.id, &entry.bot, &entry.page, &entry.ciphertext); err != nil {
			return err
		}
		credentials = append(credentials, entry)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, entry := range credentials {
		legacyAAD := "/website-login/v1\x00" + entry.id + "\x00" + entry.bot + "\x00" + entry.page
		cleartext, err := gcm.Open(nil, nil, entry.ciphertext, []byte("botora"+legacyAAD))
		if err != nil {
			cleartext, err = gcm.Open(nil, nil, entry.ciphertext, []byte("bothub"+legacyAAD))
			if err != nil {
				return errors.New("历史网站登录凭据未通过加密校验")
			}
		}
		sealed := gcm.Seal(nil, nil, cleartext, appsecret.WebsiteLoginAAD(entry.id, entry.page))
		clear(cleartext)
		if _, err := tx.Exec("UPDATE website_logins SET ciphertext=? WHERE id=?", sealed, entry.id); err != nil {
			return err
		}
	}
	return nil
}
