package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cloudwego/eino/schema"
)

const maxResponseBytes = 4 << 20
const modelGatewayTimeoutStatus = 524

type reasoningEffortKey struct{}

type reasoningEffortOverride struct {
	effort string
}

// WithReasoningEffort attaches a per-request reasoning effort setting (including
// empty string to restore model default) onto ctx so page-level controls apply
// dynamically across all model protocols.
func WithReasoningEffort(ctx context.Context, effort string) context.Context {
	effort = strings.TrimSpace(effort)
	if !ValidEffort(effort) {
		return ctx
	}
	return context.WithValue(ctx, reasoningEffortKey{}, reasoningEffortOverride{effort: effort})
}

func effectiveReasoningEffort(ctx context.Context, fallback string) string {
	if ctx != nil {
		if ov, ok := ctx.Value(reasoningEffortKey{}).(reasoningEffortOverride); ok {
			return ov.effort
		}
	}
	return fallback
}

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
	timeout   time.Duration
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

func (t *requestTiming) stopped(parent, request context.Context, err error) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if errors.Is(context.Cause(request), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		t.failure("timeout", "timeout", t.timeout)
		return RequestTimeoutError{Stage: RequestStage(t.stage.Load()), Timeout: t.timeout}
	}
	if errors.Is(err, context.Canceled) || errors.Is(request.Err(), context.Canceled) {
		return context.Canceled
	}
	return nil
}

var sharedNoRedirectTransport = sync.OnceValue(func() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = proxyForRequest
	tr.MaxIdleConnsPerHost = 16
	tr.IdleConnTimeout = 30 * time.Second
	return tr
})

// NewProxyHTTPClient returns an HTTP client sharing Botora's proxy-aware transport.
func NewProxyHTTPClient(timeout time.Duration, followRedirects bool) *http.Client {
	client := &http.Client{
		Transport: sharedNoRedirectTransport(),
		Timeout:   timeout,
	}
	if !followRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return client
}

func newNoRedirectClient() *http.Client {
	return NewProxyHTTPClient(0, false)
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
	if c.AuthType == AuthTypeChatGPTOAuth {
		if expectedProtocol != "responses" {
			return errors.New("ChatGPT 订阅授权仅支持 Responses 协议")
		}
		if strings.TrimSpace(c.Model) == "" || (c.TokenSource == nil && strings.TrimSpace(c.APIKey) == "") {
			return errors.New("缺少模型 ID 或 ChatGPT 授权凭据")
		}
	} else if c.AuthType != "" && c.AuthType != AuthTypeAPIKey {
		return errors.New("不支持的模型认证方式")
	} else if strings.TrimSpace(c.Model) == "" || strings.TrimSpace(c.APIKey) == "" {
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

func requestContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return context.WithCancel(ctx)
}

func jsonRequest(ctx context.Context, endpoint, apiKey string, payload []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	return req, nil
}

const maxErrorBodyBytes = 64 << 10

func statusError(res *http.Response, protocol string) HTTPError {
	return statusErrorWithBody(res, protocol, "", false)
}

func statusErrorWithBody(res *http.Response, protocol, authType string, readBody bool) HTTPError {
	value := strings.TrimSpace(res.Header.Get("Retry-After"))
	var delay time.Duration
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds > 0 {
		delay = time.Duration(seconds) * time.Second
	} else if until, err := http.ParseTime(value); err == nil {
		delay = max(0, time.Until(until))
	}
	out := HTTPError{
		Status:     res.StatusCode,
		Protocol:   protocol,
		RetryAfter: delay,
		RequestID:  strings.TrimSpace(res.Header.Get("X-Request-Id")),
		AuthType:   authType,
	}
	if readBody && res.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(res.Body, maxErrorBodyBytes))
		if err == nil && len(raw) > 0 {
			var parsed struct {
				Code  string `json:"code"`
				Error *struct {
					Code  string `json:"code"`
					Param string `json:"param"`
				} `json:"error"`
			}
			if json.Unmarshal(raw, &parsed) == nil {
				if parsed.Error != nil {
					out.Code = strings.TrimSpace(parsed.Error.Code)
					out.Param = strings.TrimSpace(parsed.Error.Param)
				}
				if out.Code == "" {
					out.Code = strings.TrimSpace(parsed.Code)
				}
			}
		}
	}
	return out
}

func resolveConfigToken(ctx context.Context, cfg Config) (string, error) {
	if cfg.TokenSource != nil {
		return cfg.TokenSource.Token(ctx)
	}
	return cfg.APIKey, nil
}

func resolveConfigTokenLogged(ctx context.Context, protocol string, cfg Config) (string, error) {
	if cfg.TokenSource == nil {
		return cfg.APIKey, nil
	}
	started := time.Now()
	token, err := resolveConfigToken(ctx, cfg)
	if err != nil && !errors.Is(err, context.Canceled) {
		proto := strings.TrimSpace(protocol)
		if proto == "" {
			proto = cfg.Protocol
		}
		var host string
		if u, parseErr := url.Parse(cfg.Endpoint); parseErr == nil {
			host = u.Hostname()
		}
		slog.Warn("model auth token failed",
			"protocol", proto,
			"host", host,
			"auth_type", cfg.AuthType,
			"elapsed", time.Since(started).Round(time.Millisecond),
			"reason", classifyAuthTokenFailure(err),
		)
	}
	return token, err
}

func classifyAuthTokenFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrConnection):
		return "connection"
	case errors.Is(err, ErrReadResponse):
		return "response_read"
	case errors.Is(err, ErrInvalidResponse):
		return "response_format"
	case errors.Is(err, ErrInvalidRequest):
		return "request_format"
	}
	var httpErr HTTPError
	if errors.As(err, &httpErr) {
		return "http_" + strconv.Itoa(httpErr.Status)
	}
	if isNonRetryable(err) {
		return "reauth_required"
	}
	return "auth_error"
}

func refreshConfigTokenOnUnauthorized(ctx context.Context, cfg Config, failedToken string) (string, error) {
	if cfg.TokenSource == nil {
		return "", nil
	}
	return cfg.TokenSource.RefreshOnUnauthorized(ctx, failedToken)
}

func doModelPostOnce(ctx context.Context, client *http.Client, endpoint, apiKey, protocol, authType, accept string, payload []byte, readResponse func(*http.Response) ([]byte, error)) ([]byte, bool, error) {
	req, err := jsonRequest(ctx, endpoint, apiKey, payload)
	if err != nil {
		return nil, false, ErrInvalidRequest
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, false, err
		}
		var op *net.OpError
		retry := isTransientConnectionError(err) || (errors.As(err, &op) && op.Op == "dial")
		return nil, retry, ErrConnection
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, false, statusErrorWithBody(res, protocol, authType, true)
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

type peekedResponseBody struct {
	*bufio.Reader
	io.Closer
}

func isEventStreamBody(res *http.Response) bool {
	if res == nil {
		return false
	}
	if isEventStreamResponse(res) {
		return true
	}
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mediaType != "" && mediaType != "text/plain" && mediaType != "application/octet-stream" {
		return false
	}
	if res.Body == nil {
		return false
	}
	pb, ok := res.Body.(peekedResponseBody)
	if !ok {
		pb = peekedResponseBody{
			Reader: bufio.NewReaderSize(res.Body, 4096),
			Closer: res.Body,
		}
		res.Body = pb
	}
	ssePrefixes := [...][]byte{
		[]byte("event:"),
		[]byte("data:"),
		[]byte("id:"),
		[]byte("retry:"),
	}
	for n := 1; n <= 32; n++ {
		peeked, err := pb.Peek(n)
		trimmed := bytes.TrimPrefix(peeked, []byte("\xef\xbb\xbf"))
		trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
		if len(trimmed) > 0 {
			if trimmed[0] == '{' || trimmed[0] == '[' {
				return false
			}
			if trimmed[0] == ':' {
				return true
			}
			possible := false
			for _, prefix := range ssePrefixes {
				if bytes.HasPrefix(trimmed, prefix) {
					return true
				}
				if len(trimmed) < len(prefix) && bytes.HasPrefix(prefix, trimmed) {
					possible = true
				}
			}
			if !possible {
				return false
			}
		}
		if err != nil {
			break
		}
	}
	return false
}

type modelResponseReader struct {
	accept        string
	streamTimeout time.Duration
	read          func(*http.Response) ([]byte, error)
}

func startModelRequest(ctx context.Context, endpoint, protocol string, timeout, streamTimeout time.Duration) (context.Context, context.CancelFunc, *requestTiming, func(*http.Response, bool) error) {
	request, timing := trackRequest(ctx, endpoint, protocol)
	timing.timeout = timeout
	if timeout <= 0 || streamTimeout <= timeout {
		request, cancel := requestContext(request, timeout)
		return request, cancel, timing, func(*http.Response, bool) error { return nil }
	}
	// Only a successful event stream can extend the initial deadline. Both
	// deadlines are relative to when the request started.
	request, cancel := context.WithDeadline(request, timing.started.Add(streamTimeout))
	request, cancelInitial := context.WithCancelCause(request)
	initialDeadline := timing.started.Add(timeout)
	initial := time.AfterFunc(time.Until(initialDeadline), func() { cancelInitial(context.DeadlineExceeded) })
	return request, func() {
			initial.Stop()
			cancelInitial(nil)
			cancel()
		}, timing, func(res *http.Response, isSSE bool) error {
			if !time.Now().Before(initialDeadline) {
				return context.DeadlineExceeded
			}
			if isSSE || isEventStreamResponse(res) {
				if !initial.Stop() {
					return context.DeadlineExceeded
				}
				timing.timeout = streamTimeout
			}
			return nil
		}
}

func doJSONPost(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte) ([]byte, error) {
	return doModelPost(ctx, client, endpoint, apiKey, protocol, timeout, payload, modelResponseReader{read: readJSONResponse})
}

func doModelPost(ctx context.Context, client *http.Client, endpoint, apiKey, protocol string, timeout time.Duration, payload []byte, reader modelResponseReader) ([]byte, error) {
	return doModelPostWithAuth(ctx, client, Config{Endpoint: endpoint, APIKey: apiKey, Timeout: timeout, StreamTimeout: reader.streamTimeout}, protocol, payload, reader)
}

func (t *requestTiming) recordError(err error, attrs ...any) {
	switch {
	case errors.Is(err, ErrReadResponse):
		t.failure("response_read", attrs...)
	case errors.Is(err, ErrResponseTooLarge):
		t.failure("response_too_large", attrs...)
	case errors.Is(err, ErrInvalidResponse):
		t.failure("response_format", attrs...)
	case errors.Is(err, ErrIncompleteResponse):
		t.failure("response_incomplete", attrs...)
	case errors.Is(err, ErrInvalidRequest):
		t.failure("request_format", attrs...)
	default:
		t.failure("connection", attrs...)
	}
}

func doModelPostWithAuth(ctx context.Context, client *http.Client, cfg Config, protocol string, payload []byte, reader modelResponseReader) ([]byte, error) {
	token, err := resolveConfigTokenLogged(ctx, protocol, cfg)
	if err != nil {
		return nil, err
	}
	authRetried := false
	request, cancel, timing, beginResponse := startModelRequest(ctx, cfg.Endpoint, protocol, cfg.Timeout, reader.streamTimeout)
	defer cancel()
	readResponse := func(res *http.Response) ([]byte, error) {
		streamed := isEventStreamBody(res)
		if err := beginResponse(res, streamed); err != nil {
			return nil, err
		}
		data, err := reader.read(res)
		if timing.timeout > 0 && !time.Now().Before(timing.started.Add(timing.timeout)) {
			return nil, context.DeadlineExceeded
		}
		return data, err
	}
	for attempt := 1; ; attempt++ {
		if attempt > 1 && !authRetried {
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-request.Done():
				timer.Stop()
				return nil, timing.stopped(ctx, request, request.Err())
			case <-timer.C:
			}
		}
		data, retry, err := doModelPostOnce(request, client, cfg.Endpoint, token, protocol, cfg.AuthType, reader.accept, payload, readResponse)
		if err == nil {
			timing.completed()
			return data, nil
		}
		var status HTTPError
		if errors.As(err, &status) {
			if status.Status == http.StatusUnauthorized && cfg.TokenSource != nil && !authRetried {
				refreshed, refreshErr := refreshConfigTokenOnUnauthorized(ctx, cfg, token)
				if refreshErr != nil {
					timing.failure("oauth_refresh", "detail", classifyAuthTokenFailure(refreshErr))
					return nil, refreshErr
				}
				if refreshed != "" {
					token = refreshed
					authRetried = true
					continue
				}
			}
			timing.failure("http_status", "status", status.Status)
			return nil, err
		}
		if stopped := timing.stopped(ctx, request, err); stopped != nil {
			return nil, stopped
		}
		if retry && attempt < 3 && ctx.Value(managedRetriesKey{}) == nil {
			continue
		}
		timing.recordError(err, "attempts", attempt)
		return data, err
	}
}
