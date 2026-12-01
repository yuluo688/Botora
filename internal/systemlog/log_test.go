package systemlog

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
)

func TestLogCollectionAndRotation(t *testing.T) {
	log := New(t.TempDir())
	write := func(message string) {
		t.Helper()
		if _, err := io.WriteString(log, message); err != nil {
			t.Fatal(err)
		}
	}
	configure := func(enabled bool) {
		t.Helper()
		if err := log.Configure(enabled, nil); err != nil {
			t.Fatal(err)
		}
	}
	write("disabled by default\n")
	if _, err := os.Stat(log.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled log created a file: %v", err)
	}
	configure(true)
	write(string(bytes.Repeat([]byte("a"), maxLogBytes-1)) + "\n")
	write("rotated\n")
	persistErr := errors.New("storage failure")
	if err := log.Configure(false, func() error { return persistErr }); !errors.Is(err, persistErr) {
		t.Fatalf("unexpected persistence error: %v", err)
	}
	write("still enabled\n")
	configure(false)
	write("disabled\n")
	if _, err := log.Snapshot(); !errors.Is(err, ErrDisabled) {
		t.Fatalf("snapshot while disabled: %v", err)
	}
	configure(true)
	data, err := log.Snapshot()
	if err != nil || len(data) != maxLogBytes+len("rotated\nstill enabled\n") || !bytes.HasSuffix(data, []byte("rotated\nstill enabled\n")) {
		t.Fatalf("unexpected log snapshot: %d bytes, %v", len(data), err)
	}
}
