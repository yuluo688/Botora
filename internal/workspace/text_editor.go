package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const MaxEditorBytes = 32 << 10

var ErrTextChanged = errors.New("原文件已变化，请重新查看后再保存")

func editableText(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ValidPath(path) && (ext == ".txt" || ext == ".md")
}

// ReadEditorText retains exact bytes, including line endings, in the version.
func ReadEditorText(dir, bot, path string) (string, string, error) {
	if !editableText(path) {
		return "", "", ErrFile
	}
	data, err := DownloadFile(dir, bot, path)
	if err != nil || len(data) > MaxEditorBytes || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", "", ErrFile
	}
	hash := sha256.Sum256(data)
	return string(data), hex.EncodeToString(hash[:]), nil
}

// SaveEditorCopy never writes the original. The version check detects changes
// observed before copying, but cannot serialize unrelated filesystem writers.
func SaveEditorCopy(dir, bot, source, version, name, content string) error {
	if !editableText(source) || strings.ContainsAny(name, `/\`) || !editableText(name) || len(content) > MaxEditorBytes || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return ErrFile
	}
	_, actual, err := ReadEditorText(dir, bot, source)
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
	return UploadFile(dir, bot, parent+name, []byte(content))
}
