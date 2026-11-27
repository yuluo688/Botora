package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"botora/internal/launcher"
	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

const trayEventName = `Local\Botora.Tray.OpenPanel`

type startup struct {
	origin string
	err    error
}

type backend struct {
	input  io.WriteCloser
	ready  <-chan startup
	exited <-chan error
	stderr *logTail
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
	flags := flag.NewFlagSet("botora-tray", flag.ContinueOnError)
	config := flags.String("config", "", "JSON 配置路径")
	openOnStart := flags.Bool("open", false, "启动后打开本机网页")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("无法读取启动参数: %w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("Botora 托盘启动器不接受位置参数")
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
				return fmt.Errorf("无法打开正在运行的 Botora: %w", err)
			}
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("无法初始化 Botora 托盘: %w", err)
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
			result <- fmt.Errorf("无法加载 Botora 托盘图标: %w", err)
			systray.Quit()
			return
		}
		systray.SetTooltip("Botora 正在启动")
		openItem := systray.AddMenuItem("打开 Botora", "在默认浏览器中打开 Botora")
		openItem.Disable()
		exitItem := systray.AddMenuItem("退出 Botora", "停止本地服务")
		go func() {
			server, err := startBackend(directory, *config)
			if err == nil {
				err = overseeBackend(ctx, server, openRequests, openItem, exitItem, *openOnStart)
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
		return errors.New("Botora 托盘已关闭，后台服务正在退出")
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
		return nil, fmt.Errorf("无法启动 Botora 服务: %w", err)
	}

	started := make(chan startup, 1)
	go func() {
		defer stdout.Close()
		var ready launcher.Ready
		err := json.NewDecoder(io.LimitReader(stdout, 4096)).Decode(&ready)
		started <- startup{origin: ready.Origin, err: err}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return &backend{input: input, ready: started, exited: exited, stderr: stderr}, nil
}

func overseeBackend(ctx context.Context, server *backend, requests <-chan struct{}, openItem, exitItem *systray.MenuItem, openWhenReady bool) error {
	defer server.input.Close()
	var origin string
	var startupErr error
	stopping := false
	shutdown := ctx.Done()
	ready := server.ready
	stop := func() {
		stopping = true
		shutdown = nil
		openItem.Disable()
		exitItem.Disable()
		exitItem.SetTitle("正在退出 Botora")
		systray.SetTooltip("Botora 正在退出")
		_ = server.input.Close()
	}
	open := func() {
		if stopping {
			return
		}
		if origin == "" {
			openWhenReady = true
			return
		}
		if err := openPanel(origin); err != nil {
			showError("无法打开浏览器。请访问 " + origin)
		}
	}
	for {
		select {
		case update := <-ready:
			ready = nil
			if stopping {
				continue
			}
			if update.err != nil || !validOrigin(update.origin) {
				startupErr = errors.New("Botora 服务未能就绪")
				stop()
				continue
			}
			origin = update.origin
			systray.SetTooltip("Botora 正在运行")
			openItem.Enable()
			if openWhenReady {
				open()
			}
		case <-requests:
			open()
		case <-openItem.ClickedCh:
			open()
		case <-exitItem.ClickedCh:
			if !stopping {
				stop()
			}
		case <-shutdown:
			stop()
		case err := <-server.exited:
			if stopping && startupErr == nil {
				return nil
			}
			if message := strings.TrimSpace(strings.ToValidUTF8(string(server.stderr.data), "")); message != "" {
				return fmt.Errorf("Botora 服务已停止。\n\n%s", message)
			}
			if err != nil {
				return fmt.Errorf("Botora 服务已停止: %w", err)
			}
			if startupErr != nil {
				return startupErr
			}
			return errors.New("Botora 服务已停止")
		}
	}
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()
}

func openPanel(origin string) error {
	address, err := windows.UTF16PtrFromString(origin + "/")
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), address, nil, nil, windows.SW_SHOWNORMAL)
}

func showError(message string) {
	body := windows.StringToUTF16Ptr(strings.ReplaceAll(message, "\x00", ""))
	windows.MessageBox(0, body, windows.StringToUTF16Ptr("Botora"), windows.MB_OK|windows.MB_ICONERROR)
}
