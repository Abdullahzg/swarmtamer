package rig

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

var (
	modkernel32       = windows.NewLazySystemDLL("kernel32.dll")
	procOpenJobObject = modkernel32.NewProc("OpenJobObjectW")
	procGetTickCount  = modkernel32.NewProc("GetTickCount64")
)

const (
	jobObjectQuery     = 0x0004
	jobObjectTerminate = 0x0008
)

// tripMB is the watchdog's low-memory line: max(1.5 GB, 10% of RAM).
func tripMB(totalMB int) int { return max(1536, totalMB/10) }

// envMarked is Linux-only; on Windows the marker is read from the command line.
func envMarked(uint32, string) bool { return false }

// On Windows this machine is the host.
func needHost() bool                { return false }
func readHost() (HostReading, bool) { return HostReading{}, false }

// raisePriority keeps the watchdog responsive while sims burn CPU.
func raisePriority() {
	windows.SetPriorityClass(windows.CurrentProcess(), windows.ABOVE_NORMAL_PRIORITY_CLASS)
}

// BootTime returns when this boot session started (unix seconds, +-1 s).
func BootTime() int64 {
	ms, _, _ := procGetTickCount.Call()
	return time.Now().Add(-time.Duration(ms) * time.Millisecond).Unix()
}

// KillProc ends one process, checking its identity first.
func KillProc(id sample.ProcID) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id.PID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if id.Create != 0 {
		var c, e, k, u windows.Filetime
		if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
			return err
		}
		if c.Nanoseconds() != id.Create {
			return errors.New("pid was reused")
		}
	}
	return windows.TerminateProcess(h, 137)
}

func openJob(name string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, _, e := procOpenJobObject.Call(uintptr(access), 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return 0, e
	}
	return windows.Handle(h), nil
}

// CloseCage ends every process in the named cage. A cage that is already
// gone is not an error.
func CloseCage(name string) error {
	h, err := openJob(name, jobObjectTerminate)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil
		}
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateJobObject(h, 137)
}

// CageAlive reports whether the named cage still exists.
func CageAlive(name string) bool {
	h, err := openJob(name, jobObjectQuery)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

func selfCreate() int64 {
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &c, &e, &k, &u) != nil {
		return 0
	}
	return c.Nanoseconds()
}

// RunCage puts this process in a new Job Object with a hard memory limit, a
// process count limit and kill-on-close, then runs argv inside it. Everything
// the command starts inherits the job. When this process exits (or the
// watchdog terminates the job) every caged process dies with it.
func RunCage(name string, limitMB, procs int, infoPath string, forceSoft bool, argv []string, stdout, stderr io.Writer) int {
	namep, err := windows.UTF16PtrFromString(name)
	if err != nil {
		fmt.Fprintln(stderr, "cage:", err)
		return ExitFail
	}
	h, err := windows.CreateJobObject(nil, namep)
	if err != nil {
		fmt.Fprintln(stderr, "cage: CreateJobObject:", err)
		return ExitFail
	}
	var li windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	li.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_JOB_MEMORY |
		windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
	li.BasicLimitInformation.ActiveProcessLimit = uint32(procs)
	li.JobMemoryLimit = uintptr(limitMB) << 20
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&li)), uint32(unsafe.Sizeof(li))); err != nil {
		fmt.Fprintln(stderr, "cage: set limits:", err)
		return ExitFail
	}
	if err := windows.AssignProcessToJobObject(h, windows.CurrentProcess()); err != nil {
		fmt.Fprintln(stderr, "cage: assign:", err)
		return ExitFail
	}
	// Prove the limit is really on before anything heavy starts.
	var back windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&back)), uint32(unsafe.Sizeof(back)), nil); err != nil ||
		back.JobMemoryLimit != li.JobMemoryLimit {
		fmt.Fprintln(stderr, "cage: the memory limit did not take; refusing to run:", err)
		return ExitUnsafe
	}
	info := CageInfo{Name: name, Kind: "job", PID: uint32(os.Getpid()), Create: selfCreate(), LimitMB: limitMB, Procs: procs}
	if infoPath != "" {
		if err := WriteJSON(infoPath, info); err != nil {
			fmt.Fprintln(stderr, "cage:", err)
			return ExitFail
		}
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, stdout, stderr
	runErr := c.Run()
	info.Exit = exitCode(runErr)
	if runErr != nil && info.Exit == -2 {
		fmt.Fprintln(stderr, "cage:", runErr)
	}
	if windows.QueryInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&back)), uint32(unsafe.Sizeof(back)), nil) == nil {
		info.PeakMB = int(back.PeakJobMemoryUsed >> 20)
	}
	info.Done = true
	if infoPath != "" {
		WriteJSON(infoPath, info)
	}
	return info.Exit
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -2
}
