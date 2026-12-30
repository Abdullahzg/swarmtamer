//go:build l3 && soak && windows

package l3

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var getProcessHandleCount = kernel32.NewProc("GetProcessHandleCount")

// handleCount is how many handles process pid has open, or -1 when the
// system does not say.
func handleCount(pid int) int {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return -1
	}
	defer windows.CloseHandle(h)
	var n uint32
	if r, _, _ := getProcessHandleCount.Call(uintptr(h), uintptr(unsafe.Pointer(&n))); r == 0 {
		return -1
	}
	return int(n)
}
