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
	u, ok := publicWebURL(raw)
	if !ok || u.Host != s.Name {
		return "", false
	}
	return u.String(), true
}

// PublicWeb scopes a chat task to one HTTPS hostname. The egress gateway must
// still resolve that hostname itself and dial only a verified public address.
func PublicWeb(raw string) (Site, bool) {
	u, ok := publicWebURL(raw)
	if !ok {
		return Site{}, false
	}
	return Site{Name: u.Host, URL: u.String()}, true
}

func publicWebURL(raw string) (*url.URL, bool) {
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
		case "login", "log-in", "signin", "sign-in",
			"logout", "log-out", "signup", "sign-up", "oauth", "authorize", "delete", "subscribe", "unsubscribe", "checkout", "follow", "unfollow", "like", "unlike":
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
