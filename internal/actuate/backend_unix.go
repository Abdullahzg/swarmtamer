//go:build !windows

package actuate

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// osBackend acts with signals and scheduling calls. The per-system files
// supply signal (which checks identity before it sends), owner, threads and
// ioPriority.
type osBackend struct{}

// check answers whether pid still belongs to the process in id.
func check(id sample.ProcID) error {
	same, running := sample.Same(id)
	switch {
	case !same && !running:
		return ErrGone
	case !same:
		return ErrStale
	case !running:
		return ErrGone
	}
	return nil
}

func (osBackend) SameUser(id sample.ProcID) (bool, error) {
	if err := check(id); err != nil {
		return false, err
	}
	return owner(id.PID), nil
}

const (
	niceBelowNormal = 5
	niceIdle        = 19
)

func (osBackend) Lower(id sample.ProcID, idle bool) error {
	if err := check(id); err != nil {
		return err
	}
	nice := niceBelowNormal
	if idle {
		nice = niceIdle
	}
	// On Linux niceness belongs to a thread; new threads and children inherit
	// it. Raising priority back is refused by the kernel without privilege,
	// so a thread that is already lower stays as it is.
	var first error
	for i, tid := range threads(id.PID) {
		err := unix.Setpriority(unix.PRIO_PROCESS, tid, nice)
		if err != nil && i == 0 && !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EPERM) {
			first = err
		}
		ioPriority(tid, idle)
	}
	if errors.Is(first, unix.ESRCH) {
		return ErrGone
	}
	if first != nil {
		return fmt.Errorf("lower priority of %d: %w", id.PID, first)
	}
	return nil
}

func (osBackend) Freeze(id sample.ProcID) error { return signal(id, unix.SIGSTOP) }
func (osBackend) Thaw(id sample.ProcID) error   { return signal(id, unix.SIGCONT) }
func (osBackend) Kill(id sample.ProcID) error   { return signal(id, unix.SIGKILL) }

// Trim has no equivalent here: a stopped process's pages are reclaimed by
// the kernel under pressure like any other idle memory.
func (osBackend) Trim(sample.ProcID) error { return ErrUnsupported }
