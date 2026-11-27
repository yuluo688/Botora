package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"botora/internal/botid"
)

const MaxFileDownload = 8 << 20

var ErrFileExists = errors.New("文件已存在，不会覆盖")

// CreateDirectory creates a single new directory below an anchored parent.
// It never follows a supplied name as a path or replaces an existing entry.
func CreateDirectory(dir, bot, parent, name string) error {
	if name == "" || strings.ContainsAny(name, `/\`) || !ValidPath(name) {
		return ErrFile
	}
	path := name
	if parent != "" {
		path = parent + "/" + name
	}
	if !ValidPath(path) {
		return ErrFile
	}
	root, err := directory(dir, bot, parent)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Mkdir(name, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrFileExists
		}
		return err
	}
	return nil
}

type Entry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Size      int64  `json:"size,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// descend opens each actual directory relative to its already anchored parent.
// The identity check rejects a symlink or directory replacement during open.
func descend(root *os.Root, name string) (*os.Root, error) {
	before, err := root.Lstat(name)
	if err != nil || !before.IsDir() {
		return nil, ErrFile
	}
	next, err := root.OpenRoot(name)
	if err != nil {
		return nil, ErrFile
	}
	after, err := next.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		next.Close()
		return nil, ErrFile
	}
	return next, nil
}

func directory(dir, bot, path string) (*os.Root, error) {
	if !botid.Valid(bot) || path != "" && !ValidPath(path) {
		return nil, ErrFile
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrFile
	}
	parts := []string{"bots", bot, "workspace"}
	if path != "" {
		parts = append(parts, strings.Split(path, "/")...)
	}
	for _, part := range parts {
		next, e := descend(root, part)
		root.Close()
		if e != nil {
			return nil, e
		}
		root = next
	}
	return root, nil
}

// ListFiles excludes hidden, sensitive-looking and symbolic-link entries.
func ListFiles(dir, bot, path string) ([]Entry, error) {
	root, err := directory(dir, bot, path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return nil, ErrFile
	}
	defer f.Close()
	infos, err := f.ReadDir(501)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, ErrFile
	}
	if len(infos) > 500 {
		return nil, errors.New("目录超过 500 项，无法安全列出")
	}
	entries := make([]Entry, 0, len(infos))
	for _, entry := range infos {
		name := entry.Name()
		rel := name
		if path != "" {
			rel = path + "/" + name
		}
		if !ValidPath(rel) {
			continue
		}
		info, e := root.Lstat(name)
		if e != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		entries = append(entries, Entry{
			Name:      name,
			Path:      rel,
			Directory: info.IsDir(),
			Size:      info.Size(),
			UpdatedAt: info.ModTime().UTC().Format(time.RFC3339Nano),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Directory != entries[j].Directory {
			return entries[i].Directory
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// ListAllFiles collects entries across a Bot's workspace subdirectories up to a safe bound.
func ListAllFiles(dir, bot string) []Entry {
	const (
		maxDepth   = 3
		maxEntries = 200
	)
	var out []Entry
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		if depth > maxDepth || len(out) >= maxEntries {
			return
		}
		items, err := ListFiles(dir, bot, rel)
		if err != nil {
			return
		}
		for _, item := range items {
			out = append(out, item)
			if len(out) >= maxEntries {
				return
			}
			if item.Directory && depth < maxDepth {
				walk(item.Path, depth+1)
			}
		}
	}
	walk("", 0)
	if out == nil {
		return []Entry{}
	}
	return out
}

// DownloadFile copies a stable ordinary file without interpreting its contents.
func DownloadFile(dir, bot, path string) ([]byte, error) {
	if !ValidPath(path) {
		return nil, ErrFile
	}
	parent, name := "", path
	if n := strings.LastIndexByte(path, '/'); n >= 0 {
		parent, name = path[:n], path[n+1:]
	}
	root, err := directory(dir, bot, parent)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > MaxFileDownload {
		return nil, ErrFile
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, ErrFile
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, ErrFile
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileDownload+1))
	if err != nil || len(data) > MaxFileDownload {
		return nil, ErrFile
	}
	after, err := f.Stat()
	if err != nil || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) || int64(len(data)) != opened.Size() {
		return nil, ErrFile
	}
	return data, nil
}

func FileName(path string) string { return filepath.Base(path) }

// UploadFile publishes a complete staged file with a no-replace hard link.
// The hidden staging name is created exclusively within the anchored target
// directory and never overwrites or removes an existing user file.
func UploadFile(dir, bot, path string, data []byte) error {
	if !ValidPath(path) || len(data) > MaxFileDownload {
		return ErrFile
	}
	parent, name := "", path
	if n := strings.LastIndexByte(path, '/'); n >= 0 {
		parent, name = path[:n], path[n+1:]
	}
	root, err := directory(dir, bot, parent)
	if err != nil {
		return err
	}
	defer root.Close()
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	tmp := ".botora-upload-" + hex.EncodeToString(nonce[:])
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	n, writeErr := f.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err = root.Link(tmp, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrFileExists
		}
		return err
	}
	return nil
}
