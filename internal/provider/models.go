package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type ProbeModelsResult struct {
	NormalizedEndpoint string   `json:"normalized_endpoint"`
	Models             []string `json:"models"`
	LatencyMS          int64    `json:"latency_ms"`
}

func modelsEndpoint(normalized, protocol string) (string, error) {
	u, err := url.Parse(normalized)
	if err != nil {
		return "", errors.New("API 地址格式无效")
	}
	switch protocol {
	case "gemini":
		u.Path = strings.TrimSuffix(u.Path, "/") + "/models"
		u.RawPath = ""
		return u.String(), nil
	case "anthropic":
		trimmed := strings.TrimSuffix(u.Path, "/messages")
		if trimmed == "" || trimmed == "/" {
			u.Path = "/v1/models"
		} else {
			u.Path = strings.TrimSuffix(trimmed, "/") + "/models"
		}
		u.RawPath = ""
		return u.String(), nil
	}
	suffix := "/responses"
	if protocol == "chat_completions" {
		suffix = "/chat/completions"
	}
	trimmed := strings.TrimSuffix(u.Path, suffix)
	if trimmed == "" || trimmed == "/" {
		u.Path = "/v1/models"
	} else {
		u.Path = strings.TrimSuffix(trimmed, "/") + "/models"
	}
	u.RawPath = ""
	return u.String(), nil
}

// ProbeModels checks connectivity/auth against a provider's /models endpoint.
func ProbeModels(ctx context.Context, endpoint, protocol, apiKey string) (ProbeModelsResult, error) {
	if protocol == "" {
		protocol = "responses"
	}
	normalized, err := NormalizeEndpoint(endpoint, protocol)
	if err != nil {
		return ProbeModelsResult{}, err
	}
	key := strings.TrimSpace(apiKey)
	if key == "" || len(key) > 2048 || strings.ContainsAny(key, " \t\r\n\x00") {
		return ProbeModelsResult{}, errors.New("缺少有效 API 密钥")
	}
	target, err := modelsEndpoint(normalized, protocol)
	if err != nil {
		return ProbeModelsResult{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return ProbeModelsResult{}, errors.New("模型列表请求地址无效")
	}
	switch protocol {
	case "anthropic":
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	case "gemini":
		req.Header.Set("x-goog-api-key", key)
	default:
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := newNoRedirectClient()
	start := time.Now()
	res, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		if reqCtx.Err() != nil {
			return ProbeModelsResult{}, reqCtx.Err()
		}
		return ProbeModelsResult{}, ErrConnection
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return ProbeModelsResult{}, HTTPError{Status: res.StatusCode, Protocol: protocol}
	}
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed {
		return ProbeModelsResult{
			NormalizedEndpoint: normalized,
			Models:             []string{},
			LatencyMS:          latency,
		}, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return ProbeModelsResult{}, HTTPError{Status: res.StatusCode, Protocol: protocol}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return ProbeModelsResult{}, errors.New("无法读取模型列表响应")
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Name                       string   `json:"name"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ProbeModelsResult{
			NormalizedEndpoint: normalized,
			Models:             []string{},
			LatencyMS:          latency,
		}, nil
	}
	out := make([]string, 0, len(payload.Data)+len(payload.Models))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, item := range payload.Models {
		if len(item.SupportedGenerationMethods) > 0 && !slices.Contains(item.SupportedGenerationMethods, "generateContent") {
			continue
		}
		id := strings.TrimPrefix(strings.TrimSpace(item.Name), "models/")
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return ProbeModelsResult{
		NormalizedEndpoint: normalized,
		Models:             out,
		LatencyMS:          latency,
	}, nil
}
