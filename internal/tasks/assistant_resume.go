package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

type resumedInput struct {
	text    string
	secrets []string
}

func approvalFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (a *assistantRun) checkpoint() store.AssistantCheckpoint {
	a.actionsMu.Lock()
	defer a.actionsMu.Unlock()
	return store.AssistantCheckpoint{Actions: maps.Clone(a.actions)}
}

func resumeInstructions(checkpoint store.AssistantCheckpoint, receipt *store.UserInputReceipt, input resumedInput) string {
	var msg strings.Builder
	msg.WriteString("服务已重启，正在从已保存的任务状态继续。先观察当前文件或页面状态，再继续；浏览器控件坐标、会话中的旧观察和上次命令的内存结果已失效。")
	if checkpoint.AwaitBrowser {
		msg.WriteString("\n上次停止在等待浏览器协助。先从原任务要求的地址重新观察页面，确实需要接管时重新发起请求。")
	}
	if len(checkpoint.Actions) > 0 {
		names := make(map[string]bool)
		for _, name := range checkpoint.Actions {
			names[name] = true
		}
		fmt.Fprintf(&msg, "\n重启前已尝试过这些可能改变状态的工具：%s。核对实际结果；相同的修改操作不会自动重放。", strings.Join(slices.Sorted(maps.Keys(names)), "、"))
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

func tracksAction(name string) bool {
	switch name {
	case "host_write", "host_edit", "host_exec", "host_mouse", "host_keyboard", "host_windows", "host_launch",
		"host_clipboard", "host_file_manage", "host_process", "host_background", "replace_note",
		"click_browser_workspace", "pointer_browser_workspace", "type_browser_workspace", "key_browser_workspace",
		"evaluate_browser_workspace", "handle_browser_dialog", savedLoginTool, scheduleToolName,
		createBotToolName, updateBotToolName, deleteBotToolName, createGroupToolName, installMCPTool, installSkillTool:
		return true
	}
	return strings.HasPrefix(name, "mcp__")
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
	fingerprint := approvalFingerprint(t.name + "\x00" + canonicalArgs)
	if err := a.toolReady(ctx, t.gen, t.name); err != nil {
		return toolWaitResult(err)
	}
	if _, seen := a.restoredActions[fingerprint]; seen {
		return `{"previously_attempted":true,"message":"恢复前已经尝试过相同的修改。请先核对实际状态。"}`, nil
	}
	out, err := t.InvokableTool.InvokableRun(ctx, arguments, opts...)
	a.s.mu.Lock()
	awaitingConfirmation := a.r.t.PendingInput != nil || a.r.gen != t.gen
	a.s.mu.Unlock()
	if !awaitingConfirmation && !strings.Contains(out, `"waiting_for_user_confirmation":true`) && !strings.HasPrefix(out, `{"error":`) {
		a.actionsMu.Lock()
		if a.actions == nil {
			a.actions = make(map[string]string)
		}
		a.actions[fingerprint] = t.name
		a.actionsMu.Unlock()
	}
	return out, err
}
