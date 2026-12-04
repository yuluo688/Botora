//go:build !windows

package host

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

func startPlatformBgJob(command, cwd string) (*bgJob, error) {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = cwd
	cmd.Env = sanitizedEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout := newLockedHeadTailBuffer()
	stderr := newLockedHeadTailBuffer()
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pgid := cmd.Process.Pid
	job := &bgJob{
		id:        randomJobID(),
		command:   command,
		cwd:       cwd,
		shell:     "sh",
		pid:       pgid,
		startedAt: time.Now(),
		cmd:       cmd,
		stdout:    stdout,
		stderr:    stderr,
		done:      make(chan struct{}),
		running:   true,
		killTree: func() {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		},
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
		job.mu.Lock()
		job.running = false
		job.exitCode = code
		job.endedAt = time.Now()
		job.mu.Unlock()
		close(job.done)
	}()
	return job, nil
}
