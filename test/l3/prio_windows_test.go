//go:build l3

package l3

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// priorityOf reads the real priority of a process from the operating system:
// "normal", "below" (what the governor gives work) or "idle" (background mode).
func priorityOf(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	c, err := windows.GetPriorityClass(h)
	if err != nil {
		return "", err
	}
	switch c {
	case windows.NORMAL_PRIORITY_CLASS:
		return "normal", nil
	case windows.BELOW_NORMAL_PRIORITY_CLASS:
		return "below", nil
	case windows.IDLE_PRIORITY_CLASS:
		return "idle", nil
	}
	return fmt.Sprintf("class 0x%x", c), nil
}
