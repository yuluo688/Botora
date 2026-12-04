//go:build linux

package platform

import (
	"os"
	"strconv"
	"strings"
)

// SystemMemoryBytes returns total physical RAM detected on Linux, or 0 if unavailable.
func SystemMemoryBytes() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			kb, err := strconv.ParseUint(fields[1], 10, 64)
			if err == nil {
				return kb * 1024
			}
		}
		break
	}
	return 0
}
