package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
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
		switch expectedProtocol {
		case "responses":
			return errors.New("模型仅支持显式配置协议 responses")
		case "chat_completions":
			return errors.New("模型协议须为 chat_completions")
		case "anthropic":
			return errors.New("模型协议须为 anthropic")
		case "gemini":
			return errors.New("模型协议须为 gemini")
		default:
			return errors.New("不支持的模型协议")
		}
	}
	u, err := parseResponsesURL(c.Endpoint)
	if err != nil {
		return err
	}
	if requiredSuffix != "" && !strings.HasSuffix(u.Path, requiredSuffix) {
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

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

func isTransientConnectionError(err error) bool {
	if err == nil {
		return false
	}
	cause := unwrapURLError(err)
	if errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled) {
		return false
	}
	if errors.Is(cause, io.EOF) || errors.Is(cause, io.ErrUnexpectedEOF) ||
		errors.Is(cause, syscall.ECONNRESET) || errors.Is(cause, syscall.ECONNABORTED) || errors.Is(cause, syscall.EPIPE) {
		return true
	}
	var netErr net.Error
	if errors.As(cause, &netErr) && netErr.Timeout() {
		return true
	}
	msg := cause.Error()
	return msg == "EOF" ||
		strings.Contains(msg, "unexpected EOF") ||
		strings.Contains(msg, "TLS handshake timeout") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "forcibly closed by the remote host") ||
		strings.Contains(msg, "http2: client connection lost") ||
		strings.Contains(msg, "http2: server sent GOAWAY")
}

func doJSONPostOnce(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte) ([]byte, bool, error) {
	started := time.Now()
	reqCtx := ctx
	cancel := func() {}
	if timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	res, err := client.Do(req)
	if err != nil {
		if reqCtx.Err() != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				slog.Warn("model request timed out", "protocol", protocol, "host", req.URL.Hostname(), "timeout", timeout)
			}
			return nil, false, reqCtx.Err()
		}
		cause := unwrapURLError(err)
		if isTransientConnectionError(cause) {
			return nil, true, cause
		}
		slog.Warn("model request connection failed", "protocol", protocol, "host", req.URL.Hostname(), "error", cause)
		return nil, false, ErrConnection
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, false, HTTPError{Status: res.StatusCode, Protocol: protocol}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		if reqCtx.Err() != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
				slog.Warn("model response stream timed out", "protocol", protocol, "host", req.URL.Hostname(), "timeout", timeout)
			}
			return nil, false, reqCtx.Err()
		}
		return nil, false, errors.New("无法读取模型输出")
	}
	if len(data) > maxResponseBytes {
		return nil, false, errors.New("模型输出过大")
	}
	if elapsed := time.Since(started); elapsed >= 15*time.Second {
		slog.Info("model request completed", "protocol", protocol, "host", req.URL.Hostname(), "elapsed", elapsed.Round(time.Millisecond))
	}
	return data, false, nil
}

func doJSONPost(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte) ([]byte, error) {
	u, _ := url.Parse(endpoint)
	host := ""
	if u != nil {
		host = u.Hostname()
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		data, retry, err := doJSONPostOnce(ctx, client, endpoint, apiKey, protocol, timeout, payload)
		if err == nil {
			return data, nil
		}
		if !retry {
			return nil, err
		}
		lastErr = err
	}
	slog.Warn("model request connection failed", "protocol", protocol, "host", host, "error", lastErr)
	return nil, ErrConnection
}
