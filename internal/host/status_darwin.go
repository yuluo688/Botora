package host

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"botora/internal/platform"
	"golang.org/x/sys/unix"
)

func collectPlatformStatus(ctx context.Context, st *Status) {
	st.CPUModel, _ = unix.Sysctl("machdep.cpu.brand_string")
	if boot, err := unix.SysctlTimeval("kern.boottime"); err == nil && boot.Sec > 0 {
		st.UptimeSeconds = uint64(max(0, time.Now().Unix()-boot.Sec))
	}
	if out, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg").Output(); err == nil {
		var load LoadAvg
		if _, err := fmt.Sscanf(string(out), "{ %f %f %f }", &load.Load1, &load.Load5, &load.Load15); err == nil {
			st.LoadAvg = &load
		}
	}
	if total := platform.SystemMemoryBytes(); total > 0 {
		st.Memory = MemoryStatus{TotalBytes: total, TotalGiB: bytesToGiB(total)}
		if out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output(); err == nil {
			if available, ok := availableMemoryDarwin(string(out)); ok {
				st.Memory = buildMemoryStatus(total, min(total, available))
			}
		}
	}
	if dfOut, err := exec.CommandContext(ctx, "/bin/df", "-kP").Output(); err == nil {
		st.Disks = darwinParseDFDisks(string(dfOut))
	}
	if len(st.Disks) == 0 {
		home, _ := os.UserHomeDir()
		for _, path := range []string{st.DefaultWorkspace, home, "/"} {
			var info unix.Statfs_t
			if path != "" && unix.Statfs(path, &info) == nil && info.Blocks > 0 {
				size := uint64(info.Bsize)
				st.Disks = []DiskStatus{buildDiskStatus(unix.ByteSliceToString(info.Mntonname[:]), info.Blocks*size, info.Bavail*size)}
				break
			}
		}
	}
	if procs, err := ListProcesses(ctx, "", "memory", 5); err == nil {
		for _, p := range procs {
			st.TopMemoryProcesses = append(st.TopMemoryProcesses, ProcessStatus{PID: p.PID, Name: p.Name, MemoryMB: p.MemoryMB})
		}
	}
	st.CPUUsagePercent = darwinCPUUsage(ctx)
}

func darwinCPUUsage(ctx context.Context) *float64 {
	// top computes utilization from the delta between its two samples.
	cmd := exec.CommandContext(ctx, "/usr/bin/top", "-l", "2", "-s", "1", "-n", "0")
	cmd.Env = darwinReplaceEnv(cmd.Environ(), "LC_ALL", "C")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var latest string
	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.HasPrefix(line, "CPU usage:") {
			latest = line
		}
	}
	var user, system, idle float64
	if _, err := fmt.Sscanf(latest, "CPU usage: %f%% user, %f%% sys, %f%% idle", &user, &system, &idle); err != nil || idle < 0 || idle > 100 {
		return nil
	}
	usage := round1(100 - idle)
	return &usage
}

func availableMemoryDarwin(vmStat string) (uint64, bool) {
	// vm_stat reports kernel page size, which can differ from the process page
	// size under Rosetta. Include purgeable cache alongside free/inactive/speculative.
	_, details, ok := strings.Cut(vmStat, "(page size of ")
	if !ok {
		return 0, false
	}
	size, _, _ := strings.Cut(details, " ")
	pageSize, err := strconv.ParseUint(size, 10, 64)
	if err != nil || pageSize == 0 {
		return 0, false
	}
	var availablePages uint64
	var hasFree bool
	for line := range strings.SplitSeq(vmStat, "\n") {
		label, value, _ := strings.Cut(line, ":")
		switch label {
		case "Pages free", "Pages inactive", "Pages speculative", "Pages purgeable":
			pages, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(value), "."), 10, 64)
			if err != nil {
				return 0, false
			}
			availablePages += pages
			hasFree = hasFree || label == "Pages free"
		}
	}
	return availablePages * pageSize, hasFree
}
