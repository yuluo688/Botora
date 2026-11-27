package live_test

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/cloudwego/eino/components/model"
)

// Opt-in test: reads the source-dev model configuration but runs a public
// browsing task in a temporary database and profile; credentials stay local.
func TestLiveModelPublicBrowserTask(t *testing.T) {
	if os.Getenv("BOTORA_LIVE_MODEL_E2E") != "1" {
		t.Skip("requires configured real model and public internet")
	}
	runLiveBrowserTask(t, "打开 https://example.com/，读取页面标题和正文，截取当前页面并附在回复中。不要操作其他网站。", false)
}

func TestLiveModelZhihuBrowserTask(t *testing.T) {
	if os.Getenv("BOTORA_LIVE_ZHIHU_E2E") != "1" {
		t.Skip("requires configured real model and public internet")
	}
	runLiveBrowserTask(t, "打开知乎找一个你喜欢的帖子给我看，截图并附在回复中。如果遇到登录或验证，请请求我接管，不要绕过。", true)
}

func configuredLiveModel(t *testing.T) model.ToolCallingChatModel {
	t.Helper()
	configDir, err := filepath.Abs("../../data/ui-dev-preview")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.ToSlash(filepath.Join(configDir, "botora.sqlite"))
	if _, statErr := os.Lstat(filepath.Join(configDir, "botora.sqlite")); statErr != nil {
		path = filepath.ToSlash(filepath.Join(configDir, "bothub.sqlite"))
	}
	if filepath.VolumeName(configDir) != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	dbConfig, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal("cannot open configured settings")
	}
	var sealed string
	err = dbConfig.QueryRow(`SELECT value FROM settings WHERE key='application_v1'`).Scan(&sealed)
	_ = dbConfig.Close()
	if err != nil {
		t.Fatal("configured model unavailable")
	}
	key, err := os.ReadFile(filepath.Join(configDir, ".application-key"))
	if err != nil {
		t.Fatal("model key unavailable")
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		t.Fatal("model key invalid")
	}
	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal("cannot open model settings")
	}
	data, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		t.Fatal("model settings invalid")
	}
	cleartext, err := gcm.Open(nil, nil, data, []byte("botora/application_v1"))
	if err != nil {
		cleartext, err = gcm.Open(nil, nil, data, []byte("bothub/application_v1"))
	}
	if err != nil {
		t.Fatal("cannot decrypt model settings")
	}
	var settings appsettings.Settings
	err = json.Unmarshal(cleartext, &settings)
	clear(cleartext)
	if err != nil || settings.Model == nil {
		t.Fatal("configured model unavailable")
	}
	cfg := provider.Config{Endpoint: settings.Model.Endpoint, Model: settings.Model.Name, Protocol: settings.Model.Protocol, APIKey: settings.Model.Key, Timeout: 45 * time.Second, ContextTokens: settings.Model.ContextTokens, ReasoningEffort: settings.Model.Effort, IncludeEncryptedReasoning: settings.Model.Reason}
	if cfg.Protocol == "" {
		cfg.Protocol = "responses"
	}
	var m model.ToolCallingChatModel
	if cfg.Protocol == "chat_completions" {
		m, err = provider.NewChatCompletions(cfg)
	} else {
		m, err = provider.NewResponses(cfg)
	}
	if err != nil {
		t.Fatal("model configuration invalid")
	}
	return m
}

func runLiveBrowserTask(t *testing.T, goal string, zhihu bool) {
	t.Helper()
	m := configuredLiveModel(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := browser.New(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, WorkspaceProfiles: profiles, Grace: time.Minute})
	defer svc.Close()
	handedBack := false
	job, err := db.SubmitMessage("b1", "live-public-check", goal, true, "")
	if err != nil {
		t.Fatal(err)
	}
	for {
		thread, err := db.Conversation("b1", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(thread.Turns) > 0 {
			turn := thread.Turns[len(thread.Turns)-1]
			if zhihu && turn.TaskID == job.ID && turn.State == "waiting_user" && handedBack {
				events, _ := db.Events(job.ID, 0)
				for _, e := range events {
					t.Logf("after_handback event=%s %s", e.Type, e.Message)
				}
				t.Log("未登录时再次等待人工；未绕过验证")
				return
			}
			if zhihu && turn.TaskID == job.ID && turn.State == "waiting_user" {
				work, err := svc.Workspace("b1", "fixture-owner")
				if err != nil || !work.Takeover || len(work.Pages) == 0 {
					t.Fatalf("human takeover not available: %v %+v", err, work)
				}
				events, _ := db.Events(job.ID, 0)
				for _, e := range events {
					t.Logf("event=%s %s", e.Type, e.Message)
				}
				manual, token, err := svc.TakeoverBot("b1", job.ID, work.Task.Version, "fixture-owner")
				if err != nil {
					t.Fatalf("cannot claim takeover: %v", err)
				}
				control, err := svc.ConnectBot(ctx, "b1", job.ID, "fixture-owner", token)
				if err != nil {
					t.Fatalf("cannot connect takeover: %v", err)
				}
				t.Logf("takeover_connected=%t interactive=%t", control.PageID() != "", control.InteractiveWeb())
				select {
				case frame := <-control.Frames():
					if frame == nil || len(frame.JPEG) == 0 {
						t.Fatal("empty takeover frame")
					}
					t.Logf("takeover_frame_bytes=%d", len(frame.JPEG))
				case <-ctx.Done():
					t.Fatal("takeover frame timeout")
				}
				returned, err := svc.ReleaseBot("b1", job.ID, manual.Version, "fixture-owner")
				if err != nil || returned.State != "running" {
					t.Fatalf("handback failed: %s %v", returned.State, err)
				}
				t.Log("handback=running；未输入账号，未声称登录成功")
				handedBack = true
				continue
			}
			if turn.TaskID == job.ID && (turn.State == "failed" || turn.State == "succeeded" || turn.State == "interrupted") {
				if zhihu {
					events, _ := db.Events(job.ID, 0)
					for _, e := range events {
						t.Logf("event=%s %s", e.Type, e.Message)
					}
					t.Logf("reply=%s", turn.Reply)
					if turn.Screenshot != nil {
						t.Logf("screenshot_url=%s", turn.Screenshot.URL)
					}
				}
				t.Logf("state=%s screenshot=%t reply_mentions_example=%t", turn.State, turn.Screenshot != nil, strings.Contains(strings.ToLower(turn.Reply), "example"))
				if turn.State != "succeeded" || turn.Screenshot == nil {
					t.Fatalf("live task did not deliver screenshot: %s", turn.Message)
				}
				image, err := db.ScreenshotJPEG("b1", job.ID)
				if err != nil || len(image) == 0 {
					t.Fatal("screenshot unavailable", err)
				}
				t.Logf("verified screenshot bytes=%d", len(image))
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("live task timed out")
		case <-time.After(250 * time.Millisecond):
		}
	}
}
