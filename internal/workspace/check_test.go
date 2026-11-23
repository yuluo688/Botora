package workspace

import (
	"strings"
	"testing"
)

// A small MVP module which exports memory and check(ptr, len). The test
// module's function body is all that changes between cases.
func testModule(memoryPages byte, code ...byte) []byte {
	mod := []byte{
		0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
		1, 7, 1, 0x60, 2, 0x7f, 0x7f, 1, 0x7f,
		3, 2, 1, 0,
		5, 3, 1, 0, memoryPages,
		7, 18, 2, 6, 'm', 'e', 'm', 'o', 'r', 'y', 2, 0, 5, 'c', 'h', 'e', 'c', 'k', 0, 0,
		10, byte(4 + len(code)), 1, byte(2 + len(code)), 0,
	}
	return append(append(mod, code...), 0x0b)
}

func TestCheckModuleIsolatedMemoryAndABI(t *testing.T) {
	// local.get 0; i32.load8_u align=0 offset=0; i32.const 65; i32.ne
	mod := testModule(1, 0x20, 0, 0x2d, 0, 0, 0x41, 0xc1, 0, 0x47)
	for _, v := range []struct {
		data   string
		status uint32
	}{{"A test", 0}, {"B test", 1}} {
		r, err := runCheck(t.Context(), mod, []byte(v.data))
		if err != nil || r.Status != v.status || len(r.InputSHA256) != 64 || len(r.ModuleSHA256) != 64 {
			t.Fatal(r, err)
		}
	}
	if _, err := runCheck(t.Context(), testModule(65, 0x41, 0), nil); err == nil {
		t.Fatal("accepted initial memory above budget")
	}
	// A valid module with an import of an external function, never linked.
	imported := append([]byte{}, mod[:17]...)
	imported = append(imported, 2, 7, 1, 1, 'h', 1, 'f', 0, 0)
	imported = append(imported, mod[17:]...)
	for i := 17 + 9; i < len(imported)-7; i++ {
		if string(imported[i:i+5]) == "check" {
			imported[i+6] = 1
			break
		}
	}
	if _, err := runCheck(t.Context(), imported, nil); err == nil || !strings.Contains(err.Error(), "不得导入") {
		t.Fatal("did not reject host imports", err)
	}
}

func TestCheckLoopStopsAtDeadline(t *testing.T) {
	// loop; br 0; end; i32.const 0
	if _, err := runCheck(t.Context(), testModule(1, 0x03, 0x40, 0x0c, 0, 0x0b, 0x41, 0), nil); err == nil || !strings.Contains(err.Error(), "2 秒") {
		t.Fatal("loop did not stop on deadline", err)
	}
}
