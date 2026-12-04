package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func DataDir() (string, error) {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, "Botora"), nil
		}
	}
	if runtime.GOOS == "linux" {
		if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
			return filepath.Join(dir, "botora"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "botora"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Botora"), nil
}

func BrowserPath(override string) (string, error) {
	if override != "" {
		path, err := exec.LookPath(override)
		if err != nil {
			return "", err
		}
		return filepath.Abs(path)
	}
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
			if root == "" {
				continue
			}
			for _, relative := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`} {
				path := filepath.Join(root, relative)
				if st, err := os.Stat(path); err == nil && !st.IsDir() {
					return path, nil
				}
			}
		}
	} else {
		for _, candidate := range []string{"chromium", "chromium-browser", "google-chrome", "chrome", "chrome-headless-shell", "microsoft-edge"} {
			if path, err := exec.LookPath(candidate); err == nil {
				return filepath.Abs(path)
			}
		}
		if runtime.GOOS == "darwin" {
			appDirs := []string{"/Applications"}
			if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
				appDirs = append(appDirs, filepath.Join(home, "Applications"))
			}
			for _, dir := range appDirs {
				for _, app := range []string{"Google Chrome", "Microsoft Edge", "Chromium", "Google Chrome for Testing"} {
					path := filepath.Join(dir, app+".app", "Contents", "MacOS", app)
					if exe, err := exec.LookPath(path); err == nil {
						return exe, nil
					}
				}
			}
		}
	}
	return "", errors.New("找不到兼容的浏览器，请安装 Chrome、Edge 或 Chromium")
}
