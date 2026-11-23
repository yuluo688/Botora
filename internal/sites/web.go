package sites

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

type Site struct {
	Name string // normalized hostname
	URL  string // starting URL
}

func (s Site) BrowseURL(raw string) (string, bool) {
	u, ok := publicWebURL(raw, false)
	if !ok || u.Host != s.Name {
		return "", false
	}
	return u.String(), true
}

// PublicWeb scopes a chat task to one HTTPS hostname. The egress gateway must
// still resolve that hostname itself and dial only a verified public address.
func PublicWeb(raw string) (Site, bool) {
	u, ok := publicWebURL(raw, false)
	if !ok {
		return Site{}, false
	}
	return Site{Name: u.Host, URL: u.String()}, true
}

// LoginEntry is only for an operator-configured human session. It does not
// grant a public browser tool access to sign-in forms or gated pages.
func LoginEntry(raw string) (Site, bool) {
	u, ok := publicWebURL(raw, true)
	if !ok {
		return Site{}, false
	}
	return Site{Name: u.Host, URL: u.String()}, true
}

// LoginRead validates an exact document on the sign-in origin, not a grant.
func LoginRead(entry, address string) (Site, bool) {
	login, ok := LoginEntry(entry)
	read, valid := PublicWeb(address)
	return read, ok && valid && read.Name == login.Name && read.URL != login.URL && !IsAccessPage("", read.URL)
}

var loginContentSelector = regexp.MustCompile(`^(?:main|article|[.#][a-zA-Z_][a-zA-Z0-9_-]{0,63})$`)

func LoginReadSelector(value string) bool { return loginContentSelector.MatchString(value) }

// A deployment-approved directory, not a URL, wildcard, or whole-site grant.
var loginPathPrefix = regexp.MustCompile(`^/(?:[a-zA-Z0-9_-]+/)+$`)

func LoginReadPrefix(prefix string) bool {
	if len(prefix) > 256 || !loginPathPrefix.MatchString(prefix) {
		return false
	}
	const host = "https://example.org"
	_, ok := LoginRead(host+"/login", host+prefix)
	return ok
}

func InLoginReadPrefix(site Site, prefix string) bool {
	validated, ok := PublicWeb(site.URL)
	if !ok || validated != site || !LoginReadPrefix(prefix) || IsAccessPage("", site.URL) {
		return false
	}
	u, _ := url.Parse(site.URL)
	if !strings.HasPrefix(u.EscapedPath(), prefix) || u.EscapedPath() == prefix {
		return false
	}
	// No reserved punctuation that a router might reinterpret as a path
	// separator, path parameters, or a second authority. Unicode slugs work.
	return !strings.ContainsFunc(u.Path, func(r rune) bool {
		if r > unicode.MaxASCII {
			return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
		}
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/-._~", r))
	})
}

func publicWebURL(raw string, login bool) (*url.URL, bool) {
	if len(raw) > 1536 || strings.ContainsAny(raw, "\\#") || strings.ContainsFunc(raw, unicode.IsSpace) {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Host != u.Hostname() {
		return nil, false
	}
	u.Host = strings.ToLower(u.Host)
	if !PublicHostname(u.Host) {
		return nil, false
	}
	p := strings.ToLower(u.EscapedPath())
	if strings.Contains(p, "%2f") || strings.Contains(p, "%5c") || strings.Contains(p, "%25") || strings.Contains(u.Path, "//") || strings.ContainsFunc(u.Path, unicode.IsControl) {
		return nil, false
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if clean := path.Clean(u.Path); clean != u.Path && clean+"/" != u.Path {
		return nil, false
	}
	for _, seg := range strings.Split(strings.ToLower(u.Path), "/") {
		switch seg {
		case "login", "log-in", "signin", "sign-in":
			if !login {
				return nil, false
			}
		case "logout", "log-out", "signup", "sign-up", "oauth", "authorize", "delete", "subscribe", "unsubscribe", "checkout", "follow", "unfollow", "like", "unlike":
			return nil, false
		}
	}
	return u, true
}

var dnsSuffix = regexp.MustCompile(`^(?:[a-z]{2,63}|xn--[a-z0-9-]{2,59})$`)

func PublicHostname(host string) bool {
	i := strings.LastIndexByte(host, '.')
	if i < 1 || !validHost(host) || !dnsSuffix.MatchString(host[i+1:]) {
		return false
	}
	switch host[i+1:] {
	case "local", "internal", "lan", "localhost", "test", "invalid", "example", "onion", "arpa", "home", "corp":
		return false
	}
	return true
}
