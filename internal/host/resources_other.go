//go:build !windows && !linux && !darwin

package host

import "context"

type resourceGroups struct{}

func findResourceGroups() resourceGroups { return resourceGroups{} }

func (resourceGroups) memory() MemoryStatus             { return MemoryStatus{} }
func (resourceGroups) sample(context.Context) Resources { return Resources{} }
