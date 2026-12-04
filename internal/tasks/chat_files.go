package tasks

import (
	"bytes"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"botora/internal/agent"
	"botora/internal/limits"
	"botora/internal/store"
)

func toAgentFiles(files []store.ChatInputFile, remainingBudget *int, singleLimit ...int64) []agent.FileInput {
	if len(files) == 0 {
		return nil
	}
	singleMax := int(limits.Default().AttachmentTextPreviewBytes)
	if len(singleLimit) > 0 && singleLimit[0] > 0 {
		singleMax = int(singleLimit[0])
	}
	const truncatedNotice = "\n...（文件内容过长，已截断）"
	out := make([]agent.FileInput, 0, len(files))
	for _, f := range files {
		preview := ""
		if remainingBudget != nil && *remainingBudget > 0 {
			limit := min(*remainingBudget, singleMax)
			needNotice := int64(len(f.Data)) < f.Size || len(f.Data) > limit
			clipBudget := limit
			if needNotice && limit > len(truncatedNotice) {
				clipBudget = limit - len(truncatedNotice)
			}
			if len(f.Data) > clipBudget {
				cut := clipBudget
				for cut > 0 && !utf8.RuneStart(f.Data[cut]) {
					cut--
				}
				f.Data = f.Data[:cut]
			}
			if isReadableTextAttachment(f) {
				preview = string(f.Data)
				if needNotice && limit > len(truncatedNotice) {
					preview += truncatedNotice
				}
				*remainingBudget -= len(preview)
			}
		}
		out = append(out, agent.FileInput{
			Name:        f.Name,
			MIMEType:    f.MIMEType,
			Size:        int(f.Size),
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
	// Generic application/octet-stream (or empty) UTF-8 text without control characters in inspected prefix.
	if mt == "" || mt == "application/octet-stream" {
		for _, b := range f.Data {
			if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
				return false
			}
		}
		return true
	}
	return false
}
