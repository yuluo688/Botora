package host

import (
	"context"
	"runtime"
)

// Resources is the small subset of host telemetry used for admission decisions.
type Resources struct {
	Memory  MemoryStatus
	CPUs    float64
	CPULoad float64 // fraction of available CPU capacity
}

type ResourceSampler struct {
	groups resourceGroups
}

func NewResourceSampler() *ResourceSampler {
	return &ResourceSampler{groups: findResourceGroups()}
}

func (s *ResourceSampler) Sample(ctx context.Context) Resources {
	resources := s.groups.sample(ctx)
	if resources.CPUs <= 0 {
		resources.CPUs = float64(runtime.GOMAXPROCS(0))
	}
	return resources
}

func (s *ResourceSampler) Memory() MemoryStatus { return s.groups.memory() }
