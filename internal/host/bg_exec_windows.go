//go:build windows

package host

import (
	"errors"
	"os/exec"
	"time"

	"golang.org/x/sys/windows"
)

func startPlatformBgJob(command, cwd string) (*bgJob, error) {
	shellPath, err := findWindowsShell()
	if err != nil {
		return nil, err
	}
	wrapped := "$ProgressPreference = 'SilentlyContinue'\n" +
		"[Console]::OutputEncoding = [System.Text.Encoding]::UTF8\n" +
		"$OutputEncoding = [System.Text.Encoding]::UTF8\n" +
		"chcp 65001 > $null\n" +
		command
	encoded := encodePowerShellUTF16Base64(wrapped)

	cmd := exec.Command(shellPath, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encoded)
	cmd.Dir = cwd
	cmd.Env = sanitizedEnv()
	cmd.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}

	stdout := newLockedHeadTailBuffer()
	stderr := newLockedHeadTailBuffer()
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	closeJob, jobErr := ownChildJob(cmd.Process.Pid)
	job := &bgJob{
		id:        randomJobID(),
		command:   command,
		cwd:       cwd,
		shell:     "powershell",
		pid:       cmd.Process.Pid,
		startedAt: time.Now(),
		cmd:       cmd,
		stdout:    stdout,
		stderr:    stderr,
		done:      make(chan struct{}),
		running:   true,
	}
	if jobErr == nil {
		job.killTree = closeJob
	}
	go func() {
		waitErr := cmd.Wait()
		code := 0
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				code = -1
			}
		}
		if closeJob != nil {
			closeJob()
		}
		job.mu.Lock()
		job.running = false
		job.exitCode = code
		job.endedAt = time.Now()
		job.mu.Unlock()
		close(job.done)
	}()
	return job, nil
}
