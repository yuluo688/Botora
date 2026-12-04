package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestChatStreamDeliversBeforeUpstreamCompletesAndContinuesAfterTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	allowTool := make(chan struct{})
	allowFinal := make(chan struct{})
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(raw), `"stream":true`) {
			t.Errorf("expected streaming request: %s (%v)", raw, err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(data string) {
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		if calls.Add(1) == 1 {
			send(`{"type":"response.output_text.delta","delta":"先核查"}`)
			select {
			case <-allowTool:
			case <-r.Context().Done():
				return
			}
			send(`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"先核查"}]},{"type":"function_call","call_id":"check","name":"report_task_progress","arguments":"{\"message\":\"已核对进度\"}"}]}}`)
			return
		}
		if !strings.Contains(string(raw), `"type":"function_call_output"`) || !strings.Contains(string(raw), `"published\":true`) {
			t.Errorf("real tool result missing from next request: %s", raw)
		}
		send(`{"type":"response.output_text.delta","delta":"最终"}`)
		select {
		case <-allowFinal:
		case <-r.Context().Done():
			return
		}
		send(`{"type":"response.output_text.delta","delta":"结果"}`)
		send(`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"最终结果"}]}]}}`)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, opt, err := NewApplicationSettings(db, dir, "http://localhost", appsettings.Settings{
		DefaultProvider: "stream", DefaultModel: "test",
		Providers: []appsettings.ModelProvider{{ID: "stream", Name: "测试", Endpoint: upstream.URL + "/responses", Protocol: "responses", Key: "secret", Models: []appsettings.ProviderModel{{ID: "test"}}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, nil, opt)
	defer svc.Close()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := db.AddSession(digest(token), "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewApplication(db, svc, "http://localhost", "", settings))
	defer func() {
		cancel()
		srv.Close()
	}()
	openEvents := func() *bufio.Scanner {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: cookie, Value: token})
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("event status=%d", resp.StatusCode)
		}
		return bufio.NewScanner(resp.Body)
	}
	events := openEvents()
	task, err := svc.SubmitMessage("b1", "stream-test", "", "核查后告诉我结果", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	awaitText := func(scanner *bufio.Scanner, want string) {
		t.Helper()
		for scanner.Scan() {
			var turns []tasks.LiveChatTurn
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok && json.Unmarshal([]byte(data), &turns) == nil {
				for _, turn := range turns {
					if turn.TaskID == task.ID && turn.Text == want {
						return
					}
				}
			}
		}
		t.Fatalf("stream did not receive %q while upstream was still writing: %v", want, scanner.Err())
	}
	awaitText(events, "先核查")
	awaitText(openEvents(), "先核查")
	if current, err := db.Task(task.ID); err != nil || current.State != "running" {
		t.Fatalf("task no longer running: %+v (%v)", current, err)
	}
	close(allowTool)
	awaitText(events, "最终")
	close(allowFinal)
	for ctx.Err() == nil {
		thread, err := db.Conversation("b1", 0)
		if err == nil && len(thread.Turns) == 1 && thread.Turns[0].State == "succeeded" {
			turn := thread.Turns[0]
			if turn.Reply != "最终结果" || len(turn.Notices) != 1 || turn.Notices[0] != "已核对进度" || calls.Load() != 2 {
				t.Fatalf("unexpected persisted tool progress or result: %+v (calls=%d)", turn, calls.Load())
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("task did not persist the final answer")
}
