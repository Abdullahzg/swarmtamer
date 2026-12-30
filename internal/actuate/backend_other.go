//go:build !windows && !linux

package actuate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// macOS and the other Unix systems: experimental, never run on real hardware.
// There is no handle on a process here, so identity is checked and then the
// signal is sent by number.
func signal(id sample.ProcID, sig unix.Signal) error {
	if err := check(id); err != nil {
		return err
	}
	err := unix.Kill(int(id.PID), sig)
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

func owner(pid uint32) bool {
	out, err := exec.Command("ps", "-o", "uid=,ruid=", "-p", strconv.FormatUint(uint64(pid), 10)).Output()
	if err != nil {
		return false
	}
	me := strconv.Itoa(os.Getuid())
	f := strings.Fields(string(out))
	return len(f) >= 2 && f[0] == me && f[1] == me
}

func threads(pid uint32) []int { return []int{int(pid)} }

func ioPriority(int, bool) {}
