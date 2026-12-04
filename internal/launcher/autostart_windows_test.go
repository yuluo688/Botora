package launcher

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestSetAutoStart(t *testing.T) {
	keyPath := fmt.Sprintf(`Software\BotoraAutoStartTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	const tray = `C:\Users\Test User\Botora\botora-tray.exe`
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, keyPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
			t.Error(err)
		}
	})
	if err := setAutoStart(keyPath, tray, true); err != nil {
		t.Fatal(err)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if command, _, err := key.GetStringValue("Botora"); err != nil || command != `"`+tray+`"` {
		t.Fatalf("startup command: %q, %v", command, err)
	}
	for range 2 {
		if err := setAutoStart(keyPath, tray, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := key.GetStringValue("Botora"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("startup command was not removed: %v", err)
	}
}
