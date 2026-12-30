//go:build linux

package actuate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// signal sends through a pidfd: a handle on one process, like a Windows
// process handle. The start stamp is checked after the handle is open, so
// the signal cannot reach a different process that was given the same pid.
// (The stamp being matched is in the past, so a process born after the
// handle was opened cannot carry it.)
func signal(id sample.ProcID, sig unix.Signal) error {
	fd, err := unix.PidfdOpen(int(id.PID), 0)
	switch {
	case err == nil:
		defer unix.Close(fd)
		if err := check(id); err != nil {
			return err
		}
		err = unix.PidfdSendSignal(fd, sig, nil, 0)
	case errors.Is(err, unix.ESRCH):
		return ErrGone
	default:
		// A kernel older than 5.3 has no pidfd. Check, then send by number:
		// the window between the two is a few microseconds.
		if err := check(id); err != nil {
			return err
		}
		err = unix.Kill(int(id.PID), sig)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ESRCH):
		return ErrGone
	case errors.Is(err, unix.EPERM):
		return ErrOtherUser
	}
	return fmt.Errorf("signal %d to %d: %w", int(sig), id.PID, err)
}

// owner reports whether the process runs as this user: both its real and its
// effective user id must be ours.
func owner(pid uint32) bool {
	b, err := os.ReadFile("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/status")
	if err != nil {
		return false
	}
	me := strconv.Itoa(os.Getuid())
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if !bytes.HasPrefix(line, []byte("Uid:")) {
			continue
		}
		f := bytes.Fields(line[4:])
		return len(f) >= 2 && string(f[0]) == me && string(f[1]) == me
	}
	return false
}

// threads lists the thread ids of a process, the main thread first.
func threads(pid uint32) []int {
	out := []int{int(pid)}
	ents, err := os.ReadDir("/proc/" + strconv.FormatUint(uint64(pid), 10) + "/task")
	if err != nil {
		return out
	}
	for _, e := range ents {
		if tid, err := strconv.Atoi(e.Name()); err == nil && tid != int(pid) {
			out = append(out, tid)
		}
	}
	return out
}

const (
	ioprioWhoProcess = 1
	ioprioClassShift = 13
	ioprioBestEffort = 2
	ioprioIdle       = 3
)

// ioPriority puts a thread's disk I/O at the back of the queue: the lowest
// best-effort level, or the idle class in background mode. Best effort: not
// every kernel or I/O scheduler honours it, and failing is harmless.
func ioPriority(tid int, idle bool) {
	prio := ioprioBestEffort<<ioprioClassShift | 7
	if idle {
		prio = ioprioIdle << ioprioClassShift
	}
	unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), uintptr(prio))
}
