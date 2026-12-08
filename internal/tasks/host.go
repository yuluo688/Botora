package tasks

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"botora/internal/host"
	"botora/internal/limits"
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

func (a *assistantRun) botDataDir() string {
	if a == nil || a.s == nil || a.s.db == nil {
		return ""
	}
	return a.s.db.DataDir()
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

func hostReadPolicy(dataDir, workspace, level, approvedPath string) func(string) bool {
	approvedInternal := approvedPath != "" && host.IsBotoraDataPath(dataDir, workspace, approvedPath)
	return func(path string) bool {
		protected, _ := host.IsSensitiveReadPath(dataDir, workspace, path)
		if !protected {
			return true
		}
		internal := host.IsBotoraDataPath(dataDir, workspace, path)
		return level == store.HostControlFull && !internal ||
			approvedPath != "" && (!internal || approvedInternal) && host.IsWithinDir(path, approvedPath)
	}
}

func (a *assistantRun) approveHostRead(ctx context.Context, workspace, path, action string) (string, any, error) {
	dataDir := a.s.db.DataDir()
	protected, reason := host.IsSensitiveReadPath(dataDir, workspace, path)
	if !protected || !a.requiresHostConfirmation(host.IsBotoraDataPath(dataDir, workspace, path)) {
		return "", nil, nil
	}
	if a.consumeHostApproval(action+"\x00"+path, "") {
		return path, nil, nil
	}
	description := fmt.Sprintf("风险原因：%s\n目标路径：%s", reason, path)
	result, err := a.requestHostConfirmation(ctx, action+"\x00"+path, "", "确认"+action+"受保护路径", description, action+" "+clipHostNotice(path, 80))
	return "", result, err
}

func (a *assistantRun) appendHostTools(gen uint64, out []tool.BaseTool) []tool.BaseTool {
	if a.hostControl == store.HostControlOff {
		return out
	}
	l := a.s.Limits()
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
			fmt.Sprintf("Search UTF-8 text files recursively (per-file limit %s) for regex or literal query.", limits.FormatBytes(l.HostGrepMaxFileBytes)),
			a.runHostGrep,
		),
		newGatedTool(a, gen, "host_read",
			fmt.Sprintf("Read a page of UTF-8 lines from a regular file (up to %s per read; pass offset/limit to read in segments). total_lines is only known at EOF.", limits.FormatBytes(l.HostReadMaxBytes)),
			a.runHostRead,
		),
		newGatedTool(a, gen, "host_write",
			fmt.Sprintf("Write UTF-8 text to a host file (<= %s).", limits.FormatBytes(l.HostWriteMaxBytes)),
			a.runHostWrite,
		),
		newGatedTool(a, gen, "host_edit",
			fmt.Sprintf("Replace exact text in a UTF-8 host file (whole-file edit <= %s).", limits.FormatBytes(l.HostEditMaxBytes)),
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
			"Launch a desktop app or local file/folder detached (not a browser/URL unless explicitly requested).",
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
			fmt.Sprintf("Attach a host file (<= %s single, %s turn total, max %d files) to this chat reply for download.", limits.FormatBytes(l.BotAttachmentMaxBytes), limits.FormatBytes(l.BotTurnAttachmentTotalBytes), l.BotAttachmentMaxCount),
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
			"Pause and let user view/control the host desktop screen (for web tasks use request_browser_takeover).",
			a.runRequestHostTakeover,
		),
	)
}

func (a *assistantRun) runHostRead(ctx context.Context, in hostReadInput) (any, error) {
	ws := a.botWorkspaceDir()
	path, err := host.ResolveReadPath(ws, in.Path)
	if err != nil {
		return nil, err
	}
	approved, pending, err := a.approveHostRead(ctx, ws, path, "读取")
	if pending != nil || err != nil {
		return pending, err
	}
	res, err := host.ReadFile(ctx, ws, path, in.Offset, in.Limit, hostReadPolicy(a.s.db.DataDir(), ws, a.hostControl, approved))
	if err != nil {
		return nil, err
	}
	a.event("tool_step", "已读取文件 · "+clipHostNotice(res.Path, 80))
	return res, nil
}

func (a *assistantRun) runHostGrep(ctx context.Context, in hostGrepInput) (any, error) {
	ws := a.botWorkspaceDir()
	path, err := host.ResolveReadPath(ws, in.Path)
	if err != nil {
		return nil, err
	}
	approved, pending, err := a.approveHostRead(ctx, ws, path, "检索")
	if pending != nil || err != nil {
		return pending, err
	}
	allowPath := hostReadPolicy(a.s.db.DataDir(), ws, a.hostControl, approved)
	res, err := host.GrepText(ctx, ws, path, in.Query, in.Glob, in.CaseInsensitive, in.FixedStrings, in.MaxMatches, allowPath)
	if err != nil {
		return nil, err
	}
	a.event("tool_step", "已检索文件内容")
	return res, nil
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
				preview := clipHostDescription(a.redactOutput(in.Content), 200)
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
				desc := fmt.Sprintf("风险原因：%s\n目标路径：%s\n变更预览：\n- %s\n+ %s", reason, absPath, clipHostNotice(a.redactOutput(in.OldText), 140), clipHostNotice(a.redactOutput(in.NewText), 140))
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
	cwd, pending, err := a.approveHostCommand(ctx, "exec", "执行", in.Command, in.Cwd)
	if pending != nil || err != nil {
		return pending, err
	}
	a.event("tool_step", "正在执行宿主机命令")
	result, err := host.Exec(ctx, "", host.ExecRequest{
		Command:        in.Command,
		Cwd:            cwd,
		TimeoutSeconds: in.TimeoutSeconds,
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

func (a *assistantRun) approveHostCommand(ctx context.Context, kind, action, command, rawCwd string) (string, any, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", nil, errors.New("命令不能为空")
	}
	cwd, err := host.ResolvePath(a.botWorkspaceDir(), rawCwd)
	if err != nil {
		return "", nil, err
	}
	if a.hostControl == store.HostControlFull {
		if err := host.CheckFullAutoCommand(command, cwd, a.botDataDir(), a.botWorkspaceDir()); err != nil {
			return "", nil, err
		}
		return cwd, nil, nil
	}
	// A free-form shell command cannot be proven read-only by its text.
	key := kind + "\x00" + cwd + "\x00" + command
	if a.consumeHostApproval(key, "") {
		return cwd, nil, nil
	}
	description := fmt.Sprintf("工作目录：%s\n待执行命令：\n%s", cwd, command)
	preview := a.redactOutput(description)
	if clipHostDescription(preview, 580) != preview {
		return "", nil, errors.New("命令无法在确认卡片中完整显示，请拆分后执行")
	}
	summary := action + "宿主机命令 " + clipHostNotice(a.redactOutput(command), 80)
	pending, err := a.requestHostConfirmation(ctx, key, "", "确认"+action+"宿主机命令", description, summary)
	return "", pending, err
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
		PromptID:     store.ID(),
		Title:        clipHostNotice(a.redactOutput(title), 180),
		Description:  clipHostDescription(a.redactOutput(description), 580),
		Confirmation: true,
		Options:      options,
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
	a.s.clearLiveLocked(a.r)
	a.r.checkpointSaved = true
	summary = a.redactOutput(summary)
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
	return clipHostText(s, maxRunes, true)
}

func clipHostDescription(s string, maxRunes int) string {
	return clipHostText(s, maxRunes, false)
}

func clipHostText(s string, maxRunes int, flattenWhitespace bool) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			if flattenWhitespace {
				return ' '
			}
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
