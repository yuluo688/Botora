package appsettings

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"botora/internal/store"
	"golang.org/x/net/idna"
)

var (
	ErrNoWebsiteLogin               = errors.New("此登录页没有可用的共享凭据")
	ErrWebsiteLoginURL              = errors.New("请输入有效的 HTTPS 登录页地址，本机回环地址可用 HTTP")
	ErrWebsiteLoginDetails          = errors.New("请填写有效的名称和登录凭据")
	ErrWebsiteLoginPasswordRequired = errors.New("新增凭据、更新账号或更改登录页时，请重新填写密码")
)

type WebsiteLoginChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type WebsiteLoginChoicesError struct {
	Choices []WebsiteLoginChoice
}

func (*WebsiteLoginChoicesError) Error() string {
	return "此登录页有多条已保存的凭据，请指定要使用的条目"
}

type websiteSecret struct {
	Username string
	Password string
}

type WebsiteVault struct {
	vault Vault
	mu    sync.RWMutex
}

func (v Vault) WebsiteVault() *WebsiteVault {
	return &WebsiteVault{vault: v}
}

// WebsiteLoginAddress drops query strings and fragments, which may carry login
// tokens. Match the resulting scheme, host, port and escaped path exactly.
func WebsiteLoginAddress(raw string) (page, origin string, err error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || strings.Contains(raw, "\\") || strings.ContainsFunc(raw, unicode.IsControl) ||
		u.User != nil || u.Opaque != "" || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", "", ErrWebsiteLoginURL
	}
	host := strings.ToLower(u.Hostname())
	ip, ipErr := netip.ParseAddr(host)
	if ipErr == nil {
		if ip.Zone() != "" {
			return "", "", ErrWebsiteLoginURL
		}
		host = ip.String()
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || host == "" {
			return "", "", ErrWebsiteLoginURL
		}
	}
	if u.Scheme == "http" && host != "localhost" && !ip.IsLoopback() {
		return "", "", ErrWebsiteLoginURL
	}
	port := u.Port()
	u.Host = host
	if ip.Is6() {
		u.Host = "[" + host + "]"
	}
	if port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return "", "", ErrWebsiteLoginURL
		}
		if (u.Scheme != "https" || number != 443) && (u.Scheme != "http" || number != 80) {
			u.Host = net.JoinHostPort(host, strconv.FormatUint(number, 10))
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
	return u.String(), u.Scheme + "://" + u.Host, nil
}

func (v *WebsiteVault) HasLogins(ctx context.Context) bool {
	return v.vault.db.HasWebsiteLogin(ctx)
}

func (v *WebsiteVault) ProtectsOrigin(ctx context.Context, address string) (bool, error) {
	_, origin, err := WebsiteLoginAddress(address)
	if err != nil {
		return false, nil
	}
	return v.vault.db.HasWebsiteLoginOrigin(ctx, origin)
}

func (v *WebsiteVault) Save(ctx context.Context, info store.WebsiteLogin, username *string, password string) (store.WebsiteLogin, error) {
	info.Name = strings.TrimSpace(info.Name)
	if info.Name == "" || utf8.RuneCountInString(info.Name) > 80 || strings.ContainsFunc(info.Name, unicode.IsControl) ||
		len(password) > 1024 || strings.ContainsFunc(password, unicode.IsControl) ||
		(username != nil && (len(*username) > 512 || strings.ContainsFunc(*username, unicode.IsControl))) {
		return store.WebsiteLogin{}, ErrWebsiteLoginDetails
	}
	var err error
	info.LoginURL, info.Origin, err = WebsiteLoginAddress(info.LoginURL)
	if err != nil {
		return store.WebsiteLogin{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if info.ID == "" {
		info.ID = store.ID()
	}
	record := store.SealedWebsiteLogin{WebsiteLogin: info}
	var old store.SealedWebsiteLogin
	if info.Revision > 0 {
		old, err = v.vault.db.WebsiteLoginByID(ctx, info.ID)
		if err != nil {
			return store.WebsiteLogin{}, err
		}
		if old.Revision != info.Revision {
			return store.WebsiteLogin{}, store.ErrConflict
		}
	}
	samePage := old.LoginURL == info.LoginURL
	if password != "" {
		secret := websiteSecret{Password: password}
		if username != nil {
			secret.Username = *username
		} else if samePage {
			previous, err := v.open(old)
			if err != nil {
				return store.WebsiteLogin{}, err
			}
			secret.Username = previous.Username
		}
		gcm, err := v.vault.cipher(true)
		if err != nil {
			return store.WebsiteLogin{}, err
		}
		data, err := json.Marshal(secret)
		if err != nil {
			return store.WebsiteLogin{}, err
		}
		defer clear(data)
		record.Ciphertext = gcm.Seal(nil, nil, data, websiteLoginAAD(record))
	} else {
		if !samePage || username != nil {
			return store.WebsiteLogin{}, ErrWebsiteLoginPasswordRequired
		}
		record.Ciphertext = old.Ciphertext
		record.LegacyBotID = old.LegacyBotID
	}
	return v.vault.db.SaveWebsiteLogin(ctx, record)
}

func (v *WebsiteVault) Delete(ctx context.Context, id string, revision int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.vault.db.DeleteWebsiteLogin(ctx, id, revision)
}

// Use selects a credential for the exact observed page. Keep the read lock
// until the browser has finished using the credential.
func (v *WebsiteVault) Use(ctx context.Context, botID, address, credentialID string, send func(page, username, password string) error) error {
	page, _, err := WebsiteLoginAddress(address)
	if err != nil {
		return ErrNoWebsiteLogin
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	records, err := v.vault.db.WebsiteLoginsForPage(ctx, botID, page, credentialID)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return ErrNoWebsiteLogin
	}
	if len(records) > 1 {
		choices := make([]WebsiteLoginChoice, 0, len(records))
		for _, record := range records {
			choices = append(choices, WebsiteLoginChoice{ID: record.ID, Name: record.Name})
		}
		return &WebsiteLoginChoicesError{Choices: choices}
	}
	secret, err := v.open(records[0])
	if err != nil {
		return err
	}
	return send(page, secret.Username, secret.Password)
}

func (v *WebsiteVault) open(record store.SealedWebsiteLogin) (websiteSecret, error) {
	var secret websiteSecret
	gcm, err := v.vault.cipher(false)
	if err != nil {
		return secret, err
	}
	cleartext, err := gcm.Open(nil, nil, record.Ciphertext, websiteLoginAAD(record))
	if err != nil && record.LegacyBotID != "" {
		// Compatibility fallback for credentials encrypted before the BotHub -> Botora rename.
		cleartext, err = gcm.Open(nil, nil, record.Ciphertext, legacyWebsiteLoginAAD(record))
	}
	if err != nil {
		return secret, err
	}
	defer clear(cleartext)
	err = json.Unmarshal(cleartext, &secret)
	return secret, err
}

func websiteLoginAAD(l store.SealedWebsiteLogin) []byte {
	if l.LegacyBotID != "" {
		return []byte("botora/website-login/v1\x00" + l.ID + "\x00" + l.LegacyBotID + "\x00" + l.LoginURL)
	}
	return []byte("botora/website-login/v2\x00" + l.ID + "\x00" + l.LoginURL)
}

func legacyWebsiteLoginAAD(l store.SealedWebsiteLogin) []byte {
	return []byte("bothub/website-login/v1\x00" + l.ID + "\x00" + l.LegacyBotID + "\x00" + l.LoginURL)
}
