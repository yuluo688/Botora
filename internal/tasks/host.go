package tasks

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"botora/internal/host"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

func (a *assistantRun) botWorkspaceDir() string {
	if a == nil || a.s == nil || a.s.db == nil {
		return ""
	}
	ws, err := a.s.db.EnsureBotWorkspace(a.r.t.BotID)
	if err != nil {
		return ""
	}
	return ws
}

type hostEmptyInput struct{}

type hostListInput struct {
	Path       string `json:"path,omitempty" jsonschema_description:"Dir path, ~, or relative"`
	MaxEntries int    `json:"max_entries,omitempty" jsonschema_description:"Max entries (default 200)"`
}

type hostGlobInput struct {
	Path       string `json:"path,omitempty" jsonschema_description:"Base dir (empty = Bot workspace)"`
	Pattern    string `json:"pattern,omitempty" jsonschema_description:"Glob pattern (default **/*)"`
	MaxResults int    `json:"max_results,omitempty" jsonschema_description:"Max files (default 100)"`
}

type hostGrepInput struct {
	Query           string `json:"query" jsonschema:"required" jsonschema_description:"Text or regex to search"`
	Path            string `json:"path,omitempty" jsonschema_description:"File or dir (empty = Bot workspace)"`
	Glob            string `json:"glob,omitempty" jsonschema_description:"Optional filename glob filter"`
	CaseInsensitive bool   `json:"case_insensitive,omitempty" jsonschema_description:"Ignore case"`
	FixedStrings    bool   `json:"fixed_strings,omitempty" jsonschema_description:"Treat query as literal text"`
	MaxMatches      int    `json:"max_matches,omitempty" jsonschema_description:"Max matches (default 60)"`
}

type hostReadInput struct {
	Path   string `json:"path" jsonschema:"required" jsonschema_description:"File path"`
	Offset int    `json:"offset,omitempty" jsonschema_description:"1-based start line"`
	Limit  int    `json:"limit,omitempty" jsonschema_description:"Max lines (default 200)"`
}

type hostWriteInput struct {
	Path    string `json:"path" jsonschema:"required" jsonschema_description:"File path"`
	Content string `json:"content" jsonschema:"required" jsonschema_description:"Text content"`
	Mode    string `json:"mode,omitempty" jsonschema_description:"overwrite, append, or create_only"`
}

type hostEditInput struct {
	Path       string `json:"path" jsonschema:"required" jsonschema_description:"File path"`
	OldText    string `json:"old_text" jsonschema:"required" jsonschema_description:"Text to replace"`
	NewText    string `json:"new_text" jsonschema:"required" jsonschema_description:"Replacement"`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema_description:"Replace all matches"`
}

type hostExecInput struct {
	Command        string `json:"command" jsonschema:"required" jsonschema_description:"Command line"`
	Cwd            string `json:"cwd,omitempty" jsonschema_description:"Working dir (empty = workspace)"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema_description:"Timeout seconds (default 30, max 300)"`
}

func (a *assistantRun) requiresHostConfirmation(isBotoraData bool) bool {
	if isBotoraData {
		return true
	}
	return a.hostControl != store.HostControlFull
}

func (a *assistantRun) appendHostTools(gen uint64, out []tool.BaseTool) []tool.BaseTool {
	if a.loginView.URL != "" || a.loginDelivery != "" || a.hostControl == store.HostControlOff {
		return out
	}
	return append(out,
		newGatedTool(a, gen, "get_host_status",
			"Read host OS, CPU, memory, disks, uptime, top memory processes (each Chromium browser spawns multiple renderer/GPU subprocesses), user, and Bot workspace.",
			func(ctx context.Context, _ hostEmptyInput) (any, error) {
				st, err := host.GetStatus(ctx, a.botWorkspaceDir())
				if err != nil {
					return nil, err
				}
				a.event("tool_step", "已获取宿主机系统状态")
				return st, nil
			},
		),
		newGatedTool(a, gen, "host_list",
			"List a host directory (empty = Bot workspace).",
			func(ctx context.Context, in hostListInput) (any, error) {
				res, err := host.ListDir(ctx, a.botWorkspaceDir(), in.Path, in.MaxEntries)
				if err != nil {
					return nil, err
				}
				a.event("tool_step", "已列出目录 · "+clipHostNotice(res.Path, 80))
				return res, nil
			},
		),
		newGatedTool(a, gen, "host_glob",
			"Find files recursively by glob (e.g. **/*.go), newest first.",
			func(ctx context.Context, in hostGlobInput) (any, error) {
				res, err := host.GlobFiles(ctx, a.botWorkspaceDir(), in.Path, in.Pattern, in.MaxResults)
				if err != nil {
					return nil, err
				}
				a.event("tool_step", "已搜索文件 · "+clipHostNotice(res.Pattern, 60))
				return res, nil
			},
		),
		newGatedTool(a, gen, "host_grep",
			"Search UTF-8 text files recursively for regex or literal query.",
			func(ctx context.Context, in hostGrepInput) (any, error) {
				res, err := host.GrepText(ctx, a.botWorkspaceDir(), in.Path, in.Query, in.Glob, in.CaseInsensitive, in.FixedStrings, in.MaxMatches)
				if err != nil {
					return nil, err
				}
				a.event("tool_step", "已检索文件内容 · "+clipHostNotice(res.Query, 50))
				return res, nil
			},
		),
		newGatedTool(a, gen, "host_read",
			"Read UTF-8 text lines from a host file.",
			func(ctx context.Context, in hostReadInput) (any, error) {
				offset, limit := in.Offset, in.Limit
				if offset == 0 {
					offset = 1
				}
				if limit == 0 {
					limit = 200
				}
				res, err := host.ReadFile(ctx, a.botWorkspaceDir(), in.Path, offset, limit)
				if err != nil {
					return nil, err
				}
				a.event("tool_step", "已读取文件 · "+clipHostNotice(res.Path, 80))
				return res, nil
			},
		),
		newGatedTool(a, gen, "host_write",
			"Write UTF-8 text to a host file (<=512 KiB).",
			a.runHostWrite,
		),
		newGatedTool(a, gen, "host_edit",
			"Replace exact text in a UTF-8 host file.",
			a.runHostEdit,
		),
		newGatedTool(a, gen, "host_exec",
			"Run a host command (PowerShell/sh, max 300s).",
			a.runHostExec,
		),
		newGatedTool(a, gen, "host_screen",
			"Inspect host displays/cursor (info), analyze desktop via vision (see), or attach screenshot to chat (capture).",
			a.runHostScreen,
		),
		newGatedTool(a, gen, "host_mouse",
			"Control desktop mouse (position/move/click/double_click/right_click/drag/scroll) in coordinates reported by host_screen.",
			a.runHostMouse,
		),
		newGatedTool(a, gen, "host_keyboard",
			"Type UTF-8/Chinese text or press global keys/chords (e.g. Ctrl+C / Win+R on Windows, Cmd+C / Cmd+Space on macOS).",
			a.runHostKeyboard,
		),
		newGatedTool(a, gen, "host_windows",
			"List desktop windows or focus/minimize/maximize/restore/move_resize/close a window.",
			a.runHostWindows,
		),
		newGatedTool(a, gen, "host_launch",
			"Launch a desktop app or open a file/folder/URL detached.",
			a.runHostLaunch,
		),
		newGatedTool(a, gen, "host_clipboard",
			"Read (get) or write (set) host system clipboard text.",
			a.runHostClipboard,
		),
		newGatedTool(a, gen, "host_file_manage",
			"Manage host files/dirs: stat, mkdir, copy, move, delete.",
			a.runHostFileManage,
		),
		newGatedTool(a, gen, "host_attach_file",
			"Attach a host file (<= 8 MiB) to this chat reply for download.",
			a.runHostAttachFile,
		),
		newGatedTool(a, gen, "host_process",
			"List running host processes or terminate a process by PID/name.",
			a.runHostProcess,
		),
		newGatedTool(a, gen, "host_background",
			"Start, list, read output from, or stop long-running background shell commands.",
			a.runHostBackground,
		),
		newGatedTool(a, gen, "request_host_takeover",
			"Pause and let user view/control the host desktop screen in remote viewer.",
			a.runRequestHostTakeover,
		),
	)
}

func (a *assistantRun) runHostWrite(ctx context.Context, in hostWriteInput) (any, error) {
	ws := a.botWorkspaceDir()
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "overwrite"
	}
	if mode != "overwrite" && mode != "append" && mode != "create_only" {
		return nil, errors.New("mode 仅支持 overwrite、append 或 create_only")
	}
	absPath, err := host.ResolvePath(ws, in.Path)
	if err != nil {
		return nil, err
	}
	if sensitive, reason := host.IsSensitiveWritePath(a.s.db.DataDir(), ws, absPath); sensitive {
		isInternal := host.IsBotoraDataPath(a.s.db.DataDir(), ws, absPath)
		if a.requiresHostConfirmation(isInternal) {
			sum := sha256.Sum256([]byte(in.Content))
			key := fmt.Sprintf("write\x00%s\x00%s\x00%x", mode, absPath, sum)
			if !a.consumeHostApproval(key, "") {
				summary := "写入文件 " + clipHostNotice(absPath, 80)
				preview := clipHostDescription(in.Content, 200)
				desc := fmt.Sprintf("风险原因：%s\n目标路径：%s\n写入模式：%s（%d 字节）\n内容预览：\n%s", reason, absPath, mode, len(in.Content), preview)
				return a.requestHostConfirmation(ctx, key, "", "确认写入受保护宿主机文件", desc, summary)
			}
		}
	}
	res, err := host.WriteFile(ctx, ws, in.Path, in.Content, mode)
	if err != nil {
		return nil, err
	}
	a.event("tool_step", "已写入文件 · "+clipHostNotice(res.Path, 80))
	return res, nil
}

func (a *assistantRun) runHostEdit(ctx context.Context, in hostEditInput) (any, error) {
	ws := a.botWorkspaceDir()
	if in.OldText == "" {
		return nil, errors.New("old_text 不能为空")
	}
	if in.OldText == in.NewText {
		return nil, errors.New("new_text 与 old_text 相同，没有需要修改的内容")
	}
	absPath, err := host.ResolvePath(ws, in.Path)
	if err != nil {
		return nil, err
	}
	if sensitive, reason := host.IsSensitiveWritePath(a.s.db.DataDir(), ws, absPath); sensitive {
		isInternal := host.IsBotoraDataPath(a.s.db.DataDir(), ws, absPath)
		if a.requiresHostConfirmation(isInternal) {
			h := sha256.New()
			_, _ = h.Write([]byte(in.OldText))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(in.NewText))
			key := fmt.Sprintf("edit\x00%t\x00%s\x00%x", in.ReplaceAll, absPath, h.Sum(nil))
			if !a.consumeHostApproval(key, "") {
				summary := "修改文件 " + clipHostNotice(absPath, 80)
				desc := fmt.Sprintf("风险原因：%s\n目标路径：%s\n变更预览：\n- %s\n+ %s", reason, absPath, clipHostNotice(in.OldText, 140), clipHostNotice(in.NewText, 140))
				return a.requestHostConfirmation(ctx, key, "", "确认修改受保护宿主机文件", desc, summary)
			}
		}
	}
	res, err := host.EditFile(ctx, ws, in.Path, in.OldText, in.NewText, in.ReplaceAll)
	if err != nil {
		return nil, err
	}
	a.event("tool_step", "已修改文件 · "+clipHostNotice(res.Path, 80))
	return res, nil
}

func (a *assistantRun) runHostExec(ctx context.Context, in hostExecInput) (any, error) {
	ws := a.botWorkspaceDir()
	timeoutSec := in.TimeoutSeconds
	if timeoutSec == 0 {
		timeoutSec = 30
	}
	if strings.TrimSpace(in.Command) == "" {
		return nil, errors.New("command 不能为空")
	}
	absCwd, err := host.ResolvePath(ws, in.Cwd)
	if err != nil {
		return nil, err
	}
	risk := host.ClassifyCommand(in.Command)
	needConfirm := risk.HighRisk
	reason := risk.Reason
	allowCat := ""
	if risk.HighRisk && host.AllowsTaskCategoryApproval(risk.Category) {
		allowCat = risk.Category
	}
	if a.isExternalTainted() && !risk.HighRisk {
		needConfirm = true
		allowCat = ""
		reason = "当前任务已读取网页、外部 MCP、剪贴板或外部文件等非对话框内容，执行宿主机命令需人工确认"
	}
	if needConfirm && a.requiresHostConfirmation(false) {
		key := "exec\x00" + absCwd + "\x00" + strings.TrimSpace(in.Command)
		if !a.consumeHostApproval(key, allowCat) {
			summary := "执行命令 " + clipHostNotice(strings.TrimSpace(in.Command), 80)
			desc := fmt.Sprintf("风险原因：%s\n工作目录：%s\n待执行命令：%s", reason, absCwd, clipHostNotice(strings.TrimSpace(in.Command), 360))
			return a.requestHostConfirmation(ctx, key, allowCat, "确认执行高危宿主机命令", desc, summary)
		}
		a.event("tool_step", "正在执行已获批准的宿主机命令")
	} else {
		a.event("tool_step", "正在执行宿主机命令")
	}
	result, err := host.Exec(ctx, ws, host.ExecRequest{
		Command:        in.Command,
		Cwd:            absCwd,
		TimeoutSeconds: timeoutSec,
	})
	if err != nil || ctx.Err() != nil {
		return result, err
	}
	elapsed := float64(result.DurationMS) / 1000
	switch {
	case result.TimedOut:
		a.event("tool_error", fmt.Sprintf("宿主机命令执行超时（已运行 %g 秒）", elapsed))
	case result.ExitCode != 0:
		a.event("tool_error", fmt.Sprintf("宿主机命令执行失败（退出码 %d，耗时 %g 秒）", result.ExitCode, elapsed))
	default:
		a.event("tool_step", fmt.Sprintf("宿主机命令执行完成（耗时 %g 秒）", elapsed))
	}
	return result, nil
}

func (a *assistantRun) consumeHostApproval(key, allowCategory string) bool {
	if a == nil || a.s == nil || a.r == nil {
		return false
	}
	a.s.mu.Lock()
	ok := a.r.approvedHostKeys != nil && a.r.approvedHostKeys[key]
	if ok {
		delete(a.r.approvedHostKeys, key)
	} else if allowCategory != "" && a.r.approvedHostCategories != nil && a.r.approvedHostCategories[allowCategory] {
		ok = true
	}
	if !ok && a.r.resumedApproval != nil {
		checkpoint := a.r.resumedApproval
		switch checkpoint.Decision {
		case "approve":
			ok = checkpoint.ApprovalHash == approvalFingerprint(key)
			if ok {
				a.r.resumedApproval = nil
			}
		case "approve_category":
			ok = allowCategory != "" && checkpoint.Category == allowCategory
		}
	}
	a.s.mu.Unlock()
	if ok {
		a.inputRuntime = ""
	}
	return ok
}

func (a *assistantRun) requestHostConfirmation(ctx context.Context, key, allowCategory, title, description, summary string) (any, error) {
	return a.requestConfirmation(ctx, key, allowCategory, title, description, summary, false)
}

func (a *assistantRun) requestActionConfirmation(ctx context.Context, key, title, description, summary string) (any, error) {
	return a.requestConfirmation(ctx, key, "", title, description, summary, true)
}

func (a *assistantRun) requestConfirmation(ctx context.Context, key, allowCategory, title, description, summary string, nonHost bool) (any, error) {
	approveDesc := "仅允许执行这一次上述完全一致的操作"
	denyDesc := "取消此次操作，不执行任何高危动作"
	if nonHost {
		approveDesc = "仅允许执行这一次上述操作"
		denyDesc = "取消此次操作"
	}
	options := []store.UserInputOption{
		{ID: "approve", Label: "允许这一次", Description: approveDesc},
	}
	if allowCategory != "" {
		options = append(options, store.UserInputOption{
			ID:          "approve_category",
			Label:       "本任务内同类放行",
			Description: "允许当前任务内后续同类操作（" + allowCategory + "）不再重复确认",
		})
	}
	options = append(options, store.UserInputOption{
		ID:          "deny",
		Label:       "拒绝执行",
		Description: denyDesc,
	})
	prompt := store.UserInputPrompt{
		PromptID:    store.ID(),
		Title:       clipHostNotice(title, 180),
		Description: clipHostDescription(description, 580),
		Options:     options,
	}
	if !store.NormalizeAndValidateUserInputPrompt(&prompt) {
		return nil, errors.New("无法生成操作确认卡片")
	}
	a.s.mu.Lock()
	if ctx.Err() != nil || a.r.ctx.Err() != nil || a.r.t.State != "running" {
		a.s.mu.Unlock()
		return nil, errFenced
	}
	pending, _ := ctx.Value(actionFingerprintContextKey{}).(string)
	checkpoint := store.AssistantCheckpoint{ApprovalHash: approvalFingerprint(key), Category: allowCategory, PendingAction: pending}
	updated, err := a.s.db.RequestAssistantInput(a.r.t.ID, a.r.t.Version, prompt, checkpoint)
	if err != nil {
		a.s.mu.Unlock()
		return nil, err
	}
	a.r.t = updated
	a.r.checkpointSaved = true
	a.r.pendingHostApproval = &hostApproval{
		PromptID: prompt.PromptID,
		Key:      key,
		Category: allowCategory,
		Summary:  summary,
		NonHost:  nonHost,
	}
	select {
	case a.r.wake <- struct{}{}:
	default:
	}
	a.s.mu.Unlock()
	return map[string]any{
		"waiting_for_user_confirmation": true,
		"prompt_id":                     prompt.PromptID,
		"summary":                       summary,
	}, nil
}

func clipHostNotice(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return s
}

func clipHostDescription(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return s
}
