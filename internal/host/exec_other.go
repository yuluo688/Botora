//go:build !windows

package host

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func execPlatform(ctx context.Context, command, cwd string) (ExecResult, error) {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = cwd
	cmd.Env = sanitizedEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout := newHeadTailBuffer()
	stderr := newHeadTailBuffer()
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return ExecResult{}, err
	}
	pgid := cmd.Process.Pid

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-waitDone:
	case <-ctx.Done():
		timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		waitErr = <-waitDone
	}

	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = -1
		} else {
			return ExecResult{}, waitErr
		}
	}

	outText, outTrunc := stdout.render()
	errText, errTrunc := stderr.render()

	return ExecResult{
		Command:    command,
		Cwd:        cwd,
		Shell:      "sh",
		ExitCode:   exitCode,
		DurationMS: time.Since(start).Milliseconds(),
		Stdout:     outText,
		Stderr:     errText,
		TimedOut:   timedOut,
		Truncated:  outTrunc || errTrunc,
	}, nil
}

func decodePlatformBytes(raw []byte) string {
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}
