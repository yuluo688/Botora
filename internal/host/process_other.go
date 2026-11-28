//go:build !windows

package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func listProcessesPlatform(ctx context.Context) ([]ProcessDetail, error) {
	if runtime.GOOS == "linux" {
		entries, err := os.ReadDir("/proc")
		if err == nil {
			pageSize := uint64(os.Getpagesize())
			var out []ProcessDetail
			for _, entry := range entries {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if !entry.IsDir() {
					continue
				}
				pid, err := strconv.Atoi(entry.Name())
				if err != nil || pid <= 0 {
					continue
				}
				comm, err := os.ReadFile("/proc/" + entry.Name() + "/comm")
				if err != nil {
					continue
				}
				var memMB float64
				if statm, err := os.ReadFile("/proc/" + entry.Name() + "/statm"); err == nil {
					fields := strings.Fields(string(statm))
					if len(fields) >= 2 {
						if rssPages, pErr := strconv.ParseUint(fields[1], 10, 64); pErr == nil {
							memMB = round1(float64(rssPages*pageSize) / (1024 * 1024))
						}
					}
				}
				exePath, _ := os.Readlink("/proc/" + entry.Name() + "/exe")
				out = append(out, ProcessDetail{
					PID:      pid,
					Name:     strings.TrimSpace(string(comm)),
					MemoryMB: memMB,
					ExePath:  filepath.Clean(exePath),
				})
			}
			return out, nil
		}
	}
	out, err := exec.CommandContext(ctx, "ps", "-A", "-ww", "-o", "pid=", "-o", "ppid=", "-o", "rss=", "-o", "comm=").Output()
	if err != nil {
		return nil, err
	}
	var list []ProcessDetail
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, _ := strconv.Atoi(fields[1])
		rssKB, _ := strconv.ParseFloat(fields[2], 64)
		if err1 != nil || pid <= 0 {
			continue
		}
		entry := ProcessDetail{
			PID:       pid,
			ParentPID: ppid,
			Name:      strings.Join(fields[3:], " "),
			MemoryMB:  round1(rssKB / 1024),
		}
		if runtime.GOOS == "darwin" && filepath.IsAbs(entry.Name) {
			entry.ExePath = entry.Name
			entry.Name = filepath.Base(entry.ExePath)
		}
		list = append(list, entry)
	}
	return list, nil
}

func killPIDPlatform(ctx context.Context, pid int, force bool) (ProcessDetail, error) {
	detail := ProcessDetail{PID: pid}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(pid, sig); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return detail, errors.New("进程不存在或已退出")
		}
		return detail, err
	}
	if !force {
		time.Sleep(300 * time.Millisecond)
		if syscall.Kill(pid, 0) == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	return detail, nil
}
