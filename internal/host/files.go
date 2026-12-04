package host

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"botora/internal/limits"
	"botora/internal/platform"
)

var ErrProtectedReadPath = errors.New("当前读取范围不包含此受保护路径")

const (
	defaultListEntries = 200
	maxListEntries     = 500
	defaultReadLines   = 200
	maxReadLines       = 400
)

type FileEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	IsDir      bool   `json:"is_dir"`
	Size       int64  `json:"size,omitempty"`
	ModifiedAt string `json:"modified_at,omitempty"`
}

type ListResult struct {
	Path       string      `json:"path"`
	TotalCount int         `json:"total_count"`
	Truncated  bool        `json:"truncated,omitempty"`
	Entries    []FileEntry `json:"entries"`
}

type ReadResult struct {
	Path          string `json:"path"`
	Size          int64  `json:"size"`
	TotalLines    *int   `json:"total_lines,omitempty"`
	TruncatedLine bool   `json:"truncated_line,omitempty"`
	StartLine     int    `json:"start_line"`
	EndLine       int    `json:"end_line"`
	HasMore       bool   `json:"has_more"`
	Content       string `json:"content"`
}

type WriteResult struct {
	Path         string `json:"path"`
	Mode         string `json:"mode"`
	BytesWritten int    `json:"bytes_written"`
	Created      bool   `json:"created"`
}

type EditResult struct {
	Path         string `json:"path"`
	Replacements int    `json:"replacements"`
	BytesWritten int    `json:"bytes_written"`
}

// ResolvePath resolves empty, ~-prefixed, workspace-relative, or absolute host paths.
func ResolvePath(baseWorkspace, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if strings.ContainsFunc(p, func(r rune) bool {
		return r == 0 || r == '\r' || r == '\n' || unicode.IsControl(r)
	}) {
		return "", errors.New("路径包含非法控制字符")
	}
	if p == "" {
		if baseWorkspace != "" {
			return filepath.Abs(filepath.Clean(baseWorkspace))
		}
		wd, err := os.Getwd()
		if err != nil {
			return "", errors.New("无法确定当前工作目录")
		}
		return filepath.Abs(wd)
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("无法解析用户主目录 ~")
		}
		rest := strings.TrimLeft(p[1:], `/\`)
		if rest == "" {
			p = home
		} else {
			p = filepath.Join(home, rest)
		}
	} else if !filepath.IsAbs(p) {
		base := baseWorkspace
		if base == "" {
			var err error
			base, err = os.Getwd()
			if err != nil {
				return "", errors.New("无法解析相对路径")
			}
		}
		p = filepath.Join(base, p)
	}
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		return "", err
	}
	return abs, nil
}

func ResolveReadPath(workspace, path string) (string, error) {
	abs, err := ResolvePath(workspace, path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// ListDir lists one host directory with bounded entry count.
func ListDir(ctx context.Context, baseWorkspace, rawPath string, maxEntries int) (ListResult, error) {
	if err := ctx.Err(); err != nil {
		return ListResult{}, err
	}
	abs, err := ResolvePath(baseWorkspace, rawPath)
	if err != nil {
		return ListResult{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return ListResult{}, err
	}
	if !info.IsDir() {
		return ListResult{}, errors.New("目标路径不是目录")
	}
	dirEntries, err := os.ReadDir(abs)
	if err != nil {
		return ListResult{}, err
	}
	if maxEntries <= 0 {
		maxEntries = defaultListEntries
	} else if maxEntries > maxListEntries {
		maxEntries = maxListEntries
	}
	entries := make([]FileEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		if err := ctx.Err(); err != nil {
			return ListResult{}, err
		}
		fi, err := de.Info()
		if err != nil {
			entries = append(entries, FileEntry{
				Name:  de.Name(),
				Path:  filepath.Join(abs, de.Name()),
				IsDir: de.IsDir(),
			})
			continue
		}
		entries = append(entries, FileEntry{
			Name:       de.Name(),
			Path:       filepath.Join(abs, de.Name()),
			IsDir:      de.IsDir() || fi.IsDir(),
			Size:       fi.Size(),
			ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	total := len(entries)
	truncated := false
	if len(entries) > maxEntries {
		entries = entries[:maxEntries]
		truncated = true
	}
	return ListResult{
		Path:       abs,
		TotalCount: total,
		Truncated:  truncated,
		Entries:    entries,
	}, nil
}

// ReadFile scans only the requested line range using the default host read cap.
func ReadFile(ctx context.Context, baseWorkspace, rawPath string, offsetLine, limitLines int, allowPath func(string) bool) (ReadResult, error) {
	return ReadFileWithLimit(ctx, baseWorkspace, rawPath, offsetLine, limitLines, allowPath, limits.Default().HostReadMaxBytes)
}

// ReadFileWithLimit scans only the requested line range bounded by maxBytes. The total is known only at EOF.
func ReadFileWithLimit(ctx context.Context, baseWorkspace, rawPath string, offsetLine, limitLines int, allowPath func(string) bool, maxBytes int64) (ReadResult, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().HostReadMaxBytes
	}
	readCap := int(maxBytes)
	abs, err := ResolveReadPath(baseWorkspace, rawPath)
	if err != nil {
		return ReadResult{}, err
	}
	if allowPath != nil && !allowPath(abs) {
		return ReadResult{}, ErrProtectedReadPath
	}
	f, info, release, err := openRegularFile(ctx, abs)
	if err != nil {
		return ReadResult{}, err
	}
	defer release()
	offsetLine = max(1, offsetLine)
	if limitLines <= 0 {
		limitLines = defaultReadLines
	}
	limitLines = min(limitLines, maxReadLines)
	r := bufio.NewReaderSize(f, max(64<<10, readCap+utf8.UTFMax))
	probe, err := r.Peek(4096)
	if err != nil && !errors.Is(err, io.EOF) {
		return ReadResult{}, err
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		return ReadResult{}, errors.New("文件包含空字节，疑似二进制文件")
	}
	result := ReadResult{Path: abs, Size: info.Size()}
	var content strings.Builder
	line := 1
	lineHasData := false
	for {
		if err := ctx.Err(); err != nil {
			return ReadResult{}, err
		}
		if result.EndLine != 0 && (line-offsetLine >= limitLines || content.Len() == readCap) {
			_, err := r.Peek(1)
			if errors.Is(err, io.EOF) {
				result.TotalLines = new(line - 1)
			} else if err != nil {
				return ReadResult{}, err
			} else {
				result.HasMore = true
			}
			break
		}
		piece, readErr := r.ReadSlice('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, bufio.ErrBufferFull) {
			return ReadResult{}, readErr
		}
		if len(piece) > 0 && line >= offsetLine {
			if bytes.IndexByte(piece, 0) >= 0 {
				return ReadResult{}, errors.New("文件不是有效的 UTF-8 纯文本")
			}
			if len(piece) > readCap-content.Len() {
				result.HasMore = true
				if content.Len() == 0 {
					prefix := clipUTF8String(string(piece), readCap)
					if !utf8.ValidString(prefix) {
						return ReadResult{}, errors.New("文件不是有效的 UTF-8 纯文本")
					}
					result.StartLine, result.EndLine = line, line
					result.TruncatedLine = true
					content.WriteString(prefix)
				}
				break
			}
			if !utf8.Valid(piece) {
				return ReadResult{}, errors.New("文件不是有效的 UTF-8 纯文本")
			}
			if result.StartLine == 0 {
				result.StartLine = line
			}
			result.EndLine = line
			content.Write(piece)
		}
		lineHasData = lineHasData || len(piece) > 0
		if lineHasData && !errors.Is(readErr, bufio.ErrBufferFull) {
			line++
			lineHasData = false
		}
		if errors.Is(readErr, io.EOF) {
			result.TotalLines = new(line - 1)
			break
		}
	}
	result.Content = content.String()
	return result, nil
}

// OpenRegular opens an existing regular non-symlink file with context cancellation safety.
func OpenRegular(ctx context.Context, path string) (*os.File, os.FileInfo, func(), error) {
	return openRegularFile(ctx, path)
}

func openRegularFile(ctx context.Context, path string) (*os.File, os.FileInfo, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, nil, errors.New("目标须为普通文件")
	}
	f, err := openHostRead(path)
	if err != nil {
		return nil, nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		_ = f.Close()
		if err == nil {
			err = errors.New("文件在打开时已发生变化")
		}
		return nil, nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = f.Close() })
	return f, opened, func() {
		stop()
		_ = f.Close()
	}, nil
}

func clipUTF8String(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// WriteFile creates, overwrites, or appends a UTF-8 text file on the host using the default write limit.
func WriteFile(ctx context.Context, baseWorkspace, rawPath, content, mode string) (WriteResult, error) {
	return WriteFileWithLimit(ctx, baseWorkspace, rawPath, content, mode, limits.Default().HostWriteMaxBytes)
}

// WriteFileWithLimit creates, overwrites, or appends a UTF-8 text file bounded by maxBytes.
func WriteFileWithLimit(ctx context.Context, baseWorkspace, rawPath, content, mode string, maxBytes int64) (WriteResult, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().HostWriteMaxBytes
	}
	if err := ctx.Err(); err != nil {
		return WriteResult{}, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return WriteResult{}, errors.New("请提供目标文件路径")
	}
	if int64(len(content)) > maxBytes {
		return WriteResult{}, fmt.Errorf("单次写入文本不能超过 %s", limits.FormatBytes(maxBytes))
	}
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return WriteResult{}, errors.New("写入内容必须是有效的 UTF-8 文本且不能包含空字节")
	}
	switch mode {
	case "", "overwrite":
		mode = "overwrite"
	case "append", "create_only":
	default:
		return WriteResult{}, errors.New("mode 仅支持 overwrite、append 或 create_only")
	}
	abs, err := ResolvePath(baseWorkspace, rawPath)
	if err != nil {
		return WriteResult{}, err
	}
	if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
		return WriteResult{}, errors.New("目标路径是目录，不能作为文件写入")
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		return WriteResult{}, err
	}
	_, statErr := os.Lstat(abs)
	created := errors.Is(statErr, os.ErrNotExist)

	switch mode {
	case "create_only":
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return WriteResult{}, err
		}
		n, wErr := f.WriteString(content)
		cErr := f.Close()
		if wErr != nil {
			return WriteResult{}, wErr
		}
		if cErr != nil {
			return WriteResult{}, cErr
		}
		return WriteResult{Path: abs, Mode: mode, BytesWritten: n, Created: true}, nil
	case "append":
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return WriteResult{}, err
		}
		n, wErr := f.WriteString(content)
		cErr := f.Close()
		if wErr != nil {
			return WriteResult{}, wErr
		}
		if cErr != nil {
			return WriteResult{}, cErr
		}
		return WriteResult{Path: abs, Mode: mode, BytesWritten: n, Created: created}, nil
	default:
		if err := writeAtomic(abs, []byte(content)); err != nil {
			return WriteResult{}, err
		}
		return WriteResult{Path: abs, Mode: mode, BytesWritten: len(content), Created: created}, nil
	}
}

// EditFile performs an exact string replacement on a UTF-8 host file using the default edit limit.
func EditFile(ctx context.Context, baseWorkspace, rawPath, oldText, newText string, replaceAll bool) (EditResult, error) {
	return EditFileWithLimit(ctx, baseWorkspace, rawPath, oldText, newText, replaceAll, limits.Default().HostEditMaxBytes)
}

// EditFileWithLimit performs an exact string replacement bounded by maxBytes.
func EditFileWithLimit(ctx context.Context, baseWorkspace, rawPath, oldText, newText string, replaceAll bool, maxBytes int64) (EditResult, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().HostEditMaxBytes
	}
	if err := ctx.Err(); err != nil {
		return EditResult{}, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return EditResult{}, errors.New("请提供目标文件路径")
	}
	if oldText == "" {
		return EditResult{}, errors.New("old_text 不能为空")
	}
	if oldText == newText {
		return EditResult{}, errors.New("new_text 与 old_text 相同，没有需要修改的内容")
	}
	if !utf8.ValidString(newText) || strings.ContainsRune(newText, 0) {
		return EditResult{}, errors.New("new_text 必须是有效的 UTF-8 文本")
	}
	abs, err := ResolvePath(baseWorkspace, rawPath)
	if err != nil {
		return EditResult{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return EditResult{}, err
	}
	if info.IsDir() {
		return EditResult{}, errors.New("目标路径是目录")
	}
	if info.Size() > maxBytes {
		return EditResult{}, fmt.Errorf("文件超过 %s，不适合用 host_edit 整文件替换", limits.FormatBytes(maxBytes))
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return EditResult{}, err
	}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return EditResult{}, errors.New("目标文件不是有效的 UTF-8 文本")
	}
	content := string(raw)
	count := strings.Count(content, oldText)
	if count == 0 {
		return EditResult{}, errors.New("未在文件中找到匹配的 old_text")
	}
	if count > 1 && !replaceAll {
		return EditResult{}, errors.New("old_text 在文件中匹配了多处，请补充更多上下文或设置 replace_all=true")
	}
	var updated string
	replacements := 1
	if replaceAll {
		updated = strings.ReplaceAll(content, oldText, newText)
		replacements = count
	} else {
		updated = strings.Replace(content, oldText, newText, 1)
	}
	if err := writeAtomic(abs, []byte(updated)); err != nil {
		return EditResult{}, err
	}
	return EditResult{
		Path:         abs,
		Replacements: replacements,
		BytesWritten: len(updated),
	}, nil
}

func writeAtomic(abs string, data []byte) error {
	dir := filepath.Dir(abs)
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".botora-tmp-"+hex.EncodeToString(nonce[:]))
	perm := os.FileMode(0644)
	if st, err := os.Stat(abs); err == nil {
		perm = st.Mode().Perm()
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	n, wErr := f.Write(data)
	if wErr == nil && n != len(data) {
		wErr = io.ErrShortWrite
	}
	if wErr == nil {
		wErr = f.Sync()
	}
	cErr := f.Close()
	if wErr != nil {
		_ = os.Remove(tmp)
		return wErr
	}
	if cErr != nil {
		_ = os.Remove(tmp)
		return cErr
	}
	if err := os.Rename(tmp, abs); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func evalLongestPrefix(abs string) string {
	cur := filepath.Clean(abs)
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			out := resolved
			for i := len(tail) - 1; i >= 0; i-- {
				out = filepath.Join(out, tail[i])
			}
			return filepath.Clean(out)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs)
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func pathForSensitiveMatch(p string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p)
	}
	return p
}

func IsWithinDir(target, dir string) bool {
	if dir == "" {
		return false
	}
	return platform.PathWithinDir(evalLongestPrefix(target), evalLongestPrefix(dir))
}

// IsSensitiveWritePath reports whether writing to absPath touches Botora internal
// state, OS system directories, or sensitive credential/startup files.
func IsSensitiveWritePath(dataDir, baseWorkspace, absPath string) (bool, string) {
	resolved := evalLongestPrefix(absPath)
	if baseWorkspace != "" && platform.PathWithinDir(resolved, evalLongestPrefix(baseWorkspace)) {
		return false, ""
	}
	if dataDir != "" && platform.PathWithinDir(resolved, evalLongestPrefix(dataDir)) {
		return true, "目标位于 Botora 数据目录内部（数据库、密钥或浏览器资料）"
	}

	norm := pathForSensitiveMatch(resolved)
	slash := filepath.ToSlash(norm)
	parts := strings.Split(slash, "/")
	for _, seg := range parts {
		switch seg {
		case ".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".git":
			return true, "目标位于敏感配置或密钥目录（" + seg + "）"
		}
	}
	base := strings.ToLower(filepath.Base(resolved))
	switch base {
	case ".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".profile",
		"microsoft.powershell_profile.ps1", ".npmrc", ".pypirc", ".netrc", ".gitconfig":
		return true, "目标为 Shell 启动脚本或全局凭据配置文件（" + filepath.Base(resolved) + "）"
	}

	if runtime.GOOS == "windows" {
		for _, env := range []string{"SystemRoot", "windir", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
			if v := os.Getenv(env); v != "" && platform.PathWithinDir(resolved, evalLongestPrefix(v)) {
				return true, "目标位于 Windows 系统或程序目录（" + v + "）"
			}
		}
		if strings.Contains(slash, "/start menu/programs/startup") {
			return true, "目标位于 Windows 开机启动项目录"
		}
		if strings.HasPrefix(slash, "c:/windows/") || slash == "c:/windows" {
			return true, "目标位于 Windows 系统目录"
		}
	} else {
		for _, sysDir := range []string{"/etc", "/usr", "/bin", "/sbin", "/boot", "/lib", "/lib64", "/sys", "/proc", "/dev", "/var", "/root", "/System", "/Library"} {
			// macOS keeps per-user temporary files and caches under /var/folders.
			if runtime.GOOS == "darwin" && sysDir == "/var" && platform.PathWithinDir(resolved, "/private/var/folders") {
				continue
			}
			if platform.PathWithinDir(resolved, sysDir) {
				return true, "目标位于系统目录（" + sysDir + "）"
			}
		}
		if reason := darwinSensitiveWriteReason(slash); reason != "" {
			return true, reason
		}
	}
	return false, ""
}

func darwinSensitiveWriteReason(slash string) string {
	slashLower := strings.ToLower(slash)
	for _, marker := range []struct {
		pattern string
		reason  string
	}{
		{"/library/launchagents/", "目标位于 macOS 自启动代理目录（LaunchAgents）"},
		{"/library/launchdaemons/", "目标位于 macOS 系统守护进程目录（LaunchDaemons）"},
		{"/library/keychains/", "目标位于 macOS 钥匙串目录（Library/Keychains）"},
	} {
		trimmed := strings.TrimSuffix(marker.pattern, "/")
		if strings.Contains(slashLower, marker.pattern) || strings.HasSuffix(slashLower, trimmed) {
			return marker.reason
		}
	}
	if slashLower == "/applications" || strings.HasPrefix(slashLower, "/applications/") {
		return "目标位于 macOS 应用程序目录（/Applications）"
	}
	return ""
}
