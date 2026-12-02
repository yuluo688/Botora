package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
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
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/buildinfo"
	"botora/internal/config"
	"botora/internal/desktop"
	"botora/internal/fixture"
	"botora/internal/host"
	"botora/internal/httpapi"
	"botora/internal/launcher"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/updater"
	"botora/internal/workspace"
)

type exitCodeError struct {
	code int
}

func (e exitCodeError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

func main() {
	if err := run(); err != nil {
		var codeErr exitCodeError
		if errors.As(err, &codeErr) {
			os.Exit(codeErr.code)
		}
		log.Fatal(err)
	}
}

func run() error {
	action := "serve"
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println("Botora", buildinfo.Version)
		return nil
	}
	if len(args) > 0 && args[0] == "update" {
		return runUpdateCLI(args[1:])
	}
	if len(args) > 0 && args[0] == "update-helper" {
		return runUpdateHelperCLI(args[1:])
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
		return errors.New("用法: botora [serve|doctor|backup|workspace-check|update] -help，或 botora version；管理员密码在网页设置")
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
	key := os.Getenv("RAINCPA_API_KEY")
	xToken := strings.TrimSpace(os.Getenv("BOTORA_X_USER_TOKEN"))
	updGitHubToken := strings.TrimSpace(os.Getenv("BOTORA_UPDATE_GITHUB_TOKEN"))
	// Chromium and its children must not inherit deployment credentials.
	for _, name := range []string{
		"RAINCPA_API_KEY",
		"BOTORA_MODEL_API_KEY", "BOTORA_X_USER_TOKEN", "BOTORA_GITHUB_EVENT_SECRET", "BOTORA_UPDATE_GITHUB_TOKEN",
		"BOTHUB_MODEL_API_KEY", "BOTHUB_X_USER_TOKEN", "BOTHUB_GITHUB_EVENT_SECRET",
	} {
		if err = os.Unsetenv(name); err != nil {
			return err
		}
	}
	if action == "doctor" {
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
		browserVer, err := b.Version()
		if err != nil {
			return fmt.Errorf("浏览器启动诊断: %w", err)
		}
		fmt.Println("浏览器版本:", browserVer)
		if cfg.DesktopImage != "" {
			if _, err := desktop.New(cfg.DesktopImage); err != nil {
				return err
			}
			fmt.Println("隔离编辑器: 已验证本机 rootless Podman 与镜像存在；未运行桌面交互测试")
		}
		return nil
	}

	updater.CleanupStaleHelpers()
	systemdCfg, exitForUpdate, err := serveInstance(cfg, *file, key, xToken, updGitHubToken, *openPanel, *launcherPipe)
	if err != nil {
		return err
	}
	if systemdCfg != nil {
		systemdCfg.Relaunch = false
		if applyErr := updater.ApplyStaged(context.Background(), *systemdCfg); applyErr != nil {
			return applyErr
		}
	}
	if exitForUpdate {
		return exitCodeError{code: updater.UpdateExitCode}
	}
	return nil
}

func serveInstance(cfg config.Config, cfgPath, key, xToken, updGitHubToken string, openPanel, launcherPipe bool) (systemdCfg *updater.HelperConfig, exitForUpdate bool, err error) {
	if os.Geteuid() == 0 {
		return nil, false, errors.New("请使用普通用户运行，Botora 不会关闭 Chromium 沙箱")
	}
	sampler := host.NewResourceSampler()
	memory := sampler.Memory().TotalBytes
	configureRuntimeMemory(memory)
	// Claim the address before touching shared state (including schema migrations).
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, false, fmt.Errorf("无法监听 %s: %w", cfg.Listen, err)
	}
	defer listener.Close()

	unlock, err := platform.LockData(cfg.DataDir)
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()

	var setupToken string
	if _, err = db.Password(); errors.Is(err, sql.ErrNoRows) {
		if strings.HasPrefix(cfg.PublicOrigin, "https://") {
			setupToken = store.ID()
		}
	} else if err != nil {
		return nil, false, fmt.Errorf("读取管理员设置失败: %w", err)
	}
	if err = db.Recover(); err != nil {
		return nil, false, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	proxy, closeFixture, err := fixture.Start()
	if err != nil {
		return nil, false, err
	}
	defer closeFixture()
	exe := ""
	if cfg.BrowserExecutable != "" {
		exe, err = platform.BrowserPath(cfg.BrowserExecutable)
		if err != nil {
			return nil, false, err
		}
	}
	resources := tasks.NewResources(sampler.Sample)
	b := browser.NewWithConfig(ctx, exe, proxy, envDuration(time.Minute, "BOTORA_BROWSER_IDLE"), browser.ManagerConfig{
		AcquireProcess: resources.AcquireBrowser,
	})
	defer b.Close()
	loginProxy, stopLogin, err := fixture.StartGitHubLogin()
	if err != nil {
		return nil, false, err
	}
	defer stopLogin()
	profiles, err := browser.NewProfiles(ctx, cfg.DataDir, exe, loginProxy, b)
	if err != nil {
		return nil, false, err
	}
	defer profiles.Close()
	workspaceProxy, stopWorkspace, err := fixture.StartManualWeb()
	if err != nil {
		return nil, false, err
	}
	defer stopWorkspace()
	workspaceProfiles, err := browser.NewDirectWorkspaceProfiles(ctx, cfg.DataDir, exe, workspaceProxy, b)
	if err != nil {
		return nil, false, err
	}
	defer workspaceProfiles.Close()

	initial := appsettings.Settings{GitHubLogin: cfg.GitHubLogin, Patches: cfg.WorkspacePatches, DesktopImage: cfg.DesktopImage}
	if m := cfg.FixtureModel; m != nil && strings.TrimSpace(key) != "" && m.Protocol == "responses" {
		initial.Diagnostic = &appsettings.Model{Endpoint: m.Endpoint, Name: m.Model, Key: key, Reason: m.IncludeEncryptedReasoning, ContextTokens: m.ContextTokens}
	}
	if xToken != "" {
		initial.XAccount, initial.XToken = cfg.XAccount, xToken
	}
	settings, options, err := httpapi.NewApplicationSettings(db, cfg.DataDir, cfg.PublicOrigin, initial, profiles)
	if err != nil {
		return nil, false, err
	}
	if cfg.DesktopVideoIP != "" {
		settings.SetDesktopVideoIP(net.ParseIP(cfg.DesktopVideoIP))
	} else if err := settings.EnableDesktopTURN(os.Getenv("BOTORA_CLOUDFLARE_TURN_KEY_ID"), os.Getenv("BOTORA_CLOUDFLARE_TURN_API_TOKEN")); err != nil {
		return nil, false, err
	}
	previousLogger, console, consoleFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewMultiHandler(
		slog.NewTextHandler(console, nil),
		slog.NewTextHandler(settings.SystemLog(), nil),
	)))
	// Keep the one-time setup link and other CLI messages on the console.
	log.SetOutput(console)
	log.SetFlags(consoleFlags)
	defer func() {
		slog.SetDefault(previousLogger)
		log.SetOutput(console)
		log.SetFlags(consoleFlags)
	}()
	execPath, _ := os.Executable()
	if launcherPipe && cfgPath == "" {
		if apply := launcher.AutoStart(execPath); apply != nil {
			if err := settings.SetAutoStart(apply); err != nil {
				slog.Warn("无法应用开机启动设置", "error", err)
			}
		}
	}
	settings.EnableWorkspaceProfiles(workspaceProfiles, &options)
	if cfg.BrowserLoginURL != "" {
		if err := settings.EnableBrowserLogin(ctx, exe, cfg.BrowserLoginURL, cfg.BrowserLoginRead, cfg.BrowserLoginText, cfg.BrowserLoginPath, cfg.BrowserLoginJSON, b, &options); err != nil {
			return nil, false, err
		}
		defer options.LoginProfiles.Close()
	}
	options.WorkspaceIdleTTL = envDuration(defaultServeIdleTTL(memory), "BOTORA_WORKSPACE_IDLE")
	options.WorkspaceIdleMax = envInt(0, "BOTORA_WORKSPACE_IDLE_MAX")
	options.Resources = resources
	options.AutoMemoryExtract = true
	options.AutoEvolution = true
	svc := tasks.New(ctx, db, b, options)
	defer svc.Close()

	var (
		applyMu     sync.Mutex
		pendingSysd *updater.HelperConfig
		updateExit  atomic.Bool
		trayPID     = 0
	)
	if launcherPipe {
		trayPID = os.Getppid()
	}
	env := updater.DetectEnvironment(execPath, buildinfo.Version, launcherPipe)
	blockerProbe := func() updater.Blockers {
		active, manualClaim := svc.UpdateActivity()
		counts, _ := db.TaskCounts()
		manual := counts["manual"]
		if manualClaim && manual == 0 {
			manual = 1
		}
		return updater.Blockers{
			ActiveTasks:     active,
			QueuedTasks:     counts["queued"],
			ManualTakeovers: manual,
		}
	}
	onApply := func(hCfg updater.HelperConfig) error {
		ok, err := svc.BeginUpdate(hCfg.Force)
		if err != nil {
			return err
		}
		if !ok {
			return updater.ErrApplyBlocked
		}
		hCfg.ParentPID = os.Getpid()
		hCfg.TrayPID = trayPID
		if env.Kind == updater.KindLinuxWritable && env.ManagedSystemd {
			applyMu.Lock()
			cfgCopy := hCfg
			pendingSysd = &cfgCopy
			applyMu.Unlock()
			updateExit.Store(true)
			go func() {
				time.Sleep(150 * time.Millisecond)
				stop()
			}()
			return nil
		}
		if err := updater.LaunchSelfUpdateHelper(hCfg); err != nil {
			svc.AbortUpdate()
			return err
		}
		if launcherPipe {
			updateExit.Store(true)
		}
		go func() {
			time.Sleep(150 * time.Millisecond)
			stop()
		}()
		return nil
	}
	updMgr := updater.NewManager(ctx, updater.Options{
		CurrentVersion: buildinfo.Version,
		Commit:         buildinfo.Commit,
		SchemaVersion:  store.SchemaVersion(),
		DataDir:        cfg.DataDir,
		ExecPath:       execPath,
		ConfigPath:     cfgPath,
		IsTrayChild:    launcherPipe,
		TrayPID:        trayPID,
		HealthURL:      "http://" + cfg.Listen + "/api/setup",
		OpenPanel:      openPanel || launcherPipe,
		GitHubToken:    updGitHubToken,
	}, settings.UpdatePreferences(), blockerProbe, onApply)
	settings.SetUpdater(updMgr)
	updMgr.StartBackground(envDuration(30*time.Second, "BOTORA_UPDATE_STARTUP_DELAY"), envDuration(6*time.Hour, "BOTORA_UPDATE_CHECK_INTERVAL"))

	var stdoutMu sync.Mutex
	if launcherPipe {
		stdoutMu.Lock()
		if err := json.NewEncoder(os.Stdout).Encode(launcher.Ready{Origin: cfg.PublicOrigin}); err != nil {
			stdoutMu.Unlock()
			return nil, false, fmt.Errorf("无法向启动器报告服务地址: %w", err)
		}
		stdoutMu.Unlock()

		updateEvents, unsub := updMgr.Subscribe()
		defer unsub()
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case st := <-updateEvents:
					ver := ""
					if st.Latest != nil {
						ver = st.Latest.Version
					} else if st.StagedVersion != "" {
						ver = st.StagedVersion
					}
					msg := launcher.Ready{
						Type:    "update_status",
						State:   string(st.State),
						Version: ver,
						Ready:   st.ReadyToInstall,
					}
					stdoutMu.Lock()
					_ = json.NewEncoder(os.Stdout).Encode(msg)
					stdoutMu.Unlock()
				}
			}
		}()

		go func() {
			scanner := bufio.NewScanner(os.Stdin)
			for scanner.Scan() {
				var cmd launcher.Command
				if json.Unmarshal(scanner.Bytes(), &cmd) != nil {
					continue
				}
				switch cmd.Action {
				case "check_update":
					go func() { _, _ = updMgr.CheckNow(ctx) }()
				case "apply_update":
					go func() { _, _ = updMgr.Apply(updater.ApplyRequest{WaitIdle: true}) }()
				}
			}
			stop()
		}()
	}

	handler := httpapi.NewApplication(db, svc, cfg.PublicOrigin, setupToken, settings,
		httpapi.ApplicationOptions{LoginClientIPHeader: cfg.LoginClientIPHeader})
	server := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, BaseContext: func(_ net.Listener) context.Context { return ctx }}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	slog.Info("Botora 服务已启动", "version", buildinfo.Version, "origin", cfg.PublicOrigin)
	defer slog.Info("Botora 服务已停止")
	if setupToken != "" {
		log.Printf("首次 HTTPS 初始化：仅管理员打开此一次性网页链接（不要分享） %s/#setup=%s", cfg.PublicOrigin, setupToken)
	} else if openPanel && strings.HasPrefix(cfg.PublicOrigin, "http://") {
		// The listener already owns its port. Do not wait for or read console input.
		panelURL := cfg.PublicOrigin + "/"
		switch runtime.GOOS {
		case "windows":
			go func() { _ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", panelURL).Run() }()
		case "darwin":
			go func() {
				if err := exec.CommandContext(ctx, "/usr/bin/open", panelURL).Run(); err != nil && ctx.Err() == nil {
					log.Printf("无法自动打开本机网页: %v", err)
				}
			}()
		}
	}
	if err = server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		slog.Error("Botora 服务异常退出", "error", err)
		return nil, false, err
	}
	<-stopped
	applyMu.Lock()
	sysd := pendingSysd
	applyMu.Unlock()
	return sysd, updateExit.Load(), nil
}

// configureRuntimeMemory caps Go's soft heap target on memory-constrained hosts
// when GOMEMLIMIT is unset, leaving headroom for concurrent Chromium processes.
func configureRuntimeMemory(total uint64) {
	if _, ok := os.LookupEnv("GOMEMLIMIT"); ok {
		return
	}
	if total == 0 {
		return
	}
	const minLimit = 128 << 20
	const maxLimit = 4 << 30
	limit := int64(min(uint64(maxLimit), max(uint64(minLimit), total/4)))
	debug.SetMemoryLimit(limit)
}

func defaultServeIdleTTL(total uint64) time.Duration {
	if total > 0 && total <= 4<<30 {
		return 3 * time.Minute
	}
	return 10 * time.Minute
}

func envDuration(fallback time.Duration, key string) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(key)))
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func envInt(fallback int, key string) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return fallback
	}
	return n
}
