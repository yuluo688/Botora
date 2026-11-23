package sites

import (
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
		if ok && !IsAccessPage("", site.URL) {
			out = append(out, site)
		}
	}
	return out
}
