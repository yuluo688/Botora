package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"botora/internal/platform"
)

const (
	// UpdateExitCode signals to botora-tray or systemd that Botora is exiting
	// intentionally to complete an update handoff rather than crashing.
	UpdateExitCode = 42

	maxUpdateBackups = 3
	healthProbeMax   = 15 * time.Second
)

var ErrSchemaMismatch = errors.New("目标版本修改了数据库结构（Schema），为保证数据安全请先备份并手动升级")

type HelperConfig struct {
	Force         bool
	ParentPID     int
	TrayPID       int
	Kind          InstallKind
	TargetExe     string
	DataDir       string
	ConfigPath    string
	OldVersion    string
	Relaunch      bool
	OpenPanel     bool
	HealthURL     string
	Staged        StagedUpdate
	SkipBackup    bool
	BackupParent  string
	SchemaVersion int
	PublicKey     ed25519.PublicKey
}

func verifiedStagedAsset(staged StagedUpdate, kind InstallKind, version string, schema int, pub ed25519.PublicKey) (Asset, error) {
	key, err := resolvePublicKey(Options{PublicKey: pub})
	if err != nil {
		return Asset{}, err
	}
	manifest, err := staged.signedManifest.verify(key)
	if err != nil {
		return Asset{}, err
	}
	if version != "" {
		order, err := CompareVersions(manifest.Version, version)
		if err != nil || order <= 0 {
			return Asset{}, errors.New("暂存更新版本不高于当前版本")
		}
	}
	if schema != 0 && manifest.SchemaVersion != schema {
		return Asset{}, ErrSchemaMismatch
	}
	id, asset, found := SelectAsset(manifest, runtime.GOOS, runtime.GOARCH, kind)
	if !found || id != staged.AssetKey || !sameInstallLayout(staged.InstallKind, kind) ||
		manifest.Channel != staged.Source.Channel || (kind == KindWindowsInstaller) != (asset.Kind == AssetKindInstaller) {
		return Asset{}, errors.New("暂存更新与当前渠道或安装形态不匹配")
	}
	return asset, nil
}

func VerifyStagedIntegrity(staged StagedUpdate, opts Options) error {
	asset, err := verifiedStagedAsset(staged, detectFromOptions(opts).Kind, opts.CurrentVersion, opts.SchemaVersion, opts.PublicKey)
	if err != nil {
		return err
	}
	return verifyAsset(staged.AssetPath, asset, io.Discard)
}

// verifyAsset hashes the same bytes written to the private application directory.
func verifyAsset(assetPath string, asset Asset, dst io.Writer) error {
	if assetPath == "" {
		return errors.New("暂存更新缺少主包路径")
	}
	info, err := os.Lstat(assetPath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("暂存更新包不是可读取的普通文件: %s", assetPath)
	}
	f, err := os.Open(assetPath)
	if err != nil {
		return fmt.Errorf("无法读取暂存更新包: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(f, asset.Size+1))
	if err != nil {
		return fmt.Errorf("校验暂存更新包失败: %w", err)
	}
	if n != asset.Size {
		return errors.New("暂存更新包大小已被修改，已拒绝安装")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	want := asset.SHA256
	if !strings.EqualFold(sum, want) {
		return errors.New("暂存更新包 SHA-256 校验未通过，已拒绝安装")
	}
	return nil
}

func prepareUpdateFiles(staged StagedUpdate, asset Asset, dir string) (updateFiles, error) {
	var files updateFiles
	name := asset.Name
	pkg := filepath.Join(dir, name)
	out, err := os.OpenFile(pkg, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return files, err
	}
	if err := errors.Join(verifyAsset(staged.AssetPath, asset, out), out.Close()); err != nil {
		return files, err
	}
	switch asset.Kind {
	case AssetKindInstaller:
		files.InstallerPath = pkg
	case AssetKindBinary:
		files.BinaryPath = pkg
	case AssetKindArchive:
		lower := strings.ToLower(name)
		dest := filepath.Join(dir, "extracted")
		switch {
		case strings.HasSuffix(lower, ".zip"):
			err = extractZipTargets(pkg, dest, &files)
		case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
			err = extractTarGzTargets(pkg, dest, &files)
		default:
			err = errors.New("更新包格式不受支持")
		}
		if err != nil {
			return files, err
		}
		if files.BinaryPath == "" {
			return files, errors.New("更新包中未找到可执行的 Botora 主程序")
		}
	default:
		return files, errors.New("更新清单中的产物类型无效")
	}
	return files, nil
}

// BackupBeforeUpdate creates a timestamped full backup via platform.Backup outside DataDir
// and prunes older pre-update-* snapshots beyond maxUpdateBackups.
func BackupBeforeUpdate(dataDir, oldVersion, backupParent string) (string, error) {
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(absData, "botora.sqlite")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	if strings.TrimSpace(backupParent) == "" {
		backupParent = filepath.Join(filepath.Dir(absData), "botora-backups")
	}
	if err := os.MkdirAll(backupParent, 0700); err != nil {
		return "", err
	}
	tag := sanitizeVersionDir(oldVersion)
	stamp := time.Now().UTC().Format("20060102-150405")
	dst := filepath.Join(backupParent, fmt.Sprintf("pre-update-%s-%s", tag, stamp))
	for i := 1; ; i++ {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = filepath.Join(backupParent, fmt.Sprintf("pre-update-%s-%s-%d", tag, stamp, i))
	}
	if err := platform.Backup(absData, dst); err != nil {
		return "", fmt.Errorf("更新前备份数据目录失败: %w", err)
	}
	pruneOldBackups(backupParent, maxUpdateBackups)
	return dst, nil
}

func pruneOldBackups(parent string, keep int) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var items []item
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "pre-update-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{name: e.Name(), mod: info.ModTime()})
	}
	if len(items) <= keep {
		return
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].mod.Equal(items[j].mod) {
			return items[i].name < items[j].name
		}
		return items[i].mod.Before(items[j].mod)
	})
	for i := 0; i < len(items)-keep; i++ {
		_ = os.RemoveAll(filepath.Join(parent, items[i].name))
	}
}

// LaunchSelfUpdateHelper copies the running binary into os.TempDir() and spawns
// `botora update-helper ...` detached so it can wait for this process (and tray)
// to exit and release locks before swapping files and restarting.
func LaunchSelfUpdateHelper(cfg HelperConfig, env []string) error {
	if _, err := verifiedStagedAsset(cfg.Staged, cfg.Kind, cfg.OldVersion, cfg.SchemaVersion, cfg.PublicKey); err != nil {
		return err
	}
	srcExe := cfg.TargetExe
	if srcExe == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		srcExe = exe
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	helperPath := filepath.Join(os.TempDir(), fmt.Sprintf("botora-update-helper-%d-%d%s", os.Getpid(), time.Now().UnixNano(), ext))
	if err := copyVerifiedFile(srcExe, helperPath, 0755); err != nil {
		return fmt.Errorf("准备更新辅助进程失败: %w", err)
	}
	args := []string{
		"update-helper",
		"-parent-pid", strconv.Itoa(cfg.ParentPID),
		"-tray-pid", strconv.Itoa(cfg.TrayPID),
		"-kind", string(cfg.Kind),
		"-target", cfg.TargetExe,
		"-data-dir", cfg.DataDir,
		"-old-version", cfg.OldVersion,
		"-manifest-digest", fmt.Sprintf("%x", sha256.Sum256(cfg.Staged.Document)),
		"-relaunch=" + strconv.FormatBool(cfg.Relaunch),
		"-open=" + strconv.FormatBool(cfg.OpenPanel),
	}
	if cfg.ConfigPath != "" {
		args = append(args, "-config", cfg.ConfigPath)
	}
	if cfg.HealthURL != "" {
		args = append(args, "-health-url", cfg.HealthURL)
	}
	if cfg.BackupParent != "" {
		args = append(args, "-backup-parent", cfg.BackupParent)
	}
	if cfg.SkipBackup {
		args = append(args, "-skip-backup")
	}
	cmd := exec.Command(helperPath, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = env
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(helperPath)
		return fmt.Errorf("启动更新辅助进程失败: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// RunUpdateHelper executes inside the temporary helper process after waiting for parent exit.
func RunUpdateHelper(ctx context.Context, cfg HelperConfig) error {
	if cfg.ParentPID > 0 {
		if err := waitForPIDExit(ctx, cfg.ParentPID, 30*time.Second); err != nil {
			return err
		}
	}
	if cfg.TrayPID > 0 {
		if err := waitForPIDExit(ctx, cfg.TrayPID, 15*time.Second); err != nil {
			return err
		}
	}
	if cfg.TargetExe != "" {
		if err := waitForFileUnlocked(ctx, cfg.TargetExe, 15*time.Second); err != nil {
			return err
		}
	}
	if err := ApplyStaged(ctx, cfg); err != nil {
		_ = recordHelperError(cfg.DataDir, err)
		return err
	}
	_ = clearHelperError(cfg.DataDir)
	return nil
}

// ApplyStaged verifies the staged update, performs pre-update backup, replaces binaries
// or runs the installer, and relaunches with automatic rollback on startup failure.
func ApplyStaged(ctx context.Context, cfg HelperConfig) error {
	if cfg.Kind == KindMacOSApp || (runtime.GOOS == "darwin" && macOSAppExecutable(cfg.TargetExe)) {
		return ErrMacOSAppManualUpdate
	}
	asset, err := verifiedStagedAsset(cfg.Staged, cfg.Kind, cfg.OldVersion, cfg.SchemaVersion, cfg.PublicKey)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(cfg.Staged.AssetPath), ".apply-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	files, err := prepareUpdateFiles(cfg.Staged, asset, dir)
	if err != nil {
		return err
	}
	if !cfg.SkipBackup && cfg.DataDir != "" {
		if _, err := BackupBeforeUpdate(cfg.DataDir, cfg.OldVersion, cfg.BackupParent); err != nil {
			return err
		}
	}
	switch cfg.Kind {
	case KindWindowsInstaller:
		installDir := filepath.Dir(cfg.TargetExe)
		args := []string{"/SILENT", "/BOTORAUPDATE", "/BOTORANOLAUNCH", "/NORESTART", "/DIR=" + installDir}
		cmd := exec.CommandContext(ctx, files.InstallerPath, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("安装程序执行失败: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if cfg.Relaunch {
			trayExe := filepath.Join(installDir, "botora-tray.exe")
			relaunchExe := trayExe
			relaunchArgs := []string{}
			if !fileExists(trayExe) {
				relaunchExe = cfg.TargetExe
				relaunchArgs = buildServeArgs(cfg.ConfigPath, cfg.OpenPanel)
			} else {
				if cfg.OpenPanel {
					relaunchArgs = append(relaunchArgs, "-open")
				}
				if cfg.ConfigPath != "" {
					relaunchArgs = append(relaunchArgs, "-config", cfg.ConfigPath)
				}
			}
			cmd := exec.Command(relaunchExe, relaunchArgs...)
			cmd.Dir = installDir
			configureDetachedProcess(cmd)
			if err := cmd.Start(); err != nil {
				return fmt.Errorf("更新已安装，但重启 Botora 失败: %w", err)
			}
		}
		clearStagedFiles(cfg.DataDir)
		return nil

	case KindWindowsPortable, KindLinuxWritable, KindLinuxReadOnly:
		if cfg.TargetExe == "" {
			return errors.New("缺少目标程序路径")
		}
		targetDir := filepath.Dir(cfg.TargetExe)
		bakExe := cfg.TargetExe + ".bak"
		_ = os.Remove(bakExe)
		if err := os.Rename(cfg.TargetExe, bakExe); err != nil {
			return fmt.Errorf("备份原程序失败: %w", err)
		}
		if err := replaceFileSafe(files.BinaryPath, cfg.TargetExe, 0755); err != nil {
			_ = os.Rename(bakExe, cfg.TargetExe)
			return fmt.Errorf("替换主程序失败: %w", err)
		}
		var trayBak string
		trayTarget := filepath.Join(targetDir, "botora-tray.exe")
		if runtime.GOOS == "windows" && files.TrayPath != "" && fileExists(trayTarget) {
			trayBak = trayTarget + ".bak"
			_ = os.Remove(trayBak)
			if err := os.Rename(trayTarget, trayBak); err == nil {
				if err := replaceFileSafe(files.TrayPath, trayTarget, 0755); err != nil {
					_ = os.Rename(trayBak, trayTarget)
				}
			}
		}
		if files.ChecksumsPath != "" {
			_ = replaceFileSafe(files.ChecksumsPath, filepath.Join(targetDir, "SHA256SUMS"), 0644)
		}
		_ = os.Remove(filepath.Join(targetDir, "botora.next.exe"))
		_ = os.Remove(filepath.Join(targetDir, "SHA256SUMS.next"))

		if cfg.Relaunch {
			if err := launchAndVerify(ctx, cfg.TargetExe, targetDir, buildServeArgs(cfg.ConfigPath, cfg.OpenPanel), cfg.HealthURL); err != nil {
				// Wait for the failed child to release Windows executable file locks before rolling back.
				_ = waitForFileUnlocked(ctx, cfg.TargetExe, 5*time.Second)
				// Automatic rollback when the newly deployed binary fails startup health checks.
				if rmErr := os.Remove(cfg.TargetExe); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					return fmt.Errorf("新版本启动失败，且无法移除故障程序以回滚: %w (原错误: %v)", rmErr, err)
				}
				if rnErr := os.Rename(bakExe, cfg.TargetExe); rnErr != nil {
					return fmt.Errorf("新版本启动失败，且回滚旧程序失败: %w (原错误: %v)", rnErr, err)
				}
				if trayBak != "" {
					_ = os.Remove(trayTarget)
					_ = os.Rename(trayBak, trayTarget)
				}
				fallback := exec.Command(cfg.TargetExe, buildServeArgs(cfg.ConfigPath, false)...)
				fallback.Dir = targetDir
				configureDetachedProcess(fallback)
				_ = fallback.Start()
				return fmt.Errorf("新版本启动校验失败，已自动回滚到旧版本: %w", err)
			}
		}
		_ = os.Remove(bakExe)
		if trayBak != "" {
			_ = os.Remove(trayBak)
		}
		clearStagedFiles(cfg.DataDir)
		return nil

	default:
		return errors.New("当前运行模式不支持执行替换更新")
	}
}

func buildServeArgs(configPath string, openPanel bool) []string {
	args := []string{"serve"}
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	if openPanel {
		args = append(args, "-open")
	}
	return args
}

func launchAndVerify(ctx context.Context, exePath, workDir string, args []string, healthURL string) error {
	var probeReq *http.Request
	if healthURL != "" {
		var err error
		probeReq, err = http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			return err
		}
	}
	cmd := exec.Command(exePath, args...)
	cmd.Dir = workDir
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	var exitErr error
	go func() { exitErr = cmd.Wait(); close(exited) }()
	verified := false
	defer func() {
		if !verified {
			_ = cmd.Process.Kill()
			<-exited
		}
	}()

	if healthURL == "" {
		select {
		case <-exited:
			if exitErr != nil {
				return fmt.Errorf("新程序立即退出: %w", exitErr)
			}
			return errors.New("新程序意外提前退出")
		case <-time.After(1200 * time.Millisecond):
			verified = true
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	probeClient := &http.Client{
		Timeout: 1500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	deadline := time.NewTimer(healthProbeMax)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-exited:
			if exitErr != nil {
				return fmt.Errorf("新程序在就绪前退出: %w", exitErr)
			}
			return errors.New("新程序在就绪前退出")
		case <-deadline.C:
			return errors.New("新程序健康检查超时")
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			resp, err := probeClient.Do(probeReq.Clone(ctx))
			if err == nil {
				ready := setupReady(resp)
				resp.Body.Close()
				if ready {
					select {
					case <-exited:
						return errors.New("新程序在就绪检查期间退出")
					default:
						verified = true
						return nil
					}
				}
			}
		}
	}
}

func setupReady(resp *http.Response) bool {
	var setup struct {
		Required *bool `json:"required"`
	}
	return resp.StatusCode == http.StatusOK &&
		json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&setup) == nil && setup.Required != nil
}

func replaceFileSafe(src, dst string, mode os.FileMode) error {
	if err := os.Rename(src, dst); err == nil {
		_ = os.Chmod(dst, mode)
		return nil
	}
	return copyVerifiedFile(src, dst, mode)
}

func copyVerifiedFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	err = errors.Join(err, out.Close())
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(dst, mode)
	return nil
}

func clearStagedFiles(dataDir string) {
	if dataDir == "" {
		return
	}
	_ = os.Remove(StagedMetadataPath(dataDir))
	_ = os.RemoveAll(filepath.Join(StagingRoot(dataDir), "staging"))
}

// CleanupStaleHelpers removes temporary update helper executables left over in os.TempDir().
func CleanupStaleHelpers() {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-5 * time.Minute)
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "botora-update-helper-") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(os.TempDir(), e.Name()))
	}
}

func recordHelperError(dataDir string, err error) error {
	if dataDir == "" || err == nil {
		return nil
	}
	return writeFileAtomic(filepath.Join(StagingRoot(dataDir), "last-error.txt"), []byte(err.Error()), 0600)
}

func clearHelperError(dataDir string) error {
	if dataDir == "" {
		return nil
	}
	err := os.Remove(filepath.Join(StagingRoot(dataDir), "last-error.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func readHelperError(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(StagingRoot(dataDir), "last-error.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
