package host

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type resourceGroups struct {
	memoryDirs, cpuDirs []string // leaf first, including the visible ancestors
	memoryV2, cpuV2     bool
	cpuAccountingDir    string // cgroup v1 may mount cpuacct separately
}

func findResourceGroups() resourceGroups {
	membership, _ := os.ReadFile("/proc/self/cgroup")
	mounts, _ := os.ReadFile("/proc/self/mountinfo")
	return parseResourceGroups(string(membership), string(mounts))
}

func parseResourceGroups(membership, mounts string) resourceGroups {
	paths := map[string]string{}
	for line := range strings.SplitSeq(membership, "\n") {
		fields := strings.SplitN(line, ":", 3)
		if len(fields) == 3 {
			for name := range strings.SplitSeq(fields[1], ",") {
				if filepath.Clean(fields[2]) == fields[2] && filepath.IsAbs(fields[2]) {
					paths[name] = fields[2]
				}
			}
		}
	}
	var groups resourceGroups
	for line := range strings.SplitSeq(mounts, "\n") {
		pre, post, ok := strings.Cut(line, " - ")
		left, right := strings.Fields(pre), strings.Fields(post)
		if !ok || len(left) < 5 || len(right) < 3 {
			continue
		}
		unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
		root, mount := unescape.Replace(left[3]), unescape.Replace(left[4])
		switch right[0] {
		case "cgroup2":
			if dirs := groupAncestors(root, mount, paths[""]); len(dirs) > 0 {
				if len(groups.memoryDirs) == 0 {
					groups.memoryDirs, groups.memoryV2 = dirs, true
				}
				if len(groups.cpuDirs) == 0 {
					groups.cpuDirs, groups.cpuV2 = dirs, true
				}
			}
		case "cgroup":
			for controller := range strings.SplitSeq(right[2], ",") {
				switch controller {
				case "memory":
					if dirs := groupAncestors(root, mount, paths[controller]); len(dirs) > 0 {
						groups.memoryDirs, groups.memoryV2 = dirs, false
					}
				case "cpu":
					if dirs := groupAncestors(root, mount, paths[controller]); len(dirs) > 0 {
						groups.cpuDirs, groups.cpuV2 = dirs, false
					}
				case "cpuacct":
					if dirs := groupAncestors(root, mount, paths[controller]); len(dirs) > 0 {
						groups.cpuAccountingDir = dirs[0]
					}
				}
			}
		}
	}
	return groups
}

func groupAncestors(root, mount, membership string) []string {
	if membership == "" {
		return nil
	}
	mount = filepath.Clean(mount)
	rel, err := filepath.Rel(root, membership)
	if err != nil {
		return nil
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		if membership != "/" {
			return nil
		}
		rel = "."
	}
	var dirs []string
	for dir := filepath.Join(mount, rel); ; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
		if dir == mount {
			return dirs
		}
	}
}

func groupNumber(dir, file string) (uint64, bool) {
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

func groupStat(dir, file, key string) uint64 {
	b, _ := os.ReadFile(filepath.Join(dir, file))
	for line := range strings.SplitSeq(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == key {
			value, _ := strconv.ParseUint(fields[1], 10, 64)
			return value
		}
	}
	return 0
}

func (g resourceGroups) memory() MemoryStatus {
	host := readMemoryStatus()
	total, available := host.TotalBytes, host.AvailableBytes
	limitFile, usageFile, reclaimable := "memory.limit_in_bytes", "memory.usage_in_bytes", "total_inactive_file"
	if g.memoryV2 {
		limitFile, usageFile, reclaimable = "memory.max", "memory.current", "inactive_file"
	}
	for _, dir := range g.memoryDirs {
		limit, limited := groupNumber(dir, limitFile)
		if !limited || limit >= 1<<60 {
			continue
		}
		usage, ok := groupNumber(dir, usageFile)
		if !ok {
			continue
		}
		usage -= min(usage, groupStat(dir, "memory.stat", reclaimable))
		free := limit - min(limit, usage)
		if total == 0 {
			total, available = max(1, limit), free
		} else {
			total, available = max(1, min(total, limit)), min(available, free)
		}
	}
	return buildMemoryStatus(total, min(total, available))
}

func (g resourceGroups) cpuQuota(dir string) float64 {
	var budget, period uint64
	if g.cpuV2 {
		b, _ := os.ReadFile(filepath.Join(dir, "cpu.max"))
		if fields := strings.Fields(string(b)); len(fields) == 2 {
			budget, _ = strconv.ParseUint(fields[0], 10, 64)
			period, _ = strconv.ParseUint(fields[1], 10, 64)
		}
	} else {
		budget, _ = groupNumber(dir, "cpu.cfs_quota_us")
		period, _ = groupNumber(dir, "cpu.cfs_period_us")
	}
	if period > 0 {
		return float64(budget) / float64(period)
	}
	return 0
}

func (g resourceGroups) cpuUsageMicros(index int, dir string) uint64 {
	if g.cpuV2 {
		return groupStat(dir, "cpu.stat", "usage_usec")
	}
	usage, ok := groupNumber(dir, "cpuacct.usage")
	if !ok && index == 0 && g.cpuAccountingDir != "" {
		usage, _ = groupNumber(g.cpuAccountingDir, "cpuacct.usage")
	}
	return usage / 1000
}

func (g resourceGroups) sample(ctx context.Context) Resources {
	cpus := float64(runtime.GOMAXPROCS(0))
	quotas := make([]float64, len(g.cpuDirs))
	for i, dir := range g.cpuDirs {
		quotas[i] = g.cpuQuota(dir)
		if quotas[i] > 0 {
			cpus = min(cpus, quotas[i])
		}
	}
	start := time.Now()
	counters := make([]uint64, len(g.cpuDirs))
	for i, dir := range g.cpuDirs {
		if i == 0 || quotas[i] > 0 {
			counters[i] = g.cpuUsageMicros(i, dir)
		}
	}
	cpu, _ := sampleCPUUsage(ctx)
	load := cpu / 100
	elapsed := max(1, time.Since(start).Microseconds())
	for i, dir := range g.cpuDirs {
		capacity := quotas[i]
		if i == 0 {
			capacity = cpus
		}
		if capacity == 0 {
			continue
		}
		used := g.cpuUsageMicros(i, dir)
		// Check the leaf and any bounded ancestor so busy sibling services
		// count against the CPU quota they share with this service.
		if used > counters[i] {
			load = max(load, float64(used-counters[i])/float64(elapsed)/capacity)
		}
	}
	return Resources{Memory: g.memory(), CPUs: cpus, CPULoad: load}
}
