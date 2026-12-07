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
	"net/url"
	"os"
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
	"botora/internal/host"
	"botora/internal/httpapi"
	"botora/internal/i18n"
	"botora/internal/launcher"
	"botora/internal/limits"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tailscale"
	"botora/internal/tasks"
	"botora/internal/updater"
	"botora/internal/workspace"
)

type exitCodeError struct {
	code int
}

type deploymentCredentials struct {
	updateGitHubToken string
	turnKeyID         string
	turnAPIToken      string
}

func (e exitCodeError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

func main() {
	i18n.ConfigurePreference(i18n.PreferenceSystem)
	if runDesktopApp() {
		return
	}
	if err := run(context.Background(), nil); err != nil {
		var codeErr exitCodeError
		if errors.As(err, &codeErr) {
			os.Exit(codeErr.code)
		}
		log.Fatal(err)
	}
}

func run(ctx context.Context, onReady func(origin, setupToken string)) error {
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
	if len(args) > 0 && args[0] == "chatgpt-oauth" {
		return runChatGPTOAuthCLI(ctx, args[1:])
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
		return errors.New("用法: botora [serve|doctor|backup|workspace-check|update|chatgpt-oauth] -help，或 botora version；管理员密码在网页设置")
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
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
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
	credentials := deploymentCredentials{
		updateGitHubToken: strings.TrimSpace(os.Getenv("BOTORA_UPDATE_GITHUB_TOKEN")),
		turnKeyID:         os.Getenv("BOTORA_CLOUDFLARE_TURN_KEY_ID"),
		turnAPIToken:      os.Getenv("BOTORA_CLOUDFLARE_TURN_API_TOKEN"),
	}
	// Chromium, Host Control and MCP subprocesses inherit the service environment.
	for _, name := range []string{
		"RAINCPA_API_KEY",
		"BOTORA_MODEL_API_KEY",
		"BOTORA_UPDATE_GITHUB_TOKEN",
		"BOTORA_UPDATE_SIGNING_KEY",
		"BOTORA_CLOUDFLARE_TURN_KEY_ID",
		"BOTORA_CLOUDFLARE_TURN_API_TOKEN",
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
		proxy, closeProxy, err := browser.StartEgressProxy()
		if err != nil {
			return err
		}
		defer closeProxy()
		b := browser.New(ctx, exe, proxy, time.Minute)
		defer b.Close()
		browserVer, err := b.Version()
		if err != nil {
			return fmt.Errorf("浏览器启动诊断: %w", err)
		}
		fmt.Println("浏览器版本:", browserVer)
		return nil
	}

	updater.CleanupStaleHelpers()
	systemdCfg, exitForUpdate, err := serveInstance(ctx, cfg, *file, credentials, *openPanel, *launcherPipe, onReady)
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

func serveInstance(ctx context.Context, cfg config.Config, cfgPath string, credentials deploymentCredentials, openPanel, launcherPipe bool, onReady func(string, string)) (systemdCfg *updater.HelperConfig, exitForUpdate bool, err error) {
	sampler := host.NewResourceSampler()
	memory := sampler.Memory().TotalBytes
	configureRuntimeMemory(memory)
	activeLimits, err := limits.Resolve(cfg.Limits, memory)
	if err != nil {
		return nil, false, err
	}
	// Claim the address before opening the data directory.
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, false, fmt.Errorf("无法监听 %s: %w", cfg.Listen, err)
	}
	defer listener.Close()
	listenAddr := listener.Addr().String()

	unlock, err := platform.LockData(cfg.DataDir)
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	db, err := store.OpenWithLimits(cfg.DataDir, activeLimits)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	uiLocalePref, err := db.UILocale()
	if err != nil {
		slog.Warn("读取界面语言设置失败", "error", err)
	}
	activeLocale := i18n.ConfigurePreference(uiLocalePref)
	if err := db.ReconcileMedia(ctx); err != nil {
		slog.Warn("附件存储清理未完成", "error", err)
	}

	var needsSetup bool
	if _, err = db.Password(); errors.Is(err, sql.ErrNoRows) {
		needsSetup = true
	} else if err != nil {
		return nil, false, fmt.Errorf("读取管理员设置失败: %w", err)
	}
	if err = db.Recover(); err != nil {
		return nil, false, err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	proxy, stopProxy, err := browser.StartEgressProxy()
	if err != nil {
		return nil, false, err
	}
	defer stopProxy()
	exe := ""
	if cfg.BrowserExecutable != "" {
		exe, err = platform.BrowserPath(cfg.BrowserExecutable)
		if err != nil {
			return nil, false, err
		}
	}
	resources := tasks.NewResources(sampler.Sample)
	b := browser.NewWithConfig(ctx, exe, proxy, envDuration(time.Minute, "BOTORA_BROWSER_IDLE"), browser.ManagerConfig{
		HostMemoryBytes: memory,
		AcquireProcess:  resources.AcquireBrowser,
	})
	defer b.Close()
	workspaceProfiles, err := browser.NewDirectWorkspaceProfiles(ctx, cfg.DataDir, exe, proxy, b)
	if err != nil {
		return nil, false, err
	}
	defer workspaceProfiles.Close()

	settings, options, err := httpapi.NewApplicationSettings(db, cfg.DataDir, cfg.PublicOrigin, appsettings.Settings{}, workspaceProfiles)
	if err != nil {
		return nil, false, err
	}
	defer settings.Close()
	tsMgr := tailscale.NewManager(ctx, cfg.DataDir, listenAddr, cfg.PublicOrigin, cfg.Tailscale != nil)
	defer tsMgr.Close()
	settings.SetTailscale(tsMgr)
	startupTS := settings.TailscaleConfig()
	if cfg.Tailscale != nil {
		startupTS = cfg.Tailscale.Clone()
	}
	remoteAccess := settings.RemoteAccessConfig()
	if remoteAccess == nil {
		remoteAccess = cfg.RemoteAccess
	}
	if remoteAccess != nil && remoteAccess.LocalOnly {
		startupTS = tailscale.Config{Mode: tailscale.ModeOff}
	}
	var setupToken string
	if needsSetup {
		remoteEnabled := config.ListenAllInterfaces(cfg.Listen) || strings.HasPrefix(cfg.PublicOrigin, "https://") ||
			len(cfg.AllowedOrigins) > 0 ||
			startupTS.Enabled() || (remoteAccess != nil && !remoteAccess.LocalOnly)
		if !remoteEnabled {
			if u, parseErr := url.Parse(cfg.PublicOrigin); parseErr == nil {
				if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
					remoteEnabled = true
				}
			}
		}
		if remoteEnabled {
			setupToken = store.ID()
		}
	}
	if cfg.DesktopVideoIP != "" {
		settings.SetDesktopVideoIP(net.ParseIP(cfg.DesktopVideoIP))
	} else if err := settings.EnableDesktopTURN(credentials.turnKeyID, credentials.turnAPIToken); err != nil {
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
	settings.StartChatGPTOAuthKeepAlive(ctx)
	execPath, _ := os.Executable()
	if launcherPipe && cfgPath == "" {
		if apply := launcher.AutoStart(execPath); apply != nil {
			if err := settings.SetAutoStart(apply); err != nil {
				slog.Warn("无法应用开机启动设置", "error", err)
			}
		}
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
		// Only the trusted updater inherits the credentials it needs to relaunch Botora.
		updateEnv := append(os.Environ(),
			"BOTORA_UPDATE_GITHUB_TOKEN="+credentials.updateGitHubToken,
			"BOTORA_CLOUDFLARE_TURN_KEY_ID="+credentials.turnKeyID,
			"BOTORA_CLOUDFLARE_TURN_API_TOKEN="+credentials.turnAPIToken,
		)
		if err := updater.LaunchSelfUpdateHelper(hCfg, updateEnv); err != nil {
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
		HealthURL:      "http://" + platform.LocalTCPAddress(listenAddr) + "/api/setup",
		OpenPanel:      openPanel || launcherPipe,
		GitHubToken:    credentials.updateGitHubToken,
	}, settings.UpdatePreferences(), blockerProbe, onApply)
	settings.SetUpdater(updMgr)
	updMgr.StartBackground(envDuration(30*time.Second, "BOTORA_UPDATE_STARTUP_DELAY"), envDuration(6*time.Hour, "BOTORA_UPDATE_CHECK_INTERVAL"))

	var stdoutMu sync.Mutex
	var onLocaleChange func(i18n.Locale)
	if launcherPipe {
		stdoutMu.Lock()
		if err := json.NewEncoder(os.Stdout).Encode(launcher.Ready{Origin: cfg.PublicOrigin, Locale: string(activeLocale)}); err != nil {
			stdoutMu.Unlock()
			return nil, false, fmt.Errorf("无法向启动器报告服务地址: %w", err)
		}
		stdoutMu.Unlock()
		onLocaleChange = func(loc i18n.Locale) {
			stdoutMu.Lock()
			_ = json.NewEncoder(os.Stdout).Encode(launcher.Ready{
				Type:   "locale",
				Locale: string(loc),
			})
			stdoutMu.Unlock()
		}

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

	server := &http.Server{Addr: listenAddr, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, BaseContext: func(_ net.Listener) context.Context { return ctx }}
	defer server.Close()
	httpapi.NewApplication(db, svc, cfg.PublicOrigin, setupToken, settings,
		httpapi.ApplicationOptions{
			LoginClientIPHeader: cfg.LoginClientIPHeader,
			AllowedOrigins:      cfg.AllowedOrigins,
			Tailscale:           tsMgr,
			StartupTailscale:    cfg.Tailscale,
			StartupRemoteAccess: cfg.RemoteAccess,
			Server:              server,
			OnLocaleChange:      onLocaleChange,
		})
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
		log.Printf("首次远程访问初始化码（仅管理员使用）：%s", setupToken)
		origins := make([]string, 0, len(cfg.AllowedOrigins)+1)
		if remoteAccess != nil {
			origins = append(origins, remoteAccess.AllowedOrigins()...)
		}
		origins = append(origins, cfg.PublicOrigin)
		origins = append(origins, cfg.AllowedOrigins...)
		for _, origin := range tailscale.DedupeStrings(origins) {
			log.Printf("首次远程初始化：请使用一次性网页链接设置管理员密码 %s/#setup=%s", origin, setupToken)
		}
		if startupTS.Enabled() {
			log.Printf("若通过 Tailscale 地址首次初始化，请在对应访问地址后追加 /#setup=%s", setupToken)
		}
	}
	if openPanel && isLoopbackHTTPOrigin(cfg.PublicOrigin) {
		// The listener already owns its port. Do not wait for or read console input.
		go func() {
			if err := platform.OpenBrowser(ctx, cfg.PublicOrigin+"/"); err != nil && ctx.Err() == nil {
				log.Printf("无法自动打开本机网页: %v", err)
			}
		}()
	}
	if onReady != nil {
		onReady(cfg.PublicOrigin, setupToken)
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

func isLoopbackHTTPOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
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
