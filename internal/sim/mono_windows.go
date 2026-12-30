package sim

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32   = windows.NewLazySystemDLL("kernel32.dll")
	procPerfCount = modKernel32.NewProc("QueryPerformanceCounter")
	procPerfFreq  = modKernel32.NewProc("QueryPerformanceFrequency")
)

// MonoMs is milliseconds on a clock that every process on the machine shares
// and that never jumps (the performance counter, which counts from boot). The
// harness uses it to compare moments recorded by different sim processes; the
// wall clock can be set while a test runs.
func MonoMs() int64 {
	var c, f int64
	procPerfFreq.Call(uintptr(unsafe.Pointer(&f)))
	procPerfCount.Call(uintptr(unsafe.Pointer(&c)))
	if f <= 0 || c <= 0 {
		return time.Now().UnixMilli()
	}
	return c/f*1000 + c%f*1000/f
}
