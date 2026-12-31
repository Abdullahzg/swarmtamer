package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// cagePeakMB is the most memory the cage this process runs in has held so
// far, in MB, or 0 when it runs in none. (A zero handle asks about the job of
// the calling process.) It only grows, so room judged by it is never too
// generous; it stands in when the current use cannot be read.
func cagePeakMB() int {
	var li windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&li)), uint32(unsafe.Sizeof(li)), nil); err != nil {
		return 0
	}
	return int(li.PeakJobMemoryUsed >> 20)
}

var procGetProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// processMemoryCountersEx is PROCESS_MEMORY_COUNTERS_EX.
type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// cageNowMB is the memory the processes of the cage this process runs in have
// committed right now, in MB: what the cage's limit counts. It is 0 when this
// process runs in no cage or the list of its processes cannot be read.
func cageNowMB() int {
	const jobObjectBasicProcessIdList = 3
	var list struct {
		Assigned uint32
		InList   uint32
		PIDs     [4096]uintptr
	}
	if err := windows.QueryInformationJobObject(0, jobObjectBasicProcessIdList,
		uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil); err != nil {
		return 0
	}
	var sum uint64
	for _, pid := range list.PIDs[:min(int(list.InList), len(list.PIDs))] {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			continue // it ended in between
		}
		var c processMemoryCountersEx
		c.CB = uint32(unsafe.Sizeof(c))
		if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.CB)); r != 0 {
			sum += uint64(c.PrivateUsage)
		}
		windows.CloseHandle(h)
	}
	return int(sum >> 20)
}
