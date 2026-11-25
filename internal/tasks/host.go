package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"bothub/internal/host"
	"bothub/internal/store"
	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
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

type gatedHostTool[In any] struct {
	run      *assistantRun
	gen      uint64
	info     *schema.ToolInfo
	required []string
	fn       func(context.Context, In) (any, error)
}

func (t *gatedHostTool[In]) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *gatedHostTool[In]) InvokableRun(ctx context.Context, raw string, _ ...tool.Option) (string, error) {
	a := t.run
	a.r.gate.Lock()
	defer a.r.gate.Unlock()
	a.s.mu.Lock()
	current := a.r.gen == t.gen && a.r.t.State == "running" && ctx.Err() == nil
	a.s.mu.Unlock()
	if !current {
		return "", errFenced
	}
	a.calls++

	var input In
	if len(raw) > 512<<10 {
		return `{"error":"工具参数格式无效或过大"}`, nil
	}
	rawBody := strings.TrimSpace(raw)
	if rawBody == "" {
		rawBody = "{}"
	}
	var rawMap map[string]json.RawMessage
	if json.Unmarshal([]byte(rawBody), &rawMap) != nil || rawMap == nil {
		return `{"error":"工具参数格式无效或过大"}`, nil
	}
	for _, key := range t.required {
		if _, ok := rawMap[key]; !ok {
			return `{"error":"缺少必需的工具参数"}`, nil
		}
	}
	dec := json.NewDecoder(strings.NewReader(rawBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return `{"error":"包含未定义的参数字段或类型无效"}`, nil
	}

	result, err := t.fn(ctx, input)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		result = map[string]any{"error": err.Error()}
	}
	b, err := json.Marshal(result)
	return string(b), err
}

func addHostTool[In any](a *assistantRun, gen uint64, name, description string, fn func(context.Context, In) (any, error)) tool.BaseTool {
	info, err := toolutils.GoStruct2ToolInfo[In](name, description)
	if err != nil {
		info = &schema.ToolInfo{Name: name, Desc: description}
	}
	var required []string
	if info.ParamsOneOf != nil {
		if js, sErr := info.ParamsOneOf.ToJSONSchema(); sErr == nil && js != nil {
			required = js.Required
		}
	}
	return &gatedHostTool[In]{run: a, gen: gen, info: info, required: required, fn: fn}
}

func (a *assistantRun) requiresHostConfirmation(isBotHubData bool) bool {
	if isBotHubData {
		return true
	}
	return a.hostControl != store.HostControlFull
}

func (a *assistantRun) appendHostTools(gen uint64, out []tool.BaseTool) []tool.BaseTool {
	if a.restricted || a.loginDelivery != "" || a.hostControl == store.HostControlOff {
		return out
	}
	return append(out,
		addHostTool(a, gen, "get_host_status",
			"Read host OS, CPU, memory, disks, uptime, top memory processes, user, and Bot workspace.",
			func(ctx context.Context, _ hostEmptyInput) (any, error) {
				st, err := host.GetStatus(ctx, a.botWorkspaceDir())
				if err != nil {
					return nil, err
				}
				a.event("tool_step", "已获取宿主机系统状态")
				return st, nil
			},
		),
		addHostTool(a, gen, "host_list",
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
		addHostTool(a, gen, "host_glob",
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
		addHostTool(a, gen, "host_grep",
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
		addHostTool(a, gen, "host_read",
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
		addHostTool(a, gen, "host_write",
			"Write UTF-8 text to a host file (<=512 KiB).",
			a.runHostWrite,
		),
		addHostTool(a, gen, "host_edit",
			"Replace exact text in a UTF-8 host file.",
			a.runHostEdit,
		),
		addHostTool(a, gen, "host_exec",
			"Run a host command (PowerShell/sh, max 300s).",
			a.runHostExec,
		),
		addHostTool(a, gen, "host_screen",
			"Inspect host displays/cursor (info), analyze desktop via vision (see), or attach screenshot to chat (capture).",
			a.runHostScreen,
		),
		addHostTool(a, gen, "host_mouse",
			"Control desktop mouse (position/move/click/double_click/right_click/drag/scroll) in screen pixels.",
			a.runHostMouse,
		),
		addHostTool(a, gen, "host_keyboard",
			"Type UTF-8/Chinese text or press global keys/chords (e.g. Ctrl+C, Alt+Tab, Win+R).",
			a.runHostKeyboard,
		),
		addHostTool(a, gen, "host_windows",
			"List desktop windows or focus/minimize/maximize/restore/move_resize/close a window.",
			a.runHostWindows,
		),
		addHostTool(a, gen, "host_launch",
			"Launch a desktop app or open a file/folder/URL detached.",
			a.runHostLaunch,
		),
		addHostTool(a, gen, "host_clipboard",
			"Read (get) or write (set) host system clipboard text.",
			a.runHostClipboard,
		),
		addHostTool(a, gen, "host_file_manage",
			"Manage host files/dirs: stat, mkdir, copy, move, delete.",
			a.runHostFileManage,
		),
		addHostTool(a, gen, "host_attach_file",
			"Attach a host file (<= 8 MiB) to this chat reply for download.",
			a.runHostAttachFile,
		),
		addHostTool(a, gen, "host_process",
			"List running host processes or terminate a process by PID/name.",
			a.runHostProcess,
		),
		addHostTool(a, gen, "host_background",
			"Start, list, read output from, or stop long-running background shell commands.",
			a.runHostBackground,
		),
		addHostTool(a, gen, "request_host_takeover",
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
		isInternal := host.IsBotHubDataPath(a.s.db.DataDir(), ws, absPath)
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
		isInternal := host.IsBotHubDataPath(a.s.db.DataDir(), ws, absPath)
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
	if risk.HighRisk && a.requiresHostConfirmation(false) {
		key := "exec\x00" + absCwd + "\x00" + strings.TrimSpace(in.Command)
		allowCat := ""
		if host.AllowsTaskCategoryApproval(risk.Category) {
			allowCat = risk.Category
		}
		if !a.consumeHostApproval(key, allowCat) {
			summary := "执行命令 " + clipHostNotice(strings.TrimSpace(in.Command), 80)
			desc := fmt.Sprintf("风险原因：%s\n工作目录：%s\n待执行命令：%s", risk.Reason, absCwd, clipHostNotice(strings.TrimSpace(in.Command), 360))
			return a.requestHostConfirmation(ctx, key, allowCat, "确认执行高危宿主机命令", desc, summary)
		}
		a.event("tool_step", "已按用户批准执行命令 · "+clipHostNotice(strings.TrimSpace(in.Command), 70))
	} else {
		a.event("tool_step", "正在执行命令 · "+clipHostNotice(strings.TrimSpace(in.Command), 70))
	}
	return host.Exec(ctx, ws, host.ExecRequest{
		Command:        in.Command,
		Cwd:            absCwd,
		TimeoutSeconds: timeoutSec,
	})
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
	a.s.mu.Unlock()
	if ok {
		a.inputRuntime = ""
	}
	return ok
}

func (a *assistantRun) requestHostConfirmation(ctx context.Context, key, allowCategory, title, description, summary string) (any, error) {
	options := []store.UserInputOption{
		{ID: "approve", Label: "允许这一次", Description: "仅允许执行这一次上述完全一致的操作"},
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
		Description: "取消此次操作，不执行任何高危动作",
	})
	prompt := store.UserInputPrompt{
		PromptID:    store.ID(),
		Title:       clipHostNotice(title, 180),
		Description: clipHostDescription(description, 580),
		Options:     options,
	}
	if !store.NormalizeAndValidateUserInputPrompt(&prompt) {
		return nil, errors.New("无法生成高危操作确认卡片")
	}
	a.s.mu.Lock()
	if ctx.Err() != nil || a.r.ctx.Err() != nil || a.r.t.State != "running" {
		a.s.mu.Unlock()
		return nil, errFenced
	}
	updated, err := a.s.db.RequestUserInput(a.r.t.ID, a.r.t.Version, prompt)
	if err != nil {
		a.s.mu.Unlock()
		return nil, err
	}
	a.r.t = updated
	a.r.pendingHostApproval = &hostApproval{
		PromptID: prompt.PromptID,
		Key:      key,
		Category: allowCategory,
		Summary:  summary,
	}
	select {
	case a.r.wake <- struct{}{}:
	default:
	}
	cancelStep := a.r.stepCancel
	a.s.mu.Unlock()
	if cancelStep != nil {
		cancelStep()
	}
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
