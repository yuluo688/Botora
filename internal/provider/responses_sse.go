package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// The wire stream repeats content in deltas and completion events. Its limit
// is larger than the limit on the final response object and each event.
const maxResponsesStreamBytes = 8 * maxResponseBytes
const maxResponsesEventBytes = maxResponseBytes + 1024

func readResponsesResponse(res *http.Response) ([]byte, error) {
	if !isEventStreamResponse(res) {
		return readJSONResponse(res)
	}
	limited := &io.LimitedReader{R: res.Body, N: maxResponsesStreamBytes + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), maxResponsesEventBytes)
	var data bytes.Buffer
	var event string
	for scanner.Scan() {
		if limited.N == 0 {
			return nil, ErrResponseTooLarge
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			if data.Len() > 0 {
				response, err := parseResponsesStreamEvent(event, data.Bytes()[:data.Len()-1])
				if response != nil || err != nil {
					return response, err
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
				return nil, ErrResponseTooLarge
			}
			data.Write(value)
			data.WriteByte('\n')
		}
	}
	if err := scanner.Err(); err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return nil, err
		case errors.Is(err, bufio.ErrTooLong):
			return nil, ErrResponseTooLarge
		default:
			return nil, ErrReadResponse
		}
	}
	return nil, ErrIncompleteResponse
}

func parseResponsesStreamEvent(event string, data []byte) ([]byte, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || event == "ping" || event == "keepalive" {
		return nil, nil
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		return nil, ErrIncompleteResponse
	}
	if event == "error" {
		return nil, ErrIncompleteResponse
	}
	var frame struct {
		Type     string
		Response json.RawMessage
	}
	if json.Unmarshal(data, &frame) != nil {
		return nil, ErrInvalidResponse
	}
	if event == "" || event == "message" {
		event = frame.Type
	} else if frame.Type != "" && event != frame.Type {
		return nil, ErrInvalidResponse
	}
	switch event {
	case "response.completed", "response.incomplete", "response.failed":
		if len(frame.Response) > maxResponseBytes {
			return nil, ErrResponseTooLarge
		}
		var terminal struct{ Status string }
		if json.Unmarshal(frame.Response, &terminal) != nil || terminal.Status != strings.TrimPrefix(event, "response.") {
			return nil, ErrInvalidResponse
		}
		if event != "response.completed" {
			return frame.Response, ErrIncompleteResponse
		}
		return frame.Response, nil
	case "error":
		return nil, ErrIncompleteResponse
	default:
		return nil, nil
	}
}
