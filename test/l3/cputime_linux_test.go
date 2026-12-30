//go:build l3 && linux

package l3

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// cpuTime is the CPU time process pid has used, from the scheduler's own
// nanosecond count for each of its threads. (The usual count, utime and stime,
// moves in clock ticks of 10 ms and is too coarse for a process that works a
// few milliseconds a second.) Threads that have exited are not in it; the
// governor keeps its threads.
func cpuTime(pid int) (time.Duration, bool) {
	tasks, err := filepath.Glob("/proc/" + strconv.Itoa(pid) + "/task/*/schedstat")
	if err != nil || len(tasks) == 0 {
		return 0, false
	}
	var total int64
	for _, f := range tasks {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // the thread just exited
		}
		fields := strings.Fields(string(b))
		if len(fields) < 1 {
			return 0, false
		}
		ns, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return 0, false
		}
		total += ns
	}
	return time.Duration(total), total > 0
}
