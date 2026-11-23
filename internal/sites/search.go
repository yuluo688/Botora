package sites

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const searchHost = "cn.bing.com"
const searchLimit = 192 << 10
const maxSearchResults = 12

var ErrSearchUnavailable = errors.New("公开搜索暂时不可用")

type SearchResult struct {
	Title string
	Site  Site
}

var searchClient = newSearchClient(searchHost)

func newSearchClient(host string) *http.Client {
	return &http.Client{
		Timeout: 7 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if network != "tcp" || address != host+":443" {
					return nil, ErrSearchUnavailable
				}
				return DialPublicHTTPS(ctx, host)
			},
			TLSHandshakeTimeout:   4 * time.Second,
			ResponseHeaderTimeout: 5 * time.Second,
			MaxConnsPerHost:       3,
			IdleConnTimeout:       30 * time.Second,
		},
	}
}

// SearchWeb fetches a bounded RSS result list from a fixed search endpoint.
// Search pages, snippets and redirects never enter Chromium or become receipts.
func SearchWeb(ctx context.Context, query string) ([]SearchResult, error) {
	q := url.Values{"format": {"rss"}, "q": {query}, "setlang": {"zh-CN"}}
	return fetchSearch(ctx, searchClient, "https://"+searchHost+"/search?"+q.Encode(), "application/rss+xml, application/xml, text/xml", parseResults)
}

func fetchSearch(ctx context.Context, client *http.Client, address, accept string, parse func(io.Reader) ([]SearchResult, error)) ([]SearchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, ErrSearchUnavailable
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.6")
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrSearchUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrSearchUnavailable
	}
	return parse(res.Body)
}

func parseResults(r io.Reader) ([]SearchResult, error) {
	data, err := io.ReadAll(io.LimitReader(r, searchLimit+1))
	if err != nil || len(data) > searchLimit {
		return nil, ErrSearchUnavailable
	}
	var rss struct {
		XMLName xml.Name `xml:"rss"`
		Channel *struct {
			Items []struct {
				Title string `xml:"title"`
				Link  string `xml:"link"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(data, &rss); err != nil || rss.Channel == nil {
		return nil, ErrSearchUnavailable
	}
	results := make([]SearchResult, 0, maxSearchResults)
	seen := make(map[string]bool)
	for _, item := range rss.Channel.Items {
		results = appendSearchResult(results, seen, item.Title, item.Link)
		if len(results) == maxSearchResults {
			break
		}
	}
	return results, nil
}

func appendSearchResult(results []SearchResult, seen map[string]bool, label, address string) []SearchResult {
	label = strings.Join(strings.Fields(label), " ")
	site, ok := PublicWeb(strings.TrimSpace(address))
	if !ok || seen[site.URL] || label == "" || IsAccessPage(label, site.URL) {
		return results
	}
	seen[site.URL] = true
	if runes := []rune(label); len(runes) > 160 {
		label = string(runes[:160])
	}
	return append(results, SearchResult{label, site})
}

func IsAccessPage(title, address string) bool {
	label := strings.ToLower(strings.TrimSpace(title))
	if strings.Contains(label, "visitor system") {
		return true
	}
	for _, prefix := range []string{"登录", "登入", "请登录", "注册", "访客验证", "安全验证", "sign in", "log in", "login", "captcha", "access denied"} {
		if strings.HasPrefix(label, prefix) {
			return true
		}
	}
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
