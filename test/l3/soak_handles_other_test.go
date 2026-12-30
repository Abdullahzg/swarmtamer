//go:build l3 && soak && !windows

package l3

import (
	"os"
	"strconv"
)

// handleCount is how many file descriptors process pid has open, or -1 when
// the system does not say (no /proc).
func handleCount(pid int) int {
	ents, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/fd")
	if err != nil {
		return -1
	}
	return len(ents)
}
