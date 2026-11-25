package provider

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeModelsEndpointAndResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") == "Bearer bad-key" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"id": "gpt-5.4"},
				{"id": "gpt-4.1"},
				{"id": "gpt-5.4"},
			},
		})
	}))
	defer srv.Close()

	res, err := ProbeModels(t.Context(), srv.URL+"/v1", "chat_completions", "good-key")
	if err != nil {
		t.Fatal(err)
	}
	if res.NormalizedEndpoint != srv.URL+"/v1/chat/completions" {
		t.Fatalf("unexpected normalized endpoint: %s", res.NormalizedEndpoint)
	}
	if len(res.Models) != 2 || res.Models[0] != "gpt-5.4" || res.Models[1] != "gpt-4.1" {
		t.Fatalf("unexpected models list: %+v", res.Models)
	}

	_, err = ProbeModels(t.Context(), srv.URL+"/v1/responses", "responses", "bad-key")
	var httpErr HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 401 {
		t.Fatalf("expected 401 HTTPError, got %v", err)
	}
}
