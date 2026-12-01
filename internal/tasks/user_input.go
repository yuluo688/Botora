package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"botora/internal/agent"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

func parseOptionsRaw(raw any) ([]store.UserInputOption, error) {
	if raw == nil {
		return nil, nil
	}
	if str, ok := raw.(string); ok {
		str = strings.TrimSpace(str)
		if str == "" {
			return nil, nil
		}
		var parsed any
		if err := json.Unmarshal([]byte(str), &parsed); err != nil {
			return nil, errors.New("options JSON 格式无效")
		}
		raw = parsed
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, errors.New("options 须为数组")
	}
	out := make([]store.UserInputOption, 0, len(arr))
	for i, item := range arr {
		switch v := item.(type) {
		case string:
			label := strings.TrimSpace(v)
			if label != "" {
				out = append(out, store.UserInputOption{
					ID:    fmt.Sprintf("opt_%d", i+1),
					Label: label,
				})
			}
		case map[string]any:
			opt := store.UserInputOption{
				ID:          strings.TrimSpace(asString(v["id"])),
				Label:       strings.TrimSpace(asString(v["label"])),
				Description: strings.TrimSpace(asString(v["description"])),
			}
			if opt.Label == "" {
				opt.Label = strings.TrimSpace(asString(v["title"]))
			}
			if opt.ID == "" {
				opt.ID = fmt.Sprintf("opt_%d", i+1)
			}
			if opt.Label != "" {
				out = append(out, opt)
			}
		}
	}
	return out, nil
}

func parseFieldsRaw(raw any) ([]store.UserInputField, error) {
	if raw == nil {
		return nil, nil
	}
	if str, ok := raw.(string); ok {
		str = strings.TrimSpace(str)
		if str == "" {
			return nil, nil
		}
		var parsed any
		if err := json.Unmarshal([]byte(str), &parsed); err != nil {
			return nil, errors.New("fields JSON 格式无效")
		}
		raw = parsed
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, errors.New("fields 须为数组")
	}
	out := make([]store.UserInputField, 0, len(arr))
	for i, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		f := store.UserInputField{
			Name:        strings.TrimSpace(asString(m["name"])),
			Label:       strings.TrimSpace(asString(m["label"])),
			Type:        strings.TrimSpace(asString(m["type"])),
			Placeholder: strings.TrimSpace(asString(m["placeholder"])),
			Required:    asBool(m["required"]),
		}
		if f.Label == "" {
			f.Label = f.Name
		}
		if f.Name == "" {
			f.Name = fmt.Sprintf("field_%d", i+1)
		}
		if f.Type == "" {
			f.Type = "text"
		}
		out = append(out, f)
	}
	return out, nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asBool(v any) bool {
	switch val := v.(type) {
	case bool:
		return val
	case string:
		return strings.EqualFold(strings.TrimSpace(val), "true")
	default:
		return false
	}
}

func (a *assistantRun) userInputTool(gen uint64) tool.BaseTool {
	return agent.Tool{
		Name:        "request_user_input",
		Description: "Send an interactive choice and/or credential input card to the user and pause until they submit or skip. Use when offering selectable choices (A/B options) or requesting credentials/secrets (use type='password' for masked inputs) or missing parameters.",
		Params: map[string]*schema.ParameterInfo{
			"title":        {Type: schema.String, Desc: "Concise Chinese question or form title, up to 200 chars.", Required: true},
			"description":  {Type: schema.String, Desc: "Optional brief helper sentence explaining why this is needed.", Required: false},
			"options_json": {Type: schema.String, Desc: "Optional JSON array of selectable options: [{\"id\":\"A\",\"label\":\"Option text\",\"description\":\"Optional detail\"}]", Required: false},
			"multi_select": {Type: schema.Boolean, Desc: "Whether multiple options can be selected simultaneously.", Required: false},
			"allow_custom": {Type: schema.Boolean, Desc: "Whether to include a custom free-text option/input.", Required: false},
			"custom_label": {Type: schema.String, Desc: "Optional label for the custom option, default 其他。", Required: false},
			"fields_json":  {Type: schema.String, Desc: "Optional JSON array of input fields: [{\"name\":\"username\",\"label\":\"账号\",\"type\":\"text\",\"required\":true},{\"name\":\"password\",\"label\":\"密码\",\"type\":\"password\",\"required\":true}]", Required: false},
		},
		Run: func(ctx context.Context, raw string) (string, error) {
			a.r.gate.Lock()
			defer a.r.gate.Unlock()
			if err := a.toolReady(ctx, gen, "request_user_input"); err != nil {
				return toolWaitResult(err)
			}
			var payload map[string]any
			if len(raw) > 64<<10 || json.Unmarshal([]byte(raw), &payload) != nil || payload == nil {
				return `{"error":"请求参数无效"}`, nil
			}
			optionsVal := payload["options_json"]
			if optionsVal == nil {
				optionsVal = payload["options"]
			}
			opts, err := parseOptionsRaw(optionsVal)
			if err != nil {
				b, _ := json.Marshal(map[string]string{"error": err.Error()})
				return string(b), nil
			}
			fieldsVal := payload["fields_json"]
			if fieldsVal == nil {
				fieldsVal = payload["fields"]
			}
			fields, err := parseFieldsRaw(fieldsVal)
			if err != nil {
				b, _ := json.Marshal(map[string]string{"error": err.Error()})
				return string(b), nil
			}
			prompt := store.UserInputPrompt{
				PromptID:    store.ID(),
				Title:       strings.TrimSpace(asString(payload["title"])),
				Description: strings.TrimSpace(asString(payload["description"])),
				MultiSelect: asBool(payload["multi_select"]),
				AllowCustom: asBool(payload["allow_custom"]),
				CustomLabel: strings.TrimSpace(asString(payload["custom_label"])),
				Options:     opts,
				Fields:      fields,
			}
			prompt.Description = a.redactOutput(prompt.Description)
			prompt.CustomLabel = a.redactOutput(prompt.CustomLabel)
			for i, option := range prompt.Options {
				if a.redactOutput(option.ID) != option.ID {
					return `{"error":"选项 ID 含有已提交的敏感值"}`, nil
				}
				prompt.Options[i].Label = a.redactOutput(option.Label)
				prompt.Options[i].Description = a.redactOutput(option.Description)
			}
			for i, field := range prompt.Fields {
				if a.redactOutput(field.Name) != field.Name {
					return `{"error":"字段名称含有已提交的敏感值"}`, nil
				}
				prompt.Fields[i].Label = a.redactOutput(field.Label)
				prompt.Fields[i].Placeholder = a.redactOutput(field.Placeholder)
			}
			if !store.NormalizeAndValidateUserInputPrompt(&prompt) {
				return `{"error":"交互卡片标题、选项或字段格式无效"}`, nil
			}
			if err := a.validateNotice(prompt.Title); err != nil {
				b, _ := json.Marshal(map[string]string{"error": err.Error()})
				return string(b), nil
			}
			a.s.mu.Lock()
			if ctx.Err() != nil || a.r.ctx.Err() != nil || a.r.t.State != "running" {
				a.s.mu.Unlock()
				return "", errFenced
			}
			updated, err := a.s.db.RequestAssistantInput(a.r.t.ID, a.r.t.Version, prompt, store.AssistantCheckpoint{})
			if err != nil {
				a.s.mu.Unlock()
				b, _ := json.Marshal(map[string]string{"error": err.Error()})
				return string(b), nil
			}
			a.r.t = updated
			a.r.checkpointSaved = true
			select {
			case a.r.wake <- struct{}{}:
			default:
			}
			a.s.mu.Unlock()
			b, _ := json.Marshal(map[string]any{
				"waiting_for_user_input": true,
				"prompt_id":              prompt.PromptID,
				"title":                  prompt.Title,
			})
			return string(b), nil
		},
	}
}

func formatSubmissionRuntime(prompt store.UserInputPrompt, sub store.UserInputSubmission, receipt store.UserInputReceipt) (string, map[string]string) {
	if sub.Skipped {
		return fmt.Sprintf("用户已跳过交互请求「%s」。请说明跳过的影响，并询问是否需要其他方式继续。", prompt.Title), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "用户已完成交互卡片「%s」的填写，以下是用户的真实答复；据此继续执行原任务，不要在聊天正文或步骤提示中复述任何密码或密钥：\n", prompt.Title)
	if len(receipt.SelectedLabels) > 0 {
		fmt.Fprintf(&b, "- 已选选项：%s\n", strings.Join(receipt.SelectedLabels, "；"))
	}
	if receipt.CustomText != "" {
		fmt.Fprintf(&b, "- 补充说明：%s\n", receipt.CustomText)
	}
	var credentials map[string]string
	for _, f := range prompt.Fields {
		val := sub.Values[f.Name]
		if f.Type != "password" {
			val = strings.TrimSpace(val)
		}
		if val == "" {
			continue
		}
		if f.Type == "password" {
			if credentials == nil {
				credentials = make(map[string]string)
			}
			ref := "botora-credential-" + store.ID()
			credentials[ref], val = val, ref
		}
		fmt.Fprintf(&b, "- %s（%s）：%s\n", f.Label, f.Name, val)
	}
	if len(credentials) > 0 {
		b.WriteString("密码字段使用本任务内的凭据引用。只在当前任务已授权的目标中，将完整引用原样作为 type_browser_workspace 的 text、host_keyboard 的 type 文本或 MCP 工具的独立字符串参数。不要把引用拼入命令、文件、网址或回复。")
	}
	return b.String(), credentials
}

func (a *assistantRun) rememberInputCredentials(credentials map[string]string) {
	if len(credentials) == 0 {
		return
	}
	if a.inputCredentials == nil {
		a.inputCredentials = make(map[string]string)
	}
	if a.noticeSecrets == nil {
		a.noticeSecrets = make(map[string]struct{})
	}
	for ref, secret := range credentials {
		a.inputCredentials[ref] = secret
		a.noticeSecrets[secret] = struct{}{}
		a.noticeSecrets[ref] = struct{}{}
	}
}

func (a *assistantRun) resolveInputCredential(value string) string {
	if secret, ok := a.inputCredentials[value]; ok {
		return secret
	}
	return value
}

func mapStringValues(value any, transform func(string) string) any {
	switch v := value.(type) {
	case string:
		return transform(v)
	case map[string]any:
		for key, value := range v {
			v[key] = mapStringValues(value, transform)
		}
	case []any:
		for i, value := range v {
			v[i] = mapStringValues(value, transform)
		}
	}
	return value
}

func (s *Service) SubmitTaskInput(taskID string, version int, sub store.UserInputSubmission) (store.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.active[taskID]
	if r == nil {
		updated, prompt, receipt, err := s.db.ResumeAssistantInput(taskID, version, sub)
		if err == nil {
			runtimeText, credentials := formatSubmissionRuntime(prompt, sub, receipt)
			if s.resumedInputs == nil {
				s.resumedInputs = make(map[string]resumedInput)
			}
			s.resumedInputs[taskID] = resumedInput{text: runtimeText, credentials: credentials}
		}
		return updated, err
	}
	updated, prompt, receipt, err := s.db.SubmitUserInput(taskID, version, sub)
	if err != nil {
		return updated, err
	}
	runtimeText, credentials := formatSubmissionRuntime(prompt, sub, receipt)
	if r.pendingHostApproval != nil && r.pendingHostApproval.PromptID == strings.TrimSpace(sub.PromptID) {
		pending := r.pendingHostApproval
		r.pendingHostApproval = nil
		if !sub.Skipped && slices.Contains(sub.SelectedOptions, "approve_category") && pending.Category != "" {
			if r.approvedHostCategories == nil {
				r.approvedHostCategories = make(map[string]bool)
			}
			r.approvedHostCategories[pending.Category] = true
			runtimeText = fmt.Sprintf("用户已批准本任务内放行此类操作（%s，当前触发：%s）。请立即用完全相同的参数重新调用对应工具执行该操作，然后根据真实返回结果答复用户。", pending.Category, pending.Summary)
		} else if !sub.Skipped && slices.Contains(sub.SelectedOptions, "approve") {
			if r.approvedHostKeys == nil {
				r.approvedHostKeys = make(map[string]bool)
			}
			r.approvedHostKeys[pending.Key] = true
			if pending.NonHost {
				runtimeText = fmt.Sprintf("用户已批准执行这一次操作（%s）。请立即用完全相同的参数重新调用对应工具执行该操作，然后根据真实返回结果答复用户。", pending.Summary)
			} else {
				runtimeText = fmt.Sprintf("用户已批准执行这一次高危宿主机操作（%s）。请立即用完全相同的参数重新调用对应工具执行该操作（不要改动命令、路径、内容或工作目录），然后根据真实返回结果答复用户。", pending.Summary)
			}
		} else {
			if pending.NonHost {
				if r.deniedActionKeys == nil {
					r.deniedActionKeys = make(map[string]bool)
				}
				r.deniedActionKeys[pending.Key] = true
				runtimeText = fmt.Sprintf("用户已拒绝执行操作（%s）。严禁再次尝试执行该操作；请告知用户操作已取消。", pending.Summary)
			} else {
				runtimeText = fmt.Sprintf("用户已拒绝执行高危宿主机操作（%s）。严禁再次尝试执行该操作；请告知用户操作已取消，或询问是否改用更安全的方案。", pending.Summary)
			}
		}
	}
	r.t = updated
	r.pendingInputResult = runtimeText
	r.pendingInputCredentials = credentials
	r.gen++
	if r.stepCancel != nil {
		r.stepCancel()
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return updated, nil
}
