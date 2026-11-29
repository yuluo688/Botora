package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cloudwego/eino/schema"
)

const maxResponseBytes = 4 << 20

var (
	ErrInvalidRequest     = errors.New("无法构建模型接口请求")
	ErrReadResponse       = errors.New("模型响应读取中断")
	ErrResponseTooLarge   = errors.New("模型响应超过大小上限")
	ErrInvalidResponse    = errors.New("模型响应格式无效")
	ErrIncompleteResponse = errors.New("模型响应未完成")
	ErrEmptyResponse      = errors.New("模型没有返回文本或工具调用")
	ErrInvalidToolCall    = errors.New("模型返回了无效的工具调用，操作未执行")
)

type RequestStage uint32

const (
	StageSendRequest RequestStage = iota
	StageWaitResponse
	StageReadResponse
)

func (s RequestStage) String() string {
	switch s {
	case StageWaitResponse:
		return "wait_response"
	case StageReadResponse:
		return "read_response"
	default:
		return "send_request"
	}
}

type RequestTimeoutError struct {
	Stage   RequestStage
	Timeout time.Duration
}

func (e RequestTimeoutError) Error() string {
	switch e.Stage {
	case StageWaitResponse:
		return "等待模型接口响应超时"
	case StageReadResponse:
		return "接收模型响应超时"
	default:
		return "连接或发送模型请求超时"
	}
}

func (e RequestTimeoutError) Unwrap() error { return context.DeadlineExceeded }

type requestTiming struct {
	started   time.Time
	protocol  string
	host      string
	stage     atomic.Uint32
	firstByte atomic.Int64
}

func trackRequest(ctx context.Context, endpoint, protocol string) (context.Context, *requestTiming) {
	timing := &requestTiming{started: time.Now(), protocol: protocol}
	if u, err := url.Parse(endpoint); err == nil {
		timing.host = u.Hostname()
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) { timing.stage.Store(uint32(StageSendRequest)) },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				timing.stage.CompareAndSwap(uint32(StageSendRequest), uint32(StageWaitResponse))
			}
		},
		GotFirstResponseByte: func() {
			timing.firstByte.CompareAndSwap(0, int64(time.Since(timing.started)))
			timing.stage.Store(uint32(StageReadResponse))
		},
	}), timing
}

func (t *requestTiming) failure(reason string, attrs ...any) {
	fields := []any{
		"protocol", t.protocol, "host", t.host, "stage", RequestStage(t.stage.Load()).String(),
		"elapsed", time.Since(t.started).Round(time.Millisecond), "reason", reason,
	}
	if first := time.Duration(t.firstByte.Load()); first > 0 {
		fields = append(fields, "first_byte", first.Round(time.Millisecond))
	}
	slog.Warn("model request failed", append(fields, attrs...)...)
}

func (t *requestTiming) completed() {
	if elapsed := time.Since(t.started); elapsed >= 15*time.Second {
		fields := []any{"protocol", t.protocol, "host", t.host, "elapsed", elapsed.Round(time.Millisecond)}
		if first := time.Duration(t.firstByte.Load()); first > 0 {
			fields = append(fields, "first_byte", first.Round(time.Millisecond))
		}
		slog.Info("model request completed", fields...)
	}
}

func (t *requestTiming) stopped(parent, request context.Context, err error, timeout time.Duration) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if errors.Is(context.Cause(request), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		t.failure("timeout", "timeout", timeout)
		return RequestTimeoutError{Stage: RequestStage(t.stage.Load()), Timeout: timeout}
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	return nil
}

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

func doModelPostOnce(ctx context.Context, client *http.Client, endpoint, apiKey, protocol, accept string, payload []byte, readResponse func(*http.Response) ([]byte, error)) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, false, ErrInvalidRequest
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, false, err
		}
		return nil, isTransientConnectionError(err), ErrConnection
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, false, HTTPError{Status: res.StatusCode, Protocol: protocol}
	}
	data, err := readResponse(res)
	return data, false, err
}

func readJSONResponse(res *http.Response) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, ErrReadResponse
	}
	if len(data) > maxResponseBytes {
		return nil, ErrResponseTooLarge
	}
	return data, nil
}

func isEventStreamResponse(res *http.Response) bool {
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return mediaType == "text/event-stream"
}

type modelResponseReader struct {
	accept        string
	streamTimeout time.Duration
	read          func(*http.Response) ([]byte, error)
}

func doJSONPost(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte) ([]byte, error) {
	return doModelPost(ctx, client, endpoint, apiKey, protocol, timeout, payload, modelResponseReader{read: readJSONResponse})
}

func doModelPost(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte, reader modelResponseReader) ([]byte, error) {
	request, timing := trackRequest(ctx, endpoint, protocol)
	activeTimeout := timeout
	readResponse := reader.read
	if timeout > 0 {
		absoluteTimeout := max(timeout, reader.streamTimeout)
		var cancel context.CancelFunc
		request, cancel = context.WithDeadline(request, timing.started.Add(absoluteTimeout))
		defer cancel()
		if absoluteTimeout > timeout {
			// Only a successful SSE response can extend the initial request
			// budget. The extended deadline remains relative to request start.
			var cancelInitial context.CancelCauseFunc
			request, cancelInitial = context.WithCancelCause(request)
			defer cancelInitial(nil)
			initialDeadline := timing.started.Add(timeout)
			initial := time.AfterFunc(time.Until(initialDeadline), func() { cancelInitial(context.DeadlineExceeded) })
			defer initial.Stop()
			readResponse = func(res *http.Response) ([]byte, error) {
				if !time.Now().Before(initialDeadline) {
					return nil, context.DeadlineExceeded
				}
				if isEventStreamResponse(res) {
					if !initial.Stop() {
						return nil, context.DeadlineExceeded
					}
					activeTimeout = absoluteTimeout
				}
				data, err := reader.read(res)
				if !time.Now().Before(timing.started.Add(activeTimeout)) {
					return nil, context.DeadlineExceeded
				}
				return data, err
			}
		}
	}
	for attempt := 1; ; attempt++ {
		if attempt > 1 {
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-request.Done():
				timer.Stop()
				return nil, timing.stopped(ctx, request, request.Err(), activeTimeout)
			case <-timer.C:
			}
		}
		data, retry, err := doModelPostOnce(request, client, endpoint, apiKey, protocol, reader.accept, payload, readResponse)
		if err == nil {
			timing.completed()
			return data, nil
		}
		var status HTTPError
		if errors.As(err, &status) {
			timing.failure("http_status", "status", status.Status)
			return nil, err
		}
		if stopped := timing.stopped(ctx, request, err, activeTimeout); stopped != nil {
			return nil, stopped
		}
		if retry && attempt < 3 {
			continue
		}
		switch {
		case errors.Is(err, ErrReadResponse):
			timing.failure("response_read")
		case errors.Is(err, ErrResponseTooLarge):
			timing.failure("response_too_large")
		case errors.Is(err, ErrInvalidResponse):
			timing.failure("response_format")
		case errors.Is(err, ErrIncompleteResponse):
			timing.failure("response_incomplete")
		case errors.Is(err, ErrInvalidRequest):
			timing.failure("request_format")
		default:
			timing.failure("connection", "attempts", attempt)
		}
		return data, err
	}
}
