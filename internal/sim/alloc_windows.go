//go:build windows

package sim

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// allocChunk commits n bytes outside the Go heap so a failed allocation is an
// error we can report, not a runtime crash.
func allocChunk(n int) ([]byte, error) {
	addr, err := windows.VirtualAlloc(0, uintptr(n), windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		return nil, err
	}
	// Convert without tripping vet: the memory is not Go-managed.
	p := *(*unsafe.Pointer)(unsafe.Pointer(&addr))
	return unsafe.Slice((*byte)(p), n), nil
}
