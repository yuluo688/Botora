package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

var errIncompleteStream = fmt.Errorf("模型输出连接中断或未完整结束：%w", ErrIncompleteResponse)

type streamConsumer func(context.Context, io.Reader, func(*schema.Message) bool) error

func openSSE(ctx context.Context, client *http.Client, cfg Config, protocol string, payload []byte,
	decode func(context.Context, []byte) (*schema.Message, error), consume streamConsumer,
) (*schema.StreamReader[*schema.Message], error) {
	token, err := resolveConfigTokenLogged(ctx, protocol, cfg)
	if err != nil {
		return nil, err
	}
	authRetried := false
	for {
		reqCtx, cancel, timing, beginResponse := startModelRequest(ctx, cfg.Endpoint, protocol, cfg.Timeout, cfg.StreamTimeout)
		req, err := jsonRequest(reqCtx, cfg.Endpoint, token, payload)
		if err != nil {
			cancel()
			return nil, ErrInvalidRequest
		}
		req.Header.Set("Accept", "text/event-stream, application/json")
		res, err := client.Do(req)
		if err != nil {
			if stopped := timing.stopped(ctx, reqCtx, err); stopped != nil {
				err = stopped
			} else {
				timing.failure("connection")
				err = ErrConnection
			}
			cancel()
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			statusErr := statusErrorWithBody(res, protocol, cfg.AuthType, true)
			res.Body.Close()
			cancel()
			if statusErr.Status == http.StatusUnauthorized && cfg.TokenSource != nil && !authRetried {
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
			timing.failure("http_status", "status", statusErr.Status)
			return nil, statusErr
		}
		streamed := isEventStreamBody(res)
		if err := beginResponse(res, streamed); err != nil {
			stopped := timing.stopped(ctx, reqCtx, err)
			res.Body.Close()
			cancel()
			return nil, stopped
		}
		deferClose := func() {
			res.Body.Close()
			cancel()
		}
		reader, writer := schema.Pipe[*schema.Message](1)
		go func() {
			defer writer.Close()
			defer deferClose()
			send := func(m *schema.Message) bool { return !writer.Send(m, nil) }
			var err error
			if streamed {
				err = consume(reqCtx, res.Body, send)
			} else {
				// Some compatible endpoints ignore stream=true and return a JSON reply.
				var data []byte
				data, err = readJSONResponse(res)
				if err == nil {
					var msg *schema.Message
					msg, err = decode(ctx, data)
					if err == nil {
						send(msg)
					}
				}
			}
			if stopped := timing.stopped(ctx, reqCtx, err); stopped != nil {
				err = stopped
			}
			if err != nil {
				var status HTTPError
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !errors.As(err, &status) {
					timing.recordError(err, "content_type", res.Header.Get("Content-Type"), "auth_type", cfg.AuthType)
				}
				writer.Send(nil, err)
			} else {
				timing.completed()
			}
		}()
		return reader, nil
	}
}

func visitSSE(body io.Reader, visit func([]byte) (bool, error)) error {
	limited := &io.LimitedReader{R: body, N: maxResponseBytes + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), maxResponseBytes)
	var data bytes.Buffer
	for scanner.Scan() {
		if limited.N == 0 {
			return ErrResponseTooLarge
		}
		line := scanner.Bytes()
		if len(line) == 0 && data.Len() > 0 {
			done, err := visit(data.Bytes())
			if done || err != nil {
				return err
			}
			data.Reset()
		} else if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			if data.Len() != 0 {
				data.WriteByte('\n')
			}
			value, _ = bytes.CutPrefix(value, []byte(" "))
			data.Write(value)
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return ErrResponseTooLarge
		}
		return ErrReadResponse
	}
	return errIncompleteStream
}

func (r *Responses) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	payload, allowed, err := r.request(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	decode := func(ctx context.Context, data []byte) (*schema.Message, error) { return r.decode(ctx, data, allowed) }
	return openSSE(ctx, r.client, r.config, "Responses", payload, decode, func(ctx context.Context, body io.Reader, send func(*schema.Message) bool) error {
		var text strings.Builder
		return visitResponsesStream(body, func(frame responsesStreamFrame) (bool, error) {
			if frame.Type == "response.output_text.delta" && frame.Delta != "" {
				text.WriteString(frame.Delta)
				return !send(schema.AssistantMessage(frame.Delta, nil)), nil
			}
			if frame.Type == "error" {
				code, param := frame.errorCodeAndParam()
				return true, streamAPIErrorWithAuth("Responses", r.config.AuthType, code, param)
			}
			response, err := frame.terminalResponse()
			if len(response) == 0 {
				return false, err
			}
			out, decodeErr := decode(ctx, response)
			if err != nil {
				var status HTTPError
				if errors.As(decodeErr, &status) {
					return true, status
				}
				return true, err
			}
			if decodeErr != nil {
				return true, decodeErr
			}
			remaining, matches := strings.CutPrefix(out.Content, text.String())
			if !matches {
				slog.Warn("responses stream prefix mismatch", "auth_type", r.config.AuthType, "streamed_len", text.Len(), "decoded_len", len(out.Content), "tool_calls", len(out.ToolCalls))
				return true, ErrInvalidResponse
			}
			out.Content = remaining
			send(out)
			return true, nil
		})
	})
}

func (c *ChatCompletions) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	payload, allowed, err := c.request(ctx, msgs, true, opts...)
	if err != nil {
		return nil, err
	}
	const protocol = "Chat Completions"
	decode := func(ctx context.Context, data []byte) (*schema.Message, error) { return c.decode(ctx, data, allowed) }
	return openSSE(ctx, c.client, c.config, protocol, payload, decode, func(ctx context.Context, body io.Reader, send func(*schema.Message) bool) error {
		type function struct {
			id, kind, name string
			args           strings.Builder
		}
		calls := map[int]*function{}
		var usage *schema.TokenUsage
		var finish string
		var hasText bool
		return visitSSE(body, func(data []byte) (bool, error) {
			if bytes.Equal(data, []byte("[DONE]")) {
				c.config.recordUsage(ctx, usage)
				if finish != "stop" && finish != "tool_calls" {
					return true, ErrIncompleteResponse
				}
				indices := make([]int, 0, len(calls))
				for index := range calls {
					indices = append(indices, index)
				}
				slices.Sort(indices)
				out := schema.AssistantMessage("", nil)
				out.ResponseMeta = &schema.ResponseMeta{FinishReason: finish, Usage: usage}
				seen := map[string]bool{}
				for _, index := range indices {
					call := calls[index]
					var args map[string]json.RawMessage
					if call.kind != "function" || call.id == "" || seen[call.id] || !allowed[call.name] || json.Unmarshal([]byte(call.args.String()), &args) != nil || args == nil {
						return true, ErrInvalidToolCall
					}
					seen[call.id] = true
					out.ToolCalls = append(out.ToolCalls, schema.ToolCall{ID: call.id, Type: call.kind, Function: schema.FunctionCall{Name: call.name, Arguments: call.args.String()}})
				}
				if !hasText && len(out.ToolCalls) == 0 {
					return true, ErrEmptyResponse
				}
				send(out)
				return true, nil
			}
			var chunk struct {
				Choices []struct {
					Index  int
					Finish string `json:"finish_reason"`
					Delta  struct {
						Role, Content string
						Tools         []struct {
							Index    int
							ID, Type string
							Function struct{ Name, Arguments string }
						} `json:"tool_calls"`
					}
				}
				Usage json.RawMessage
				Error *struct{ Code any }
			}
			if json.Unmarshal(data, &chunk) != nil || len(chunk.Choices) > 1 {
				return false, ErrInvalidResponse
			}
			if chunk.Error != nil {
				code, _ := chunk.Error.Code.(string)
				return false, streamAPIError(protocol, code)
			}
			if u := decodeOpenAIUsage(chunk.Usage); u != nil {
				usage = u
			}
			if len(chunk.Choices) == 0 {
				return false, nil
			}
			choice := chunk.Choices[0]
			if choice.Index != 0 || (choice.Delta.Role != "" && choice.Delta.Role != "assistant") {
				return false, ErrInvalidResponse
			}
			if choice.Finish != "" {
				finish = choice.Finish
			}
			for _, tool := range choice.Delta.Tools {
				call := calls[tool.Index]
				if call == nil {
					call = &function{}
					calls[tool.Index] = call
				}
				call.id += tool.ID
				if tool.Type != "" {
					call.kind = tool.Type
				}
				call.name += tool.Function.Name
				call.args.WriteString(tool.Function.Arguments)
			}
			if choice.Delta.Content != "" {
				hasText = true
				return !send(schema.AssistantMessage(choice.Delta.Content, nil)), nil
			}
			return false, nil
		})
	})
}

func streamAPIError(protocol, code string) error {
	return streamAPIErrorWithAuth(protocol, "", code, "")
}

func streamAPIErrorWithAuth(protocol, authType, code, param string) error {
	code = strings.TrimSpace(code)
	param = strings.TrimSpace(param)
	switch code {
	case "rate_limit_exceeded", "rate_limit_error", "subscription_sharing_usage_limit_exceeded":
		return HTTPError{Status: http.StatusTooManyRequests, Protocol: protocol, Code: code, Param: param, AuthType: authType}
	case "subscription_sharing_user_not_eligible", "subscription_sharing_user_unavailable", "chatpass_v2_scope_not_authorized":
		return HTTPError{Status: http.StatusForbidden, Protocol: protocol, Code: code, Param: param, AuthType: authType}
	case "subscription_sharing_unsupported_capability", "subscription_sharing_route_not_supported", "subscription_sharing_invalid_user", "chatpass_v2_invalid_authorization_context":
		return HTTPError{Status: http.StatusBadRequest, Protocol: protocol, Code: code, Param: param, AuthType: authType}
	case "server_error", "internal_error", "service_unavailable", "overloaded_error", "subscription_sharing_usage_unavailable":
		return HTTPError{Status: http.StatusServiceUnavailable, Protocol: protocol, Code: code, Param: param, AuthType: authType}
	default:
		return ErrIncompleteResponse
	}
}
