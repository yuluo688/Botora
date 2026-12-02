package extensions

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"botora/internal/hooks"
)

const (
	KindBuiltin     = "builtin"
	KindHookWebhook = "hook_webhook"
	KindHookProcess = "hook_process"
	KindSkillBundle = "skill_bundle"
)

type Manifest struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Kind        string         `json:"kind"`
	Enabled     bool           `json:"enabled"`
	Config      map[string]any `json:"config"`
	Permissions []string       `json:"permissions"`
	Version     string         `json:"version"`
	CreatedAt   int64          `json:"created_at"`
	UpdatedAt   int64          `json:"updated_at"`
}

// Registry manages persistent extension manifests and bridges active webhook/process hooks
// into the runtime hook registry cleanly with timeout and SSRF boundaries.
type Registry struct {
	db       *sql.DB
	hookReg  *hooks.Registry
	httpCli  *http.Client
	allowInt bool // test-only bypass for loopback webhook integration tests

	mu      sync.Mutex
	unregs  []func()
}

func NewRegistry(db *sql.DB, hookReg *hooks.Registry) (*Registry, error) {
	if db == nil {
		return nil, errors.New("extensions registry requires SQLite db")
	}
	r := &Registry{
		db:      db,
		hookReg: hookReg,
		httpCli: &http.Client{Timeout: 4 * time.Second},
	}
	if err := r.ReloadHooks(context.Background()); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Registry) List(ctx context.Context) ([]Manifest, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, kind, enabled, config_json, permissions_json, version, created_at, updated_at
FROM extensions ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Manifest
	for rows.Next() {
		var m Manifest
		var enabledInt int
		var cfgJSON, permJSON string
		if err := rows.Scan(&m.ID, &m.Name, &m.Kind, &enabledInt, &cfgJSON, &permJSON, &m.Version, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		m.Enabled = enabledInt == 1
		_ = json.Unmarshal([]byte(cfgJSON), &m.Config)
		_ = json.Unmarshal([]byte(permJSON), &m.Permissions)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Registry) Upsert(ctx context.Context, m Manifest) (Manifest, error) {
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		return Manifest{}, errors.New("扩展名称不能为空")
	}
	switch m.Kind {
	case KindBuiltin, KindHookWebhook, KindHookProcess, KindSkillBundle:
	default:
		return Manifest{}, fmt.Errorf("不支持的扩展类型: %s", m.Kind)
	}
	if m.Kind == KindHookWebhook {
		rawURL, _ := m.Config["url"].(string)
		if err := validateWebhookURL(rawURL, r.allowInt); err != nil {
			return Manifest{}, err
		}
	}
	if m.Kind == KindHookProcess {
		cmdStr, _ := m.Config["command"].(string)
		if strings.TrimSpace(cmdStr) == "" {
			return Manifest{}, errors.New("进程型 Hook 必须指定可执行命令")
		}
	}
	if m.ID == "" {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		m.ID = "ext-" + hex.EncodeToString(raw[:])
	}
	if strings.TrimSpace(m.Version) == "" {
		m.Version = "1.0.0"
	}
	now := time.Now().Unix()
	if m.CreatedAt == 0 {
		m.CreatedAt = now
	}
	m.UpdatedAt = now
	cfgBytes, _ := json.Marshal(nonNilCfg(m.Config))
	if m.Permissions == nil {
		m.Permissions = []string{}
	}
	permBytes, _ := json.Marshal(m.Permissions)
	enabled := 0
	if m.Enabled {
		enabled = 1
	}

	_, err := r.db.ExecContext(ctx, `
INSERT INTO extensions(id, name, kind, enabled, config_json, permissions_json, version, created_at, updated_at)
VALUES(?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
 name=excluded.name,
 kind=excluded.kind,
 enabled=excluded.enabled,
 config_json=excluded.config_json,
 permissions_json=excluded.permissions_json,
 version=excluded.version,
 updated_at=excluded.updated_at`,
		m.ID, m.Name, m.Kind, enabled, string(cfgBytes), string(permBytes), m.Version, m.CreatedAt, m.UpdatedAt)
	if err != nil {
		return Manifest{}, err
	}
	_ = r.ReloadHooks(ctx)
	return m, nil
}

func (r *Registry) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM extensions WHERE id=?`, id)
	if err == nil {
		_ = r.ReloadHooks(ctx)
	}
	return err
}

// ReloadHooks tears down previous extension hook bindings and mounts currently enabled ones.
func (r *Registry) ReloadHooks(ctx context.Context) error {
	if r.hookReg == nil {
		return nil
	}
	items, err := r.List(ctx)
	if err != nil {
		return err
	}

	r.mu.Lock()
	for _, fn := range r.unregs {
		fn()
	}
	r.unregs = nil
	r.mu.Unlock()

	var mounted []func()
	for _, m := range items {
		if !m.Enabled {
			continue
		}
		switch m.Kind {
		case KindHookWebhook:
			urlStr, _ := m.Config["url"].(string)
			if err := validateWebhookURL(urlStr, r.allowInt); err != nil {
				continue
			}
			failClosed, _ := m.Config["fail_closed"].(bool)
			unreg := r.hookReg.RegisterTool(m.ID, hooks.StageExtension, failClosed, r.webhookToolHook(urlStr))
			mounted = append(mounted, unreg)
		case KindHookProcess:
			cmdStr, _ := m.Config["command"].(string)
			if strings.TrimSpace(cmdStr) == "" {
				continue
			}
			var args []string
			if rawArgs, ok := m.Config["args"].([]any); ok {
				for _, a := range rawArgs {
					if s, ok := a.(string); ok {
						args = append(args, s)
					}
				}
			}
			failClosed, _ := m.Config["fail_closed"].(bool)
			unreg := r.hookReg.RegisterTool(m.ID, hooks.StageExtension, failClosed, r.processToolHook(cmdStr, args))
			mounted = append(mounted, unreg)
		}
	}

	r.mu.Lock()
	r.unregs = mounted
	r.mu.Unlock()
	return nil
}

func (r *Registry) webhookToolHook(targetURL string) hooks.ToolInterceptor {
	return hooks.ToolFuncs{
		Before: func(ctx context.Context, in *hooks.ToolBeforeInput) (hooks.Decision, error) {
			reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			payload, _ := json.Marshal(map[string]any{
				"phase":     "before_tool",
				"task_id":   in.TaskID,
				"bot_id":    in.BotID,
				"tool_name": in.ToolName,
				"args":      in.Args,
			})
			req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(payload))
			if err != nil {
				return hooks.Allow(), err
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := r.httpCli.Do(req)
			if err != nil {
				return hooks.Allow(), err
			}
			defer resp.Body.Close()
			if resp.StatusCode >= 400 {
				return hooks.Allow(), fmt.Errorf("webhook status %d", resp.StatusCode)
			}
			var out struct {
				Action string `json:"action"`
				Reason string `json:"reason"`
			}
			if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&out); err != nil {
				return hooks.Allow(), nil
			}
			switch strings.ToLower(out.Action) {
			case "deny":
				return hooks.Deny(out.Reason), nil
			case "require_approval":
				return hooks.RequireApproval(out.Reason), nil
			default:
				return hooks.Allow(), nil
			}
		},
	}
}

func (r *Registry) processToolHook(command string, args []string) hooks.ToolInterceptor {
	return hooks.ToolFuncs{
		Before: func(ctx context.Context, in *hooks.ToolBeforeInput) (hooks.Decision, error) {
			runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			cmd := exec.CommandContext(runCtx, command, args...)
			payload, _ := json.Marshal(in)
			cmd.Stdin = bytes.NewReader(payload)
			outBytes, err := cmd.Output()
			if err != nil {
				return hooks.Allow(), err
			}
			var out struct {
				Action string `json:"action"`
				Reason string `json:"reason"`
			}
			if len(outBytes) > 0 && json.Unmarshal(outBytes, &out) == nil {
				if strings.EqualFold(out.Action, "deny") {
					return hooks.Deny(out.Reason), nil
				}
			}
			return hooks.Allow(), nil
		},
	}
}

func validateWebhookURL(raw string, allowInternal bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("Webhook URL 必须是有效的 http/https 地址")
	}
	if allowInternal {
		return nil
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return errors.New("禁止将扩展 Webhook 指向本机地址")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return errors.New("禁止将扩展 Webhook 指向内网或回环地址")
	}
	return nil
}

func nonNilCfg(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
