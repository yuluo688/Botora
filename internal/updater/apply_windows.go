//go:build windows

package updater

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.DETACHED_PROCESS,
	}
}

func waitForPIDExit(ctx context.Context, pid int, timeout time.Duration) error {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// Process already exited.
		return nil
	}
	defer windows.CloseHandle(h)
	deadline := time.Now().Add(timeout)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		state, err := windows.WaitForSingleObject(h, 200)
		if err != nil || state == windows.WAIT_OBJECT_0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("等待旧版 Botora 进程退出超时")
		}
	}
}

func waitForFileUnlocked(ctx context.Context, path string, timeout time.Duration) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			_ = windows.CloseHandle(h)
			return nil
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("程序文件仍被占用，无法完成替换")
		}
		time.Sleep(150 * time.Millisecond)
	}
}
