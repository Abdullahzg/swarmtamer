//go:build !windows

package daemon

import "golang.org/x/sys/unix"

// normalPriority puts the governor back at normal priority when it inherited
// a lowered one from the work that started it. On Unix an ordinary user may
// not raise priority again, so this only succeeds where the system allows it
// (RLIMIT_NICE); a governor left at nice 5 still runs, it just gets a smaller
// share when every core is busy.
func normalPriority() {
	unix.Setpriority(unix.PRIO_PROCESS, 0, 0)
}
