package sites

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

const secondaryHost = "www.so.com"
const secondaryLimit = 1 << 20

var secondaryClient = newSearchClient(secondaryHost)

// SearchSecondary returns another public index's direct links. It never
// executes page scripts, follows tracking redirects, or returns excerpts.
func SearchSecondary(ctx context.Context, query string) ([]SearchResult, error) {
	q := url.Values{"q": {query}}
	return fetchSearch(ctx, secondaryClient, "https://"+secondaryHost+"/s?"+q.Encode(), "text/html", parseSecondary)
}

func parseSecondary(r io.Reader) ([]SearchResult, error) {
	data, err := io.ReadAll(io.LimitReader(r, secondaryLimit+1))
	if err != nil || len(data) > secondaryLimit {
		return nil, ErrSearchUnavailable
	}
	root, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, ErrSearchUnavailable
	}
	results := make([]SearchResult, 0, maxSearchResults)
	seen := map[string]bool{}
	found := false
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Data != "ul" || !hasClass(n, "result") {
			continue
		}
		found = true
		for h := range n.Descendants() {
			if h.Type != html.ElementNode || h.Data != "h3" || !hasClass(h, "res-title") {
				continue
			}
			for a := range h.ChildNodes() {
				if a.Type != html.ElementNode || a.Data != "a" {
					continue
				}
				address := attribute(a, "data-mdurl")
				if address == "" {
					address = attribute(a, "href")
				}
				if u, _ := url.Parse(address); u != nil && u.Hostname() == secondaryHost {
					continue
				}
				var title strings.Builder
				for child := range a.Descendants() {
					if child.Type == html.TextNode {
						title.WriteString(child.Data)
					}
				}
				results = appendSearchResult(results, seen, title.String(), address)
				if len(results) == maxSearchResults {
					return results, nil
				}
			}
		}
	}
	if !found {
		return nil, ErrSearchUnavailable
	}
	return results, nil
}

func attribute(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class string) bool {
	for _, c := range strings.Fields(attribute(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}
