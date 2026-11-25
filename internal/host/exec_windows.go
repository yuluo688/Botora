//go:build windows

package host

import (
	"context"
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")

func encodePowerShellUTF16Base64(script string) string {
	u16 := utf16.Encode([]rune(script))
	raw := make([]byte, len(u16)*2)
	for i, v := range u16 {
		raw[2*i] = byte(v)
		raw[2*i+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func findWindowsShell() (string, error) {
	for _, candidate := range []string{"powershell.exe", "pwsh.exe"} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", errors.New("未找到 PowerShell（powershell.exe 或 pwsh.exe）")
}

func ownChildJob(pid int) (func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	defer windows.CloseHandle(proc)
	if err = windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() { _ = windows.CloseHandle(job) })
	}, nil
}

func execPlatform(ctx context.Context, command, cwd string) (ExecResult, error) {
	shellPath, err := findWindowsShell()
	if err != nil {
		return ExecResult{}, err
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

	stdout := newHeadTailBuffer()
	stderr := newHeadTailBuffer()
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return ExecResult{}, err
	}
	closeJob, jobErr := ownChildJob(cmd.Process.Pid)
	if jobErr == nil {
		defer closeJob()
	}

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
		if closeJob != nil {
			closeJob()
		} else {
			_ = cmd.Process.Kill()
		}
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
		Shell:      "powershell",
		ExitCode:   exitCode,
		DurationMS: time.Since(start).Milliseconds(),
		Stdout:     outText,
		Stderr:     errText,
		TimedOut:   timedOut,
		Truncated:  outTrunc || errTrunc,
	}, nil
}

func decodePlatformBytes(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	const cpACP = 0
	r1, _, _ := procMultiByteToWideChar.Call(
		cpACP,
		0,
		uintptr(unsafe.Pointer(&raw[0])),
		uintptr(len(raw)),
		0,
		0,
	)
	if r1 == 0 {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	buf := make([]uint16, r1)
	r2, _, _ := procMultiByteToWideChar.Call(
		cpACP,
		0,
		uintptr(unsafe.Pointer(&raw[0])),
		uintptr(len(raw)),
		uintptr(unsafe.Pointer(&buf[0])),
		r1,
	)
	if r2 == 0 {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	return windows.UTF16ToString(buf[:r2])
}
