//go:build l3 && windows

package l3

import (
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows counts a process's CPU time in two ways. The usual one
// (GetProcessTimes, Task Manager's seconds) charges a whole 15.6 ms clock
// tick to whatever runs when the clock fires: for a process that works 5 ms
// a second it is a lottery. The other counts processor cycles and is exact.
// The tests use the exact one.

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	queryProcessCycleTime = kernel32.NewProc("QueryProcessCycleTime")
	queryThreadCycleTime  = kernel32.NewProc("QueryThreadCycleTime")

	cycleOnce sync.Once
	cycleRate float64 // cycles a second of CPU time; 0 when it could not be measured
)

// measureCycleRate finds how many cycles one second of running is, by
// running for a known time on one thread. A thread that is interrupted counts
// fewer cycles, so the best of several tries is taken.
func measureCycleRate() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th := windows.CurrentThread()
	for try := 0; try < 6; try++ {
		var c0, c1 uint64
		if r, _, _ := queryThreadCycleTime.Call(uintptr(th), uintptr(unsafe.Pointer(&c0))); r == 0 {
			return
		}
		t0 := time.Now()
		for time.Since(t0) < 40*time.Millisecond {
		}
		took := time.Since(t0)
		if r, _, _ := queryThreadCycleTime.Call(uintptr(th), uintptr(unsafe.Pointer(&c1))); r == 0 {
			return
		}
		cycleRate = max(cycleRate, float64(c1-c0)/took.Seconds())
	}
	if cycleRate < 5e8 || cycleRate > 8e9 {
		cycleRate = 0 // not a processor clock this test understands
	}
}

// cpuTime is the CPU time process pid has used since it started, exactly.
func cpuTime(pid int) (time.Duration, bool) {
	cycleOnce.Do(measureCycleRate)
	if cycleRate == 0 {
		return 0, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	var c uint64
	if r, _, _ := queryProcessCycleTime.Call(uintptr(h), uintptr(unsafe.Pointer(&c))); r == 0 {
		return 0, false
	}
	return time.Duration(float64(c) / cycleRate * float64(time.Second)), true
}
