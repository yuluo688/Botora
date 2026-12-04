package host

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"botora/internal/limits"
)

const (
	defaultGlobResults = 100
	maxGlobResults     = 300
	maxWalkEntries     = 20000
	defaultGrepMatches = 60
	maxGrepMatches     = 200
	maxGrepLineRunes   = 240
)

var defaultIgnoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"target":       true,
	"__pycache__":  true,
	".next":        true,
	".nuxt":        true,
	".venv":        true,
	"venv":         true,
}

type GlobEntry struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Size         int64  `json:"size"`
	ModifiedAt   string `json:"modified_at"`
	modUnixNano  int64
}

type GlobResult struct {
	BasePath  string      `json:"base_path"`
	Pattern   string      `json:"pattern"`
	Count     int         `json:"count"`
	Truncated bool        `json:"truncated,omitempty"`
	Files     []GlobEntry `json:"files"`
}

type GrepMatch struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type GrepResult struct {
	ProtectedPathsSkipped int         `json:"protected_paths_skipped,omitempty"`
	FilesSkipped          int         `json:"files_skipped,omitempty"`
	BasePath              string      `json:"base_path"`
	Query                 string      `json:"query"`
	Count                 int         `json:"count"`
	Truncated             bool        `json:"truncated,omitempty"`
	Matches               []GrepMatch `json:"matches"`
}

func shouldSkipDir(name, pattern string) bool {
	if !defaultIgnoredDirs[strings.ToLower(name)] {
		return false
	}
	lowerPat := strings.ToLower(filepath.ToSlash(pattern))
	return !strings.Contains(lowerPat, strings.ToLower(name))
}

// matchGlobPattern matches slash-separated relative paths against glob patterns including **.
func matchGlobPattern(pattern, relSlash string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(pattern)), "./")
	relSlash = strings.TrimPrefix(filepath.ToSlash(relSlash), "./")
	if pattern == "" || pattern == "*" || pattern == "**" || pattern == "**/*" {
		return true
	}
	if !strings.Contains(pattern, "/") && !strings.Contains(pattern, "**") {
		ok, err := filepath.Match(strings.ToLower(pattern), strings.ToLower(filepath.Base(relSlash)))
		return err == nil && ok
	}
	patParts := strings.Split(pattern, "/")
	pathParts := strings.Split(relSlash, "/")
	return matchGlobSegments(patParts, pathParts)
}

func matchGlobSegments(pat, path []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(path); i++ {
				if matchGlobSegments(pat[1:], path[i:]) {
					return true
				}
			}
			return false
		}
		if len(path) == 0 {
			return false
		}
		ok, err := filepath.Match(strings.ToLower(pat[0]), strings.ToLower(path[0]))
		if err != nil || !ok {
			return false
		}
		pat = pat[1:]
		path = path[1:]
	}
	return len(path) == 0
}

// GlobFiles recursively searches a host directory matching a glob pattern,
// returning newest-modified files first while skipping heavy vendor/build directories.
func GlobFiles(ctx context.Context, baseWorkspace, rawDir, pattern string, maxResults int) (GlobResult, error) {
	if err := ctx.Err(); err != nil {
		return GlobResult{}, err
	}
	base, err := ResolvePath(baseWorkspace, rawDir)
	if err != nil {
		return GlobResult{}, err
	}
	info, err := os.Stat(base)
	if err != nil {
		return GlobResult{}, err
	}
	if !info.IsDir() {
		return GlobResult{}, errors.New("目标路径不是目录")
	}
	if strings.TrimSpace(pattern) == "" {
		pattern = "**/*"
	}
	if maxResults <= 0 {
		maxResults = defaultGlobResults
	} else if maxResults > maxGlobResults {
		maxResults = maxGlobResults
	}

	var entries []GlobEntry
	visited := 0
	walkCapHit := false

	_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return nil
		}
		visited++
		if visited > maxWalkEntries {
			walkCapHit = true
			return fs.SkipAll
		}
		if d.IsDir() {
			if path != base && shouldSkipDir(d.Name(), pattern) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if !matchGlobPattern(pattern, relSlash) {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		entries = append(entries, GlobEntry{
			Path:         path,
			RelativePath: relSlash,
			Size:         fi.Size(),
			ModifiedAt:   fi.ModTime().UTC().Format(time.RFC3339),
			modUnixNano:  fi.ModTime().UnixNano(),
		})
		return nil
	})
	if err := ctx.Err(); err != nil {
		return GlobResult{}, err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].modUnixNano != entries[j].modUnixNano {
			return entries[i].modUnixNano > entries[j].modUnixNano
		}
		return entries[i].RelativePath < entries[j].RelativePath
	})
	truncated := walkCapHit
	if len(entries) > maxResults {
		entries = entries[:maxResults]
		truncated = true
	}
	return GlobResult{
		BasePath:  base,
		Pattern:   pattern,
		Count:     len(entries),
		Truncated: truncated,
		Files:     entries,
	}, nil
}

// GrepText recursively searches UTF-8 text files under a directory using the default per-file cap.
func GrepText(ctx context.Context, baseWorkspace, rawPath, query, fileGlob string, caseInsensitive, fixedStrings bool, maxMatches int, allowPath func(string) bool) (GrepResult, error) {
	return GrepTextWithLimit(ctx, baseWorkspace, rawPath, query, fileGlob, caseInsensitive, fixedStrings, maxMatches, allowPath, limits.Default().HostGrepMaxFileBytes)
}

// GrepTextWithLimit recursively searches UTF-8 text files under a directory (or one file) bounded by maxFileBytes per file.
func GrepTextWithLimit(ctx context.Context, baseWorkspace, rawPath, query, fileGlob string, caseInsensitive, fixedStrings bool, maxMatches int, allowPath func(string) bool, maxFileBytes int64) (GrepResult, error) {
	if maxFileBytes <= 0 {
		maxFileBytes = limits.Default().HostGrepMaxFileBytes
	}
	if err := ctx.Err(); err != nil {
		return GrepResult{}, err
	}
	if query == "" {
		return GrepResult{}, errors.New("搜索关键词 query 不能为空")
	}
	base, err := ResolveReadPath(baseWorkspace, rawPath)
	if err != nil {
		return GrepResult{}, err
	}
	if allowPath != nil && !allowPath(base) {
		return GrepResult{}, ErrProtectedReadPath
	}
	info, err := os.Stat(base)
	if err != nil {
		return GrepResult{}, err
	}
	if maxMatches <= 0 {
		maxMatches = defaultGrepMatches
	} else if maxMatches > maxGrepMatches {
		maxMatches = maxGrepMatches
	}

	expr := query
	if fixedStrings {
		expr = regexp.QuoteMeta(query)
	}
	if caseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return GrepResult{}, err
	}

	var matches []GrepMatch
	truncated := false
	protectedSkipped := 0
	filesSkipped := 0

	scanFile := func(filePath, displayName string) error {
		f, fi, release, err := openRegularFile(ctx, filePath)
		if err != nil {
			return err
		}
		defer release()
		if fi.Size() > maxFileBytes {
			return errors.New("检索文件超过大小上限")
		}
		r := bufio.NewReaderSize(io.LimitReader(f, fi.Size()), 32<<10)
		probe, err := r.Peek(2048)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if bytes.IndexByte(probe, 0) >= 0 {
			return errors.New("检索文件包含空字节，疑似二进制文件")
		}
		lineNo := 0
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			line, readErr := r.ReadString('\n')
			if len(line) > 0 {
				lineNo++
				clean := strings.TrimRight(line, "\r\n")
				if !utf8.ValidString(clean) || strings.ContainsRune(clean, 0) {
					return errors.New("检索文件不是有效的 UTF-8 纯文本")
				}
				if re.MatchString(clean) {
					matches = append(matches, GrepMatch{
						File: displayName,
						Line: lineNo,
						Text: clipGrepLine(clean, maxGrepLineRunes),
					})
					if len(matches) >= maxMatches {
						truncated = true
						return fs.SkipAll
					}
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}

	if !info.IsDir() {
		if err := scanFile(base, base); err != nil && !errors.Is(err, fs.SkipAll) {
			return GrepResult{}, err
		}
	} else {
		visited := 0
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				filesSkipped++
				return nil
			}
			visited++
			if visited > maxWalkEntries {
				truncated = true
				return fs.SkipAll
			}
			if allowPath != nil && path != base && !allowPath(path) {
				protectedSkipped++
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if path != base && shouldSkipDir(d.Name(), fileGlob) {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, err := filepath.Rel(base, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if fileGlob != "" && !matchGlobPattern(fileGlob, relSlash) {
				return nil
			}
			if err := scanFile(path, relSlash); err != nil {
				if errors.Is(err, fs.SkipAll) || ctx.Err() != nil {
					return err
				}
				filesSkipped++
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.SkipAll) {
			return GrepResult{}, err
		}
	}

	return GrepResult{
		BasePath:              base,
		Query:                 query,
		Count:                 len(matches),
		Truncated:             truncated,
		Matches:               matches,
		ProtectedPathsSkipped: protectedSkipped,
		FilesSkipped:          filesSkipped,
	}, nil
}

func clipGrepLine(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}
