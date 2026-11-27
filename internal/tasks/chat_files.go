package tasks

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"botora/internal/agent"
	"botora/internal/store"
)

const (
	totalAgentFileTextPreviewBudget  = 24 << 10
	singleAgentFileTextPreviewBudget = 8 << 10
)

func toAgentFiles(files []store.ChatInputFile, remainingBudget *int) []agent.FileInput {
	if len(files) == 0 {
		return nil
	}
	out := make([]agent.FileInput, 0, len(files))
	for _, f := range files {
		preview := ""
		if remainingBudget != nil && *remainingBudget > 0 && isReadableTextAttachment(f) {
			limit := min(*remainingBudget, singleAgentFileTextPreviewBudget)
			preview = clipUTF8Text(f.Data, limit)
			*remainingBudget -= len(preview)
		}
		out = append(out, agent.FileInput{
			Name:        f.Name,
			MIMEType:    f.MIMEType,
			Size:        f.Size,
			TextPreview: preview,
		})
	}
	return out
}

func isReadableTextAttachment(f store.ChatInputFile) bool {
	if len(f.Data) == 0 || bytes.IndexByte(f.Data, 0) >= 0 || !utf8.Valid(f.Data) {
		return false
	}
	mt := strings.ToLower(strings.TrimSpace(f.MIMEType))
	if idx := strings.IndexByte(mt, ';'); idx >= 0 {
		mt = strings.TrimSpace(mt[:idx])
	}
	if strings.HasPrefix(mt, "text/") {
		return true
	}
	switch mt {
	case "application/json",
		"application/ld+json",
		"application/xml",
		"application/javascript",
		"application/typescript",
		"application/x-javascript",
		"application/x-yaml",
		"application/yaml",
		"application/toml",
		"application/sql",
		"application/x-sh",
		"application/x-httpd-php":
		return true
	}
	switch strings.ToLower(filepath.Ext(f.Name)) {
	case ".txt", ".md", ".markdown", ".json", ".jsonl", ".csv", ".tsv",
		".yaml", ".yml", ".toml", ".xml", ".html", ".htm", ".css", ".scss",
		".js", ".mjs", ".cjs", ".jsx", ".ts", ".mts", ".cts", ".tsx", ".vue",
		".go", ".py", ".rb", ".rs", ".java", ".kt", ".swift", ".c", ".cc", ".cpp", ".h", ".hpp",
		".sh", ".bash", ".zsh", ".ps1", ".bat", ".cmd", ".sql", ".log", ".ini", ".conf", ".env", ".svg":
		return true
	}
	// Generic application/octet-stream (or empty) small UTF-8 text without control characters.
	if mt == "" || mt == "application/octet-stream" {
		if len(f.Data) <= 64<<10 {
			for _, b := range f.Data {
				if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
					return false
				}
			}
			return true
		}
	}
	return false
}

func clipUTF8Text(data []byte, limit int) string {
	if limit <= 0 || len(data) == 0 {
		return ""
	}
	if len(data) <= limit {
		return string(data)
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(data[cut]) {
		cut--
	}
	if cut == 0 {
		return ""
	}
	return string(data[:cut]) + "\n...（文件内容过长，已截断）"
}
