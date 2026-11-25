package host

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
)

const (
	defaultProcessLimit = 60
	maxProcessLimit     = 200
)

// ProcessDetail describes a running OS process.
type ProcessDetail struct {
	PID       int     `json:"pid"`
	ParentPID int     `json:"parent_pid,omitempty"`
	Name      string  `json:"name"`
	MemoryMB  float64 `json:"memory_mb"`
	ExePath   string  `json:"exe_path,omitempty"`
}

// KillProcessResult reports the result of terminating OS process(es).
type KillProcessResult struct {
	Killed []ProcessDetail `json:"killed"`
	Count  int             `json:"count"`
}

// ListProcesses returns running processes filtered and sorted by memory, pid, or name.
func ListProcesses(ctx context.Context, filter, sortBy string, limit int) ([]ProcessDetail, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultProcessLimit
	} else if limit > maxProcessLimit {
		limit = maxProcessLimit
	}
	procs, err := listProcessesPlatform(ctx)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle != "" {
		filtered := procs[:0]
		for _, p := range procs {
			if strings.Contains(strings.ToLower(p.Name), needle) ||
				strings.Contains(strings.ToLower(p.ExePath), needle) {
				filtered = append(filtered, p)
			}
		}
		procs = filtered
	}
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "pid":
		sort.Slice(procs, func(i, j int) bool { return procs[i].PID < procs[j].PID })
	case "name":
		sort.Slice(procs, func(i, j int) bool {
			ni, nj := strings.ToLower(procs[i].Name), strings.ToLower(procs[j].Name)
			if ni != nj {
				return ni < nj
			}
			return procs[i].PID < procs[j].PID
		})
	default:
		sort.Slice(procs, func(i, j int) bool {
			if procs[i].MemoryMB != procs[j].MemoryMB {
				return procs[i].MemoryMB > procs[j].MemoryMB
			}
			return procs[i].PID < procs[j].PID
		})
	}
	if len(procs) > limit {
		procs = procs[:limit]
	}
	return procs, nil
}

// KillProcess terminates a process by PID or exact name, protecting BotHub and critical PIDs.
func KillProcess(ctx context.Context, pid int, name string, force bool) (KillProcessResult, error) {
	if err := ctx.Err(); err != nil {
		return KillProcessResult{}, err
	}
	name = strings.TrimSpace(name)
	if pid <= 0 && name == "" {
		return KillProcessResult{}, errors.New("请提供 pid 或 name")
	}
	selfPID := os.Getpid()
	if pid > 0 {
		if pid <= 4 || pid == selfPID {
			return KillProcessResult{}, errors.New("出于系统保护，拒绝结束系统核心进程或 BotHub 自身进程")
		}
		p, err := killPIDPlatform(ctx, pid, force)
		if err != nil {
			return KillProcessResult{}, err
		}
		return KillProcessResult{Killed: []ProcessDetail{p}, Count: 1}, nil
	}

	all, err := listProcessesPlatform(ctx)
	if err != nil {
		return KillProcessResult{}, err
	}
	lowerName := strings.ToLower(name)
	var targets []ProcessDetail
	for _, p := range all {
		if p.PID <= 4 || p.PID == selfPID {
			continue
		}
		pn := strings.ToLower(p.Name)
		if pn == lowerName || strings.TrimSuffix(pn, ".exe") == strings.TrimSuffix(lowerName, ".exe") {
			targets = append(targets, p)
		}
	}
	if len(targets) == 0 {
		return KillProcessResult{}, errors.New("未找到匹配的运行中进程")
	}
	if len(targets) > 16 {
		return KillProcessResult{}, errors.New("匹配进程数量过多（超过 16 个），请改用精确 pid 结束")
	}
	var killed []ProcessDetail
	for _, target := range targets {
		p, kErr := killPIDPlatform(ctx, target.PID, force)
		if kErr != nil {
			return KillProcessResult{Killed: killed, Count: len(killed)}, kErr
		}
		killed = append(killed, p)
	}
	return KillProcessResult{Killed: killed, Count: len(killed)}, nil
}
