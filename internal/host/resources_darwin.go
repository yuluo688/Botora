package host

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"

	"botora/internal/platform"
)

type resourceGroups struct{}

func findResourceGroups() resourceGroups { return resourceGroups{} }

func (resourceGroups) memory() MemoryStatus {
	return MemoryStatus{TotalBytes: platform.SystemMemoryBytes()}
}

func (g resourceGroups) sample(ctx context.Context) Resources {
	var r Resources
	if total := g.memory().TotalBytes; total > 0 {
		if out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output(); err == nil {
			if available, ok := availableMemoryDarwin(string(out)); ok {
				r.Memory = buildMemoryStatus(total, min(total, available))
			}
		}
	}
	if out, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg").Output(); err == nil {
		var load float64
		if n, _ := fmt.Sscanf(string(out), "{ %f", &load); n == 1 {
			r.CPULoad = load / float64(runtime.GOMAXPROCS(0))
		}
	}
	return r
}
