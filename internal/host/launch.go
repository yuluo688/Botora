package host

import (
	"context"
	"errors"
	"strings"
)

// LaunchRequest launches a desktop app, document, folder, or URL detached from the caller.
type LaunchRequest struct {
	Target string   `json:"target"`
	Args   []string `json:"args,omitempty"`
	Cwd    string   `json:"cwd,omitempty"`
}

// LaunchResult reports the launched target and optional spawned PID.
type LaunchResult struct {
	Target string `json:"target"`
	PID    int    `json:"pid,omitempty"`
	Method string `json:"method"`
}

// LaunchApp opens a program, file, folder, or URL cleanly without blocking or
// tying its lifetime to a transient shell command job.
func LaunchApp(ctx context.Context, baseWorkspace string, req LaunchRequest) (LaunchResult, error) {
	if err := ctx.Err(); err != nil {
		return LaunchResult{}, err
	}
	target := strings.TrimSpace(req.Target)
	if target == "" || hasNulRune(target) {
		return LaunchResult{}, errors.New("target 不能为空或包含非法字符")
	}
	for _, a := range req.Args {
		if hasNulRune(a) {
			return LaunchResult{}, errors.New("启动参数包含非法空字节")
		}
	}
	return launchAppPlatform(ctx, baseWorkspace, req)
}

func looksLikeURLOrURI(target string) bool {
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "file://") ||
		strings.HasPrefix(lower, "ms-settings:") || strings.HasPrefix(lower, "ms-") {
		return true
	}
	return false
}

func looksLikePathRef(target string) bool {
	if target == "~" || strings.HasPrefix(target, "~/") || strings.HasPrefix(target, `~\`) ||
		strings.HasPrefix(target, "./") || strings.HasPrefix(target, `.\`) ||
		strings.HasPrefix(target, "../") || strings.HasPrefix(target, `..\`) {
		return true
	}
	if strings.ContainsAny(target, `/\`) {
		return true
	}
	if len(target) >= 2 && target[1] == ':' {
		return true
	}
	return false
}
