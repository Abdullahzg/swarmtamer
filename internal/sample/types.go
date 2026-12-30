// Package sample reads the whole process table and system memory once per tick.
// There is one implementation per OS behind the Sampler interface, plus a fake
// for tests.
package sample

import (
	"errors"
	"time"
)

// ProcID identifies a process. PIDs are reused, so identity is always the pair.
//
// Create is the start stamp the operating system keeps for the process, in
// nanoseconds on the sampler's process clock (see Sampler.Clock). It is unix
// time on Windows and time since boot on Linux, so it is only ever compared
// with other start stamps or with a reading of that same clock, never with
// the wall clock.
type ProcID struct {
	PID    uint32
	Create int64
}

// IsZero reports whether the id is unset.
func (id ProcID) IsZero() bool { return id.PID == 0 && id.Create == 0 }

// Proc is one row of the process table.
type Proc struct {
	PID     uint32
	PPID    uint32
	Create  int64 // start stamp on the process clock, see ProcID
	Name    string
	Path    string // full executable path, empty when not readable
	Cmdline string // read once per new process and cached
	// Mem is bytes of memory attributed to the process: private working set on
	// Windows, RSS on Linux (replaced by PSS for tracked processes).
	Mem     uint64
	CPU     time.Duration // user + kernel time since process start
	Threads uint32
}

// ID returns the process identity.
func (p *Proc) ID() ProcID { return ProcID{PID: p.PID, Create: p.Create} }

// SysMem is the system memory reading.
type SysMem struct {
	Total uint64 // physical bytes
	Avail uint64 // available physical bytes

	// Windows commit charge. Zero elsewhere.
	CommitUsed  uint64
	CommitLimit uint64

	// Linux swap. Zero elsewhere.
	SwapTotal uint64
	SwapFree  uint64

	// Linux pressure stall information, when the kernel has it.
	HasPSI    bool
	PSISome10 float64
	PSIFull10 float64

	// Kernel is what the operating system itself holds outside any process
	// (Windows: the paged and non-paged pools; Linux: slab, kernel stacks and
	// page tables). KernelFixed is the part that can never be moved out of
	// memory. Both are zero where they cannot be read. They are for advice
	// (`doctor`), not for governing.
	Kernel      uint64
	KernelFixed uint64
}

// UsedPct is the share of physical memory in use, 0 to 100.
func (m SysMem) UsedPct() float64 {
	if m.Total == 0 {
		return 0
	}
	return 100 * float64(m.Total-min(m.Avail, m.Total)) / float64(m.Total)
}

// CommitPct is the share of the commit limit in use, 0 to 100 (0 when unknown).
func (m SysMem) CommitPct() float64 {
	if m.CommitLimit == 0 {
		return 0
	}
	return 100 * float64(m.CommitUsed) / float64(m.CommitLimit)
}

// Snapshot is one sampler pass.
type Snapshot struct {
	At time.Time
	// Clock is the process clock's reading when the sample was taken. Zero
	// means the process clock is the wall clock (At).
	Clock int64
	Procs []Proc
	Mem   SysMem
}

// Age is how long ago a start stamp was, measured at this sample.
func (s *Snapshot) Age(create int64) time.Duration {
	clock := s.Clock
	if clock == 0 {
		clock = s.At.UnixNano()
	}
	return time.Duration(clock - create)
}

// StartTime turns a start stamp into wall-clock time.
func (s *Snapshot) StartTime(create int64) time.Time { return s.At.Add(-s.Age(create)) }

// Sampler reads the process table.
type Sampler interface {
	// Sample reads every process and the system memory.
	Sample() (*Snapshot, error)
	// Memory reads the system memory alone. It costs next to nothing, where
	// Sample is nearly all a governor costs.
	Memory() (SysMem, error)
	// Cwd returns the working directory of a process, best effort.
	Cwd(pid uint32) (string, error)
	// Track tells the sampler which processes are tree members. Linux uses it
	// to read PSS for those only (it is expensive). Other platforms ignore it.
	Track(ids []ProcID)
	// Clock reads the clock that start stamps are taken from. step is how
	// coarse the stamps are: a process started at reading r is stamped no
	// earlier than r-step.
	Clock() (now, step int64)
}

// ErrUnsupported is returned by optional calls a platform cannot do.
var ErrUnsupported = errors.New("unsupported on this platform")
