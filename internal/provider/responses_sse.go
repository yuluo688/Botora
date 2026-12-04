package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

// The wire stream repeats content in deltas and completion events. Its limit
// is larger than the limit on the final response object and each event.
const maxResponsesStreamBytes = 8 * maxResponseBytes
const maxResponsesEventBytes = maxResponseBytes + 1024

func readResponsesResponse(res *http.Response) ([]byte, error) {
	return readResponsesResponseWithAuth(res, "")
}

func readResponsesResponseWithAuth(res *http.Response, authType string) ([]byte, error) {
	if !isEventStreamBody(res) {
		return readJSONResponse(res)
	}
	var response json.RawMessage
	err := visitResponsesStream(res.Body, func(frame responsesStreamFrame) (bool, error) {
		if frame.Type == "error" {
			code, param := frame.errorCodeAndParam()
			if code != "" {
				return true, streamAPIErrorWithAuth("Responses", authType, code, param)
			}
			return true, ErrIncompleteResponse
		}
		var err error
		response, err = frame.terminalResponse()
		return len(response) != 0, err
	})
	return response, err
}

func visitResponsesStream(body io.Reader, visit func(responsesStreamFrame) (bool, error)) error {
	limited := &io.LimitedReader{R: body, N: maxResponsesStreamBytes + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), maxResponsesEventBytes)
	var data bytes.Buffer
	var event string
	for scanner.Scan() {
		if limited.N == 0 {
			return ErrResponseTooLarge
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			if data.Len() > 0 {
				frame, err := parseResponsesStreamEvent(event, data.Bytes()[:data.Len()-1])
				if err != nil {
					return err
				}
				if frame.Type != "" {
					if done, err := visit(frame); done || err != nil {
						return err
					}
				}
			}
			data.Reset()
			event = ""
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			event = string(value)
		case "data":
			if data.Len()+len(value)+1 > maxResponsesEventBytes {
				return ErrResponseTooLarge
			}
			data.Write(value)
			data.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return err
		case errors.Is(err, bufio.ErrTooLong):
			return ErrResponseTooLarge
		default:
			return ErrReadResponse
		}
	}
	return errIncompleteStream
}

type responsesStreamFrame struct {
	Type, Delta, Code, Param string
	Error                    *struct {
		Code  string `json:"code"`
		Param string `json:"param"`
	} `json:"error"`
	Response json.RawMessage
}

func (f responsesStreamFrame) errorCodeAndParam() (string, string) {
	code := strings.TrimSpace(f.Code)
	param := strings.TrimSpace(f.Param)
	if f.Error != nil {
		if code == "" {
			code = strings.TrimSpace(f.Error.Code)
		}
		if param == "" {
			param = strings.TrimSpace(f.Error.Param)
		}
	}
	return code, param
}

func parseResponsesStreamEvent(event string, data []byte) (responsesStreamFrame, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || event == "ping" || event == "keepalive" {
		return responsesStreamFrame{}, nil
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		return responsesStreamFrame{}, ErrIncompleteResponse
	}
	var frame responsesStreamFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		if event == "error" {
			return responsesStreamFrame{}, ErrIncompleteResponse
		}
		slog.Warn("responses sse frame unmarshal failed", "event", event, "data_len", len(data), "error", err)
		return responsesStreamFrame{}, ErrInvalidResponse
	}
	if event != "" && event != "message" {
		if frame.Type != "" && event != frame.Type {
			slog.Warn("responses sse event type mismatch", "event", event, "frame_type", frame.Type)
			return responsesStreamFrame{}, ErrInvalidResponse
		}
		frame.Type = event
	}
	return frame, nil
}

func (frame responsesStreamFrame) terminalResponse() (json.RawMessage, error) {
	switch frame.Type {
	case "response.completed", "response.incomplete", "response.failed":
		if len(frame.Response) > maxResponseBytes {
			return nil, ErrResponseTooLarge
		}
		var terminal struct{ Status string }
		if err := json.Unmarshal(frame.Response, &terminal); err != nil || terminal.Status != strings.TrimPrefix(frame.Type, "response.") {
			slog.Warn("responses sse terminal status mismatch", "frame_type", frame.Type, "terminal_status", terminal.Status, "response_len", len(frame.Response), "error", err)
			return nil, ErrInvalidResponse
		}
		if frame.Type != "response.completed" {
			return frame.Response, ErrIncompleteResponse
		}
		return frame.Response, nil
	case "error":
		return nil, ErrIncompleteResponse
	default:
		return nil, nil
	}
}
