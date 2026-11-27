package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/config"
	"botora/internal/desktop"
	"botora/internal/fixture"
	"botora/internal/httpapi"
	"botora/internal/launcher"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/workspace"
)

const version = "1.0.0-dev"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	action := "serve"
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println("Botora", version)
		return nil
	}
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	file := fs.String("config", "", "JSON 配置路径")
	openPanel := fs.Bool("open", false, "启动后打开本机网页")
	launcherPipe := fs.Bool(launcher.PipeFlag, false, "通过启动器管道报告状态并控制退出")
	backupTo := fs.String("to", "", "backup 的新目标目录")
	checkBot := fs.String("bot", "", "workspace-check 的 Bot 编号（例如 b1）")
	checkModule := fs.String("module", "", "本 Bot 工作区内的 WebAssembly 检查模块")
	checkInput := fs.String("input", "", "本 Bot 工作区内明确授权的文件")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	checkFlags := *checkBot != "" || *checkModule != "" || *checkInput != ""
	if fs.NArg() != 0 || (action != "serve" && action != "doctor" && action != "backup" && action != "workspace-check") || (action == "backup") != (*backupTo != "") || (action == "workspace-check") != checkFlags || (*openPanel && action != "serve") {
		return errors.New("用法: botora [serve|doctor|backup|workspace-check] -help，或 botora version；管理员密码在网页设置")
	}
	if *launcherPipe && (action != "serve" || *openPanel) {
		return errors.New("启动器管道只能用于独立启动服务")
	}
	cfg, err := config.Load(*file)
	if err != nil {
		return err
	}
	if action == "backup" {
		if err = platform.Backup(cfg.DataDir, *backupTo); err != nil {
			return err
		}
		fmt.Println("已备份到", *backupTo)
		return nil
	}
	if action == "workspace-check" {
		if os.Geteuid() == 0 {
			return errors.New("请用拥有此工作区的普通用户运行检查")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		result, err := workspace.CheckFile(ctx, cfg.DataDir, *checkBot, *checkModule, *checkInput)
		if err != nil {
			return err
		}
		if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
			return err
		}
		if result.Status != 0 {
			return errors.New("工作区检查未通过")
		}
		return nil
	}
	var listener net.Listener
	// Legacy configuration is a compatibility fallback until the first Web save.
	key := os.Getenv("RAINCPA_API_KEY")
	productionKey := getenvAny("BOTORA_MODEL_API_KEY", "BOTHUB_MODEL_API_KEY")
	xToken := getenvAny("BOTORA_X_USER_TOKEN", "BOTHUB_X_USER_TOKEN")
	githubSecret := getenvAny("BOTORA_GITHUB_EVENT_SECRET", "BOTHUB_GITHUB_EVENT_SECRET")
	// Chromium and its children must not inherit the model key.
	for _, name := range []string{
		"RAINCPA_API_KEY",
		"BOTORA_MODEL_API_KEY", "BOTORA_X_USER_TOKEN", "BOTORA_GITHUB_EVENT_SECRET",
		"BOTHUB_MODEL_API_KEY", "BOTHUB_X_USER_TOKEN", "BOTHUB_GITHUB_EVENT_SECRET",
	} {
		if err = os.Unsetenv(name); err != nil {
			return err
		}
	}
	if action == "serve" {
		if os.Geteuid() == 0 {
			return errors.New("请使用普通用户运行，Botora 不会关闭 Chromium 沙箱")
		}
		configureRuntimeMemory()
		// Claim the address before touching shared state (including schema migrations).
		listener, err = net.Listen("tcp", cfg.Listen)
		if err != nil {
			return fmt.Errorf("无法监听 %s: %w", cfg.Listen, err)
		}
		defer listener.Close()
	}
	unlock, err := platform.LockData(cfg.DataDir)
	if err != nil {
		return err
	}
	defer unlock()
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	if action == "doctor" {
		exe, err := platform.BrowserPath(cfg.BrowserExecutable)
		identity := "未知"
		if u, e := user.Current(); e == nil {
			identity = u.Username
		}
		fmt.Printf("OS/架构: %s/%s\n身份: %s\n数据目录: %s\nSQLite: 已成功打开并初始化\n宿主机工具: 已启用（系统状态、宿主机文件读写、宿主机命令执行，高危操作需确认）\n工作区检查: 仅本机手动运行无 WASI 的 WebAssembly\n", runtime.GOOS, runtime.GOARCH, identity, cfg.DataDir)
		if err != nil {
			return err
		}
		fmt.Println("浏览器:", exe)
		proxy, closeFixture, err := fixture.Start()
		if err != nil {
			return err
		}
		defer closeFixture()
		b := browser.New(context.Background(), exe, proxy, time.Minute)
		defer b.Close()
		version, err := b.Version()
		if err != nil {
			return fmt.Errorf("浏览器启动诊断: %w", err)
		}
		fmt.Println("浏览器版本:", version)
		if cfg.DesktopImage != "" {
			if _, err := desktop.New(cfg.DesktopImage); err != nil {
				return err
			}
			fmt.Println("隔离编辑器: 已验证本机 rootless Podman 与镜像存在；未运行桌面交互测试")
		}
		return nil
	}
	var setupToken string
	if _, err = db.Password(); errors.Is(err, sql.ErrNoRows) {
		if strings.HasPrefix(cfg.PublicOrigin, "https://") {
			setupToken = store.ID()
		}
	} else if err != nil {
		return fmt.Errorf("读取管理员设置失败: %w", err)
	}
	if err = db.Recover(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *launcherPipe {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}
	proxy, closeFixture, err := fixture.Start()
	if err != nil {
		return err
	}
	defer closeFixture()
	exe := ""
	if cfg.BrowserExecutable != "" {
		exe, err = platform.BrowserPath(cfg.BrowserExecutable)
		if err != nil {
			return err
		}
	}
	b := browser.New(ctx, exe, proxy, envDuration(time.Minute, "BOTORA_BROWSER_IDLE", "BOTHUB_BROWSER_IDLE"))
	defer b.Close()
	loginProxy, stopLogin, err := fixture.StartGitHubLogin()
	if err != nil {
		return err
	}
	defer stopLogin()
	profiles, err := browser.NewProfiles(ctx, cfg.DataDir, exe, loginProxy, b)
	if err != nil {
		return err
	}
	defer profiles.Close()
	workspaceProxy, stopWorkspace, err := fixture.StartManualWeb()
	if err != nil {
		return err
	}
	defer stopWorkspace()
	workspaceProfiles, err := browser.NewDirectWorkspaceProfiles(ctx, cfg.DataDir, exe, workspaceProxy, b)
	if err != nil {
		return err
	}
	defer workspaceProfiles.Close()
	legacyModel := func(m *provider.Config, key string) *appsettings.Model {
		if m == nil || strings.TrimSpace(key) == "" || m.Protocol != "responses" {
			return nil
		}
		return &appsettings.Model{Endpoint: m.Endpoint, Name: m.Model, Key: key, Reason: m.IncludeEncryptedReasoning, ContextTokens: m.ContextTokens}
	}
	initial := appsettings.Settings{Model: legacyModel(cfg.ProductionModel, productionKey), Diagnostic: legacyModel(cfg.FixtureModel, key), Browse: cfg.PublicBrowsing, PreviewProxy: cfg.PreviewProxy, GitHubLogin: cfg.GitHubLogin, Patches: cfg.WorkspacePatches}
	if xToken != "" {
		initial.XAccount, initial.XToken = cfg.XAccount, xToken
	}
	initial.DesktopImage = cfg.DesktopImage
	if initial.Model != nil {
		if githubSecret != "" {
			initial.GitHubRepo, initial.GitHubBot, initial.GitHubSecret = cfg.GitHubRepository, cfg.GitHubBot, githubSecret
		}
	}
	settings, options, err := httpapi.NewApplicationSettings(db, cfg.DataDir, cfg.PublicOrigin, initial, profiles)
	if err != nil {
		return err
	}
	settings.EnableWorkspaceProfiles(workspaceProfiles, &options)
	if cfg.BrowserLoginURL != "" {
		if err := settings.EnableBrowserLogin(ctx, exe, cfg.BrowserLoginURL, cfg.BrowserLoginRead, cfg.BrowserLoginText, cfg.BrowserLoginPath, cfg.BrowserLoginJSON, b, &options); err != nil {
			return err
		}
		defer options.LoginProfiles.Close()
	}
	options.WorkspaceIdleTTL = envDuration(defaultServeIdleTTL(), "BOTORA_WORKSPACE_IDLE", "BOTHUB_WORKSPACE_IDLE")
	options.WorkspaceIdleMax = envInt(1, "BOTORA_WORKSPACE_IDLE_MAX", "BOTHUB_WORKSPACE_IDLE_MAX")
	svc := tasks.New(ctx, db, b, options)
	defer svc.Close()
	server := &http.Server{Addr: cfg.Listen, Handler: httpapi.NewApplication(db, svc, cfg.PublicOrigin, setupToken, settings), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, BaseContext: func(_ net.Listener) context.Context { return ctx }}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	if *launcherPipe {
		if err := json.NewEncoder(os.Stdout).Encode(launcher.Ready{Origin: cfg.PublicOrigin}); err != nil {
			return fmt.Errorf("无法向启动器报告服务地址: %w", err)
		}
	}
	log.Printf("Botora %s · 开发预览: %s", version, cfg.PublicOrigin)
	if setupToken != "" {
		log.Printf("首次 HTTPS 初始化：仅管理员打开此一次性网页链接（不要分享） %s/#setup=%s", cfg.PublicOrigin, setupToken)
	} else if *openPanel && strings.HasPrefix(cfg.PublicOrigin, "http://") && runtime.GOOS == "windows" {
		// The listener already owns its port. Do not wait for or read console input.
		go func() { _ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", cfg.PublicOrigin+"/").Run() }()
	}
	if err = server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

// configureRuntimeMemory caps Go's soft heap target on memory-constrained hosts
// when GOMEMLIMIT is unset, leaving headroom for concurrent Chromium processes.
func configureRuntimeMemory() {
	if _, ok := os.LookupEnv("GOMEMLIMIT"); ok {
		return
	}
	total := platform.SystemMemoryBytes()
	if total == 0 {
		return
	}
	const minLimit = 128 << 20
	const maxLimit = 4 << 30
	limit := int64(min(uint64(maxLimit), max(uint64(minLimit), total/4)))
	debug.SetMemoryLimit(limit)
}

func defaultServeIdleTTL() time.Duration {
	if total := platform.SystemMemoryBytes(); total > 0 && total <= 4<<30 {
		return 3 * time.Minute
	}
	return 10 * time.Minute
}

func getenvAny(keys ...string) string {
	for _, key := range keys {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			return raw
		}
	}
	return ""
}

func envDuration(fallback time.Duration, keys ...string) time.Duration {
	raw := getenvAny(keys...)
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func envInt(fallback int, keys ...string) int {
	raw := getenvAny(keys...)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}
