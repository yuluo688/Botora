// Package host implements local host status inspection, file access, command
// risk classification, and bounded command execution.
package host

import (
	"context"
	"math"
	"os"
	"os/user"
	"runtime"
)

type LoadAvg struct {
	Load1  float64 `json:"load_1m"`
	Load5  float64 `json:"load_5m"`
	Load15 float64 `json:"load_15m"`
}

type MemoryStatus struct {
	TotalBytes     uint64  `json:"total_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	UsedPercent    float64 `json:"used_percent"`
	TotalGiB       float64 `json:"total_gib"`
	UsedGiB        float64 `json:"used_gib"`
	AvailableGiB   float64 `json:"available_gib"`
}

type DiskStatus struct {
	Mount       string  `json:"mount"`
	TotalBytes  uint64  `json:"total_bytes"`
	FreeBytes   uint64  `json:"free_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	UsedPercent float64 `json:"used_percent"`
	TotalGiB    float64 `json:"total_gib"`
	UsedGiB     float64 `json:"used_gib"`
	FreeGiB     float64 `json:"free_gib"`
}

type ProcessStatus struct {
	PID      int     `json:"pid"`
	Name     string  `json:"name"`
	MemoryMB float64 `json:"memory_mb"`
}

type Status struct {
	OS                 string          `json:"os"`
	Arch               string          `json:"arch"`
	Hostname           string          `json:"hostname"`
	Username           string          `json:"username"`
	PID                int             `json:"pid"`
	NumCPU             int             `json:"num_cpu"`
	CPUModel           string          `json:"cpu_model,omitempty"`
	CPUUsagePercent    *float64        `json:"cpu_usage_percent,omitempty"`
	LoadAvg            *LoadAvg        `json:"load_avg,omitempty"`
	UptimeSeconds      uint64          `json:"uptime_seconds,omitempty"`
	Memory             MemoryStatus    `json:"memory"`
	Disks              []DiskStatus    `json:"disks,omitempty"`
	TopMemoryProcesses []ProcessStatus `json:"top_memory_processes,omitempty"`
	DefaultWorkspace   string          `json:"default_workspace,omitempty"`
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func bytesToGiB(b uint64) float64 {
	return round2(float64(b) / (1024 * 1024 * 1024))
}

func buildMemoryStatus(total, available uint64) MemoryStatus {
	var used uint64
	if total >= available {
		used = total - available
	}
	var pct float64
	if total > 0 {
		pct = round1(float64(used) * 100 / float64(total))
	}
	return MemoryStatus{
		TotalBytes:     total,
		AvailableBytes: available,
		UsedBytes:      used,
		UsedPercent:    pct,
		TotalGiB:       bytesToGiB(total),
		UsedGiB:        bytesToGiB(used),
		AvailableGiB:   bytesToGiB(available),
	}
}

func buildDiskStatus(mount string, total, free uint64) DiskStatus {
	var used uint64
	if total >= free {
		used = total - free
	}
	var pct float64
	if total > 0 {
		pct = round1(float64(used) * 100 / float64(total))
	}
	return DiskStatus{
		Mount:       mount,
		TotalBytes:  total,
		FreeBytes:   free,
		UsedBytes:   used,
		UsedPercent: pct,
		TotalGiB:    bytesToGiB(total),
		UsedGiB:     bytesToGiB(used),
		FreeGiB:     bytesToGiB(free),
	}
}

// GetStatus returns a bounded snapshot of the current host's OS, CPU, RAM, and disks.
func GetStatus(ctx context.Context, defaultWorkspace string) (Status, error) {
	hostname, _ := os.Hostname()
	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	st := Status{
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		Hostname:         hostname,
		Username:         username,
		PID:              os.Getpid(),
		NumCPU:           runtime.NumCPU(),
		DefaultWorkspace: defaultWorkspace,
	}
	collectPlatformStatus(ctx, &st)
	return st, nil
}
