package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"botora/internal/i18n"
	"botora/internal/launcher"
	"botora/internal/platform"
	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

const trayEventName = `Local\Botora.Tray.OpenPanel`

type startup struct {
	origin string
	locale string
	err    error
}

type backend struct {
	inputMu sync.Mutex
	input   io.WriteCloser
	ready   <-chan startup
	updates <-chan launcher.Ready
	exited  <-chan error
	stderr  *logTail
}

func (b *backend) sendCommand(action string) {
	b.inputMu.Lock()
	defer b.inputMu.Unlock()
	if b.input == nil {
		return
	}
	payload, err := json.Marshal(launcher.Command{Action: action})
	if err != nil {
		return
	}
	_, _ = b.input.Write(append(payload, '\n'))
}

type logTail struct {
	data []byte
}

func (l *logTail) Write(p []byte) (int, error) {
	const limit = 4096
	size := len(p)
	if size >= limit {
		l.data = append(l.data[:0], p[size-limit:]...)
		return size, nil
	}
	if overflow := len(l.data) + size - limit; overflow > 0 {
		copy(l.data, l.data[overflow:])
		l.data = l.data[:len(l.data)-overflow]
	}
	l.data = append(l.data, p...)
	return size, nil
}

func main() {
	if err := run(); err != nil {
		showError(err.Error())
		os.Exit(1)
	}
}

func run() error {
	i18n.ConfigurePreference(i18n.PreferenceSystem)
	loc := i18n.DefaultLocale()
	flags := flag.NewFlagSet("botora-tray", flag.ContinueOnError)
	config := flags.String("config", "", "JSON 配置路径")
	openOnStart := flags.Bool("open", false, "启动后打开本机网页")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf(i18n.Localize(loc, "无法读取启动参数")+": %w", err)
	}
	if flags.NArg() != 0 {
		return errors.New(i18n.Localize(loc, "Botora 托盘启动器不接受位置参数"))
	}
	if *config != "" {
		absolute, err := filepath.Abs(*config)
		if err != nil {
			return err
		}
		*config = absolute
	}

	event, err := windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(trayEventName))
	if event != 0 {
		defer windows.CloseHandle(event)
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if *openOnStart {
			if err := windows.SetEvent(event); err != nil {
				return fmt.Errorf(i18n.Localize(loc, "无法打开正在运行的 Botora")+": %w", err)
			}
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf(i18n.Localize(loc, "无法初始化 Botora 托盘")+": %w", err)
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}
	directory := filepath.Dir(executable)
	ctx, cancel := context.WithCancel(context.Background())
	openRequests := make(chan struct{}, 1)
	requestOpen := func() {
		select {
		case openRequests <- struct{}{}:
		default:
		}
	}
	watcherExited := make(chan struct{})
	go func() {
		defer close(watcherExited)
		for {
			state, err := windows.WaitForSingleObject(event, windows.INFINITE)
			if err != nil || state != windows.WAIT_OBJECT_0 || ctx.Err() != nil {
				return
			}
			requestOpen()
		}
	}()
	defer func() {
		cancel()
		_ = windows.SetEvent(event)
		<-watcherExited
	}()

	result := make(chan error, 1)
	systray.SetOnTapped(requestOpen)
	systray.Run(func() {
		if err := systray.SetIconFromFilePath(filepath.Join(directory, "botora.ico")); err != nil {
			result <- fmt.Errorf(i18n.Localize(loc, "无法加载 Botora 托盘图标")+": %w", err)
			systray.Quit()
			return
		}
		systray.SetTooltip(i18n.Localize(loc, "Botora 正在启动"))
		openItem := systray.AddMenuItem(i18n.Localize(loc, "打开 Botora"), i18n.Localize(loc, "在默认浏览器中打开 Botora"))
		openItem.Disable()
		updateItem := systray.AddMenuItem(i18n.Localize(loc, "检查更新…"), i18n.Localize(loc, "检查 Botora 新版本"))
		updateItem.Disable()
		exitItem := systray.AddMenuItem(i18n.Localize(loc, "退出 Botora"), i18n.Localize(loc, "停止本地服务"))
		go func() {
			server, err := startBackend(directory, *config)
			if err == nil {
				err = overseeBackend(ctx, server, openRequests, openItem, updateItem, exitItem, *openOnStart)
			}
			result <- err
			systray.Quit()
		}()
	}, cancel)
	cancel()
	select {
	case err := <-result:
		return err
	case <-time.After(15 * time.Second):
		return errors.New(i18n.Localize(i18n.DefaultLocale(), "Botora 托盘已关闭，后台服务正在退出"))
	}
}

func startBackend(directory, config string) (*backend, error) {
	args := []string{"serve", "-" + launcher.PipeFlag}
	if config != "" {
		args = append(args, "-config", config)
	}
	cmd := exec.Command(filepath.Join(directory, "botora.exe"), args...)
	cmd.Dir = directory
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	stderr := &logTail{}
	cmd.Stderr = stderr

	stdout, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	cmd.Stdout = writer
	input, err := cmd.StdinPipe()
	if err != nil {
		stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdout.Close()
		input.Close()
		return nil, fmt.Errorf(i18n.Localize(i18n.DefaultLocale(), "无法启动 Botora 服务")+": %w", err)
	}

	started := make(chan startup, 1)
	updates := make(chan launcher.Ready, 8)
	go func() {
		defer stdout.Close()
		defer close(updates)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 64<<10)
		first := true
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var msg launcher.Ready
			err := json.Unmarshal([]byte(line), &msg)
			if first {
				first = false
				started <- startup{origin: msg.Origin, locale: msg.Locale, err: err}
				continue
			}
			if err == nil && (msg.Type == "update_status" || msg.Type == "locale") {
				select {
				case updates <- msg:
				default:
				}
			}
		}
		if first {
			err := scanner.Err()
			if err == nil {
				err = io.EOF
			}
			started <- startup{err: err}
		}
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return &backend{input: input, ready: started, updates: updates, exited: exited, stderr: stderr}, nil
}

func overseeBackend(ctx context.Context, server *backend, requests <-chan struct{}, openItem, updateItem, exitItem *systray.MenuItem, openWhenReady bool) error {
	defer func() {
		server.inputMu.Lock()
		if server.input != nil {
			_ = server.input.Close()
		}
		server.inputMu.Unlock()
	}()
	var origin string
	var startupErr error
	loc := i18n.DefaultLocale()
	stopping := false
	readyToInstall := false
	var lastUpdate launcher.Ready
	shutdown := ctx.Done()
	ready := server.ready
	updates := server.updates
	applyUpdateUI := func(st launcher.Ready) {
		switch st.State {
		case "checking":
			updateItem.SetTitle(i18n.Localize(loc, "正在检查更新…"))
			updateItem.Disable()
		case "downloading":
			updateItem.SetTitle(i18n.Localize(loc, "正在下载更新…"))
			updateItem.Disable()
		case "applying":
			updateItem.SetTitle(i18n.Localize(loc, "正在更新并重启…"))
			updateItem.Disable()
		case "ready":
			if st.Version != "" {
				updateItem.SetTitle(i18n.Localize(loc, "安装更新 v"+st.Version+" 并重启"))
				systray.SetTooltip(i18n.Localize(loc, "Botora 正在运行（新版本 v"+st.Version+" 已就绪）"))
			} else {
				updateItem.SetTitle(i18n.Localize(loc, "安装更新并重启"))
			}
			updateItem.Enable()
		case "available":
			if st.Version != "" {
				updateItem.SetTitle(i18n.Localize(loc, "发现新版本 v"+st.Version+"…"))
			} else {
				updateItem.SetTitle(i18n.Localize(loc, "发现新版本…"))
			}
			updateItem.Enable()
		default:
			updateItem.SetTitle(i18n.Localize(loc, "检查更新…"))
			updateItem.Enable()
			if origin != "" {
				systray.SetTooltip(i18n.Localize(loc, "Botora 正在运行"))
			}
		}
	}
	applyLocale := func(raw string) {
		if parsed, ok := i18n.ParseLocale(raw); ok {
			loc = parsed
			i18n.SetDefaultLocale(parsed)
		}
		if stopping {
			exitItem.SetTitle(i18n.Localize(loc, "正在退出 Botora"))
			systray.SetTooltip(i18n.Localize(loc, "Botora 正在退出"))
			return
		}
		openItem.SetTitle(i18n.Localize(loc, "打开 Botora"))
		openItem.SetTooltip(i18n.Localize(loc, "在默认浏览器中打开 Botora"))
		updateItem.SetTooltip(i18n.Localize(loc, "检查 Botora 新版本"))
		exitItem.SetTitle(i18n.Localize(loc, "退出 Botora"))
		exitItem.SetTooltip(i18n.Localize(loc, "停止本地服务"))
		if origin == "" {
			systray.SetTooltip(i18n.Localize(loc, "Botora 正在启动"))
			return
		}
		applyUpdateUI(lastUpdate)
	}
	stop := func() {
		stopping = true
		shutdown = nil
		openItem.Disable()
		updateItem.Disable()
		exitItem.Disable()
		exitItem.SetTitle(i18n.Localize(loc, "正在退出 Botora"))
		systray.SetTooltip(i18n.Localize(loc, "Botora 正在退出"))
		server.inputMu.Lock()
		if server.input != nil {
			_ = server.input.Close()
		}
		server.inputMu.Unlock()
	}
	open := func() {
		if stopping {
			return
		}
		if origin == "" {
			openWhenReady = true
			return
		}
		if err := platform.OpenBrowser(ctx, origin+"/"); err != nil {
			showError(i18n.Localize(loc, "无法打开浏览器。请访问 ") + origin)
		}
	}
	for {
		select {
		case update := <-ready:
			ready = nil
			if stopping {
				continue
			}
			if update.locale != "" {
				applyLocale(update.locale)
			}
			if update.err != nil || !validOrigin(update.origin) {
				startupErr = errors.New(i18n.Localize(loc, "Botora 服务未能就绪"))
				stop()
				continue
			}
			origin = update.origin
			systray.SetTooltip(i18n.Localize(loc, "Botora 正在运行"))
			openItem.Enable()
			updateItem.Enable()
			if openWhenReady {
				open()
			}
		case st, ok := <-updates:
			if !ok {
				updates = nil
				continue
			}
			if stopping {
				continue
			}
			if st.Type == "locale" {
				applyLocale(st.Locale)
				continue
			}
			lastUpdate = st
			readyToInstall = st.Ready && st.Version != ""
			applyUpdateUI(st)
		case <-requests:
			open()
		case <-openItem.ClickedCh:
			open()
		case <-updateItem.ClickedCh:
			if stopping {
				continue
			}
			if readyToInstall {
				server.sendCommand("apply_update")
			} else {
				server.sendCommand("check_update")
				if origin != "" {
					open()
				}
			}
		case <-exitItem.ClickedCh:
			if !stopping {
				stop()
			}
		case <-shutdown:
			stop()
		case err := <-server.exited:
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == launcher.UpdateExitCode {
				return nil
			}
			if stopping && startupErr == nil {
				return nil
			}
			if message := strings.TrimSpace(strings.ToValidUTF8(string(server.stderr.data), "")); message != "" {
				return fmt.Errorf("%s\n\n%s", i18n.Localize(loc, "Botora 服务已停止"), message)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", i18n.Localize(loc, "Botora 服务已停止"), err)
			}
			if startupErr != nil {
				return startupErr
			}
			return errors.New(i18n.Localize(loc, "Botora 服务已停止"))
		}
	}
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if addr, err := netip.ParseAddr(host); err == nil {
		unmapped := addr.Unmap()
		return unmapped.IsLoopback() ||
			netip.MustParsePrefix("100.64.0.0/10").Contains(unmapped) ||
			netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(unmapped)
	}
	return strings.HasSuffix(host, ".ts.net") && len(host) > len(".ts.net")
}

func showError(message string) {
	body := windows.StringToUTF16Ptr(strings.ReplaceAll(message, "\x00", ""))
	windows.MessageBox(0, body, windows.StringToUTF16Ptr("Botora"), windows.MB_OK|windows.MB_ICONERROR)
}
