package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	einomcp "github.com/cloudwego/eino-ext/components/tool/mcp"
	"github.com/cloudwego/eino/components/tool"
	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
)

const (
	TransportStdio          = "stdio"
	TransportSSE            = "sse"
	TransportStreamableHTTP = "streamable_http"

	connectTimeout = 15 * time.Second
)

var validNameChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// ServerConfig describes one configured MCP server.
type ServerConfig struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Enabled          bool              `json:"enabled"`
	Transport        string            `json:"transport"`
	Command          string            `json:"command,omitempty"`
	Args             []string          `json:"args,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	URL              string            `json:"url,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
	SkipConfirmation bool              `json:"skip_confirmation,omitempty"`
}

// ToolSummary describes an MCP tool discovered during connection testing or binding.
type ToolSummary struct {
	Name        string `json:"name"`
	SafeName    string `json:"safe_name"`
	Description string `json:"description,omitempty"`
}

// ConnectedServer holds an initialized MCP client and its discovered Eino tools.
type ConnectedServer struct {
	Config ServerConfig
	client *mcpclient.Client
	Tools  []tool.BaseTool
}

// Close closes the underlying MCP transport and releases subprocesses or HTTP streams.
func (c *ConnectedServer) Close() {
	if c != nil && c.client != nil {
		_ = c.client.Close()
		c.client = nil
	}
}

// NormalizeAndValidate validates and normalizes an MCP server configuration.
func NormalizeAndValidate(cfg *ServerConfig) error {
	if cfg == nil {
		return errors.New("MCP 服务配置为空")
	}
	cfg.ID = strings.TrimSpace(cfg.ID)
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.Transport = strings.TrimSpace(cfg.Transport)
	cfg.Command = strings.TrimSpace(cfg.Command)
	cfg.URL = strings.TrimSpace(cfg.URL)

	if cfg.ID == "" || utf8.RuneCountInString(cfg.ID) > 80 || strings.ContainsFunc(cfg.ID, unicode.IsControl) {
		return errors.New("MCP 服务 ID 无效")
	}
	if cfg.Name == "" || utf8.RuneCountInString(cfg.Name) > 80 || strings.ContainsFunc(cfg.Name, unicode.IsControl) {
		return errors.New("MCP 服务名称不能为空且不超过 80 个字符")
	}

	switch cfg.Transport {
	case TransportStdio:
		if cfg.Command == "" || len(cfg.Command) > 512 || strings.ContainsAny(cfg.Command, "\r\n\x00") {
			return errors.New("Stdio 模式必须填写有效启动命令")
		}
		if len(cfg.Args) > 64 {
			return errors.New("Stdio 启动参数过多（最多 64 项）")
		}
		args := make([]string, 0, len(cfg.Args))
		for _, arg := range cfg.Args {
			if len(arg) > 1024 || strings.ContainsRune(arg, 0) {
				return errors.New("Stdio 启动参数包含非法字符或过长")
			}
			args = append(args, arg)
		}
		cfg.Args = args
		if len(cfg.Env) > 0 {
			cleanEnv, err := sanitizeKeyValues(cfg.Env, "=\r\n\x00", false, "环境变量最多配置 32 项", "MCP 环境变量键或值格式无效")
			if err != nil {
				return err
			}
			cfg.Env = cleanEnv
		}
		cfg.URL = ""
		cfg.Headers = nil
	case TransportSSE, TransportStreamableHTTP:
		u, err := url.Parse(cfg.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(cfg.URL, "\r\n\x00") {
			return errors.New("请输入有效的 MCP HTTP/SSE 服务地址，不要包含用户名或控制字符")
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("MCP 服务地址仅支持 http:// 或 https://")
		}
		if len(cfg.Headers) > 0 {
			cleanHeaders, err := sanitizeKeyValues(cfg.Headers, ":\r\n\x00", true, "请求头最多配置 32 项", "MCP 请求头名称或值无效")
			if err != nil {
				return err
			}
			cfg.Headers = cleanHeaders
		}
		cfg.Command = ""
		cfg.Args = nil
		cfg.Env = nil
	default:
		return errors.New("MCP 传输方式仅支持 stdio、streamable_http 或 sse")
	}
	return nil
}

func sanitizeKeyValues(in map[string]string, badKeyChars string, rejectHeaderNewline bool, limitErr, entryErr string) (map[string]string, error) {
	if len(in) > 32 {
		return nil, errors.New(limitErr)
	}
	clean := make(map[string]string, len(in))
	for k, v := range in {
		key := strings.TrimSpace(k)
		badVal := strings.ContainsRune(v, 0)
		if rejectHeaderNewline {
			badVal = badVal || strings.ContainsAny(v, "\r\n")
		}
		if key == "" || len(key) > 128 || strings.ContainsAny(key, badKeyChars) || badVal || len(v) > 8192 {
			return nil, errors.New(entryErr)
		}
		clean[key] = v
	}
	return clean, nil
}

// Connect establishes and initializes an MCP client session and loads its Eino tools.
func Connect(ctx context.Context, cfg ServerConfig) (*ConnectedServer, error) {
	if err := NormalizeAndValidate(&cfg); err != nil {
		return nil, err
	}
	connCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	var cli *mcpclient.Client
	var err error
	switch cfg.Transport {
	case TransportStdio:
		envList := buildSubprocessEnv(cfg.Env)
		cli, err = mcpclient.NewStdioMCPClientWithOptions(
			cfg.Command,
			envList,
			cfg.Args,
			transport.WithCommandFunc(func(cmdCtx context.Context, command string, env []string, args []string) (*exec.Cmd, error) {
				// Spawn MCP command with background lifecycle so closing the parent
				// task ctx cleanly triggers client.Close() instead of mid-flight SIGKILL.
				_ = cmdCtx
				cmd := exec.Command(command, args...)
				cmd.Env = env
				configureSubprocess(cmd)
				return cmd, nil
			}),
		)
		if err != nil {
			return nil, fmt.Errorf("启动 MCP Stdio 进程失败: %w", err)
		}
	case TransportSSE:
		var opts []transport.ClientOption
		opts = append(opts, transport.WithHTTPClient(newMCPHTTPClient()))
		if len(cfg.Headers) > 0 {
			opts = append(opts, transport.WithHeaders(cfg.Headers))
		}
		cli, err = mcpclient.NewSSEMCPClient(cfg.URL, opts...)
		if err != nil {
			return nil, fmt.Errorf("创建 MCP SSE 客户端失败: %w", err)
		}
		if err := cli.Start(connCtx); err != nil {
			_ = cli.Close()
			return nil, fmt.Errorf("连接 MCP SSE 服务失败: %w", err)
		}
	case TransportStreamableHTTP:
		opts := []transport.StreamableHTTPCOption{
			transport.WithHTTPBasicClient(newMCPHTTPClient()),
			transport.WithHTTPTimeout(30 * time.Second),
		}
		if len(cfg.Headers) > 0 {
			opts = append(opts, transport.WithHTTPHeaders(cfg.Headers))
		}
		cli, err = mcpclient.NewStreamableHttpClient(cfg.URL, opts...)
		if err != nil {
			return nil, fmt.Errorf("创建 MCP Streamable HTTP 客户端失败: %w", err)
		}
		if err := cli.Start(connCtx); err != nil {
			_ = cli.Close()
			return nil, fmt.Errorf("连接 MCP Streamable HTTP 服务失败: %w", err)
		}
	}

	initReq := mcpproto.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcpproto.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcpproto.Implementation{
		Name:    "BotHub",
		Version: "1.0.0",
	}
	if _, err := cli.Initialize(connCtx, initReq); err != nil {
		_ = cli.Close()
		return nil, fmt.Errorf("MCP 握手初始化失败: %w", err)
	}

	tools, err := einomcp.GetTools(connCtx, &einomcp.Config{
		Cli:                   cli,
		CustomHeaders:         cfg.Headers,
		ToolCallResultHandler: clipMCPToolResult,
	})
	if err != nil {
		_ = cli.Close()
		return nil, fmt.Errorf("获取 MCP 工具列表失败: %w", err)
	}

	return &ConnectedServer{
		Config: cfg,
		client: cli,
		Tools:  tools,
	}, nil
}

const maxMCPResultTextBytes = 48 << 10

func clipMCPToolResult(_ context.Context, _ string, res *mcpproto.CallToolResult) (*mcpproto.CallToolResult, error) {
	if res == nil {
		return nil, nil
	}
	for i, item := range res.Content {
		tc, ok := item.(mcpproto.TextContent)
		if !ok || len(tc.Text) <= maxMCPResultTextBytes {
			continue
		}
		n := maxMCPResultTextBytes
		for n > 0 && !utf8.RuneStart(tc.Text[n]) {
			n--
		}
		tc.Text = tc.Text[:n] + "\n[MCP 输出已截断]"
		res.Content[i] = tc
	}
	return res, nil
}

// TestServer connects temporarily to an MCP server, inspects its exposed tools, and closes it.
func TestServer(ctx context.Context, cfg ServerConfig) ([]ToolSummary, int64, error) {
	start := time.Now()
	conn, err := Connect(ctx, cfg)
	if err != nil {
		return nil, time.Since(start).Milliseconds(), err
	}
	defer conn.Close()

	usedNames := map[string]bool{}
	out := make([]ToolSummary, 0, len(conn.Tools))
	for _, t := range conn.Tools {
		info, err := t.Info(ctx)
		if err != nil || info == nil {
			continue
		}
		safe := UniqueSafeToolName(cfg.ID, info.Name, usedNames)
		out = append(out, ToolSummary{
			Name:        info.Name,
			SafeName:    safe,
			Description: strings.TrimSpace(info.Desc),
		})
	}
	return out, time.Since(start).Milliseconds(), nil
}

// UniqueSafeToolName returns an OpenAI/Anthropic/Gemini-safe unique function name (<= 64 chars).
func UniqueSafeToolName(serverID, toolName string, used map[string]bool) string {
	sSlug := sanitizeIdentifier(serverID, "srv", 16)
	tSlug := sanitizeIdentifier(toolName, "tool", 36)
	candidate := "mcp__" + sSlug + "__" + tSlug
	if len(candidate) > 64 {
		candidate = candidate[:64]
	}
	if used == nil || !used[candidate] {
		if used != nil {
			used[candidate] = true
		}
		return candidate
	}
	sum := sha256.Sum256([]byte(serverID + "\x00" + toolName))
	suffix := "_" + hex.EncodeToString(sum[:])[:6]
	prefixLen := 64 - len(suffix)
	if len(candidate) > prefixLen {
		candidate = candidate[:prefixLen]
	}
	unique := candidate + suffix
	used[unique] = true
	return unique
}

func sanitizeIdentifier(s, fallback string, maxLen int) string {
	clean := strings.Trim(validNameChars.ReplaceAllString(strings.TrimSpace(s), "_"), "_-")
	if clean == "" {
		clean = fallback
	}
	if len(clean) > maxLen {
		clean = clean[:maxLen]
	}
	return clean
}

func buildSubprocessEnv(overrides map[string]string) []string {
	envMap := make(map[string]string, 32)
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(k)
		if strings.HasPrefix(upper, "BOTHUB_") || strings.HasPrefix(upper, "RAINCPA_") {
			continue
		}
		envMap[k] = v
	}
	for k, v := range overrides {
		if v != "" {
			envMap[k] = v
		}
	}
	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+envMap[k])
	}
	return out
}

func newMCPHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
