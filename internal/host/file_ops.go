package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"botora/internal/platform"
)

// FileManageResult reports the result of mkdir, copy, move, delete, or stat.
type FileManageResult struct {
	Action     string `json:"action"`
	Path       string `json:"path"`
	Dest       string `json:"dest,omitempty"`
	Exists     bool   `json:"exists"`
	IsDir      bool   `json:"is_dir,omitempty"`
	Size       int64  `json:"size,omitempty"`
	ModifiedAt string `json:"modified_at,omitempty"`
	Items      int    `json:"items,omitempty"`
}

// IsBotoraDataPath reports whether absPath lies inside Botora's internal dataDir
// outside the Bot's own workspace directory.
func IsBotoraDataPath(dataDir, baseWorkspace, absPath string) bool {
	if dataDir == "" {
		return false
	}
	resolved := evalLongestPrefix(absPath)
	if baseWorkspace != "" && platform.PathWithinDir(resolved, evalLongestPrefix(baseWorkspace)) {
		return false
	}
	return platform.PathWithinDir(resolved, evalLongestPrefix(dataDir))
}

// IsSensitiveReadPath reports whether reading or attaching absPath accesses Botora's
// internal state or sensitive user credential/key directories.
func IsSensitiveReadPath(dataDir, baseWorkspace, absPath string) (bool, string) {
	resolved := evalLongestPrefix(absPath)
	if baseWorkspace != "" && platform.PathWithinDir(resolved, evalLongestPrefix(baseWorkspace)) {
		return false, ""
	}
	if IsBotoraDataPath(dataDir, baseWorkspace, absPath) {
		return true, "目标位于 Botora 内部数据目录（数据库、加密密钥或浏览器登录资料）"
	}
	norm := pathForSensitiveMatch(resolved)
	slash := filepath.ToSlash(norm)
	if runtime.GOOS == "linux" && strings.HasPrefix(slash, "/proc/") && filepath.Base(slash) == "environ" {
		return true, "目标包含进程环境变量及部署凭据"
	}
	for _, seg := range strings.Split(slash, "/") {
		switch seg {
		case ".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker":
			return true, "目标位于敏感密钥或凭据目录（" + seg + "）"
		}
	}
	base := strings.ToLower(filepath.Base(resolved))
	switch base {
	case ".netrc", ".npmrc", ".pypirc", ".git-credentials",
		".env", ".bash_history", ".zsh_history", ".python_history",
		"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "authorized_keys", "known_hosts":
		return true, "目标为全局凭据、私钥或历史记录文件（" + filepath.Base(resolved) + "）"
	}
	if strings.HasPrefix(base, ".env.") {
		return true, "目标为环境变量配置文件（" + filepath.Base(resolved) + "）"
	}
	if reason := darwinSensitiveReadReason(slash); reason != "" {
		return true, reason
	}
	return false, ""
}

func darwinSensitiveReadReason(slash string) string {
	slashLower := strings.ToLower(slash)
	for _, marker := range []struct {
		pattern string
		reason  string
	}{
		{"/library/keychains/", "目标位于 macOS 钥匙串目录（Library/Keychains）"},
		{"/library/cookies/", "目标位于 macOS 系统 Cookie 目录（Library/Cookies）"},
		{"/library/safari/", "目标位于 Safari 浏览器数据目录（Library/Safari）"},
		{"/library/application support/google/chrome/", "目标位于 Chrome 浏览器个人资料目录"},
		{"/library/application support/microsoft edge/", "目标位于 Edge 浏览器个人资料目录"},
		{"/library/application support/firefox/", "目标位于 Firefox 浏览器个人资料目录"},
	} {
		trimmed := strings.TrimSuffix(marker.pattern, "/")
		if strings.Contains(slashLower, marker.pattern) || strings.HasSuffix(slashLower, trimmed) {
			return marker.reason
		}
	}
	return ""
}

// StatPath inspects metadata of a host path.
func StatPath(ctx context.Context, baseWorkspace, rawPath string) (FileManageResult, error) {
	if err := ctx.Err(); err != nil {
		return FileManageResult{}, err
	}
	abs, err := ResolvePath(baseWorkspace, rawPath)
	if err != nil {
		return FileManageResult{}, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return FileManageResult{Action: "stat", Path: abs, Exists: false}, nil
		}
		return FileManageResult{}, err
	}
	return FileManageResult{
		Action:     "stat",
		Path:       abs,
		Exists:     true,
		IsDir:      info.IsDir(),
		Size:       info.Size(),
		ModifiedAt: info.ModTime().UTC().Format(time.RFC3339),
	}, nil
}

// Mkdir creates a host directory (including parents).
func Mkdir(ctx context.Context, baseWorkspace, rawPath string) (FileManageResult, error) {
	if err := ctx.Err(); err != nil {
		return FileManageResult{}, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return FileManageResult{}, errors.New("path 不能为空")
	}
	abs, err := ResolvePath(baseWorkspace, rawPath)
	if err != nil {
		return FileManageResult{}, err
	}
	if info, statErr := os.Stat(abs); statErr == nil && !info.IsDir() {
		return FileManageResult{}, errors.New("目标已存在且不是目录")
	}
	if err := os.MkdirAll(abs, 0755); err != nil {
		return FileManageResult{}, err
	}
	return FileManageResult{Action: "mkdir", Path: abs, Exists: true, IsDir: true}, nil
}

// CopyPath copies a host file or directory recursively to dest.
func CopyPath(ctx context.Context, baseWorkspace, rawSrc, rawDst string, overwrite bool, allowPath func(string) bool) (FileManageResult, error) {
	if err := ctx.Err(); err != nil {
		return FileManageResult{}, err
	}
	if strings.TrimSpace(rawSrc) == "" || strings.TrimSpace(rawDst) == "" {
		return FileManageResult{}, errors.New("copy 需要提供 path 和 dest")
	}
	src, err := ResolveReadPath(baseWorkspace, rawSrc)
	if err != nil {
		return FileManageResult{}, err
	}
	if allowPath != nil && !allowPath(src) {
		return FileManageResult{}, ErrProtectedReadPath
	}
	dst, err := ResolvePath(baseWorkspace, rawDst)
	if err != nil {
		return FileManageResult{}, err
	}
	if sameHostPath(src, dst) {
		return FileManageResult{}, errors.New("源路径与目标路径相同")
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return FileManageResult{}, err
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
		return FileManageResult{}, errors.New("源路径与目标路径相同")
	}
	if srcInfo.IsDir() && platform.PathWithinDir(dst, src) {
		return FileManageResult{}, errors.New("不能把目录复制到它自身的子目录中")
	}
	if _, err := os.Lstat(dst); err == nil && !overwrite {
		return FileManageResult{}, errors.New("目标已存在；如需覆盖请设置 overwrite=true")
	}
	if !srcInfo.IsDir() {
		if err := copySingleFile(ctx, src, dst, srcInfo, false); err != nil {
			return FileManageResult{}, err
		}
		return FileManageResult{Action: "copy", Path: src, Dest: dst, Exists: true, IsDir: false, Size: srcInfo.Size(), Items: 1}, nil
	}
	items, err := copyDirRecursive(ctx, src, dst, allowPath, false)
	if err != nil {
		return FileManageResult{}, err
	}
	return FileManageResult{Action: "copy", Path: src, Dest: dst, Exists: true, IsDir: true, Items: items}, nil
}

// MovePath moves or renames a host file or directory (including cross-volume fallback).
func MovePath(ctx context.Context, baseWorkspace, rawSrc, rawDst string, overwrite bool, allowRead func(string) bool) (FileManageResult, error) {
	if err := ctx.Err(); err != nil {
		return FileManageResult{}, err
	}
	if strings.TrimSpace(rawSrc) == "" || strings.TrimSpace(rawDst) == "" {
		return FileManageResult{}, errors.New("move 需要提供 path 和 dest")
	}
	src, err := ResolvePath(baseWorkspace, rawSrc)
	if err != nil {
		return FileManageResult{}, err
	}
	dst, err := ResolvePath(baseWorkspace, rawDst)
	if err != nil {
		return FileManageResult{}, err
	}
	src = filepath.Join(evalLongestPrefix(filepath.Dir(src)), filepath.Base(src))
	dst = filepath.Join(evalLongestPrefix(filepath.Dir(dst)), filepath.Base(dst))
	if sameHostPath(src, dst) {
		return FileManageResult{}, errors.New("源路径与目标路径相同")
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return FileManageResult{}, err
	}
	if isProtectedRoot(src) || isProtectedRoot(dst) || (baseWorkspace != "" &&
		(sameHostPath(src, baseWorkspace) || sameHostPath(dst, baseWorkspace))) {
		return FileManageResult{}, errors.New("不允许移动根目录或工作区根目录")
	}
	if platform.PathWithinDir(src, dst) || platform.PathWithinDir(dst, src) {
		return FileManageResult{}, errors.New("源路径和目标路径不能互为父子")
	}
	dstInfo, err := os.Lstat(dst)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return FileManageResult{}, err
	}
	if dstInfo != nil && !overwrite {
		return FileManageResult{}, errors.New("目标已存在；如需覆盖请设置 overwrite=true")
	}
	if dstInfo != nil && os.SameFile(srcInfo, dstInfo) {
		return FileManageResult{}, errors.New("源路径与目标路径相同")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return FileManageResult{}, err
	}
	result := FileManageResult{Action: "move", Path: src, Dest: dst, Exists: true, IsDir: srcInfo.IsDir(), Size: srcInfo.Size(), Items: 1}
	if dstInfo == nil || !srcInfo.IsDir() && !dstInfo.IsDir() {
		rename := renameHostExclusive
		if dstInfo != nil {
			rename = os.Rename
		}
		if err := rename(src, dst); err == nil {
			return result, nil
		} else if !isCrossDevice(err) {
			return FileManageResult{}, err
		}
	} else {
		if err := replaceHostMove(src, dst, nil); err == nil {
			return result, nil
		} else if !isCrossDevice(err) {
			return FileManageResult{}, err
		}
	}
	if err := moveAcrossVolumes(ctx, src, dst, srcInfo, dstInfo != nil, allowRead); err != nil {
		return FileManageResult{}, err
	}
	return result, nil
}

// replaceHostMove keeps the original destination until the move is committed.
func replaceHostMove(src, dst string, commit func() error) error {
	dir, err := os.MkdirTemp(filepath.Dir(dst), ".botora-move-")
	if err != nil {
		return err
	}
	backup := filepath.Join(dir, "previous")
	if err := renameHostExclusive(dst, backup); err != nil {
		return errors.Join(err, os.Remove(dir))
	}
	if err := renameHostExclusive(src, dst); err != nil {
		if restoreErr := renameHostExclusive(backup, dst); restoreErr != nil {
			return fmt.Errorf("移动失败，原目标保存在 %s，恢复失败: %v (移动错误: %v)", backup, restoreErr, err)
		}
		return errors.Join(err, os.Remove(dir))
	}
	if commit != nil {
		if err := commit(); err != nil {
			if rollbackErr := renameHostExclusive(dst, src); rollbackErr != nil {
				return fmt.Errorf("提交移动失败，原目标保存在 %s，撤回失败: %w", backup, errors.Join(err, rollbackErr))
			}
			if restoreErr := renameHostExclusive(backup, dst); restoreErr != nil {
				return fmt.Errorf("提交移动失败，原目标保存在 %s，恢复失败: %w", backup, errors.Join(err, restoreErr))
			}
			return errors.Join(err, os.Remove(dir))
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("移动已完成，无法清理原目标备份 %s: %w", backup, err)
	}
	return nil
}

func moveAcrossVolumes(ctx context.Context, src, dst string, info fs.FileInfo, replacing bool, allowRead func(string) bool) error {
	dir, err := os.MkdirTemp(filepath.Dir(dst), ".botora-move-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, "next")
	if allowRead != nil && !allowRead(src) {
		return ErrProtectedReadPath
	}
	if info.IsDir() {
		if _, err := copyDirRecursive(ctx, src, staged, allowRead, true); err != nil {
			return err
		}
	} else if info.Mode().IsRegular() {
		if err := copySingleFile(ctx, src, staged, info, true); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("无法跨卷移动非普通文件 %s", src)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sourceDir, err := os.MkdirTemp(filepath.Dir(src), ".botora-move-")
	if err != nil {
		return err
	}
	movedSource := filepath.Join(sourceDir, "previous")
	commit := func() error { return renameHostExclusive(src, movedSource) }
	if replacing {
		err = replaceHostMove(staged, dst, commit)
	} else if err = renameHostExclusive(staged, dst); err == nil {
		if err = commit(); err != nil {
			err = errors.Join(err, renameHostExclusive(dst, staged))
		}
	}
	if err != nil {
		if _, statErr := os.Lstat(movedSource); statErr == nil {
			return errors.Join(err, os.RemoveAll(sourceDir))
		}
		return errors.Join(err, os.Remove(sourceDir))
	}
	if err := os.RemoveAll(sourceDir); err != nil {
		return fmt.Errorf("移动已完成，无法清理原路径暂存目录 %s: %w", sourceDir, err)
	}
	return nil
}

// DeletePath deletes a host file or directory safely.
func DeletePath(ctx context.Context, baseWorkspace, rawPath string, recursive bool) (FileManageResult, error) {
	if err := ctx.Err(); err != nil {
		return FileManageResult{}, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return FileManageResult{}, errors.New("delete 需要提供 path")
	}
	abs, err := ResolvePath(baseWorkspace, rawPath)
	if err != nil {
		return FileManageResult{}, err
	}
	if isProtectedRoot(abs) || (baseWorkspace != "" && sameHostPath(abs, baseWorkspace)) {
		return FileManageResult{}, errors.New("拒绝删除系统根目录、用户主目录或 Bot 工作区根目录")
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return FileManageResult{}, err
	}
	if info.IsDir() {
		if !recursive {
			if err := os.Remove(abs); err != nil {
				return FileManageResult{}, errors.New("目录非空或无法删除；如需递归删除请设置 recursive=true")
			}
			return FileManageResult{Action: "delete", Path: abs, Exists: false, IsDir: true, Items: 1}, nil
		}
		if err := os.RemoveAll(abs); err != nil {
			return FileManageResult{}, err
		}
		return FileManageResult{Action: "delete", Path: abs, Exists: false, IsDir: true, Items: 1}, nil
	}
	if err := os.Remove(abs); err != nil {
		return FileManageResult{}, err
	}
	return FileManageResult{Action: "delete", Path: abs, Exists: false, IsDir: false, Size: info.Size(), Items: 1}, nil
}

func sameHostPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	switch runtime.GOOS {
	case "windows":
		return strings.EqualFold(a, b)
	case "darwin":
		aInfo, aErr := os.Lstat(a)
		bInfo, bErr := os.Lstat(b)
		return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
	default:
		return false
	}
}

func isProtectedRoot(abs string) bool {
	clean := filepath.Clean(abs)
	if clean == string(filepath.Separator) || filepath.Dir(clean) == clean {
		return true
	}
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(clean)
		if vol != "" && strings.EqualFold(clean, vol+`\`) {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && sameHostPath(clean, home) {
		return true
	}
	return false
}

func copySingleFile(ctx context.Context, src, dst string, info fs.FileInfo, moving bool) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, opened, release, err := openRegularFile(ctx, src)
	if err != nil {
		return err
	}
	defer release()
	if !os.SameFile(info, opened) {
		return errors.New("源文件在复制前已发生变化")
	}
	perm := info.Mode().Perm()
	if perm == 0 {
		perm = 0644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err == nil && moving {
		after, statErr := in.Stat()
		switch {
		case statErr != nil:
			err = statErr
		case n != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()):
			err = errors.New("源文件在跨卷复制期间已发生变化")
		default:
			err = out.Sync()
		}
	}
	return errors.Join(err, out.Close())
}

func copyDirRecursive(ctx context.Context, src, dst string, allowPath func(string) bool, moving bool) (int, error) {
	items := 0
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			if moving {
				return fmt.Errorf("无法跨卷移动含符号链接的目录: %s", path)
			}
			return nil
		}
		if allowPath != nil && path != src && !allowPath(path) {
			return ErrProtectedReadPath
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			mode := fs.FileMode(0755)
			if moving {
				info, err := d.Info()
				if err != nil {
					return err
				}
				mode = info.Mode().Perm()
			}
			if err := os.MkdirAll(target, mode); err != nil {
				return err
			}
			items++
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			if moving {
				return fmt.Errorf("无法跨卷移动非普通文件 %s", path)
			}
			return nil
		}
		if err := copySingleFile(ctx, path, target, fi, moving); err != nil {
			return err
		}
		items++
		return nil
	})
	return items, err
}
