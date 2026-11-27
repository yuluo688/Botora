package browser

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
)

// Request interception happens before Chromium sees any response. A separate
// cookie-less client prevents Chromium from storing Set-Cookie before CDP can
// sanitize the response. Location is re-intercepted and checked by allowRequest.
func (v *PublicPage) serveDocument(ctx context.Context, session cdp.Session, r *fetch.EventRequestPaused) {
	c, done := context.WithTimeout(ctx, 3*time.Second)
	defer done()
	if load := v.assetLoad.Load(); load != nil {
		stop := context.AfterFunc(load.ctx, done)
		defer stop()
	}
	status, headers, body := v.getDocument(c, r.Request.URL)
	if status != 0 {
		if _, err := cdp.Call(c, session, fetch.FulfillRequest, fetch.FulfillRequestParams{
			RequestID:       r.RequestID,
			ResponseCode:    status,
			ResponseHeaders: headers,
			Body:            body,
		}); err == nil {
			return
		}
	}
	cleanup, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, _ = cdp.Call(cleanup, session, fetch.FailRequest, fetch.FailRequestParams{
		RequestID:   r.RequestID,
		ErrorReason: network.ErrorReasonBlockedByClient,
	})
}

func (v *PublicPage) getDocument(ctx context.Context, address string) (int64, []*fetch.HeaderEntry, []byte) {
	if v.assets == nil {
		return 0, nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, nil, nil
	}
	req.Header.Set("User-Agent", "Botora/1.0 (Public read-only browser)")
	req.Header.Set("Accept", "text/html")
	if v.authorized != nil {
		if address != v.site.URL || !v.authorized.addCookies(req) {
			return 0, nil, nil
		}
	}
	res, err := v.assets.main.Do(req)
	if err != nil {
		return 0, nil, nil
	}
	defer res.Body.Close()
	status := int64(res.StatusCode)
	headers := []*fetch.HeaderEntry{{Name: "Cache-Control", Value: "no-store"}, {Name: "X-Content-Type-Options", Value: "nosniff"}}
	if status == 301 || status == 302 || status == 303 || status == 307 || status == 308 {
		if v.authorized != nil {
			err := publicAccessError("授权页面返回重定向；未访问跳转后的页面")
			var blocked error = err
			v.redirect.Store(&blocked)
			return 0, nil, nil
		}
		if location := res.Header.Get("Location"); location != "" {
			return status, append(headers, &fetch.HeaderEntry{Name: "Location", Value: location}), nil
		}
		return 0, nil, nil
	}
	if status >= 400 {
		return status, append(headers, &fetch.HeaderEntry{Name: "Content-Type", Value: "text/plain"}), nil
	}
	contentType := res.Header.Get("Content-Type")
	kind, _, _ := mime.ParseMediaType(contentType)
	const limit = 5 << 20
	if status < 200 || status >= 300 || kind != "text/html" || res.ContentLength > limit || strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Disposition")), "attachment") {
		return 0, nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit {
		return 0, nil, nil
	}
	headers = append(headers, &fetch.HeaderEntry{Name: "Content-Type", Value: contentType}, &fetch.HeaderEntry{Name: "Content-Security-Policy", Value: "sandbox allow-scripts allow-same-origin; connect-src https://" + v.site.Name + "; worker-src 'none'; frame-src 'none'; object-src 'none'; form-action 'none'; base-uri 'self'"})
	for _, name := range []string{"Content-Language", "Content-Security-Policy", "Cross-Origin-Embedder-Policy", "Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy", "Permissions-Policy", "Referrer-Policy", "X-Frame-Options"} {
		for _, value := range res.Header.Values(name) {
			headers = append(headers, &fetch.HeaderEntry{Name: name, Value: value})
		}
	}
	return status, headers, body
}
