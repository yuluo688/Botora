package platform

import (
	"os"
	"path/filepath"
	"runtime"
)

// PathWithinDir reports whether path is dir or a descendant, even if path does
// not exist yet. Callers can resolve symlinks first when checking containment.
func PathWithinDir(path, dir string) bool {
	if dir == "" {
		return false
	}
	if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
		return true
	}
	if runtime.GOOS != "darwin" {
		return false
	}
	// APFS volumes can differ in case sensitivity. Compare directory identity
	// to recognize alternate spellings without treating distinct paths as equal.
	root, err := os.Stat(dir)
	if err != nil || !root.IsDir() {
		return false
	}
	for path = filepath.Clean(path); ; path = filepath.Dir(path) {
		if info, err := os.Stat(path); err == nil && os.SameFile(root, info) {
			return true
		}
		if filepath.Dir(path) == path {
			return false
		}
	}
}
