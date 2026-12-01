package host

import "context"

type resourceGroups struct{}

func findResourceGroups() resourceGroups { return resourceGroups{} }

func (resourceGroups) memory() MemoryStatus {
	ms, ok := readMemoryCounters()
	if !ok {
		return MemoryStatus{}
	}
	return buildMemoryStatus(ms.totalPhys, min(ms.availPhys, ms.availPageFile))
}

func (g resourceGroups) sample(ctx context.Context) Resources {
	cpu, _ := sampleCPUUsage(ctx)
	return Resources{Memory: g.memory(), CPULoad: cpu / 100}
}
