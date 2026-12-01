package provider

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	claudemodel "github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino/components/model"
)

const anthropicUnsupportedErr = "请填写 Anthropic Messages API 地址，例如 https://api.anthropic.com/v1/messages"

// NormalizeAnthropicEndpoint normalizes base or explicit Anthropic Messages endpoints
// into a canonical URL ending with /messages (defaulting to /v1/messages).
func NormalizeAnthropicEndpoint(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	u, err := parseResponsesURL(endpoint)
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSuffix(u.EscapedPath(), "/")
	if strings.HasSuffix(trimmed, "/responses") ||
		strings.HasSuffix(trimmed, "/chat/completions") ||
		strings.HasSuffix(trimmed, ":generateContent") ||
		strings.HasSuffix(trimmed, ":streamGenerateContent") {
		return "", errors.New(anthropicUnsupportedErr)
	}
	if strings.HasSuffix(u.Path, "/messages") {
		return endpoint, nil
	}
	path := trimmed
	if strings.HasSuffix(path, "/v1") {
		path += "/messages"
	} else {
		path += "/v1/messages"
	}
	if err := setURLPath(u, path); err != nil {
		return "", err
	}
	return u.String(), nil
}

// NewAnthropic creates a native Anthropic /v1/messages chat model via eino-ext.
func NewAnthropic(c Config) (model.ToolCallingChatModel, error) {
	_, maxTokens, err := prepareWrappedConfig(&c, "anthropic", "/messages", "Anthropic API 地址须以 /messages 结尾，例如 https://api.anthropic.com/v1/messages")
	if err != nil {
		return nil, err
	}
	if maxTokens < 4096 {
		maxTokens = 4096
	}

	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return nil, err
	}

	client := newNoRedirectClient()
	client.Transport = anthropicTransport{base: client.Transport}
	baseURL := *u
	baseURL.RawQuery, baseURL.Fragment = "", ""
	if strings.HasSuffix(u.Path, "/v1/messages") {
		prefix := strings.TrimSuffix(u.Path, "/v1/messages")
		if prefix == "" {
			prefix = "/"
		} else if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		baseURL.Path = prefix
		baseURL.RawPath = ""
	} else {
		// Explicit custom /messages path without /v1 prefix: rewrite the SDK's
		// fixed v1/messages path to the configured endpoint path.
		baseURL.Path = "/"
		baseURL.RawPath = ""
		client.Transport = rewritePathRoundTripper{
			base:      client.Transport,
			matchPath: "/v1/messages",
			target:    u.Path,
			rawTarget: u.RawPath,
		}
	}

	baseStr := baseURL.String()
	cm, err := claudemodel.NewChatModel(context.Background(), &claudemodel.Config{
		BaseURL:        &baseStr,
		APIKey:         c.APIKey,
		Model:          c.Model,
		MaxTokens:      maxTokens,
		HTTPClient:     client,
		RequestTimeout: c.Timeout,
	})
	if err != nil {
		return nil, err
	}

	return &budgetModel{
		config:    c,
		protocol:  "Anthropic",
		maxTokens: maxTokens,
		base:      cm,
		bound:     cm,
		mapAPIError: func(err error) (HTTPError, bool) {
			var ptrErr *anthropic.Error
			if errors.As(err, &ptrErr) && ptrErr != nil {
				if ptrErr.StatusCode < 400 {
					var streamErr HTTPError
					ok := errors.As(streamAPIError("Anthropic", string(ptrErr.Type())), &streamErr)
					return streamErr, ok
				}
				if ptrErr.Response != nil {
					return statusError(ptrErr.Response, "Anthropic"), true
				}
				return HTTPError{Status: ptrErr.StatusCode, Protocol: "Anthropic"}, true
			}
			return HTTPError{}, false
		},
	}, nil
}

func buildAnthropicThinkingConfig(effort string, maxTokens int) *anthropic.ThinkingConfigParamUnion {
	switch effort {
	case "none":
		return &anthropic.ThinkingConfigParamUnion{
			OfDisabled: &anthropic.ThinkingConfigDisabledParam{Type: "disabled"},
		}
	case "minimal", "low":
		t := anthropic.ThinkingConfigParamOfEnabled(1024)
		return &t
	case "medium":
		t := anthropic.ThinkingConfigParamOfEnabled(2048)
		return &t
	case "high":
		t := anthropic.ThinkingConfigParamOfEnabled(int64(min(4096, maxTokens-1024)))
		return &t
	case "xhigh", "max":
		t := anthropic.ThinkingConfigParamOfEnabled(int64(max(3072, maxTokens-1024)))
		return &t
	default:
		return nil
	}
}

type anthropicTransport struct{ base http.RoundTripper }

func (t anthropicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err == nil && (res.StatusCode == modelGatewayTimeoutStatus || (res.StatusCode >= 400 && req.Context().Value(managedRetriesKey{}) != nil)) {
		// Botora handles cooldown and failover, including gateway timeouts that
		// have already waited for the upstream model.
		res.Header.Set("x-should-retry", "false")
	}
	return res, err
}

type rewritePathRoundTripper struct {
	base      http.RoundTripper
	matchPath string
	target    string
	rawTarget string
}

func (rt rewritePathRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL != nil && req.URL.Path == rt.matchPath {
		clone := req.Clone(req.Context())
		u := *req.URL
		u.Path = rt.target
		u.RawPath = rt.rawTarget
		clone.URL = &u
		return rt.base.RoundTrip(clone)
	}
	return rt.base.RoundTrip(req)
}
