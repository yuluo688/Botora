package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type timeoutOnlyNetErr struct{ msg string }

func (e timeoutOnlyNetErr) Error() string   { return e.msg }
func (e timeoutOnlyNetErr) Timeout() bool   { return true }
func (e timeoutOnlyNetErr) Temporary() bool { return true }

func TestIsTransientConnectionError(t *testing.T) {
	for _, err := range []error{
		io.EOF,
		io.ErrUnexpectedEOF,
		errors.New("unexpected EOF"),
		errors.New("net/http: TLS handshake timeout"),
		errors.New("read tcp 127.0.0.1:1->127.0.0.1:7890: wsarecv: An existing connection was forcibly closed by the remote host."),
		errors.New("http2: client connection lost"),
		timeoutOnlyNetErr{msg: "dial i/o timeout"},
	} {
		if !isTransientConnectionError(err) {
			t.Fatalf("expected transient error for %v", err)
		}
	}
	for _, err := range []error{
		nil,
		context.Canceled,
		context.DeadlineExceeded,
		errors.New("dial tcp 127.0.0.1:7890: connectex: No connection could be made because the target machine actively refused it."),
		errors.New("x509: certificate signed by unknown authority"),
	} {
		if isTransientConnectionError(err) {
			t.Fatalf("expected non-transient error for %v", err)
		}
	}
}

func TestDoJSONPostRetriesTransientEOFAndPreservesPayload(t *testing.T) {
	var hits atomic.Int32
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body on attempt %d: %v", n, err)
		}
		if n == 1 {
			if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		seenBody = string(body)
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	payload := []byte(`{"model":"gpt-test","input":"hello"}`)
	got, err := doJSONPost(t.Context(), srv.Client(), srv.URL, "secret-key", "", 5*time.Second, payload)
	if err != nil {
		t.Fatalf("expected retry recovery, got err=%v", err)
	}
	if string(got) != `{"ok":true}` {
		t.Fatalf("unexpected body %q", got)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", hits.Load())
	}
	if seenBody != string(payload) {
		t.Fatalf("payload corrupted on retry: got %q want %q", seenBody, payload)
	}
}

func TestDoJSONPostExhaustsRetriesAndSkipsPermanentErrors(t *testing.T) {
	t.Run("exhausted unexpected EOF returns ErrConnection", func(t *testing.T) {
		var calls atomic.Int32
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return nil, io.ErrUnexpectedEOF
		})}
		_, err := doJSONPost(t.Context(), client, "https://api.example/v1/responses", "k", "", 5*time.Second, []byte(`{}`))
		if !errors.Is(err, ErrConnection) || calls.Load() != 3 {
			t.Fatalf("got err=%v calls=%d, want ErrConnection after 3 attempts", err, calls.Load())
		}
	})

	t.Run("connection refused retries before failing", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		var calls atomic.Int32
		base := http.DefaultTransport
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return base.RoundTrip(r)
		})}
		_, err = doJSONPost(t.Context(), client, "http://"+addr+"/v1/responses", "k", "", 5*time.Second, []byte(`{}`))
		if !errors.Is(err, ErrConnection) || calls.Load() != 3 {
			t.Fatalf("expected ErrConnection after 3 attempts, got err=%v calls=%d", err, calls.Load())
		}
	})

	t.Run("invalid request fails on first attempt", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer srv.Close()
		_, err := doJSONPost(t.Context(), srv.Client(), srv.URL, "k", "", 5*time.Second, []byte(`{}`))
		var httpErr HTTPError
		if !errors.As(err, &httpErr) || httpErr.Status != 400 || calls.Load() != 1 {
			t.Fatalf("expected single-attempt HTTPError 400, got err=%v calls=%d", err, calls.Load())
		}
	})

	t.Run("zero timeout imposes no client deadline", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(180 * time.Millisecond)
			_, _ = io.WriteString(w, `{"ok":true}`)
		}))
		defer srv.Close()
		r, err := NewResponses(Config{
			Endpoint: srv.URL + "/responses",
			Model:    "no-timeout-test",
			Protocol: "responses",
			APIKey:   "k",
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.config.Timeout != 0 {
			t.Fatalf("expected Timeout=0 by default, got %v", r.config.Timeout)
		}
		data, err := doJSONPost(t.Context(), srv.Client(), srv.URL+"/responses", "k", "", r.config.Timeout, []byte(`{}`))
		if err != nil || string(data) != `{"ok":true}` {
			t.Fatalf("expected slow response to succeed when Timeout=0, got data=%q err=%v", data, err)
		}
	})
}

func TestModelRequestDeadlineCoversWaitingAndResponseRead(t *testing.T) {
	for _, stage := range []RequestStage{StageWaitResponse, StageReadResponse} {
		t.Run(stage.String(), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if stage == StageReadResponse {
					_, _ = io.WriteString(w, `{"partial":`)
					if err := http.NewResponseController(w).Flush(); err != nil {
						t.Error(err)
					}
				}
				<-r.Context().Done()
			}))
			defer srv.Close()

			const limit = 150 * time.Millisecond
			_, err := doJSONPost(t.Context(), srv.Client(), srv.URL, "k", "Responses", limit, []byte(`{}`))
			var timeout RequestTimeoutError
			if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &timeout) || timeout.Stage != stage || timeout.Timeout != limit {
				t.Fatalf("got %v (%+v), want deadline at %v", err, timeout, stage)
			}
		})
	}
}

func TestModelRequestDeadlineCoversRetryBackoff(t *testing.T) {
	var calls int
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, io.ErrUnexpectedEOF
	})}
	_, err := doJSONPost(t.Context(), client, "https://api.example/v1/responses", "k", "Responses", 40*time.Millisecond, []byte(`{}`))
	var timeout RequestTimeoutError
	if !errors.As(err, &timeout) || timeout.Stage != StageSendRequest || calls != 1 {
		t.Fatalf("got %v (%+v) after %d calls, want a timeout before retrying", err, timeout, calls)
	}
}

func TestModelGatewayTimeoutIsReportedWithoutRetryOrSensitiveLog(t *testing.T) {
	cases := []struct {
		protocol string
		endpoint string
		label    string
		newModel func(Config) (model.ToolCallingChatModel, error)
	}{
		{"responses", "/v1/responses", "Responses", func(c Config) (model.ToolCallingChatModel, error) { return NewResponses(c) }},
		{"chat_completions", "/v1/chat/completions", `"Chat Completions"`, func(c Config) (model.ToolCallingChatModel, error) { return NewChatCompletions(c) }},
		{"anthropic", "/v1/messages", "Anthropic", NewAnthropic},
		{"gemini", "/v1beta", "Gemini", NewGemini},
	}
	for _, tc := range cases {
		t.Run(tc.protocol, func(t *testing.T) {
			const key = "private-api-key"
			const body = "private-provider-body"
			const prompt = "private-test-prompt"
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("x-should-retry", "true")
				w.WriteHeader(524)
				_, _ = io.WriteString(w, body)
			}))
			defer srv.Close()

			var logs bytes.Buffer
			original := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(original)
			upstream, err := tc.newModel(Config{
				Endpoint: srv.URL + "/private-route" + tc.endpoint,
				Model:    "test-model",
				Protocol: tc.protocol,
				APIKey:   key,
				Timeout:  3 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = upstream.Generate(t.Context(), []*schema.Message{schema.UserMessage(prompt)})
			var status HTTPError
			if !errors.As(err, &status) || status.Status != 524 || calls.Load() != 1 {
				t.Fatalf("got %v after %d calls, want HTTP 524 after one call", err, calls.Load())
			}
			line := logs.String()
			for _, want := range []string{"protocol=" + tc.label, "host=127.0.0.1", "stage=read_response", "status=524", "elapsed="} {
				if !strings.Contains(line, want) {
					t.Errorf("log missing %q: %s", want, line)
				}
			}
			for _, private := range []string{key, body, prompt, "/private-route"} {
				if strings.Contains(line, private) || strings.Contains(err.Error(), private) {
					t.Errorf("error or log disclosed %q", private)
				}
			}
		})
	}
}

type failingTokenSource struct{ err error }

func (f failingTokenSource) Token(context.Context) (string, error) { return "", f.err }
func (f failingTokenSource) RefreshOnUnauthorized(context.Context, string) (string, error) {
	return "", f.err
}

func TestResolveConfigTokenLoggedRedactsSecrets(t *testing.T) {
	var logs bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(original)

	const secretToken = "sk-very-secret-token"
	const secretQuery = "token=secret-query-value"
	sentinelErr := fmt.Errorf("failed for %s: %w", secretToken, ErrConnection)
	cfg := Config{
		Endpoint:    "https://api.openai.com/private-route/v1/responses?" + secretQuery,
		Protocol:    "responses",
		AuthType:    AuthTypeChatGPTOAuth,
		TokenSource: failingTokenSource{err: sentinelErr},
	}

	_, err := resolveConfigTokenLogged(t.Context(), "Responses", cfg)
	if !errors.Is(err, ErrConnection) {
		t.Fatalf("expected ErrConnection, got %v", err)
	}
	line := logs.String()
	for _, want := range []string{"model auth token failed", "protocol=Responses", "host=api.openai.com", "auth_type=chatgpt_oauth", "reason=connection"} {
		if !strings.Contains(line, want) {
			t.Errorf("log missing %q: %s", want, line)
		}
	}
	for _, secret := range []string{secretToken, secretQuery, "/private-route"} {
		if strings.Contains(line, secret) {
			t.Errorf("log disclosed %q: %s", secret, line)
		}
	}
}
