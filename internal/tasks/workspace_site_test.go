package tasks

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/store"
	"github.com/chromedp/chromedp"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type fixedSiteModel struct{}

func (m fixedSiteModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m fixedSiteModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	result, err := m.Generate(ctx, messages, options...)
	return schema.StreamReaderFromArray([]*schema.Message{result}), err
}

func (m fixedSiteModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var pages []string
	for _, message := range messages {
		if message.Role == schema.Tool {
			pages = append(pages, message.Content)
		}
	}
	var call schema.FunctionCall
	switch len(pages) {
	case 0:
		call = schema.FunctionCall{Name: "inspect_public_page", Arguments: `{}`}
	case 1:
		if !strings.Contains(pages[0], "Recorded starting page") {
			return nil, fmt.Errorf("the initial workspace page was not observed: %s", pages[0])
		}
		call = schema.FunctionCall{Name: "open_public_link", Arguments: `{"id":"1"}`}
	case 2:
		if !strings.Contains(pages[1], "Verified target") {
			return nil, fmt.Errorf("the linked workspace page was not observed: %s", pages[1])
		}
		return schema.AssistantMessage("已核对示例页面。", nil), nil
	default:
		return nil, fmt.Errorf("unexpected fixed-site model history: %d observed pages", len(pages))
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: fmt.Sprintf("site-%d", len(pages)), Type: "function", Function: call}}), nil
}

func TestFixedSiteAndSavedLessonUsePersistentWorkspace(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	const start, target = "https://example.org/start", "https://example.org/next"
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.SetCookie(w, &http.Cookie{Name: "workspace", Value: "ready", Path: "/", Secure: true, HttpOnly: true})
			fmt.Fprint(w, `<title>Start</title><main><p>Recorded starting page</p><a href="/next">Next step</a></main>`)
		case "/next":
			if cookie, err := r.Cookie("workspace"); err != nil || cookie.Value != "ready" {
				http.Error(w, "missing workspace session", http.StatusForbidden)
				return
			}
			fmt.Fprint(w, `<title>Next</title><main><p>Verified target</p><div style="height: 680px"></div><p>Visible after scrolling</p><div style="height: 650px"></div></main>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "example.org:443" {
			http.Error(w, "unexpected destination", http.StatusForbidden)
			return
		}
		remote, err := net.DialTimeout("tcp", fixture.Listener.Addr().String(), time.Second)
		if err != nil {
			http.Error(w, "fixture unavailable", http.StatusBadGateway)
			return
		}
		defer remote.Close()
		local, wire, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer local.Close()
		_, _ = wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if wire.Flush() != nil {
			return
		}
		done := make(chan struct{})
		go func() { _, _ = io.Copy(remote, wire.Reader); _ = remote.Close(); close(done) }()
		_, _ = io.Copy(local, remote)
		_ = local.Close()
		<-done
	}))
	defer proxy.Close()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exe := os.Getenv("BOTHUB_BROWSER_EXECUTABLE")
	manager := browser.NewWithConfig(ctx, exe, proxy.URL, time.Second, browser.ManagerConfig{Allocator: []chromedp.ExecAllocatorOption{
		chromedp.Flag("ignore-certificate-errors", true),
	}})
	defer manager.Close()
	profiles, err := browser.NewWorkspaceProfiles(ctx, dir, exe, proxy.URL, manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	svc := New(ctx, db, manager, Options{WorkspaceProfiles: profiles})
	defer svc.Close()
	job, err := db.StartLesson("b1", "workspace-lesson", start)
	if err != nil {
		t.Fatal(err)
	}
	waitState := func(id, state string) store.Task {
		t.Helper()
		for {
			task, err := db.Task(id)
			if err != nil || task.State == "failed" || task.State == "interrupted" {
				t.Fatal(task, err)
			}
			if task.State == state {
				return task
			}
			select {
			case <-ctx.Done():
				t.Fatal("lesson did not reach", state, task)
			case <-time.After(30 * time.Millisecond):
			}
		}
	}
	job = waitState(job.ID, "waiting_user")
	workspace, err := svc.Workspace("b1", "owner")
	if err != nil || len(workspace.Pages) != 1 || !workspace.Pages[0].SharedBrowser || !svc.CanTeach(job.ID) {
		t.Fatal("lesson did not expose its real workspace", workspace, err)
	}
	job, _, err = svc.Takeover(job.ID, job.Version, "owner")
	if err != nil {
		t.Fatal(err)
	}
	steps := []store.LessonStep{{From: start, To: target, Action: "open"}, {From: target, To: target, Action: "down"}}
	if err := db.SaveLesson(job.ID, job.Version, steps); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Release(job.ID, job.Version, "owner"); err != nil {
		t.Fatal(err)
	}
	job = waitState(job.ID, "succeeded")
	run, err := db.TestLesson(job.ID, "replay")
	if err != nil {
		t.Fatal(err)
	}
	run = waitState(run.ID, "succeeded")
	reply, err := db.ChatReply(run.ID)
	if err != nil || !strings.Contains(reply, "已核对 2 个") || !strings.Contains(reply, target) {
		t.Fatal("recorded actions were not verified", reply, err)
	}
	if err := svc.ApplySettings(Options{WorkspaceProfiles: profiles, ProductionModel: fixedSiteModel{}}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	startTime := time.Now()
	routine, err := db.AddRoutine(store.Routine{BotID: "b1", Name: "旧站点例程", Goal: "核对示例页面", Site: start, Schedule: store.ScheduleOnce, RunAt: startTime.Add(time.Minute).Unix()}, startTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FireRoutines(time.Unix(routine.Next, 0), true); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Routines("b1")
	if err != nil || len(rows) != 1 || rows[0].Last == "" {
		t.Fatal("fixed-site routine was not dispatched", rows, err)
	}
	job = waitState(rows[0].Last, "succeeded")
	if got, err := db.BrowseArtifact(job.ID); err != nil || got != target {
		t.Fatal("fixed-site routine did not record the observed workspace page", got, err)
	}
}
