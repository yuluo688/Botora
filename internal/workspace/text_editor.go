package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"botora/internal/limits"
)

var ErrTextChanged = errors.New("原文件已变化，请重新查看后再保存")

func editableText(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ValidPath(path) && (ext == ".txt" || ext == ".md")
}

// ReadEditorText retains exact bytes, including line endings, in the version using the default limit.
func ReadEditorText(dir, bot, path string) (string, string, error) {
	return ReadEditorTextWithLimit(dir, bot, path, limits.Default().WorkspaceTextEditorMaxBytes)
}

// ReadEditorTextWithLimit opens the workspace file directly and rejects oversized files before loading into memory.
func ReadEditorTextWithLimit(dir, bot, path string, maxBytes int64) (string, string, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().WorkspaceTextEditorMaxBytes
	}
	if !editableText(path) {
		return "", "", ErrFile
	}
	f, info, err := OpenDownloadFile(dir, bot, path, maxBytes)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if info.Size() > maxBytes {
		return "", "", ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", "", err
	}
	if int64(len(data)) > maxBytes || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", "", ErrFile
	}
	hash := sha256.Sum256(data)
	return string(data), hex.EncodeToString(hash[:]), nil
}

// SaveEditorCopy never writes the original.
func SaveEditorCopy(dir, bot, source, version, name, content string) error {
	d := limits.Default()
	return SaveEditorCopyWithLimit(dir, bot, source, version, name, content, d.WorkspaceTextEditorMaxBytes, d.WorkspaceFileMaxBytes)
}

// SaveEditorCopyWithLimit verifies source version and writes a non-overwriting copy under configurable caps.
func SaveEditorCopyWithLimit(dir, bot, source, version, name, content string, maxEditorBytes, maxFileBytes int64) error {
	if maxEditorBytes <= 0 {
		maxEditorBytes = limits.Default().WorkspaceTextEditorMaxBytes
	}
	if maxFileBytes <= 0 {
		maxFileBytes = limits.Default().WorkspaceFileMaxBytes
	}
	if !editableText(source) || strings.ContainsAny(name, `/\`) || !editableText(name) || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return ErrFile
	}
	if int64(len(content)) > maxEditorBytes {
		return ErrTooLarge
	}
	_, actual, err := ReadEditorTextWithLimit(dir, bot, source, maxEditorBytes)
	if err != nil {
		return err
	}
	if actual != version {
		return ErrTextChanged
	}
	parent := ""
	if i := strings.LastIndexByte(source, '/'); i >= 0 {
		parent = source[:i+1]
	}
	return UploadFileFromReader(dir, bot, parent+name, strings.NewReader(content), int64(len(content)), maxFileBytes)
}

// ReadTextChunk reads a bounded UTF-8 segment starting at offsetBytes without loading large files into RAM.
func ReadTextChunk(dir, bot, path string, offsetBytes, chunkMaxBytes, fileMaxBytes int64) (content string, totalSize, nextOffset int64, hasMore bool, err error) {
	if chunkMaxBytes <= 0 {
		chunkMaxBytes = limits.Default().WorkspaceToolReadMaxBytes
	}
	if fileMaxBytes <= 0 {
		fileMaxBytes = limits.Default().WorkspaceFileMaxBytes
	}
	f, info, err := OpenDownloadFile(dir, bot, path, fileMaxBytes)
	if err != nil {
		return "", 0, 0, false, err
	}
	defer f.Close()
	totalSize = info.Size()
	if offsetBytes < 0 || offsetBytes > totalSize {
		return "", totalSize, 0, false, errors.New("请使用上次结果返回的下一段文件偏移量")
	}
	if offsetBytes == totalSize {
		return "", totalSize, totalSize, false, nil
	}
	if _, err := f.Seek(offsetBytes, io.SeekStart); err != nil {
		return "", totalSize, 0, false, err
	}
	readCap := min(chunkMaxBytes+4, totalSize-offsetBytes)
	raw, err := io.ReadAll(io.LimitReader(f, readCap))
	if err != nil {
		return "", totalSize, 0, false, err
	}
	if len(raw) > 0 && !utf8.RuneStart(raw[0]) {
		return "", totalSize, 0, false, errors.New("请使用上次结果返回的下一段文件偏移量")
	}
	for i := range raw {
		if raw[i] == 0 {
			return "", totalSize, 0, false, errors.New("该文件不是可直接读取的 UTF-8 文本")
		}
	}
	end := min(int(chunkMaxBytes), len(raw))
	if offsetBytes+int64(end) < totalSize {
		for end > 0 && !utf8.RuneStart(raw[end]) {
			end--
		}
		if end == 0 && len(raw) > 0 {
			// Single UTF-8 rune boundary spans right past chunkMaxBytes; include full valid prefix up to RuneStart.
			end = len(raw)
		}
	}
	chunk := raw[:end]
	if !utf8.Valid(chunk) {
		return "", totalSize, 0, false, errors.New("该文件不是可直接读取的 UTF-8 文本")
	}
	next := offsetBytes + int64(len(chunk))
	return string(chunk), totalSize, next, next < totalSize, nil
}
