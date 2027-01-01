//go:build windows

package tracker

import (
	"context"
	"fmt"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"

	rt "miya/internal/runtime"
)

const (
	tcpTableOwnerPIDListener = 3
	mibTCPStateListen        = 2
)

var (
	modIPHlpAPI             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIPHlpAPI.NewProc("GetExtendedTcpTable")
)

type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  [4]byte
	LocalPort  uint32
	RemoteAddr [4]byte
	RemotePort uint32
	OwningPID  uint32
}

type mibTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

func platformListeners(ctx context.Context, owned map[int]rt.Identity) ([]rt.Endpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := []rt.Endpoint{}
	seen := map[rt.Endpoint]bool{}
	add := func(pid int, host string, port int) {
		identity, ok := owned[pid]
		if !ok || port < 1 || port > 65535 {
			return
		}
		switch host {
		case "0.0.0.0":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		case "127.0.0.1", "::1":
		default:
			if !rt.LocalHost(host) {
				return
			}
		}
		ep := rt.Endpoint{Process: identity, Host: host, Port: port, Protocol: "tcp"}
		if !seen[ep] {
			seen[ep] = true
			out = append(out, ep)
		}
	}

	if err := readWindowsTCP4Listeners(add); err != nil {
		return nil, err
	}
	if err := readWindowsTCP6Listeners(add); err != nil {
		return nil, err
	}
	return out, nil
}

func ntohsPort(raw uint32) int {
	return int(((raw & 0xff) << 8) | ((raw >> 8) & 0xff))
}

func getExtendedTCPTable(family uint32) ([]byte, error) {
	var size uint32
	for range 4 {
		var ptr uintptr
		if size > 0 {
			buf := make([]byte, size)
			ptr = uintptr(unsafe.Pointer(&buf[0]))
			r1, _, _ := procGetExtendedTcpTable.Call(
				ptr,
				uintptr(unsafe.Pointer(&size)),
				0,
				uintptr(family),
				uintptr(tcpTableOwnerPIDListener),
				0,
			)
			if r1 == 0 {
				return buf[:size], nil
			}
			if r1 != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
				return nil, fmt.Errorf("GetExtendedTcpTable(%d): %w", family, windows.Errno(r1))
			}
			continue
		}
		r1, _, _ := procGetExtendedTcpTable.Call(
			0,
			uintptr(unsafe.Pointer(&size)),
			0,
			uintptr(family),
			uintptr(tcpTableOwnerPIDListener),
			0,
		)
		if r1 == 0 {
			return nil, nil
		}
		if r1 != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, fmt.Errorf("GetExtendedTcpTable(%d): %w", family, windows.Errno(r1))
		}
	}
	return nil, fmt.Errorf("GetExtendedTcpTable(%d): buffer size kept changing", family)
}

func readWindowsTCP4Listeners(add func(pid int, host string, port int)) error {
	buf, err := getExtendedTCPTable(windows.AF_INET)
	if err != nil || len(buf) < 4 {
		return err
	}
	count := *(*uint32)(unsafe.Pointer(&buf[0]))
	rowSize := unsafe.Sizeof(mibTCPRowOwnerPID{})
	for i := uint32(0); i < count; i++ {
		off := 4 + uintptr(i)*rowSize
		if off+rowSize > uintptr(len(buf)) {
			break
		}
		row := (*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[off]))
		if row.State != mibTCPStateListen {
			continue
		}
		addr := netip.AddrFrom4(row.LocalAddr)
		add(int(row.OwningPID), addr.String(), ntohsPort(row.LocalPort))
	}
	return nil
}

func readWindowsTCP6Listeners(add func(pid int, host string, port int)) error {
	buf, err := getExtendedTCPTable(windows.AF_INET6)
	if err != nil || len(buf) < 4 {
		return err
	}
	count := *(*uint32)(unsafe.Pointer(&buf[0]))
	rowSize := unsafe.Sizeof(mibTCP6RowOwnerPID{})
	for i := uint32(0); i < count; i++ {
		off := 4 + uintptr(i)*rowSize
		if off+rowSize > uintptr(len(buf)) {
			break
		}
		row := (*mibTCP6RowOwnerPID)(unsafe.Pointer(&buf[off]))
		if row.State != mibTCPStateListen {
			continue
		}
		addr := netip.AddrFrom16(row.LocalAddr).Unmap()
		add(int(row.OwningPID), addr.String(), ntohsPort(row.LocalPort))
	}
	return nil
}
