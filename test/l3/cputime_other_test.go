//go:build l3 && !windows && !linux

package l3

import "time"

// cpuTime: no exact count is read on this system.
func cpuTime(int) (time.Duration, bool) { return 0, false }
