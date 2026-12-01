package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"botora/internal/mcp"
	"botora/internal/skill"
	"botora/internal/store"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

const (
	installMCPTool   = "install_mcp"
	installSkillTool = "install_skill"
)

type installMCPInput struct {
	ID        string            `json:"id" jsonschema:"required" jsonschema_description:"要注册的服务 ID，1–64 位字母、数字、点、下划线或连字符"`
	Name      string            `json:"name,omitempty" jsonschema_description:"服务名称，留空沿用 ID"`
	Transport string            `json:"transport,omitempty" jsonschema_description:"streamable_http、sse 或 stdio。留空时按 url 或 command 推断"`
	URL       string            `json:"url,omitempty" jsonschema_description:"HTTP/SSE 的完整 MCP 端点地址"`
	Command   string            `json:"command,omitempty" jsonschema_description:"Stdio 启动程序，如 npx 或 uvx。单独填写程序名或路径"`
	Args      []string          `json:"args,omitempty" jsonschema_description:"Stdio 启动参数，按实际顺序逐项填写"`
	Env       map[string]string `json:"env,omitempty" jsonschema_description:"Stdio 专用环境变量。仅使用用户已明确提供给该服务的值"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema_description:"HTTP/SSE 请求头。仅使用用户已明确提供给该端点的值"`
}

type installSkillInput struct {
	ID       string `json:"id,omitempty" jsonschema_description:"Skill ID，默认取 SKILL.md 的 name。1–64 位字母、数字、点、下划线或连字符"`
	Markdown string `json:"markdown,omitempty" jsonschema_description:"完整的 SKILL.md，含 name 和 description 的 YAML frontmatter 以及正文"`
	URL      string `json:"url,omitempty" jsonschema_description:"公开的 HTTPS SKILL.md 原文或 GitHub 文件链接"`
	Path     string `json:"path,omitempty" jsonschema_description:"当前 Bot 工作区里的 SKILL.md 相对路径，支持本轮上传的文件"`
}

func (a *assistantRun) appendInstallTools(gen uint64, tools []tool.BaseTool) []tool.BaseTool {
	if a.r.opt.MCPCatalog != nil {
		tools = append(tools, newGatedTool(a, gen, installMCPTool,
			"按当前用户要求安装 MCP 到你自己的 Bot。传入官方启动配置或服务端点。确认后连接并检查工具列表，通过后保存并立即加载。已有服务请用 Bot 配置绑定。",
			a.installMCP))
	}
	if a.r.opt.Skills != nil {
		tools = append(tools, newGatedTool(a, gen, installSkillTool,
			"按当前用户要求为你自己的 Bot 创建或导入 Skill。markdown、url、path 三选一。先展示安装确认，成功后马上可以用 skill 工具加载。已有的其他内容不会被覆盖。",
			a.installSkill))
	}
	return tools
}

func (a *assistantRun) installMCP(ctx context.Context, in installMCPInput) (any, error) {
	cfg, err := in.serverConfig()
	if err != nil {
		return nil, err
	}
	catalog := a.r.opt.MCPCatalog
	task := a.extensionTask()
	bot, err := a.s.db.Bot(task.BotID)
	if err != nil || bot.Archived {
		return nil, errors.New("无法读取当前 Bot 的配置")
	}
	hostControl := bot.HostControl
	if a.hostControl == store.HostControlOff {
		hostControl = a.hostControl
	}
	if err := allowMCPTransport(cfg.Transport, hostControl); err != nil {
		return nil, err
	}
	servers := catalog.MCPServers()
	for _, old := range servers {
		if old.ID != cfg.ID {
			continue
		}
		if slices.Contains(bot.MCPServers, cfg.ID) && mcp.NormalizeAndValidate(&old) == nil && reflect.DeepEqual(old, cfg) {
			return a.mcpInstallResult(task.BotID, cfg), nil
		}
		return nil, errors.New("MCP 服务 ID 已存在，请使用已注册的服务或换一个 ID")
	}
	if len(servers) >= 64 || len(bot.MCPServers) >= 64 && !slices.Contains(bot.MCPServers, cfg.ID) {
		return nil, errors.New("MCP 服务已达 64 个，请先移除一个再安装")
	}
	description, err := mcpInstallDescription(cfg, bot)
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(cfg)
	key := "install_mcp:" + approvalFingerprint(string(data))
	summary := "安装 MCP「" + cfg.Name + "」"
	if !a.consumeHostApproval(key, "") {
		return a.confirmExtensionInstall(ctx, key, description, summary)
	}
	a.event("tool_step", "正在验证 MCP · "+cfg.Name)
	conn, err := mcp.ConnectForInstall(ctx, cfg)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("MCP 连接验证超时，请检查服务启动或网络连接")
		}
		if cfg.Transport == mcp.TransportStdio {
			return nil, errors.New("无法启动 MCP 或完成握手，请检查启动命令、参数和本机运行环境")
		}
		return nil, errors.New("无法完成 MCP 握手或获取工具列表，请检查端点、传输方式及请求头")
	}
	if err := catalog.InstallMCP(ctx, task, cfg); err != nil {
		conn.Close()
		return nil, err
	}
	a.mcpConns = append(a.mcpConns, mcpSession{config: cfg, conn: conn})
	a.extensionsChanged.Store(true)
	a.event("tool_step", fmt.Sprintf("已安装 MCP · %s（%d 个工具）", cfg.Name, len(conn.Tools)))
	return a.mcpInstallResult(task.BotID, cfg), nil
}

func (a *assistantRun) mcpInstallResult(botID string, cfg mcp.ServerConfig) map[string]any {
	result := map[string]any{"installed": true, "id": cfg.ID, "name": cfg.Name, "bot_id": botID, "connected": false}
	for _, session := range a.mcpConns {
		if session.config.ID == cfg.ID && session.conn != nil {
			result["connected"] = true
			result["tool_count"] = len(session.conn.Tools)
			break
		}
	}
	return result
}

func (in installMCPInput) serverConfig() (mcp.ServerConfig, error) {
	cfg := mcp.ServerConfig{
		ID: strings.TrimSpace(in.ID), Name: strings.TrimSpace(in.Name), Enabled: true,
		Transport: strings.TrimSpace(in.Transport), URL: strings.TrimSpace(in.URL),
		Command: strings.TrimSpace(in.Command), Args: in.Args, Env: in.Env, Headers: in.Headers,
	}
	if !skill.ValidID(cfg.ID) {
		return cfg, errors.New("MCP 服务 ID 仅允许字母、数字、点、下划线和连字符，长度 1–64")
	}
	if cfg.Name == "" {
		cfg.Name = cfg.ID
	}
	if cfg.Transport == "" && cfg.Command != "" {
		cfg.Transport = mcp.TransportStdio
	}
	if cfg.Transport == "" || cfg.Transport == "http" {
		cfg.Transport = mcp.TransportStreamableHTTP
	}
	if cfg.Transport == mcp.TransportStdio {
		if cfg.URL != "" || len(cfg.Headers) > 0 {
			return cfg, errors.New("Stdio 配置请使用启动命令、参数和环境变量")
		}
	} else if cfg.Command != "" || len(cfg.Args) > 0 || len(cfg.Env) > 0 {
		return cfg, errors.New("HTTP/SSE 配置请使用端点地址及请求头")
	}
	if len(cfg.Env) == 0 {
		cfg.Env = nil
	}
	if len(cfg.Headers) == 0 {
		cfg.Headers = nil
	}
	err := mcp.NormalizeAndValidate(&cfg)
	return cfg, err
}

func mcpInstallDescription(cfg mcp.ServerConfig, bot store.Bot) (string, error) {
	description := fmt.Sprintf("当前 Bot：%s（%s）\n服务 ID：%s\n传输方式：%s", clipHostNotice(bot.Name, 40), bot.ID, cfg.ID, cfg.Transport)
	invisible := func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }
	if cfg.Transport == mcp.TransportStdio {
		if strings.ContainsFunc(cfg.Command, invisible) || slices.ContainsFunc(cfg.Args, func(arg string) bool { return strings.ContainsFunc(arg, invisible) }) {
			return "", errors.New("MCP 启动命令或参数包含不可见字符")
		}
		argv, _ := json.Marshal(append([]string{cfg.Command}, cfg.Args...))
		description += "\n将在宿主机启动程序来验证和加载此服务。\n命令及参数：" + string(argv)
		if len(cfg.Env) > 0 {
			description += fmt.Sprintf("\n随进程传入 %d 项环境变量。", len(cfg.Env))
		}
	} else {
		endpoint, _ := url.Parse(cfg.URL)
		if endpoint.Fragment != "" || strings.ContainsFunc(cfg.URL, invisible) {
			return "", errors.New("MCP 服务地址包含片段或不可见字符")
		}
		if endpoint.RawQuery != "" {
			endpoint.RawQuery = ""
			endpoint.ForceQuery = false
			description += "\n端点包含查询参数。"
		}
		description += "\n将连接：" + endpoint.String()
		if len(cfg.Headers) > 0 {
			description += fmt.Sprintf("\n随请求传入 %d 项自定义请求头。", len(cfg.Headers))
		}
	}
	if utf8.RuneCountInString(description) > 580 {
		return "", errors.New("MCP 启动配置过长，无法在确认卡片中完整展示。请在应用设置中直接配置")
	}
	return description, nil
}

func (a *assistantRun) installSkill(ctx context.Context, in installSkillInput) (any, error) {
	st := a.skillStore()
	if st == nil {
		return nil, errors.New("当前 Skill 存储不可用")
	}
	task := a.extensionTask()
	markdown, source, err := a.skillMarkdown(ctx, task.BotID, in)
	if err != nil {
		return nil, err
	}
	item, err := skill.FromMarkdown(in.ID, markdown)
	if err != nil {
		return nil, err
	}
	bot, err := a.s.db.Bot(task.BotID)
	if err != nil || bot.Archived {
		return nil, errors.New("无法读取当前 Bot 的配置")
	}
	bound := slices.Contains(bot.Skills, item.ID)
	if old, err := st.GetItem(item.ID); err == nil {
		if !old.SameDefinition(item) {
			return nil, skill.ErrSkillExists
		}
		if bound && slices.Contains(a.botSkillIDs, item.ID) {
			return skillInstallResult(bot.ID, item), nil
		}
	}
	if len(bot.Skills) >= 64 && !bound {
		return nil, errors.New("此 Bot 的 Skill 已达 64 个，请先移除一个再安装")
	}
	payload, _ := json.Marshal(item)
	key := "install_skill:" + approvalFingerprint(source+"\x00"+string(payload))
	summary := "安装 Skill「" + item.Name + "」"
	if !a.consumeHostApproval(key, "") {
		desc := fmt.Sprintf("当前 Bot：%s（%s）\n技能 ID：%s\n来源：%s\n简介：%s\n正文预览（共 %d 字符）：\n",
			clipHostNotice(bot.Name, 40), bot.ID, item.ID, clipHostNotice(source, 165), clipHostNotice(item.Description, 95), utf8.RuneCountInString(item.Content))
		desc += clipHostDescription(item.Content, 580-utf8.RuneCountInString(desc))
		return a.confirmExtensionInstall(ctx, key, desc, summary)
	}
	err = st.InstallItem(item, func(created bool) error { return a.s.db.BindTaskBotSkill(ctx, task, item.ID, created) })
	if err != nil {
		if errors.Is(err, skill.ErrSkillExists) || errors.Is(err, store.ErrExtensionIDInUse) {
			return nil, err
		}
		return nil, errors.New("无法保存 Skill 及当前 Bot 的绑定")
	}
	if !slices.Contains(a.botSkillIDs, item.ID) {
		a.botSkillIDs = append(a.botSkillIDs, item.ID)
	}
	a.extensionsChanged.Store(true)
	a.event("tool_step", "已安装 Skill · "+item.Name)
	return skillInstallResult(bot.ID, item), nil
}

func skillInstallResult(botID string, item skill.Item) map[string]any {
	return map[string]any{"installed": true, "id": item.ID, "name": item.Name, "bot_id": botID}
}

func (a *assistantRun) skillMarkdown(ctx context.Context, botID string, in installSkillInput) (string, string, error) {
	path, address := strings.TrimSpace(in.Path), strings.TrimSpace(in.URL)
	switch {
	case path != "" && address == "" && in.Markdown == "":
		data, err := a.s.db.DownloadWorkspaceFile(botID, path)
		if err != nil {
			return "", "", errors.New("无法读取当前 Bot 工作区里的 Skill 文件")
		}
		return string(data), "工作区/" + path, nil
	case address != "" && path == "" && in.Markdown == "":
		source, err := skill.MarkdownURL(address)
		if err != nil {
			return "", "", err
		}
		markdown, err := skill.DownloadMarkdown(ctx, source)
		return markdown, source, err
	case strings.TrimSpace(in.Markdown) != "" && address == "" && path == "":
		return in.Markdown, "对话中提供的文本", nil
	default:
		return "", "", errors.New("请从 markdown、url 或 path 中只选择一个 Skill 来源")
	}
}

func (a *assistantRun) extensionTask() store.Task {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	return a.r.t
}

func (a *assistantRun) confirmExtensionInstall(ctx context.Context, key, description, summary string) (any, error) {
	a.s.mu.Lock()
	checkpoint := a.r.resumedApproval
	denied := a.r.deniedActionKeys[key] || checkpoint != nil && checkpoint.Decision != "approve" && checkpoint.ApprovalHash == approvalFingerprint(key)
	a.s.mu.Unlock()
	if denied {
		return nil, errors.New("用户已取消此次安装")
	}
	return a.requestActionConfirmation(ctx, key, "确认"+summary, description, summary)
}

var errExtensionsChanged = errors.New("Bot 扩展已更新")

type refreshExtensions struct {
	adk.BaseChatModelAgentMiddleware
	run *assistantRun
}

func (h *refreshExtensions) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if h.run.extensionsChanged.Load() {
		return ctx, state, errExtensionsChanged
	}
	return ctx, state, nil
}
