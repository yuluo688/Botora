//go:build linux

package host

import (
	"context"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func collectPlatformStatus(ctx context.Context, st *Status) {
	st.CPUModel = readCPUModel()
	st.UptimeSeconds = readUptimeSeconds()
	st.LoadAvg = readLoadAvg()
	st.Memory = readMemoryStatus()
	st.Disks = readDiskStatuses()
	st.TopMemoryProcesses = readTopMemoryProcesses(5)
	if pct, ok := sampleCPUUsage(ctx); ok {
		st.CPUUsagePercent = &pct
	}
}

func readCPUModel() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Hardware") {
			if _, val, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(val)
			}
		}
	}
	return ""
}

func readUptimeSeconds() uint64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || v < 0 {
		return 0
	}
	return uint64(v)
}

func readLoadAvg() *LoadAvg {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return nil
	}
	l1, err1 := strconv.ParseFloat(fields[0], 64)
	l5, err2 := strconv.ParseFloat(fields[1], 64)
	l15, err3 := strconv.ParseFloat(fields[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}
	return &LoadAvg{Load1: round2(l1), Load5: round2(l5), Load15: round2(l15)}
}

func readMemoryStatus() MemoryStatus {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return MemoryStatus{}
	}
	var totalKB, availKB, freeKB, buffersKB, cachedKB uint64
	hasAvail := false
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB = v
		case "MemAvailable:":
			availKB = v
			hasAvail = true
		case "MemFree:":
			freeKB = v
		case "Buffers:":
			buffersKB = v
		case "Cached:":
			cachedKB = v
		}
	}
	if !hasAvail {
		availKB = freeKB + buffersKB + cachedKB
	}
	return buildMemoryStatus(totalKB*1024, availKB*1024)
}

func readProcStatCPU() (idle, total uint64, ok bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	for i, f := range fields[1:] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += v
		if i == 3 || i == 4 {
			idle += v
		}
	}
	return idle, total, true
}

func sampleCPUUsage(ctx context.Context) (float64, bool) {
	i1, t1, ok := readProcStatCPU()
	if !ok {
		return 0, false
	}
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, false
	case <-timer.C:
	}
	i2, t2, ok := readProcStatCPU()
	if !ok || t2 <= t1 || i2 < i1 {
		return 0, false
	}
	totalDelta := t2 - t1
	idleDelta := i2 - i1
	if totalDelta < idleDelta {
		return 0, false
	}
	usage := float64(totalDelta-idleDelta) * 100 / float64(totalDelta)
	return round1(usage), true
}

func readDiskStatuses() []DiskStatus {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		var st syscall.Statfs_t
		if syscall.Statfs("/", &st) == nil && st.Blocks > 0 {
			return []DiskStatus{buildDiskStatus("/", st.Blocks*uint64(st.Bsize), st.Bavail*uint64(st.Bsize))}
		}
		return nil
	}
	seenDev := make(map[string]bool)
	seenMount := make(map[string]bool)
	var disks []DiskStatus
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		dev, mount, fstype := fields[0], fields[1], fields[2]
		if !strings.HasPrefix(dev, "/") && fstype != "zfs" && fstype != "btrfs" {
			continue
		}
		if seenDev[dev] || seenMount[mount] {
			continue
		}
		var st syscall.Statfs_t
		if syscall.Statfs(mount, &st) != nil || st.Blocks == 0 {
			continue
		}
		seenDev[dev] = true
		seenMount[mount] = true
		disks = append(disks, buildDiskStatus(mount, st.Blocks*uint64(st.Bsize), st.Bavail*uint64(st.Bsize)))
	}
	return disks
}

func readTopMemoryProcesses(limit int) []ProcessStatus {
	if limit <= 0 {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	pageSize := uint64(os.Getpagesize())
	type procItem struct {
		pid  int
		name string
		rss  uint64
	}
	var items []procItem
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		statm, err := os.ReadFile("/proc/" + entry.Name() + "/statm")
		if err != nil {
			continue
		}
		fields := strings.Fields(string(statm))
		if len(fields) < 2 {
			continue
		}
		rssPages, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || rssPages == 0 {
			continue
		}
		comm, err := os.ReadFile("/proc/" + entry.Name() + "/comm")
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(comm))
		if name == "" {
			continue
		}
		items = append(items, procItem{pid: pid, name: name, rss: rssPages * pageSize})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].rss != items[j].rss {
			return items[i].rss > items[j].rss
		}
		return items[i].pid < items[j].pid
	})
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]ProcessStatus, 0, len(items))
	for _, it := range items {
		out = append(out, ProcessStatus{
			PID:      it.pid,
			Name:     it.name,
			MemoryMB: round1(float64(it.rss) / (1024 * 1024)),
		})
	}
	return out
}
