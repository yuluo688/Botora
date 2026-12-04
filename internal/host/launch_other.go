//go:build !windows

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func launchAppPlatform(ctx context.Context, baseWorkspace string, req LaunchRequest) (LaunchResult, error) {
	target := strings.TrimSpace(req.Target)
	cwd, err := ResolvePath(baseWorkspace, req.Cwd)
	if err != nil {
		return LaunchResult{}, err
	}
	if info, statErr := os.Stat(cwd); statErr != nil || !info.IsDir() {
		cwd = ""
	}
	resolved := target
	if !looksLikeURLOrURI(target) && looksLikePathRef(target) {
		if abs, rErr := ResolvePath(baseWorkspace, target); rErr == nil {
			resolved = abs
		}
	}
	if len(req.Args) > 0 || (!looksLikeURLOrURI(resolved) && !looksLikePathRef(resolved)) {
		if exe, lookErr := exec.LookPath(resolved); lookErr == nil {
			cmd := exec.Command(exe, req.Args...)
			if cwd != "" {
				cmd.Dir = cwd
			}
			cmd.Env = sanitizedEnv()
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := cmd.Start(); err == nil {
				pid := cmd.Process.Pid
				go func() { _ = cmd.Wait() }()
				return LaunchResult{Target: exe, PID: pid, Method: "detached_process"}, nil
			}
		}
	}
	if runtime.GOOS == "darwin" {
		return launchDarwinApp(ctx, cwd, resolved, req.Args)
	}
	if len(req.Args) > 0 {
		return LaunchResult{}, errors.New("无法启动目标程序")
	}
	cmd := exec.Command("xdg-open", resolved)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return LaunchResult{}, err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	return LaunchResult{Target: resolved, PID: pid, Method: "shell_open"}, nil
}

func launchDarwinApp(ctx context.Context, cwd, target string, appArgs []string) (LaunchResult, error) {
	isApp := false
	if !looksLikeURLOrURI(target) {
		if cwd != "" && !looksLikePathRef(target) {
			path := filepath.Join(cwd, target)
			if _, err := os.Stat(path); err == nil {
				target = path
			}
		}
		isApp = strings.EqualFold(filepath.Ext(target), ".app") || !looksLikePathRef(target)
	}
	if strings.HasPrefix(target, "-") {
		return LaunchResult{}, errors.New("启动目标名称不能以 - 开头")
	}
	args := []string{"--", target}
	if isApp {
		args = []string{"-a", target}
		if len(appArgs) > 0 {
			args = append(append(args, "--args"), appArgs...)
		}
	} else if len(appArgs) > 0 {
		return LaunchResult{}, errors.New("请指定可接收启动参数的 macOS 应用或可执行文件")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/open", args...)
	cmd.Dir = cwd
	cmd.Env = sanitizedEnv()
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return LaunchResult{}, ctx.Err()
		}
		return LaunchResult{}, fmt.Errorf("无法打开 macOS 应用、文件或网址: %w", err)
	}
	return LaunchResult{Target: target, Method: "shell_open"}, nil
}
