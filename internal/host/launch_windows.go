//go:build windows

package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32            = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteEx = shell32.NewProc("ShellExecuteExW")
)

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskFlagNoUI       = 0x00000400
	swShowNormal          = 1
)

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

func launchAppPlatform(ctx context.Context, baseWorkspace string, req LaunchRequest) (LaunchResult, error) {
	EnsureDPIAwareness()
	target := strings.TrimSpace(req.Target)

	cwd, err := ResolvePath(baseWorkspace, req.Cwd)
	if err != nil {
		return LaunchResult{}, err
	}
	if info, statErr := os.Stat(cwd); statErr != nil || !info.IsDir() {
		cwd = ""
	}

	resolvedTarget := target
	if !looksLikeURLOrURI(target) && looksLikePathRef(target) {
		if abs, rErr := ResolvePath(baseWorkspace, target); rErr == nil {
			resolvedTarget = abs
		}
	}

	// If args are specified or target resolves directly to an executable in PATH/disk,
	// try detached process spawn first so we get an exact PID and clean env.
	if len(req.Args) > 0 {
		pid, err := spawnDetachedExe(resolvedTarget, req.Args, cwd)
		if err == nil {
			return LaunchResult{Target: resolvedTarget, PID: pid, Method: "detached_process"}, nil
		}
		// Fall through to ShellExecuteEx if target wasn't a direct executable.
	}

	if !looksLikeURLOrURI(resolvedTarget) && !looksLikePathRef(resolvedTarget) {
		if exePath, lookErr := exec.LookPath(resolvedTarget); lookErr == nil {
			if pid, sErr := spawnDetachedExe(exePath, req.Args, cwd); sErr == nil {
				return LaunchResult{Target: exePath, PID: pid, Method: "detached_process"}, nil
			}
		}
	}

	if len(req.Args) > 0 {
		return LaunchResult{}, errors.New("无法以带参数方式启动目标程序，请确认可执行文件路径")
	}

	pid, err := shellExecuteOpen(resolvedTarget, cwd)
	if err != nil {
		return LaunchResult{}, err
	}
	return LaunchResult{Target: resolvedTarget, PID: pid, Method: "shell_open"}, nil
}

func spawnDetachedExe(exe string, args []string, cwd string) (int, error) {
	for _, flags := range []uint32{
		windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB,
		windows.CREATE_NEW_PROCESS_GROUP,
	} {
		cmd := exec.Command(exe, args...)
		if cwd != "" {
			cmd.Dir = cwd
		}
		cmd.Env = sanitizedEnv()
		cmd.SysProcAttr = &windows.SysProcAttr{CreationFlags: flags}
		if err := cmd.Start(); err != nil {
			continue
		}
		pid := cmd.Process.Pid
		go func() {
			_ = cmd.Wait()
		}()
		return pid, nil
	}
	return 0, errors.New("无法启动目标进程")
}

func shellExecuteOpen(target, cwd string) (int, error) {
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return 0, err
	}
	filePtr, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return 0, err
	}
	var dirPtr *uint16
	if cwd != "" {
		dirPtr, _ = windows.UTF16PtrFromString(cwd)
	}
	sei := shellExecuteInfoW{
		cbSize:      uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:       seeMaskNoCloseProcess | seeMaskFlagNoUI,
		lpVerb:      verbPtr,
		lpFile:      filePtr,
		lpDirectory: dirPtr,
		nShow:       swShowNormal,
	}
	r1, _, callErr := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		if callErr != nil && !errors.Is(callErr, windows.ERROR_SUCCESS) {
			return 0, callErr
		}
		return 0, errors.New("无法打开指定应用、文件或网址")
	}
	var pid int
	if sei.hProcess != 0 {
		if p, gErr := windows.GetProcessId(sei.hProcess); gErr == nil {
			pid = int(p)
		}
		_ = windows.CloseHandle(sei.hProcess)
	}
	return pid, nil
}
