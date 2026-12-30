//go:build !windows

package actuate

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

func priority(t *testing.T, pid uint32) string {
	t.Helper()
	out, err := exec.Command("ps", "-o", "ni=", "-p", strconv.FormatUint(uint64(pid), 10)).Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	switch n := strings.TrimSpace(string(out)); n {
	case "0":
		return "normal"
	case "5":
		return "below normal"
	case "19":
		return "idle"
	default:
		return "nice " + n
	}
}

// otherUsersProcess picks pid 1, which belongs to root.
func otherUsersProcess(snap *sample.Snapshot) (*sample.Proc, string) {
	if os.Getuid() == 0 {
		return nil, "running as root: there is no other user's process to be refused"
	}
	for i := range snap.Procs {
		if snap.Procs[i].PID == 1 {
			return &snap.Procs[i], ""
		}
	}
	return nil, "pid 1 is not in the process list"
}
