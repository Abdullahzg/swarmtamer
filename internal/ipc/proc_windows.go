package ipc

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ancestors returns the parent chain of this process, nearest first.
func Ancestors(limit int) []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	parent := make(map[uint32]uint32, 512)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		parent[e.ProcessID] = e.ParentProcessID
	}
	var out []uint32
	pid := uint32(os.Getpid())
	for len(out) < limit {
		pp, ok := parent[pid]
		if !ok || pp == 0 || pp == pid {
			break
		}
		out = append(out, pp)
		pid = pp
	}
	return out
}

const (
	detachedProcess        = 0x00000008
	createNewProcessGroup  = 0x00000200
	createBreakawayFromJob = 0x01000000
	createNoWindow         = 0x08000000
)

// SpawnDetached starts a background process that outlives the caller: no
// console, its own process group, output appended to logPath.
func SpawnDetached(exe string, args []string, logPath string) error {
	start := func(flags uint32) error {
		c := exec.Command(exe, args...)
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			defer f.Close()
			c.Stdout, c.Stderr = f, f
		}
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		if err := c.Start(); err != nil {
			return err
		}
		return c.Process.Release()
	}
	base := uint32(detachedProcess | createNewProcessGroup)
	// Leave the caller's job when that is allowed, so the daemon is not ended
	// together with the tool call that happened to start it.
	if err := start(base | createBreakawayFromJob); err == nil {
		return nil
	}
	return start(base)
}

// Lock takes an exclusive lock on a file for the life of the returned handle.
// It fails at once when another process holds it.
func Lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var ol windows.Overlapped
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

var procProcessPrng = windows.NewLazySystemDLL("bcryptprimitives.dll").NewProc("ProcessPrng")

// osRandom fills b from the operating system's random generator. (Not
// crypto/rand: see the package comment.)
func osRandom(b []byte) error {
	if err := procProcessPrng.Find(); err != nil {
		return err
	}
	if r, _, err := procProcessPrng.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))); r == 0 {
		return err
	}
	return nil
}
