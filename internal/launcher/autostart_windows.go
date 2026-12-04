package launcher

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

const autoStartKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// AutoStart returns the registration function for the installed tray launcher.
func AutoStart(executable string) func(bool) error {
	if executable == "" {
		return nil
	}
	tray := filepath.Join(filepath.Dir(executable), "botora-tray.exe")
	if info, err := os.Stat(tray); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return func(enabled bool) error {
		return setAutoStart(autoStartKey, tray, enabled)
	}
}

func setAutoStart(path, tray string, enabled bool) error {
	const access = registry.SET_VALUE | registry.WOW64_64KEY
	const name = "Botora"
	if enabled {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, path, access)
		if err != nil {
			return err
		}
		defer key.Close()
		return key.SetStringValue(name, `"`+tray+`"`)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, access)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(name); !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
