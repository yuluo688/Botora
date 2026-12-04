//go:build windows

package host

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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
		if regPath := findAppPathRegistry(resolvedTarget); regPath != "" {
			if len(req.Args) > 0 {
				if pid, sErr := spawnDetachedExe(regPath, req.Args, cwd); sErr == nil {
					return LaunchResult{Target: regPath, PID: pid, Method: "detached_process"}, nil
				}
			} else if pid, sErr := shellExecuteOpen(regPath, cwd); sErr == nil {
				return LaunchResult{Target: regPath, PID: pid, Method: "registry_app_path"}, nil
			}
		}
		if shortcut := findAppShortcut(defaultAppSearchRoots(), resolvedTarget); shortcut != "" {
			if strings.EqualFold(filepath.Ext(shortcut), ".exe") && len(req.Args) > 0 {
				if pid, sErr := spawnDetachedExe(shortcut, req.Args, cwd); sErr == nil {
					return LaunchResult{Target: shortcut, PID: pid, Method: "detached_process"}, nil
				}
			} else if len(req.Args) == 0 {
				if pid, sErr := shellExecuteOpen(shortcut, cwd); sErr == nil {
					return LaunchResult{Target: shortcut, PID: pid, Method: "shortcut_open"}, nil
				}
			}
		}
	}

	if len(req.Args) > 0 {
		return LaunchResult{}, errors.New("无法以带参数方式启动目标程序，请确认可执行文件路径")
	}

	pid, err := shellExecuteOpen(resolvedTarget, cwd)
	if err == nil {
		return LaunchResult{Target: resolvedTarget, PID: pid, Method: "shell_open"}, nil
	}
	if !looksLikeURLOrURI(resolvedTarget) && !looksLikePathRef(resolvedTarget) {
		if appID := findStartAppID(ctx, resolvedTarget); appID != "" {
			appsTarget := `shell:AppsFolder\` + appID
			if uwpPID, uwpErr := shellExecuteOpen(appsTarget, cwd); uwpErr == nil {
				return LaunchResult{Target: appsTarget, PID: uwpPID, Method: "apps_folder"}, nil
			}
		}
	}
	return LaunchResult{}, err
}

func defaultAppSearchRoots() []string {
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			roots = append(roots, p)
		}
	}
	if v := os.Getenv("APPDATA"); v != "" {
		add(filepath.Join(v, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	if v := os.Getenv("ProgramData"); v != "" {
		add(filepath.Join(v, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, "Desktop"))
	}
	if v := os.Getenv("PUBLIC"); v != "" {
		add(filepath.Join(v, "Desktop"))
	}
	return roots
}

func findAppPathRegistry(target string) string {
	clean := strings.TrimSpace(target)
	if clean == "" {
		return ""
	}
	candidates := []string{clean}
	if !strings.HasSuffix(strings.ToLower(clean), ".exe") {
		candidates = append(candidates, clean+".exe")
	}
	const subPath = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths`
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, cand := range candidates {
			k, err := registry.OpenKey(root, subPath+`\`+cand, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			val, _, valErr := k.GetStringValue("")
			_ = k.Close()
			if valErr != nil {
				continue
			}
			val = strings.Trim(strings.TrimSpace(val), `"`)
			if expanded, expErr := registry.ExpandString(val); expErr == nil && expanded != "" {
				val = expanded
			}
			if val != "" {
				if info, statErr := os.Stat(val); statErr == nil && !info.IsDir() {
					return val
				}
			}
		}
	}
	return ""
}

func findAppShortcut(roots []string, target string) string {
	needle := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(target), filepath.Ext(strings.TrimSpace(target))))
	if needle == "" {
		return ""
	}
	const maxEntries = 2000
	visited := 0
	var bestPath string
	bestRank := 999
	bestLen := 999

	for _, root := range roots {
		if root == "" {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			visited++
			if visited > maxEntries {
				return fs.SkipAll
			}
			if d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext != ".lnk" && ext != ".exe" && ext != ".url" {
				return nil
			}
			stem := strings.ToLower(strings.TrimSuffix(d.Name(), ext))
			if stem == "" {
				return nil
			}
			for _, skip := range []string{"uninstall", "卸载", "readme", "自述"} {
				if strings.Contains(stem, skip) && !strings.Contains(needle, skip) {
					return nil
				}
			}
			rank := 0
			switch {
			case stem == needle:
				rank = 1
			case strings.HasPrefix(stem, needle):
				rank = 2
			case strings.Contains(stem, needle):
				rank = 3
			default:
				return nil
			}
			if ext == ".url" {
				rank += 3
			}
			if rank < bestRank || (rank == bestRank && len(stem) < bestLen) {
				bestPath = path
				bestRank = rank
				bestLen = len(stem)
			}
			if bestRank == 1 && ext != ".url" {
				return fs.SkipAll
			}
			return nil
		})
		if bestRank == 1 {
			break
		}
	}
	return bestPath
}

func findStartAppID(ctx context.Context, target string) string {
	shellPath, err := findWindowsShell()
	if err != nil {
		return ""
	}
	query := strings.TrimSpace(target)
	if query == "" {
		return ""
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	const script = `$q = $env:BOTORA_APP_QUERY
$apps = Get-StartApps | Where-Object { $_.Name -and $_.AppID }
$exact = $apps | Where-Object { $_.Name -ieq $q } | Select-Object -First 1
if ($exact) { $exact.AppID; exit 0 }
$prefix = $apps | Where-Object { $_.Name.StartsWith($q, [System.StringComparison]::OrdinalIgnoreCase) } | Sort-Object { $_.Name.Length } | Select-Object -First 1
if ($prefix) { $prefix.AppID; exit 0 }
$partial = $apps | Where-Object { $_.Name.IndexOf($q, [System.StringComparison]::OrdinalIgnoreCase) -ge 0 } | Sort-Object { $_.Name.Length } | Select-Object -First 1
if ($partial) { $partial.AppID }`
	cmd := exec.CommandContext(lookupCtx, shellPath, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(sanitizedEnv(), "BOTORA_APP_QUERY="+query)
	cmd.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	return strings.TrimSpace(line)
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
