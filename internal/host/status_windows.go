//go:build windows

package host

import (
	"context"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

type fileTime struct {
	lowDateTime  uint32
	highDateTime uint32
}

func (ft fileTime) uint64() uint64 {
	return uint64(ft.highDateTime)<<32 | uint64(ft.lowDateTime)
}

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGetTickCount64       = kernel32.NewProc("GetTickCount64")
	procGetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
)

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

func collectPlatformStatus(ctx context.Context, st *Status) {
	st.CPUModel = readCPUModel()
	st.UptimeSeconds = readUptimeSeconds()
	st.Memory = readMemoryStatus()
	st.Disks = readDiskStatuses()
	st.TopMemoryProcesses = readTopMemoryProcesses(5)
	if pct, ok := sampleCPUUsage(ctx); ok {
		st.CPUUsagePercent = &pct
	}
}

func readCPUModel() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	val, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

func readUptimeSeconds() uint64 {
	r1, _, _ := procGetTickCount64.Call()
	return uint64(r1) / 1000
}

func readMemoryCounters() (memoryStatusEx, bool) {
	var ms memoryStatusEx
	ms.length = uint32(unsafe.Sizeof(ms))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	return ms, r1 != 0
}

func readMemoryStatus() MemoryStatus {
	ms, ok := readMemoryCounters()
	if !ok {
		return MemoryStatus{}
	}
	return buildMemoryStatus(ms.totalPhys, ms.availPhys)
}

func readSystemTimes() (idle, kernel, user uint64, ok bool) {
	var ftIdle, ftKernel, ftUser fileTime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&ftIdle)),
		uintptr(unsafe.Pointer(&ftKernel)),
		uintptr(unsafe.Pointer(&ftUser)),
	)
	if r1 == 0 {
		return 0, 0, 0, false
	}
	return ftIdle.uint64(), ftKernel.uint64(), ftUser.uint64(), true
}

func sampleCPUUsage(ctx context.Context) (float64, bool) {
	i1, k1, u1, ok := readSystemTimes()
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
	i2, k2, u2, ok := readSystemTimes()
	if !ok || i2 < i1 || k2 < k1 || u2 < u1 {
		return 0, false
	}
	idleDelta := i2 - i1
	totalDelta := (k2 - k1) + (u2 - u1)
	if totalDelta == 0 || totalDelta < idleDelta {
		return 0, false
	}
	usage := float64(totalDelta-idleDelta) * 100 / float64(totalDelta)
	if usage < 0 {
		usage = 0
	} else if usage > 100 {
		usage = 100
	}
	return round1(usage), true
}

func readDiskStatuses() []DiskStatus {
	n, err := windows.GetLogicalDriveStrings(0, nil)
	if err != nil || n == 0 {
		return nil
	}
	buf := make([]uint16, n+1)
	n2, err := windows.GetLogicalDriveStrings(n, &buf[0])
	if err != nil || n2 == 0 {
		return nil
	}
	var disks []DiskStatus
	for i := 0; i < len(buf); {
		if buf[i] == 0 {
			break
		}
		end := i
		for end < len(buf) && buf[end] != 0 {
			end++
		}
		drive := windows.UTF16ToString(buf[i:end])
		i = end + 1
		ptr, err := windows.UTF16PtrFromString(drive)
		if err != nil {
			continue
		}
		dtype := windows.GetDriveType(ptr)
		if dtype != windows.DRIVE_FIXED && dtype != windows.DRIVE_RAMDISK {
			continue
		}
		var freeAvail, totalBytes, totalFree uint64
		if err := windows.GetDiskFreeSpaceEx(ptr, &freeAvail, &totalBytes, &totalFree); err != nil || totalBytes == 0 {
			continue
		}
		disks = append(disks, buildDiskStatus(drive, totalBytes, freeAvail))
	}
	return disks
}

func readTopMemoryProcesses(limit int) []ProcessStatus {
	if limit <= 0 {
		return nil
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}
	type procItem struct {
		pid  int
		name string
		rss  uint64
	}
	var items []procItem
	for {
		if pe.ProcessID != 0 {
			h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID)
			if err == nil {
				var pmc processMemoryCounters
				pmc.cb = uint32(unsafe.Sizeof(pmc))
				r1, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb))
				_ = windows.CloseHandle(h)
				if r1 != 0 && pmc.workingSetSize > 0 {
					items = append(items, procItem{
						pid:  int(pe.ProcessID),
						name: windows.UTF16ToString(pe.ExeFile[:]),
						rss:  uint64(pmc.workingSetSize),
					})
				}
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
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
