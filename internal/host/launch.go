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
	if len(target) >= 2 && target[1] == ':' {
		return false // Windows drive path such as C:\ or D:/
	}
	colon := strings.IndexByte(target, ':')
	if colon < 2 {
		return false
	}
	scheme := target[:colon]
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	rest := target[colon+1:]
	if strings.HasPrefix(rest, "//") {
		return true
	}
	lower := strings.ToLower(scheme)
	return lower == "mailto" || lower == "tel" || lower == "x-apple.systempreferences" || strings.HasPrefix(lower, "ms-")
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
