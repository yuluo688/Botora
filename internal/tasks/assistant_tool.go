package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"botora/internal/browser"
	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
)

var errTaskWaiting = errors.New("任务正在等待用户。可继续读取和核对，修改操作请等待用户回应")

type toolTaintKind uint8

const (
	toolTaintNone toolTaintKind = iota
	toolTaintLocal
	toolTaintExternal
)

type toolVerificationRole uint8

const (
	verifyRoleNone toolVerificationRole = iota
	verifyRoleInput
	verifyRoleBlocked
)

type toolActionScope uint8

const (
	trackNone toolActionScope = iota
	trackHost
	trackBrowser
	trackAdmin
)

type toolPolicy struct {
	allowWhileWaiting    bool
	needsObservedPage    bool
	checkpointsWorkspace bool
	unlockGateDuringWait bool
	verificationRole     toolVerificationRole
	skipCallQuota        bool
	taint                toolTaintKind
	classifyTaint        func(rawArgs string) (untrusted, external bool)
	trackScope           toolActionScope
	mayChangeState       func(action string) bool
}

var toolPolicies = map[string]toolPolicy{
	// Conversation history & progress
	"read_older_conversation": {allowWhileWaiting: true, taint: toolTaintLocal},
	"search_conversation":     {allowWhileWaiting: true, taint: toolTaintLocal},
	"report_task_progress":    {skipCallQuota: true},
	"request_user_input":      {skipCallQuota: true},
	"report_blocked":          {},

	// Extension & schedule management
	scheduleToolName:     {trackScope: trackAdmin},
	listScheduleToolName: {allowWhileWaiting: true},
	installMCPTool:       {trackScope: trackAdmin},
	installSkillTool:     {trackScope: trackAdmin},
	"skill":              {taint: toolTaintLocal},

	// Vault
	"list_vault_entries": {allowWhileWaiting: true},
	"read_vault_entry":   {allowWhileWaiting: true, taint: toolTaintLocal},
	"write_vault_entry":  {trackScope: trackAdmin},
	"save_vault_login":   {trackScope: trackAdmin},

	// Host control
	"get_host_status":       {allowWhileWaiting: true, taint: toolTaintLocal},
	"host_list":             {allowWhileWaiting: true, taint: toolTaintLocal},
	"host_glob":             {allowWhileWaiting: true, taint: toolTaintLocal},
	"host_grep":             {allowWhileWaiting: true, taint: toolTaintLocal},
	"host_read":             {allowWhileWaiting: true, taint: toolTaintLocal},
	"host_write":            {trackScope: trackHost},
	"host_edit":             {trackScope: trackHost},
	"host_exec":             {taint: toolTaintLocal, trackScope: trackHost},
	"host_screen":           {classifyTaint: classifyScreenTaint},
	"host_mouse":            {trackScope: trackHost, mayChangeState: func(a string) bool { return a != "position" }},
	"host_keyboard":         {trackScope: trackHost},
	"host_windows":          {taint: toolTaintLocal, trackScope: trackHost, mayChangeState: func(a string) bool { return a != "" && a != "list" }},
	"host_launch":           {trackScope: trackHost},
	"host_clipboard":        {classifyTaint: classifyClipboardTaint, trackScope: trackHost, mayChangeState: func(a string) bool { return a != "get" }},
	"host_file_manage":      {trackScope: trackHost, mayChangeState: func(a string) bool { return a != "stat" }},
	"host_attach_file":      {},
	"host_process":          {taint: toolTaintLocal, trackScope: trackHost, mayChangeState: func(a string) bool { return a != "" && a != "list" }},
	"host_background":       {taint: toolTaintLocal, trackScope: trackHost, mayChangeState: func(a string) bool { return a == "start" || a == "stop" }},
	"request_host_takeover": {},

	// Workspace files & reply attachments
	"attach_text_file":      {},
	"list_workspace_files":  {allowWhileWaiting: true, taint: toolTaintLocal},
	"attach_workspace_file": {},
	"read_workspace_text":   {allowWhileWaiting: true, taint: toolTaintLocal},

	// Multi-bot collaboration & group chat
	"list_collaborator_bots": {allowWhileWaiting: true},
	"ask_other_bot":          {unlockGateDuringWait: true, taint: toolTaintExternal},
	"delegate_to_bot":        {},
	"get_delegated_task":     {allowWhileWaiting: true, unlockGateDuringWait: true, taint: toolTaintExternal},
	createBotToolName:        {trackScope: trackAdmin},
	updateBotToolName:        {trackScope: trackAdmin},
	deleteBotToolName:        {trackScope: trackAdmin},
	createGroupToolName:      {trackScope: trackAdmin},
	deleteGroupToolName:      {trackScope: trackAdmin},
	"end_group_discussion":   {},

	// Persistent workspace browser
	"search_public_web":              {needsObservedPage: true, checkpointsWorkspace: true, taint: toolTaintExternal},
	"open_browser_workspace":         {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleBlocked, taint: toolTaintExternal},
	"inspect_browser_workspace":      {allowWhileWaiting: true, checkpointsWorkspace: true, taint: toolTaintExternal},
	savedLoginTool:                   {needsObservedPage: true, checkpointsWorkspace: true, trackScope: trackBrowser},
	"list_browser_tabs":              {allowWhileWaiting: true, checkpointsWorkspace: true, taint: toolTaintExternal},
	"select_browser_tab":             {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleBlocked, taint: toolTaintExternal},
	"close_browser_tab":              {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleBlocked, taint: toolTaintExternal},
	"see_browser_workspace":          {allowWhileWaiting: true, needsObservedPage: true, checkpointsWorkspace: true, taint: toolTaintExternal},
	"try_browser_verification":       {needsObservedPage: true, taint: toolTaintExternal},
	"click_browser_workspace":        {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleInput, taint: toolTaintExternal, trackScope: trackBrowser},
	"pointer_browser_workspace":      {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleInput, taint: toolTaintExternal, trackScope: trackBrowser, mayChangeState: func(a string) bool { return a != "move" }},
	"evaluate_browser_workspace":     {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleBlocked, taint: toolTaintExternal, trackScope: trackBrowser},
	"list_browser_downloads":         {taint: toolTaintLocal},
	"attach_browser_download":        {},
	"type_browser_workspace":         {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleInput, trackScope: trackBrowser},
	"key_browser_workspace":          {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleInput, trackScope: trackBrowser},
	"scroll_browser_workspace":       {needsObservedPage: true, checkpointsWorkspace: true, taint: toolTaintExternal},
	"navigate_browser_history":       {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleBlocked, taint: toolTaintExternal},
	"handle_browser_dialog":          {needsObservedPage: true, checkpointsWorkspace: true, verificationRole: verifyRoleBlocked, taint: toolTaintExternal, trackScope: trackBrowser},
	"request_browser_takeover":       {needsObservedPage: true},
	"request_browser_login":          {needsObservedPage: true},
	"capture_browser_workspace":      {needsObservedPage: true, checkpointsWorkspace: true},
	"capture_full_browser_workspace": {needsObservedPage: true, checkpointsWorkspace: true},
	"start_browser_recording":        {needsObservedPage: true, checkpointsWorkspace: true},
	"stop_browser_recording":         {checkpointsWorkspace: true},
}

func policyForTool(name string) toolPolicy {
	if strings.HasPrefix(name, "mcp__") {
		return toolPolicy{taint: toolTaintExternal}
	}
	return toolPolicies[name]
}

func parseToolAction(rawArgs string) string {
	var selector struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &selector)
	return strings.ToLower(strings.TrimSpace(selector.Action))
}

func classifyClipboardTaint(rawArgs string) (bool, bool) {
	if parseToolAction(rawArgs) == "get" {
		return true, true
	}
	return false, false
}

func classifyScreenTaint(rawArgs string) (bool, bool) {
	switch parseToolAction(rawArgs) {
	case "", "info":
		return true, false
	case "see":
		return true, true
	default:
		return false, false
	}
}

func (a *assistantRun) toolReady(ctx context.Context, gen uint64, name string) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.r.gen != gen || ctx.Err() != nil {
		return errFenced
	}
	if a.r.t.State == "running" {
		return nil
	}
	if a.r.t.State != "waiting_user" || a.r.t.PendingInput == nil {
		return errFenced
	}
	// While an input or approval is pending, read-only work can continue
	// without granting the pending action or using a manually controlled page.
	if policyForTool(name).allowWhileWaiting {
		return nil
	}
	return errTaskWaiting
}

func toolWaitResult(err error) (string, error) {
	if !errors.Is(err, errTaskWaiting) {
		return "", err
	}
	data, marshalErr := json.Marshal(map[string]string{"error": err.Error()})
	return string(data), marshalErr
}

type toolInputError struct {
	message string
}

func (e *toolInputError) Error() string { return e.message }

type gatedTool struct {
	info *schema.ToolInfo
	run  func(context.Context, string) (string, error)
}

func (t *gatedTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *gatedTool) InvokableRun(ctx context.Context, raw string, _ ...tool.Option) (string, error) {
	return t.run(ctx, raw)
}

// invokeGated executes decode and call under the run gate while enforcing the
// declarative policy (generation fencing, verification lock, call quota,
// workspace checkpoints, error redaction, and untrusted output tagging).
func (a *assistantRun) invokeGated(ctx context.Context, gen uint64, name, raw string, decode func() error, call func() (any, error)) (string, error) {
	policy := policyForTool(name)
	a.r.gate.Lock()
	if err := a.toolReady(ctx, gen, name); err != nil {
		a.r.gate.Unlock()
		return toolWaitResult(err)
	}
	if policy.needsObservedPage && a.workspaceNeedsInspection {
		a.r.gate.Unlock()
		return `{"error":"人工交还或任务恢复后，请先调用 inspect_browser_workspace 观察当前页面；不要重新打开或修改页面。"}`, nil
	}
	if msg := a.verification.blockedAction(name); msg != "" {
		a.r.gate.Unlock()
		b, _ := json.Marshal(map[string]string{"error": msg})
		return string(b), nil
	}
	if !policy.skipCallQuota {
		a.calls++
	}
	if err := decode(); err != nil {
		a.r.gate.Unlock()
		var invalid *toolInputError
		if errors.As(err, &invalid) {
			b, mErr := json.Marshal(map[string]string{"error": invalid.message})
			return string(b), mErr
		}
		return "", err
	}

	var result any
	var err error
	if policy.unlockGateDuringWait {
		a.r.gate.Unlock()
		result, err = call()
		a.r.gate.Lock()
		defer a.r.gate.Unlock()
	} else {
		defer a.r.gate.Unlock()
		result, err = call()
	}
	if a.workspaceSession != nil && policy.checkpointsWorkspace && ctx.Err() == nil {
		_ = a.s.checkpointWorkspace(ctx, a.r.t.BotID, a.workspaceSession)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if policy.unlockGateDuringWait && err == nil {
		if readyErr := a.toolReady(ctx, gen, name); readyErr != nil {
			return toolWaitResult(readyErr)
		}
	}
	if err != nil {
		var inputErr *toolInputError
		if errors.As(err, &inputErr) {
			b, mErr := json.Marshal(map[string]string{"error": inputErr.message})
			return string(b), mErr
		}
		if errors.Is(err, errFenced) {
			return "", errFenced
		}
		a.reportToolFailure(name, raw, err)
		failure := map[string]any{"error": err.Error()}
		var navigation *browser.WorkspaceNavigationError
		if errors.As(err, &navigation) {
			failure["code"], failure["http_status"] = navigation.Code, navigation.HTTPStatus
		}
		result = failure
	} else {
		a.recordToolTaint(name, raw, result)
		result = wrapUntrustedToolResult(name, raw, result)
	}
	b, mErr := json.Marshal(result)
	return string(b), mErr
}

func newGatedTool[In any](a *assistantRun, gen uint64, name, description string, fn func(context.Context, In) (any, error)) tool.BaseTool {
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
	maxArgBytes := int(a.s.Limits().GatedToolArgMaxBytes(name))
	return &gatedTool{
		info: info,
		run: func(ctx context.Context, raw string) (string, error) {
			raw = normalizeToolJSONInput(raw, maxArgBytes)
			var input In
			return a.invokeGated(ctx, gen, name, raw, func() error {
				if len(raw) > maxArgBytes {
					return &toolInputError{"工具参数格式无效或过大"}
				}
				var rawMap map[string]json.RawMessage
				if json.Unmarshal([]byte(raw), &rawMap) != nil || rawMap == nil {
					return &toolInputError{"工具参数格式无效或过大"}
				}
				for _, key := range required {
					if _, ok := rawMap[key]; !ok {
						return &toolInputError{"缺少必需的工具参数"}
					}
				}
				dec := json.NewDecoder(strings.NewReader(raw))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&input); err != nil {
					return &toolInputError{"包含未定义的参数字段或类型无效"}
				}
				return nil
			}, func() (any, error) {
				return fn(ctx, input)
			})
		},
	}
}

func newGatedParamsInfo(name, description string, params map[string]*schema.ParameterInfo) *schema.ToolInfo {
	info := &schema.ToolInfo{Name: name, Desc: description}
	if len(params) != 0 {
		info.ParamsOneOf = schema.NewParamsOneOfByParams(params)
	}
	return info
}

func normalizeToolJSONInput(raw string, maxBytes int) string {
	if len(raw) > maxBytes {
		return raw
	}
	if trimmed := strings.TrimSpace(raw); trimmed == "" {
		return "{}"
	} else {
		return trimmed
	}
}

func buildStringMapParams(fields map[string]string, optional ...string) map[string]*schema.ParameterInfo {
	params := make(map[string]*schema.ParameterInfo, len(fields))
	for k, desc := range fields {
		params[k] = &schema.ParameterInfo{Type: schema.String, Desc: desc, Required: true}
	}
	for _, key := range optional {
		if p := params[key]; p != nil {
			p.Required = false
		}
	}
	return params
}

// decodeStringMapArgs validates a flat JSON object whose values are strings or JSON numbers.
func decodeStringMapArgs(raw string, maxBytes int, params map[string]*schema.ParameterInfo) (map[string]string, error) {
	if len(raw) > maxBytes {
		return nil, &toolInputError{"工具次数或参数超出限制"}
	}
	var decoded map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&decoded); err != nil || decoded == nil || dec.More() {
		return nil, &toolInputError{"工具次数或参数超出限制"}
	}
	args := make(map[string]string, len(decoded))
	for key, val := range decoded {
		param, known := params[key]
		if !known {
			return nil, &toolInputError{"包含未定义的工具参数"}
		}
		if val == nil {
			if param.Required {
				return nil, &toolInputError{"缺少工具参数"}
			}
			continue
		}
		switch v := val.(type) {
		case string:
			args[key] = v
		case json.Number:
			args[key] = v.String()
		default:
			return nil, &toolInputError{"工具参数类型无效"}
		}
	}
	for key, param := range params {
		if _, ok := args[key]; param.Required && !ok {
			return nil, &toolInputError{"缺少工具参数"}
		}
	}
	return args, nil
}

func newGatedMapTool(a *assistantRun, gen uint64, name, description string, fields map[string]string, fn func(context.Context, map[string]string) (any, error), optional ...string) tool.BaseTool {
	params := buildStringMapParams(fields, optional...)
	maxArgBytes := int(a.s.Limits().GatedToolArgMaxBytes(name))
	return &gatedTool{
		info: newGatedParamsInfo(name, description, params),
		run: func(ctx context.Context, raw string) (string, error) {
			raw = normalizeToolJSONInput(raw, maxArgBytes)
			var args map[string]string
			return a.invokeGated(ctx, gen, name, raw, func() error {
				var err error
				args, err = decodeStringMapArgs(raw, maxArgBytes, params)
				return err
			}, func() (any, error) {
				return fn(ctx, args)
			})
		},
	}
}
