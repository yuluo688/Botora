package browser

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"botora/internal/sites"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"golang.org/x/net/publicsuffix"
)

const (
	assetCount = 64
	assetBytes = 10 << 20
)

// Fetch presentation assets ourselves so Chromium never sends page cookies,
// referrers or ambient browser credentials. The browser proxy itself remains
// single-host. Separately verified public CDN scripts and first-party images
// may use the direct asset client, never a document or authenticated request.
type assetClient struct {
	main, direct *http.Client
	slots        chan struct{}
}

func newAssetClient(proxy string, roots *x509.CertPool) *assetClient {
	dial := &net.Dialer{Timeout: 2 * time.Second}
	makeClient := func() *http.Client {
		return &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			DialContext:     dial.DialContext, TLSHandshakeTimeout: 2 * time.Second,
			ResponseHeaderTimeout: 2500 * time.Millisecond, MaxResponseHeaderBytes: 32 << 10,
			MaxIdleConns: 12, MaxIdleConnsPerHost: 6, IdleConnTimeout: 12 * time.Second,
		}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	main, direct := makeClient(), makeClient()
	main.Transport.(*http.Transport).Proxy = func(*http.Request) (*url.URL, error) { return url.Parse(proxy) }
	direct.Transport.(*http.Transport).DialContext = func(ctx context.Context, _, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		return sites.DialPublicHTTPS(ctx, host)
	}
	return &assetClient{main: main, direct: direct, slots: make(chan struct{}, 8)}
}

func (a *assetClient) close() {
	a.main.CloseIdleConnections()
	a.direct.CloseIdleConnections()
}

type assetLoad struct {
	ctx     context.Context
	cancel  context.CancelFunc
	count   int // owned by the Fetch event loop
	bytes   atomic.Int64
	pending atomic.Int32
	changed atomic.Int64
}

type assetSpec struct {
	limit int64
	types []string
}

var renderAssets = map[network.ResourceType]map[string]assetSpec{
	network.ResourceTypeStylesheet: {".css": {512 << 10, []string{"text/css"}}},
	network.ResourceTypeFont: {
		".woff":  {512 << 10, []string{"font/woff", "application/font-woff", "application/octet-stream"}},
		".woff2": {512 << 10, []string{"font/woff2", "application/font-woff2", "application/octet-stream"}},
		".ttf":   {512 << 10, []string{"font/ttf", "application/x-font-ttf", "application/octet-stream"}},
	},
	network.ResourceTypeImage: {
		".png":  {2 << 20, []string{"image/png"}},
		".jpg":  {2 << 20, []string{"image/jpeg"}},
		".jpeg": {2 << 20, []string{"image/jpeg"}},
		".gif":  {1 << 20, []string{"image/gif"}},
		".webp": {1 << 20, []string{"image/webp"}},
		".avif": {1 << 20, []string{"image/avif"}},
		".ico":  {128 << 10, []string{"image/x-icon", "image/vnd.microsoft.icon"}},
	},
}

var webScript = assetSpec{2 << 20, []string{"text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript", "application/x-javascript"}}
var webData = assetSpec{1 << 20, []string{"application/json", "text/json"}}

func publicAsset(host, address string, resource network.ResourceType) (sites.Site, assetSpec, bool) {
	if resource == network.ResourceTypeScript || resource == network.ResourceTypeXHR || resource == network.ResourceTypeFetch {
		u, err := url.Parse(address)
		if err != nil || len(address) > 2048 || strings.ContainsAny(address, "#\\\r\n\t") {
			return sites.Site{}, assetSpec{}, false
		}
		base := *u
		base.RawQuery, base.ForceQuery = "", false
		asset, ok := sites.PublicWeb(base.String())
		if !ok || sites.IsAccessPage("", asset.URL) {
			return sites.Site{}, assetSpec{}, false
		}
		u.Host = asset.Name
		asset.URL = u.String()
		if resource == network.ResourceTypeScript {
			ext := strings.ToLower(path.Ext(u.Path))
			return asset, webScript, ext == ".js" || ext == ".mjs" || (ext == "" && host == asset.Name)
		}
		return asset, webData, host == asset.Name
	}
	asset, ok := sites.PublicWeb(address)
	if !ok || sites.IsAccessPage("", asset.URL) {
		return sites.Site{}, assetSpec{}, false
	}
	if asset.Name != host && (resource != network.ResourceTypeImage || !firstParty(host, asset.Name)) {
		return sites.Site{}, assetSpec{}, false
	}
	spec, ok := renderAssets[resource][strings.ToLower(path.Ext(asset.URL))]
	if asset.Name != host && strings.HasSuffix(strings.ToLower(asset.URL), ".ico") {
		ok = false
	}
	return asset, spec, ok
}

// Do not block a task indefinitely on visual resources. Give quick styles and
// visible images time to settle; the verified HTML remains usable without them.
func (v *PublicPage) waitPresentation(ctx context.Context, maxWait time.Duration) {
	load := v.assetLoad.Load()
	if load == nil || load.ctx.Err() != nil {
		return
	}
	ctx, stop := context.WithTimeout(ctx, maxWait)
	defer stop()
	const quiet = 110 * time.Millisecond
	start := time.Now()
	tick := time.NewTicker(65 * time.Millisecond)
	defer tick.Stop()
	for {
		if load.pending.Load() == 0 && time.Since(start) >= quiet && time.Now().UnixNano()-load.changed.Load() >= int64(quiet) {
			if ready, err := evalPublic[bool](v, ctx, 250*time.Millisecond, `document.readyState !== 'loading' && (!document.fonts || document.fonts.status === 'loaded')`); err == nil && ready && load.pending.Load() == 0 {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func firstParty(a, b string) bool {
	suffix, icann := publicsuffix.PublicSuffix(a)
	if !icann && !strings.Contains(suffix, ".") { // Unknown TLD: no sibling access.
		return false
	}
	left, err := publicsuffix.EffectiveTLDPlusOne(a)
	right, err2 := publicsuffix.EffectiveTLDPlusOne(b)
	return err == nil && err2 == nil && left == right
}

func (v *PublicPage) serveAsset(ctx context.Context, session cdp.Session, r *fetch.EventRequestPaused) bool {
	if v.assets == nil || !v.readOnlyGET(r) || r.RedirectedRequestID != "" {
		return false
	}
	load := v.assetLoad.Load()
	res := v.response.Load()
	if load == nil || load.ctx.Err() != nil || res == nil || !res.html || res.status < 200 || res.status >= 300 || sites.IsAccessPage("", res.url) || load.count >= assetCount {
		return false
	}
	asset, spec, ok := publicAsset(v.site.Name, r.Request.URL, r.ResourceType)
	if !ok {
		return false
	}
	var authorized *authorizedRender
	if v.authorized != nil {
		if asset.Name != v.site.Name {
			return false // private rendering never contacts third parties
		}
		if r.ResourceType == network.ResourceTypeXHR || r.ResourceType == network.ResourceTypeFetch {
			u, _ := url.Parse(asset.URL)
			base := *u
			base.RawQuery, base.ForceQuery = "", false
			if base.String() == v.authorized.entry || !sites.InLoginReadPrefix(sites.Site{Name: asset.Name, URL: base.String()}, v.authorized.jsonPrefix) {
				return false
			}
			authorized = v.authorized
		}
	}
	load.count++
	load.pending.Add(1)
	load.changed.Store(time.Now().UnixNano())
	go func() {
		defer func() { load.changed.Store(time.Now().UnixNano()); load.pending.Add(-1) }()
		assetCtx, done := context.WithTimeout(load.ctx, 4*time.Second)
		body, headers := v.assets.get(assetCtx, load, asset, spec, v.site.Name, authorized)
		done()
		c, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		if body == nil || load.ctx.Err() != nil {
			_, _ = cdp.Call(c, session, fetch.FailRequest, fetch.FailRequestParams{RequestID: r.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
			return
		}
		_, _ = cdp.Call(c, session, fetch.FulfillRequest, fetch.FulfillRequestParams{
			RequestID:       r.RequestID,
			ResponseCode:    http.StatusOK,
			ResponseHeaders: headers,
			Body:            body,
		})
	}()
	return true
}

func (a *assetClient) get(ctx context.Context, load *assetLoad, asset sites.Site, spec assetSpec, host string, authorized *authorizedRender) ([]byte, []*fetch.HeaderEntry) {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	case <-ctx.Done():
		return nil, nil
	}
	if load.bytes.Load() >= assetBytes {
		return nil, nil
	}
	client := a.main
	if asset.Name != host {
		client = a.direct
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return nil, nil
	}
	req.Header.Set("User-Agent", "Botora/1.0 (Public read-only browser)")
	req.Header.Set("Accept", strings.Join(spec.types, ", "))
	if authorized != nil && (asset.Name != host || !authorized.addCookies(req)) {
		return nil, nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, nil
	}
	defer res.Body.Close()
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	allowed := false
	for _, candidate := range spec.types {
		allowed = allowed || kind == candidate
	}
	if res.StatusCode != http.StatusOK || !allowed || res.ContentLength > spec.limit || strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Disposition")), "attachment") {
		return nil, nil
	}
	// Reserve before reading; concurrent downloads cannot each consume the
	// same remaining byte budget, including for chunked or gzip responses.
	limit := spec.limit
	if res.ContentLength >= 0 {
		limit = res.ContentLength
	}
	for {
		used := load.bytes.Load()
		limit = min(limit, assetBytes-used)
		if limit <= 0 || res.ContentLength > limit {
			return nil, nil
		}
		if load.bytes.CompareAndSwap(used, used+limit) {
			break
		}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	load.bytes.Add(min(int64(len(body)), limit) - limit)
	if err != nil || len(body) == 0 || int64(len(body)) > limit {
		return nil, nil
	}
	headers := []*fetch.HeaderEntry{{Name: "Content-Type", Value: res.Header.Get("Content-Type")}, {Name: "Cache-Control", Value: "no-store"}, {Name: "X-Content-Type-Options", Value: "nosniff"}}
	for _, name := range []string{"Access-Control-Allow-Origin", "Cross-Origin-Resource-Policy"} {
		if value := res.Header.Get(name); value != "" {
			headers = append(headers, &fetch.HeaderEntry{Name: name, Value: value})
		}
	}
	return body, headers
}
