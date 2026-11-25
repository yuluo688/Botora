//go:build windows

package host

import (
	"context"
	"errors"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func listProcessesPlatform(ctx context.Context) ([]ProcessDetail, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil, err
	}

	var out []ProcessDetail
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if pe.ProcessID != 0 {
			item := ProcessDetail{
				PID:       int(pe.ProcessID),
				ParentPID: int(pe.ParentProcessID),
				Name:      windows.UTF16ToString(pe.ExeFile[:]),
			}
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID); err == nil {
				var pmc processMemoryCounters
				pmc.cb = uint32(unsafe.Sizeof(pmc))
				r1, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb))
				if r1 != 0 && pmc.workingSetSize > 0 {
					item.MemoryMB = round1(float64(pmc.workingSetSize) / (1024 * 1024))
				}
				var buf [512]uint16
				size := uint32(len(buf))
				r2, _, _ := procQueryFullProcessImageW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
				if r2 != 0 && size > 0 {
					item.ExePath = windows.UTF16ToString(buf[:size])
				}
				_ = windows.CloseHandle(h)
			}
			out = append(out, item)
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return out, nil
}

func killPIDPlatform(ctx context.Context, pid int, force bool) (ProcessDetail, error) {
	detail := ProcessDetail{PID: pid, Name: readProcessName(uint32(pid))}
	if !force {
		if wins, err := listWindowsPlatform(ctx, "", true); err == nil {
			sentClose := false
			for _, w := range wins {
				if w.PID == pid {
					if hwnd, pErr := parseHWND(w.HWND); pErr == nil {
						r1, _, _ := procPostMessageW.Call(hwnd, wmClose, 0, 0)
						if r1 != 0 {
							sentClose = true
						}
					}
				}
			}
			if sentClose {
				deadline := time.Now().Add(1500 * time.Millisecond)
				for time.Now().Before(deadline) {
					if !isProcessAlive(uint32(pid)) {
						return detail, nil
					}
					select {
					case <-ctx.Done():
						return detail, ctx.Err()
					case <-time.After(100 * time.Millisecond):
					}
				}
			}
		}
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "access is denied") {
			return detail, errors.New("权限不足，无法终止该进程")
		}
		return detail, err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		return detail, err
	}
	return detail, nil
}

func isProcessAlive(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	const stillActive = 259
	return code == stillActive
}
