//go:build windows

package host

import "testing"

func TestWindowsCallbacksDoNotExhaustSlots(t *testing.T) {
	// Go on Windows enforces a process-wide limit of 2000 syscall.NewCallback slots.
	// Repeated display and window enumeration must reuse fixed package callbacks.
	for i := range 2200 {
		if _, err := enumDisplays(); err != nil {
			t.Fatalf("enumDisplays failed on iteration %d: %v", i, err)
		}
		if _, err := ListWindows(t.Context(), "", false); err != nil {
			t.Fatalf("ListWindows failed on iteration %d: %v", i, err)
		}
	}
}
