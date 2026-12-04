package browser

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// Response failures are observations, not instructions. Never expose URLs with
// paths/queries, headers, request bodies, error messages or response contents.
type WorkspaceResponseError struct {
	Revision     uint64 `json:"revision"`
	Origin       string `json:"origin"`
	HTTPStatus   int64  `json:"http_status"`
	Method       string `json:"method,omitempty"`
	ResourceType string `json:"resource_type"`
	ErrorCode    int64  `json:"error_code,omitempty"`
}

type workspaceResponseError struct {
	WorkspaceResponseError
	request              network.RequestID
	json, complete, read bool
	readAttempts         uint8
	size                 float64
}

func (p *Page) trackWorkspaceResponseError(ev any) {
	p.responseMu.Lock()
	defer p.responseMu.Unlock()
	switch e := ev.(type) {
	case *network.EventRequestWillBeSent:
		if e.Type != network.ResourceTypeXHR && e.Type != network.ResourceTypeFetch {
			return
		}
		if p.responseMethods == nil {
			p.responseMethods = make(map[network.RequestID]string)
		}
		if len(p.responseMethods) >= 96 {
			for id := range p.responseMethods {
				delete(p.responseMethods, id)
				break
			}
		}
		switch e.Request.Method {
		case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
			p.responseMethods[e.RequestID] = e.Request.Method
		}
	case *network.EventResponseReceived:
		if e.Response.Status < 400 || (e.Type != network.ResourceTypeXHR && e.Type != network.ResourceTypeFetch) {
			return
		}
		u, err := url.Parse(e.Response.URL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return
		}
		p.responseSeq++
		mime := strings.ToLower(strings.Split(e.Response.MimeType, ";")[0])
		record := workspaceResponseError{WorkspaceResponseError: WorkspaceResponseError{Revision: p.responseSeq, Origin: u.Scheme + "://" + u.Host, HTTPStatus: e.Response.Status, ResourceType: string(e.Type)}, request: e.RequestID, json: mime == "application/json" || strings.HasSuffix(mime, "+json")}
		record.Method = p.responseMethods[e.RequestID]
		if len(p.responseErrors) == 6 {
			p.responseErrors = p.responseErrors[1:]
		}
		p.responseErrors = append(p.responseErrors, record)
	case *network.EventLoadingFinished:
		delete(p.responseMethods, e.RequestID)
		for i := range p.responseErrors {
			if p.responseErrors[i].request == e.RequestID {
				p.responseErrors[i].complete = true
				p.responseErrors[i].size = e.EncodedDataLength
			}
		}
	}
}

func (p *Page) clearWorkspaceResponseErrors() {
	p.responseMu.Lock()
	p.responseErrors = nil
	p.responseMethods = nil
	p.responseMu.Unlock()
}

func (p *Page) WorkspaceResponseRevision() uint64 {
	p.responseMu.Lock()
	defer p.responseMu.Unlock()
	return p.responseSeq
}

// Only failed, small JSON responses are eligible, at most two per observation.
// The returned value contains numeric error codes; response text is discarded.
func (p *Page) WorkspaceResponseErrors(ctx context.Context) []WorkspaceResponseError {
	p.responseMu.Lock()
	records := append([]workspaceResponseError(nil), p.responseErrors...)
	p.responseMu.Unlock()
	reads := 0
	for i := len(records) - 1; i >= 0 && reads < 2; i-- {
		r := records[i]
		if r.read || !r.json || !r.complete || r.size <= 0 || r.size > 32<<10 {
			continue
		}
		reads++
		code, err := pageRun(ctx, p, time.Second, func(c context.Context, t *chromedp.Target) (int64, error) {
			res, err := cdp.Call(c, t, network.GetResponseBody, network.GetResponseBodyParams{RequestID: r.request})
			if err != nil {
				return 0, err
			}
			if len(res.Body) <= 64<<10 {
				return workspaceResponseErrorCode(res.Body), nil
			}
			return 0, nil
		})
		p.responseMu.Lock()
		for j := range p.responseErrors {
			if p.responseErrors[j].Revision == r.Revision {
				p.responseErrors[j].readAttempts++
				p.responseErrors[j].read = err == nil || p.responseErrors[j].readAttempts >= 3
				if err == nil {
					p.responseErrors[j].ErrorCode = code
				}
			}
		}
		p.responseMu.Unlock()
		if ctx.Err() != nil {
			break
		}
	}
	p.responseMu.Lock()
	defer p.responseMu.Unlock()
	result := make([]WorkspaceResponseError, 0, len(p.responseErrors))
	for _, r := range p.responseErrors {
		result = append(result, r.WorkspaceResponseError)
	}
	return result
}

func workspaceResponseErrorCode(body []byte) int64 {
	var envelope struct {
		Code  json.RawMessage `json:"code"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return 0
	}
	parse := func(raw json.RawMessage) int64 {
		var text string
		if len(raw) > 0 && raw[0] == '"' {
			if json.Unmarshal(raw, &text) != nil {
				return 0
			}
		} else {
			text = string(raw)
		}
		code, err := strconv.ParseInt(text, 10, 32)
		if err != nil || code <= 0 {
			return 0
		}
		return code
	}
	var nested struct {
		Code json.RawMessage `json:"code"`
	}
	if json.Unmarshal(envelope.Error, &nested) == nil {
		if code := parse(nested.Code); code != 0 {
			return code
		}
	}
	if code := parse(envelope.Error); code != 0 {
		return code
	}
	return parse(envelope.Code)
}
