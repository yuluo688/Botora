package updater

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type InstallKind string

const (
	KindDev              InstallKind = "dev"
	KindWindowsInstaller InstallKind = "windows-installer"
	KindWindowsPortable  InstallKind = "windows-portable"
	KindMacOSApp         InstallKind = "macos-app"
	KindLinuxWritable    InstallKind = "linux-writable"
	KindLinuxReadOnly    InstallKind = "linux-readonly"
)

var ErrMacOSAppManualUpdate = errors.New("请退出 Botora，再将新版 DMG 中的 Botora.app 拖入「应用程序」替换")

type Environment struct {
	ExecPath       string
	ExecDir        string
	Kind           InstallKind
	CanSelfUpdate  bool
	CanSelfRestart bool
	ManagedByTray  bool
	ManagedSystemd bool
	Reason         string
}

// DetectEnvironment inspects the current binary path, version, and filesystem permissions
// to determine the safe self-update strategy.
func DetectEnvironment(execPath, version string, isTrayChild bool) Environment {
	if execPath == "" {
		if resolved, err := os.Executable(); err == nil {
			execPath = resolved
		}
	}
	if abs, err := filepath.Abs(execPath); err == nil {
		execPath = abs
	}
	execDir := filepath.Dir(execPath)
	env := Environment{
		ExecPath:       execPath,
		ExecDir:        execDir,
		ManagedByTray:  isTrayChild,
		ManagedSystemd: os.Getenv("INVOCATION_ID") != "" || os.Getenv("NOTIFY_SOCKET") != "",
	}
	if runtime.GOOS == "darwin" && macOSAppExecutable(execPath) {
		env.Kind = KindMacOSApp
		env.Reason = ErrMacOSAppManualUpdate.Error()
		return env
	}
	if isDevRun(execPath, version) {
		env.Kind = KindDev
		env.Reason = "当前为开发构建或 go run 临时运行环境，不执行就地覆盖更新"
		return env
	}
	if runtime.GOOS == "windows" {
		if isWindowsInstalledDir(execDir) {
			env.Kind = KindWindowsInstaller
			env.CanSelfUpdate = isDirWritable(execDir)
			env.CanSelfRestart = env.CanSelfUpdate
			if !env.CanSelfUpdate {
				env.Reason = "当前安装目录没有写入权限，请使用管理员权限运行安装包覆盖升级"
			}
			return env
		}
		env.Kind = KindWindowsPortable
		env.CanSelfUpdate = isDirWritable(execDir)
		env.CanSelfRestart = env.CanSelfUpdate
		if !env.CanSelfUpdate {
			env.Reason = "当前程序目录不可写，无法完成原地替换"
		}
		return env
	}
	if isDirWritable(execDir) {
		env.Kind = KindLinuxWritable
		env.CanSelfUpdate = true
		env.CanSelfRestart = true
		return env
	}
	env.Kind = KindLinuxReadOnly
	env.CanSelfUpdate = false
	env.CanSelfRestart = false
	env.Reason = "当前程序目录对服务运行用户只读；可先在网页下载并校验，再使用 sudo botora update apply 完成升级"
	return env
}

func macOSAppExecutable(path string) bool {
	execDir := filepath.Dir(path)
	contents := filepath.Dir(execDir)
	return filepath.Base(execDir) == "MacOS" && filepath.Base(contents) == "Contents" &&
		strings.EqualFold(filepath.Ext(filepath.Dir(contents)), ".app")
}

func isDevRun(execPath, version string) bool {
	v := strings.TrimSpace(version)
	if v == "" || strings.HasSuffix(v, "-dev") || strings.Contains(v, "-dev.") {
		return true
	}
	lower := strings.ToLower(filepath.ToSlash(execPath))
	return strings.Contains(lower, "/go-build") || strings.Contains(lower, "/temp/go-build")
}

func isDirWritable(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".botora-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func sameInstallLayout(a, b InstallKind) bool {
	return a == b || (a == KindLinuxWritable || a == KindLinuxReadOnly) &&
		(b == KindLinuxWritable || b == KindLinuxReadOnly)
}
