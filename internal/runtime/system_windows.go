//go:build windows

package runtime

import (
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	stillActive                = 259
	systemTimeOfDayInformation = 3
)

var (
	modNtdll                     = windows.NewLazySystemDLL("ntdll.dll")
	procNtQuerySystemInformation = modNtdll.NewProc("NtQuerySystemInformation")

	windowsBootOnce sync.Once
	windowsBootID   string
)

// windowsBootIdentity returns a stable identifier for the current Windows boot
// session, preferring NtQuerySystemInformation(SystemTimeOfDayInformation)'s
// exact BootTime FILETIME and falling back to a cached boot estimate.
func windowsBootIdentity() string {
	var info [48]byte
	var retLen uint32
	r1, _, _ := procNtQuerySystemInformation.Call(
		uintptr(systemTimeOfDayInformation),
		uintptr(unsafe.Pointer(&info[0])),
		uintptr(len(info)),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if r1 == 0 {
		bootTime := *(*int64)(unsafe.Pointer(&info[0]))
		if bootTime > 0 {
			return strconv.FormatInt(bootTime, 10)
		}
	}
	windowsBootOnce.Do(func() {
		boot := time.Now().UTC().Add(-time.Duration(windows.DurationSinceBoot())).Truncate(time.Second)
		windowsBootID = strconv.FormatInt(boot.Unix(), 10)
	})
	return windowsBootID
}

func SystemProcesses() ([]Process, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("snapshot processes: %w", err)
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, fmt.Errorf("enumerate processes: %w", err)
	}

	host, _ := os.Hostname()
	boot := windowsBootIdentity()
	out := make([]Process, 0, 64)
	for {
		if entry.ProcessID != 0 {
			h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
			if err == nil {
				var code uint32
				alive := windows.GetExitCodeProcess(h, &code) == nil && code == stillActive
				var creation, exit, kernel, user windows.Filetime
				if alive && windows.GetProcessTimes(h, &creation, &exit, &kernel, &user) == nil {
					out = append(out, Process{
						Identity: Identity{
							Host:  host,
							Boot:  boot,
							PID:   int(entry.ProcessID),
							Start: strconv.FormatInt(creation.Nanoseconds(), 10),
						},
						ParentPID: int(entry.ParentProcessID),
						Name:      windows.UTF16ToString(entry.ExeFile[:]),
					})
				}
				_ = windows.CloseHandle(h)
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out, nil
}
