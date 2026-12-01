package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"botora/internal/host"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

type resumedInput struct {
	text        string
	credentials map[string]string
}

type actionFingerprintContextKey struct{}

func approvalFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func resumeInstructions(checkpoint store.AssistantCheckpoint, receipt *store.UserInputReceipt, input resumedInput) string {
	var msg strings.Builder
	msg.WriteString("服务已重启或任务已重新排队，正在从已保存的任务状态继续。先观察当前文件或页面状态，再继续；浏览器控件坐标、会话中的旧观察和上次命令的内存结果已失效。")
	if checkpoint.AwaitBrowser {
		msg.WriteString("\n上次停止在等待浏览器协助。先从原任务要求的地址重新观察页面，确实需要接管时重新发起请求。")
	}
	completed, uncertain := make(map[string]int), make(map[string]int)
	for _, name := range checkpoint.Actions {
		uncertain[name]++
	}
	for _, action := range checkpoint.Receipts {
		if action.Completed {
			completed[action.Tool]++
		} else {
			uncertain[action.Tool]++
		}
	}
	if len(completed) > 0 {
		fmt.Fprintf(&msg, "\n已记录完成的修改：%s。根据已经执行的工作继续，不要再次修改。", actionCounts(completed))
	}
	if len(uncertain) > 0 {
		fmt.Fprintf(&msg, "\n已发起但结果未确认的修改：%s。先只读核对实际结果。相同的修改操作不会自动重放，也不要通过更换参数名称、控件 ID 或工具重试同一效果。", actionCounts(uncertain))
	}
	if input.text != "" {
		msg.WriteString("\n" + input.text)
	} else if receipt != nil {
		fmt.Fprintf(&msg, "\n用户输入卡片「%s」的回执：", receipt.Title)
		if receipt.Skipped {
			msg.WriteString("用户选择跳过。")
		}
		if len(receipt.SelectedLabels) > 0 {
			msg.WriteString(strings.Join(receipt.SelectedLabels, "、"))
		}
		if receipt.CustomText != "" {
			msg.WriteString("\n" + receipt.CustomText)
		}
		for _, field := range receipt.Fields {
			if field.Masked {
				fmt.Fprintf(&msg, "\n%s 的值只保存在提交时的进程内；如仍需要，请重新请求。", field.Label)
			} else {
				fmt.Fprintf(&msg, "\n%s：%s", field.Label, field.Value)
			}
		}
	}
	if checkpoint.ApprovalHash != "" {
		switch checkpoint.Decision {
		case "approve", "approve_category":
			msg.WriteString("\n用户已确认待执行操作。根据原任务和现在的状态，用与确认时相同的参数执行一次。")
		default:
			msg.WriteString("\n用户没有批准待执行操作。请保留已完成的工作，并继续可独立处理的步骤。")
		}
	}
	return msg.String()
}

func actionCounts(counts map[string]int) string {
	names := slices.Sorted(maps.Keys(counts))
	for i, name := range names {
		names[i] = fmt.Sprintf("%s（%d 项）", name, counts[name])
	}
	return strings.Join(names, "、")
}

func tracksAction(name string) bool {
	switch name {
	case "host_write", "host_edit", "host_exec", "host_mouse", "host_keyboard", "host_windows", "host_launch",
		"host_clipboard", "host_file_manage", "host_process", "host_background",
		"click_browser_workspace", "pointer_browser_workspace", "type_browser_workspace", "key_browser_workspace",
		"evaluate_browser_workspace", "handle_browser_dialog", savedLoginTool, scheduleToolName,
		createBotToolName, updateBotToolName, deleteBotToolName, createGroupToolName, installMCPTool, installSkillTool:
		return true
	}
	return false
}

func actionMayChangeState(name, arguments string) bool {
	var selector struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal([]byte(arguments), &selector)
	action := strings.ToLower(strings.TrimSpace(selector.Action))
	switch name {
	case "host_clipboard":
		return action != "get"
	case "host_mouse":
		return action != "position"
	case "host_windows", "host_process":
		return action != "" && action != "list"
	case "host_file_manage":
		return action != "stat"
	case "host_background":
		return action == "start" || action == "stop"
	case "pointer_browser_workspace":
		return action != "move"
	default:
		return true
	}
}

func (a *assistantRun) trackActions(gen uint64, tools []tool.BaseTool) []tool.BaseTool {
	for i, base := range tools {
		invokable, ok := base.(tool.InvokableTool)
		if !ok {
			continue
		}
		info, err := base.Info(a.r.ctx)
		if err == nil && tracksAction(info.Name) {
			tools[i] = &trackedAction{InvokableTool: invokable, a: a, gen: gen, name: info.Name}
		}
	}
	return tools
}

type trackedAction struct {
	tool.InvokableTool
	a    *assistantRun
	gen  uint64
	name string
}

func (t *trackedAction) InvokableRun(ctx context.Context, arguments string, opts ...tool.Option) (string, error) {
	a := t.a
	if len(arguments) > 512<<10 {
		return `{"error":"工具参数格式无效或过大"}`, nil
	}
	if !actionMayChangeState(t.name, arguments) {
		return t.InvokableTool.InvokableRun(ctx, arguments, opts...)
	}
	// Use a stable hash across JSON field ordering changes. Never save arguments.
	var value any
	canonicalArgs := arguments
	dec := json.NewDecoder(strings.NewReader(arguments))
	dec.UseNumber()
	if err := dec.Decode(&value); err == nil {
		if canonical, err := json.Marshal(value); err == nil {
			canonicalArgs = string(canonical)
		}
	}
	if err := a.toolReady(ctx, t.gen, t.name); err != nil {
		return toolWaitResult(err)
	}
	legacyKey := approvalFingerprint(t.name + "\x00" + canonicalArgs)
	fingerprint := legacyKey
	if strings.HasSuffix(t.name, "_browser_workspace") || t.name == "handle_browser_dialog" || t.name == savedLoginTool {
		a.r.gate.Lock()
		fingerprint = a.browserActionFingerprint(t.name, canonicalArgs)
		a.r.gate.Unlock()
	} else if args, ok := value.(map[string]any); ok {
		fingerprint = a.hostActionFingerprint(t.name, args, legacyKey)
	}
	previous, seen := a.restoredActions[fingerprint]
	if !seen {
		previous, seen = a.restoredActions[legacyKey]
	}
	if seen {
		if previous.Completed {
			return `{"previously_attempted":true,"completed":true,"message":"恢复前已成功完成相同的修改。请继续后续步骤。"}`, nil
		}
		return `{"previously_attempted":true,"message":"恢复前已经尝试过相同的修改。请先核对实际状态。"}`, nil
	}
	a.s.mu.Lock()
	taskID, runID := a.r.t.ID, a.r.t.RunID
	a.s.mu.Unlock()
	if err := a.s.db.BeginAssistantAction(taskID, runID, fingerprint, t.name); err != nil {
		return "", fmt.Errorf("保存工具执行前检查点：%w", err)
	}
	out, err := t.InvokableTool.InvokableRun(context.WithValue(ctx, actionFingerprintContextKey{}, fingerprint), arguments, opts...)
	var outcome struct {
		Error    json.RawMessage `json:"error"`
		Waiting  bool            `json:"waiting_for_user_confirmation"`
		ExitCode int             `json:"exit_code"`
		TimedOut bool            `json:"timed_out"`
	}
	if err == nil && json.Unmarshal([]byte(out), &outcome) == nil && len(outcome.Error) == 0 && !outcome.Waiting && outcome.ExitCode == 0 && !outcome.TimedOut {
		if err := a.s.db.CompleteAssistantAction(taskID, runID, fingerprint); err != nil {
			return "", fmt.Errorf("保存工具执行结果检查点：%w", err)
		}
	}
	return out, err
}

func (a *assistantRun) hostActionFingerprint(name string, args map[string]any, fallback string) string {
	var pathKey string
	switch name {
	case "host_write":
		pathKey = "path"
		mode, _ := args["mode"].(string)
		if mode = strings.TrimSpace(mode); mode == "" {
			mode = "overwrite"
		}
		args["mode"] = mode
	case "host_edit":
		pathKey = "path"
		if _, ok := args["replace_all"]; !ok {
			args["replace_all"] = false
		}
	case "host_exec":
		pathKey = "cwd"
		delete(args, "timeout_seconds")
	default:
		return fallback
	}
	path, _ := args[pathKey].(string)
	a.s.mu.Lock()
	bot := a.r.t.BotID
	a.s.mu.Unlock()
	workspace, err := a.s.db.EnsureBotWorkspace(bot)
	if err != nil {
		return fallback
	}
	resolved, err := host.ResolvePath(workspace, path)
	if err != nil {
		return fallback
	}
	args[pathKey] = resolved
	raw, err := json.Marshal(args)
	if err != nil {
		return fallback
	}
	return approvalFingerprint(name + "\x00" + string(raw))
}

func (a *assistantRun) browserActionFingerprint(name, canonicalArgs string) string {
	// Observation IDs and CSS coordinates can change after reopening. Use the
	// observed control's identity when available, with coordinates as a fallback.
	if name == "click_browser_workspace" {
		var args map[string]string
		_ = json.Unmarshal([]byte(canonicalArgs), &args)
		x, xErr := strconv.ParseFloat(args["x"], 64)
		y, yErr := strconv.ParseFloat(args["y"], 64)
		if xErr == nil && yErr == nil {
			for _, element := range a.workspaceView.Elements {
				if x == element.X && y == element.Y && element.Label != "" {
					return approvalFingerprint(name + "\x00" + a.workspaceView.URL + "\x00" + element.Role + "\x00" + element.Label)
				}
			}
		}
		delete(args, "observation_id")
		if raw, err := json.Marshal(args); err == nil {
			canonicalArgs = string(raw)
		}
	}
	return approvalFingerprint(name + "\x00" + a.workspaceView.URL + "\x00" + canonicalArgs)
}
