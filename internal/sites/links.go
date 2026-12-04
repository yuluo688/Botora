package sites

import (
	"net/url"
	"regexp"
	"strings"
)

var explicitHTTPS = regexp.MustCompile(`https://[^\s<>"，、。！？；（）【】]+`)

// ExplicitLinks is an authorization set, not an intent parser. Finding a
// literal link in the user's message never opens it or selects a tool.
func ExplicitLinks(text string) []Site {
	var out []Site
	for _, raw := range explicitHTTPS.FindAllString(text, 12) {
		site, ok := PublicWeb(strings.TrimRight(raw, "`),;!"))
		if ok && !isAccessPage(site.URL) {
			out = append(out, site)
		}
	}
	return out
}

func isAccessPage(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	for _, segment := range strings.Split(strings.ToLower(u.Path), "/") {
		switch strings.SplitN(segment, ".", 2)[0] {
		case "login", "signin", "logout", "captcha", "verify", "visitor", "challenge", "register":
			return true
		}
	}
	return false
}
