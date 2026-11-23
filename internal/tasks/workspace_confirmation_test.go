package tasks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/provider"
)

func TestWorkspaceVerificationChecksServerAcceptance(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	for _, acceptRetry := range []bool{true, false} {
		t.Run(fmt.Sprint(acceptRetry), func(t *testing.T) {
			a := newTestAssistant(t)
			failureStatus, failureCode := 400, 120000
			if !acceptRetry {
				failureStatus, failureCode = 403, 10001
			}
			var checks, visionCalls atomic.Int32
			thirdParty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Access-Control-Allow-Origin", "*")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(400)
				fmt.Fprint(w, `{"code":10001,"message":"private-third-party"}`)
			}))
			defer thirdParty.Close()
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/optional" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(403)
					fmt.Fprint(w, `{"code":403,"message":"private-optional"}`)
					return
				}
				if r.URL.Path == "/validate" {
					w.Header().Set("Content-Type", "application/json")
					if checks.Add(1) == 1 || !acceptRetry {
						w.WriteHeader(failureStatus)
						fmt.Fprintf(w, `{"error":{"code":%d,"message":"private-password","ticket":"private-ticket"}}`, failureCode)
					} else {
						fmt.Fprint(w, `{"ok":true}`)
					}
					return
				}
				fmt.Fprint(w, `<title>Verification fixture</title><p>ready</p><button onclick="Promise.all([fetch('/validate',{method:'POST',body:'private-request-body'}).then(r=>r.text()),fetch('/optional').then(r=>r.text()),fetch('`+thirdParty.URL+`/noise').then(r=>r.text())]).then(()=>document.querySelector('p').textContent='Verified')">Confirm</button>`)
			}))
			defer site.Close()
			vision := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				text := `{"status":"ready","guidance":"Use the visible Confirm control."}`
				if visionCalls.Add(1)%2 == 0 {
					text = `{"status":"passed","guidance":"The widget displays Verified."}`
				}
				content, _ := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}}}})
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(content)
			}))
			defer vision.Close()
			model, err := provider.NewResponses(provider.Config{Endpoint: vision.URL + "/v1/responses", Protocol: "responses", Model: "fixture", APIKey: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
				t.Fatal(err)
			}
			manager := browser.New(t.Context(), os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Second)
			defer manager.Close()
			profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", manager)
			if err != nil {
				t.Fatal(err)
			}
			defer profiles.Close()
			a.s.browser, a.s.browserSlots = manager, make(chan struct{}, 3)
			a.r.opt = &Options{WorkspaceProfiles: profiles, ProductionModel: model, Grace: time.Minute}
			defer a.close()
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := a.openWorkspace(t.Context(), map[string]string{"target": site.URL}); err != nil {
					t.Fatal(err)
				}
				ready, err := a.tryWorkspaceVerification(t.Context(), nil)
				if err != nil || ready.(map[string]any)["status"] != "attempt_ready" {
					t.Fatal(ready, err)
				}
				button := a.workspaceView.Elements[0]
				if _, err := a.clickWorkspace(t.Context(), map[string]string{"x": fmt.Sprint(button.X), "y": fmt.Sprint(button.Y), "observation_id": a.workspaceObservation}); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(3 * time.Second)
				for {
					if _, err := a.inspectWorkspace(t.Context(), nil); err != nil {
						t.Fatal(err)
					}
					if strings.Contains(a.workspaceView.Text, "Verified") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("widget did not complete")
					}
					time.Sleep(20 * time.Millisecond)
				}
				result, err := a.tryWorkspaceVerification(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				out := result.(map[string]any)
				expected := "not_confirmed"
				if attempt == 1 {
					if acceptRetry {
						expected = "passed"
					} else {
						expected = "failed"
					}
				}
				if out["status"] != expected || a.r.t.State != "running" || a.r.t.Notice != "" {
					t.Fatalf("incorrect confirmation or program notice: %v %v", out, a.r.t.Notice)
				}
				encoded, _ := json.Marshal(out)
				if strings.Contains(string(encoded), "private-") || strings.Contains(string(encoded), "/validate") {
					t.Fatal("response contents or request path leaked")
				}
				if expected != "passed" {
					failures := out["server_rejections"].([]browser.WorkspaceResponseError)
					if len(failures) != 1 || failures[0].ErrorCode != int64(failureCode) || failures[0].HTTPStatus != int64(failureStatus) || failures[0].Method != "POST" {
						t.Fatal(failures)
					}
				}
				if attempt == 0 && (out["can_request_help"] != false || a.verification.blockedAction("navigate_browser_history") != "") {
					t.Fatal("normal session recovery was blocked or immediate handoff allowed")
				}
				if attempt == 1 && !acceptRetry && out["can_request_help"] != true {
					t.Fatal("two failed attempts cannot request help")
				}
			}
		})
	}
}
