// Package workspace reads one explicitly named text file and proposes a patch.
// It never writes source files or executes a repository command.
package workspace

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"botora/internal/botid"
	"botora/internal/limits"
)

var safePart = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,79}$`)
var device = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|com[0-9]|lpt[0-9])(?:\.|$)`)
var ErrFile = errors.New("请选择工作区中的相对文本路径（UTF-8，不超过当前限制，不支持隐藏文件、密钥和符号链接）")

func ValidPath(path string) bool {
	if len(path) > 180 || !fs.ValidPath(path) {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		lower := strings.ToLower(part)
		if !safePart.MatchString(part) || device.MatchString(part) || strings.HasSuffix(part, ".") || strings.Contains(lower, "secret") || strings.Contains(lower, "credential") || strings.HasPrefix(lower, "env.") || strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key") || strings.HasSuffix(lower, ".pfx") {
			return false
		}
	}
	return true
}

func Read(dir, bot, path string) (content, hash string, err error) {
	return ReadWithLimit(dir, bot, path, limits.Default().WorkspacePatchMaxBytes)
}

func ReadWithLimit(dir, bot, path string, maxBytes int64) (content, hash string, err error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().WorkspacePatchMaxBytes
	}
	b, err := readFile(dir, bot, path, maxBytes)
	if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return "", "", ErrFile
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !ValidContentWithLimit(text, maxBytes) {
		return "", "", ErrFile
	}
	return text, fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func readFile(dir, bot, path string, limit int64) ([]byte, error) {
	if !botid.Valid(bot) || !ValidPath(path) {
		return nil, ErrFile
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrFile
	}
	defer root.Close()
	parts := append([]string{"bots", bot, "workspace"}, strings.Split(path, "/")...)
	for i := range parts {
		info, e := root.Lstat(filepath.Join(parts[:i+1]...))
		if e != nil || i < len(parts)-1 && !info.IsDir() || i == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, ErrFile
		}
	}
	f, err := root.Open(filepath.Join(parts...))
	if err != nil {
		return nil, ErrFile
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, ErrFile
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, ErrFile
	}
	return b, nil
}

func ValidContentWithLimit(text string, maxBytes int64) bool {
	if maxBytes <= 0 {
		maxBytes = limits.Default().WorkspacePatchMaxBytes
	}
	return int64(len(text)) <= maxBytes && utf8.ValidString(text) && !strings.ContainsRune(text, 0) && !strings.Contains(text, "\r")
}

// A single hunk with three lines of context around the changed region. The
// original bytes are hashed separately so reviewers can check for drift.
func Diff(path, oldText, newText string) (string, error) {
	return DiffWithLimit(path, oldText, newText, limits.Default().WorkspacePatchMaxBytes)
}

func DiffWithLimit(path, oldText, newText string, maxBytes int64) (string, error) {
	if !ValidPath(path) || !ValidContentWithLimit(oldText, maxBytes) || !ValidContentWithLimit(newText, maxBytes) || oldText == newText {
		return "", errors.New("没有可审阅的有效修改")
	}
	a, b := strings.SplitAfter(oldText, "\n"), strings.SplitAfter(newText, "\n")
	if a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	if b[len(b)-1] == "" {
		b = b[:len(b)-1]
	}
	lo, hi := 0, 0
	for lo < len(a) && lo < len(b) && a[lo] == b[lo] {
		lo++
	}
	for hi < len(a)-lo && hi < len(b)-lo && a[len(a)-1-hi] == b[len(b)-1-hi] {
		hi++
	}
	start, end := max(0, lo-3), min(hi, 3)
	ac, bc := len(a)-hi+end-start, len(b)-hi+end-start
	line := func(n int) int {
		if n == 0 {
			return start
		}
		return start + 1
	}
	var out strings.Builder
	fmt.Fprintf(&out, "diff --git a/%[1]s b/%[1]s\n--- a/%[1]s\n+++ b/%[1]s\n", path)
	fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", line(ac), ac, line(bc), bc)
	write := func(prefix byte, lines []string) {
		for _, s := range lines {
			out.WriteByte(prefix)
			out.WriteString(s)
			if !strings.HasSuffix(s, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	write(' ', a[start:lo])
	write('-', a[lo:len(a)-hi])
	write('+', b[lo:len(b)-hi])
	write(' ', a[len(a)-hi:len(a)-hi+end])
	return out.String(), nil
}
