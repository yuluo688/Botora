//go:build !windows

package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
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
	if len(req.Args) > 0 {
		return LaunchResult{}, errors.New("无法启动目标程序")
	}
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	cmd := exec.Command(opener, resolved)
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
