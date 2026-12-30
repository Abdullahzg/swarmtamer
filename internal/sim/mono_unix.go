//go:build !windows

package sim

import (
	"time"

	"golang.org/x/sys/unix"
)

// MonoMs is milliseconds on a clock that every process on the machine shares
// and that never jumps (CLOCK_MONOTONIC). The harness uses it to compare
// moments recorded by different sim processes; the wall clock can be set
// while a test runs, and inside WSL it is, to follow the Windows host.
func MonoMs() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return time.Now().UnixMilli()
	}
	return ts.Nano() / int64(time.Millisecond)
}
