package host

import (
	"context"
	"errors"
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
func CopyPath(ctx context.Context, baseWorkspace, rawSrc, rawDst string, overwrite bool) (FileManageResult, error) {
	if err := ctx.Err(); err != nil {
		return FileManageResult{}, err
	}
	if strings.TrimSpace(rawSrc) == "" || strings.TrimSpace(rawDst) == "" {
		return FileManageResult{}, errors.New("copy 需要提供 path 和 dest")
	}
	src, err := ResolvePath(baseWorkspace, rawSrc)
	if err != nil {
		return FileManageResult{}, err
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
	if runtime.GOOS == "darwin" {
		if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
			return FileManageResult{}, errors.New("源路径与目标路径相同")
		}
	}
	if srcInfo.IsDir() && platform.PathWithinDir(dst, src) {
		return FileManageResult{}, errors.New("不能把目录复制到它自身的子目录中")
	}
	if _, err := os.Lstat(dst); err == nil && !overwrite {
		return FileManageResult{}, errors.New("目标已存在；如需覆盖请设置 overwrite=true")
	}
	if !srcInfo.IsDir() {
		if err := copySingleFile(src, dst, srcInfo.Mode().Perm()); err != nil {
			return FileManageResult{}, err
		}
		return FileManageResult{Action: "copy", Path: src, Dest: dst, Exists: true, IsDir: false, Size: srcInfo.Size(), Items: 1}, nil
	}
	items, err := copyDirRecursive(ctx, src, dst)
	if err != nil {
		return FileManageResult{}, err
	}
	return FileManageResult{Action: "copy", Path: src, Dest: dst, Exists: true, IsDir: true, Items: items}, nil
}

// MovePath moves or renames a host file or directory (including cross-volume fallback).
func MovePath(ctx context.Context, baseWorkspace, rawSrc, rawDst string, overwrite bool) (FileManageResult, error) {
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
	if sameHostPath(src, dst) {
		return FileManageResult{}, errors.New("源路径与目标路径相同")
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return FileManageResult{}, err
	}
	if isProtectedRoot(src) || (baseWorkspace != "" && sameHostPath(src, baseWorkspace)) {
		return FileManageResult{}, errors.New("不允许移动根目录或工作区根目录")
	}
	if srcInfo.IsDir() && platform.PathWithinDir(dst, src) {
		return FileManageResult{}, errors.New("不能把目录移动到它自身的子目录中")
	}
	if _, err := os.Lstat(dst); err == nil {
		if !overwrite {
			return FileManageResult{}, errors.New("目标已存在；如需覆盖请设置 overwrite=true")
		}
		if err := os.RemoveAll(dst); err != nil {
			return FileManageResult{}, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return FileManageResult{}, err
	}
	if err := os.Rename(src, dst); err == nil {
		return FileManageResult{Action: "move", Path: src, Dest: dst, Exists: true, IsDir: srcInfo.IsDir(), Size: srcInfo.Size(), Items: 1}, nil
	}
	// Cross-volume fallback: copy then remove source.
	if _, err := CopyPath(ctx, baseWorkspace, src, dst, true); err != nil {
		return FileManageResult{}, err
	}
	if err := os.RemoveAll(src); err != nil {
		return FileManageResult{}, err
	}
	return FileManageResult{Action: "move", Path: src, Dest: dst, Exists: true, IsDir: srcInfo.IsDir(), Size: srcInfo.Size(), Items: 1}, nil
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

func copySingleFile(src, dst string, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if perm == 0 {
		perm = 0644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func copyDirRecursive(ctx context.Context, src, dst string) (int, error) {
	items := 0
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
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
			return nil
		}
		if err := copySingleFile(path, target, fi.Mode().Perm()); err != nil {
			return err
		}
		items++
		return nil
	})
	return items, err
}
