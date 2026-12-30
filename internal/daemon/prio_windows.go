package daemon

import "golang.org/x/sys/windows"

// normalPriority puts the governor back at normal priority when it inherited
// a lowered one. Windows hands a child the priority class of a parent that is
// below normal or idle, and the governor itself lowers the work that may end
// up starting it.
func normalPriority() {
	h := windows.CurrentProcess()
	if c, err := windows.GetPriorityClass(h); err == nil &&
		(c == windows.BELOW_NORMAL_PRIORITY_CLASS || c == windows.IDLE_PRIORITY_CLASS) {
		windows.SetPriorityClass(h, windows.NORMAL_PRIORITY_CLASS)
	}
}
