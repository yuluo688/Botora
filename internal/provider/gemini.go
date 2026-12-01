package provider

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	geminimodel "github.com/cloudwego/eino-ext/components/model/gemini"
	"github.com/cloudwego/eino/components/model"
	"google.golang.org/genai"
)

const geminiUnsupportedErr = "请填写 Gemini API 地址，例如 https://generativelanguage.googleapis.com/v1beta"

var geminiAPIVersions = []string{"v1beta", "v1alpha", "v1"}

// NormalizeGeminiEndpoint normalizes Google Gemini or compatible relay endpoints
// into a versioned base URL (defaulting to /v1beta).
func NormalizeGeminiEndpoint(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	u, err := parseResponsesURL(endpoint)
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	if strings.HasSuffix(path, "/responses") ||
		strings.HasSuffix(path, "/chat/completions") ||
		strings.HasSuffix(path, "/messages") {
		return "", errors.New(geminiUnsupportedErr)
	}
	if strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent") {
		if idx := strings.LastIndex(path, "/models/"); idx >= 0 {
			path = path[:idx]
		} else {
			return "", errors.New(geminiUnsupportedErr)
		}
	} else if strings.HasSuffix(path, "/models") {
		path = strings.TrimSuffix(path, "/models")
	}

	if _, _, ok := splitGeminiVersion(path); !ok {
		path += "/v1beta"
	}
	if err := setURLPath(u, path); err != nil {
		return "", err
	}
	return u.String(), nil
}

func splitGeminiVersion(path string) (prefix, version string, ok bool) {
	trimmed := strings.TrimSuffix(path, "/")
	for _, ver := range geminiAPIVersions {
		suffix := "/" + ver
		if strings.HasSuffix(trimmed, suffix) {
			return strings.TrimSuffix(trimmed, suffix), ver, true
		}
	}
	return trimmed, "", false
}

// NewGemini creates a native Google Gemini generateContent chat model via eino-ext.
func NewGemini(c Config) (model.ToolCallingChatModel, error) {
	_, maxTokens, err := prepareWrappedConfig(&c, "gemini", "", "")
	if err != nil {
		return nil, err
	}

	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return nil, err
	}
	prefix, version, ok := splitGeminiVersion(u.Path)
	if !ok {
		return nil, errors.New(geminiUnsupportedErr)
	}

	baseURL := *u
	baseURL.RawQuery, baseURL.Fragment, baseURL.RawPath = "", "", ""
	if prefix == "" {
		baseURL.Path = "/"
	} else {
		baseURL.Path = strings.TrimSuffix(prefix, "/") + "/"
	}

	var thinking *genai.ThinkingConfig
	if c.ReasoningEffort != "" {
		thinking = buildGeminiThinkingConfig(c.Model, c.ReasoningEffort)
	}

	client := newNoRedirectClient()
	client.Transport = geminiTransport{client.Transport}
	cli, err := genai.NewClient(context.Background(), &genai.ClientConfig{
		APIKey:     c.APIKey,
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: client,
		HTTPOptions: genai.HTTPOptions{
			BaseURL:    baseURL.String(),
			APIVersion: version,
		},
	})
	if err != nil {
		return nil, err
	}

	cm, err := geminimodel.NewChatModel(context.Background(), &geminimodel.Config{
		Client:         cli,
		Model:          c.Model,
		MaxTokens:      &maxTokens,
		ThinkingConfig: thinking,
	})
	if err != nil {
		return nil, err
	}

	return &budgetModel{
		config:   c,
		protocol: "Gemini",
		base:     cm,
		bound:    cm,
		mapAPIError: func(err error) (HTTPError, bool) {
			var ptrErr *genai.APIError
			if errors.As(err, &ptrErr) && ptrErr != nil {
				return HTTPError{Status: ptrErr.Code, Protocol: "Gemini"}, true
			}
			var valErr genai.APIError
			if errors.As(err, &valErr) {
				return HTTPError{Status: valErr.Code, Protocol: "Gemini"}, true
			}
			return HTTPError{}, false
		},
	}, nil
}

type geminiTransport struct{ base http.RoundTripper }

func (t geminiTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err == nil && res.StatusCode >= 400 {
		if observed, ok := req.Context().Value(responseStatusKey{}).(*HTTPError); ok {
			*observed = statusError(res, "Gemini")
		}
	}
	return res, err
}

func buildGeminiThinkingConfig(modelName, effort string) *genai.ThinkingConfig {
	isGemini3 := strings.Contains(strings.ToLower(modelName), "gemini-3")
	if isGemini3 {
		switch effort {
		case "none", "minimal":
			return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelMinimal}
		case "low":
			return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelLow}
		case "medium":
			return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelMedium}
		case "high", "xhigh", "max":
			return &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelHigh}
		default:
			return nil
		}
	}
	var budget int32
	switch effort {
	case "none":
		budget = 0
	case "minimal", "low":
		budget = 1024
	case "medium":
		budget = 2048
	case "high":
		budget = 4096
	case "xhigh", "max":
		budget = 8192
	default:
		return nil
	}
	return &genai.ThinkingConfig{ThinkingBudget: &budget}
}
