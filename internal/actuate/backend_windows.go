//go:build windows

package actuate

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// osBackend acts through process handles. A handle names one process for as
// long as it is open, so the start stamp read from the handle and the action
// taken on it are about the same process even if the pid is reused meanwhile.
type osBackend struct{}

var (
	ntdll            = windows.NewLazySystemDLL("ntdll.dll")
	procNtSuspend    = ntdll.NewProc("NtSuspendProcess")
	procNtResume     = ntdll.NewProc("NtResumeProcess")
	statusTerminated = uintptr(0xC000010A) // STATUS_PROCESS_IS_TERMINATING
)

const (
	processSuspendResume = 0x0800
	processSetQuota      = 0x0100
)

// Memory priority (SetProcessInformation with ProcessMemoryPriority). When
// memory runs short the system takes pages back from processes with a lower
// one first, so the programs the user is looking at keep theirs. 5 is normal.
var (
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	procSetProcessInfo = kernel32.NewProc("SetProcessInformation")
	procGetProcessInfo = kernel32.NewProc("GetProcessInformation")
)

const (
	processMemoryPriority  = 0 // the information class
	memPriorityLow         = 2
	memPriorityBelowNormal = 4
)

func getMemoryPriority(h windows.Handle) (uint32, error) {
	if procGetProcessInfo.Find() != nil {
		return 0, ErrUnsupported
	}
	var v uint32 // MEMORY_PRIORITY_INFORMATION is this one number
	if r, _, e := procGetProcessInfo.Call(uintptr(h), processMemoryPriority, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v)); r == 0 {
		return 0, e
	}
	return v, nil
}

func setMemoryPriority(h windows.Handle, v uint32) error {
	if procSetProcessInfo.Find() != nil {
		return ErrUnsupported
	}
	if r, _, e := procSetProcessInfo.Call(uintptr(h), processMemoryPriority, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v)); r == 0 {
		return e
	}
	return nil
}

// lowerMemoryPriority brings the memory priority down to want. It never
// raises one that is lower already.
func lowerMemoryPriority(h windows.Handle, want uint32) error {
	cur, err := getMemoryPriority(h)
	if err != nil || cur <= want {
		return err
	}
	return setMemoryPriority(h, want)
}

// open returns a handle on the process if it is still the one in id.
func open(id sample.ProcID, access uint32) (windows.Handle, error) {
	h, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, id.PID)
	if err != nil {
		switch {
		case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
			return 0, ErrGone
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			return 0, ErrOtherUser
		}
		return 0, fmt.Errorf("open process %d: %w", id.PID, err)
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		windows.CloseHandle(h)
		return 0, fmt.Errorf("process %d: %w", id.PID, err)
	}
	if created.Nanoseconds() != id.Create {
		windows.CloseHandle(h)
		return 0, ErrStale
	}
	if ev, _ := windows.WaitForSingleObject(h, 0); ev == windows.WAIT_OBJECT_0 {
		windows.CloseHandle(h)
		return 0, ErrGone
	}
	return h, nil
}

var (
	meOnce sync.Once
	meSID  *windows.SID
)

func mySID() *windows.SID {
	meOnce.Do(func() {
		tok, err := windows.OpenCurrentProcessToken()
		if err != nil {
			return
		}
		defer tok.Close()
		if tu, err := tok.GetTokenUser(); err == nil {
			meSID, _ = tu.User.Sid.Copy()
		}
	})
	return meSID
}

func (osBackend) SameUser(id sample.ProcID) (bool, error) {
	h, err := open(id, 0)
	if err != nil {
		if errors.Is(err, ErrOtherUser) {
			return false, nil
		}
		return false, err
	}
	defer windows.CloseHandle(h)
	me := mySID()
	if me == nil {
		return false, nil
	}
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return false, nil // a process we may not even look at is not ours to touch
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return false, nil
	}
	return windows.EqualSid(tu.User.Sid, me), nil
}

func (osBackend) Lower(id sample.ProcID, idle bool) error {
	h, err := open(id, windows.PROCESS_SET_INFORMATION)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	cur, err := windows.GetPriorityClass(h)
	if err != nil {
		return fmt.Errorf("read priority of %d: %w", id.PID, err)
	}
	want, mem := uint32(windows.BELOW_NORMAL_PRIORITY_CLASS), uint32(memPriorityBelowNormal)
	if idle {
		want, mem = windows.IDLE_PRIORITY_CLASS, memPriorityLow
	}
	low := false // the CPU priority is already as low as asked, or lower
	switch cur {
	case windows.IDLE_PRIORITY_CLASS:
		low = true
	case windows.BELOW_NORMAL_PRIORITY_CLASS:
		low = !idle
	case windows.REALTIME_PRIORITY_CLASS:
		return nil // needs a privilege to get there: someone meant it
	}
	if !low {
		if err := windows.SetPriorityClass(h, want); err != nil {
			return fmt.Errorf("lower priority of %d: %w", id.PID, err)
		}
	}
	// The memory side comes on top. A system without it has still done the
	// main thing.
	if err := lowerMemoryPriority(h, mem); err != nil && !errors.Is(err, ErrUnsupported) {
		return fmt.Errorf("lower memory priority of %d: %w", id.PID, err)
	}
	return nil
}

func ntCall(p *windows.LazyProc, h windows.Handle, what string, pid uint32) error {
	if err := p.Find(); err != nil {
		return ErrUnsupported
	}
	st, _, _ := p.Call(uintptr(h))
	switch {
	case st == 0:
		return nil
	case st == statusTerminated:
		return ErrGone
	}
	return fmt.Errorf("%s %d: status 0x%08X", what, pid, uint32(st))
}

func (osBackend) Freeze(id sample.ProcID) error {
	h, err := open(id, processSuspendResume)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return ntCall(procNtSuspend, h, "suspend", id.PID)
}

func (osBackend) Thaw(id sample.ProcID) error {
	h, err := open(id, processSuspendResume)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return ntCall(procNtResume, h, "resume", id.PID)
}

func (osBackend) Trim(id sample.ProcID) error {
	h, err := open(id, processSetQuota)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// Both sizes at -1 asks the system to take back every page it can.
	if err := windows.SetProcessWorkingSetSizeEx(h, ^uintptr(0), ^uintptr(0), 0); err != nil {
		return fmt.Errorf("trim %d: %w", id.PID, err)
	}
	return nil
}

func (osBackend) Kill(id sample.ProcID) error {
	h, err := open(id, windows.PROCESS_TERMINATE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("end %d: %w", id.PID, err)
	}
	return nil
}
