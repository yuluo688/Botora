package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
)

const maxResponseBytes = 4 << 20

func newNoRedirectClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = proxyForRequest
	tr.MaxIdleConnsPerHost = 16
	tr.IdleConnTimeout = 30 * time.Second
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func validateBaseConfig(c *Config, expectedProtocol, requiredSuffix, suffixErr string) error {
	if c.Protocol != expectedProtocol {
		if expectedProtocol == "responses" {
			return errors.New("模型仅支持显式配置协议 responses")
		}
		return errors.New("模型协议须为 chat_completions")
	}
	u, err := parseResponsesURL(c.Endpoint)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(u.Path, requiredSuffix) {
		return errors.New(suffixErr)
	}
	if strings.TrimSpace(c.Model) == "" || strings.TrimSpace(c.APIKey) == "" {
		return errors.New("缺少模型 ID 或 API Key")
	}
	if c.ContextTokens != 0 && (c.ContextTokens < 16384 || c.ContextTokens > 1048576) {
		return errors.New("模型上下文窗口留空，或填写 16384 至 1048576")
	}
	if !validEffort(c.ReasoningEffort) {
		return errors.New("不支持的思考程度")
	}
	if c.Timeout <= 0 {
		c.Timeout = 90 * time.Second
	}
	return nil
}

func normalizeEndpointWithSuffix(endpoint, suffix, unsupportedErr string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	u, err := parseResponsesURL(endpoint)
	if err != nil {
		return "", err
	}
	// Preserve explicit endpoints byte for byte (including path escapes) so
	// they continue to match the URL associated with the saved credential.
	if strings.HasSuffix(u.Path, suffix) {
		return endpoint, nil
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	if strings.HasSuffix(path, "/v1") {
		path += suffix
	} else if !strings.HasSuffix(path, suffix) {
		return "", errors.New(unsupportedErr)
	}
	if path != u.EscapedPath() {
		u.Path, err = url.PathUnescape(path)
		if err != nil {
			return "", errors.New("API 地址路径格式无效")
		}
		u.RawPath = path
	}
	return u.String(), nil
}

func toolSchemaParameters(t *schema.ToolInfo) (any, error) {
	var params any = map[string]any{"type": "object", "properties": map[string]any{}}
	if t.ParamsOneOf != nil {
		s, err := t.ParamsOneOf.ToJSONSchema()
		if err != nil {
			return nil, err
		}
		if s != nil {
			params = s
		}
	}
	return params, nil
}

func doJSONPost(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	res, err := client.Do(req)
	if err != nil {
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		var ue *url.Error
		cause := err
		if errors.As(err, &ue) && ue.Err != nil {
			cause = ue.Err
		}
		slog.Warn("model request connection failed", "protocol", protocol, "host", req.URL.Hostname(), "error", cause)
		return nil, ErrConnection
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, HTTPError{Status: res.StatusCode, Protocol: protocol}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		return nil, errors.New("无法读取模型输出")
	}
	if len(data) > maxResponseBytes {
		return nil, errors.New("模型输出过大")
	}
	return data, nil
}
