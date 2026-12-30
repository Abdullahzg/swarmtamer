//go:build l3 && !windows

package l3

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

// priorityOf reads the real priority of a process from the operating system:
// "normal", "below" (what the governor gives work: nice 5) or "idle" (nice 19).
func priorityOf(pid uint32) (string, error) {
	v, err := unix.Getpriority(unix.PRIO_PROCESS, int(pid))
	if err != nil {
		return "", err
	}
	nice := v
	if runtime.GOOS == "linux" {
		nice = 20 - v // the raw Linux call answers 20-nice so it can never be negative
	}
	switch {
	case nice == 0:
		return "normal", nil
	case nice == 5:
		return "below", nil
	case nice >= 19:
		return "idle", nil
	}
	return fmt.Sprintf("nice %d", nice), nil
}
