package actuate

import (
	"sync"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// Call is one request a Fake back end received.
type Call struct {
	Action Action
	ID     sample.ProcID
	Idle   bool
}

// Fake is a Backend that touches nothing and remembers what it was asked. It
// lets the governor's decisions be tested against invented process tables.
type Fake struct {
	// OtherUser lists pids that belong to someone else.
	OtherUser map[uint32]bool
	// Gone lists pids that have exited.
	Gone map[uint32]bool
	// Fail makes an action fail with the given error.
	Fail map[Action]error
	// Before runs before every action is recorded (for checking what is
	// already on disk at that moment).
	Before func(c Call)

	mu        sync.Mutex
	calls     []Call
	suspended map[sample.ProcID]int
	lowered   map[sample.ProcID]bool
	killed    map[sample.ProcID]bool
}

func (f *Fake) do(a Action, id sample.ProcID, idle bool) error {
	c := Call{Action: a, ID: id, Idle: idle}
	if f.Before != nil {
		f.Before(c)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Gone[id.PID] || f.killed[id] {
		return ErrGone
	}
	if err := f.Fail[a]; err != nil {
		return err
	}
	f.calls = append(f.calls, c)
	if f.suspended == nil {
		f.suspended, f.lowered, f.killed = map[sample.ProcID]int{}, map[sample.ProcID]bool{}, map[sample.ProcID]bool{}
	}
	switch a {
	case Freeze:
		f.suspended[id]++
	case Thaw:
		if f.suspended[id] > 0 {
			f.suspended[id]--
		}
	case Lower:
		f.lowered[id] = true
	case Kill:
		f.killed[id] = true
		delete(f.suspended, id)
	}
	return nil
}

func (f *Fake) SameUser(id sample.ProcID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Gone[id.PID] || f.killed[id] {
		return false, ErrGone
	}
	return !f.OtherUser[id.PID], nil
}

func (f *Fake) Lower(id sample.ProcID, idle bool) error { return f.do(Lower, id, idle) }
func (f *Fake) Freeze(id sample.ProcID) error           { return f.do(Freeze, id, false) }
func (f *Fake) Thaw(id sample.ProcID) error             { return f.do(Thaw, id, false) }
func (f *Fake) Trim(id sample.ProcID) error             { return f.do(Trim, id, false) }
func (f *Fake) Kill(id sample.ProcID) error             { return f.do(Kill, id, false) }

// Calls returns every action that was carried out, in order.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

// Did returns the processes an action was carried out on, in order.
func (f *Fake) Did(a Action) []sample.ProcID {
	var out []sample.ProcID
	for _, c := range f.Calls() {
		if c.Action == a {
			out = append(out, c.ID)
		}
	}
	return out
}

// Suspended reports whether a process is frozen right now (suspended more
// times than resumed).
func (f *Fake) Suspended(id sample.ProcID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.suspended[id] > 0
}

// SuspendCount is how many resumes a process still needs.
func (f *Fake) SuspendCount(id sample.ProcID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.suspended[id]
}

// AnySuspended lists every process frozen right now.
func (f *Fake) AnySuspended() []sample.ProcID {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sample.ProcID
	for id, n := range f.suspended {
		if n > 0 {
			out = append(out, id)
		}
	}
	return out
}

// Lowered reports whether a process had its priority lowered.
func (f *Fake) Lowered(id sample.ProcID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lowered[id]
}

// Killed reports whether a process was ended.
func (f *Fake) Killed(id sample.ProcID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.killed[id]
}

// Clear forgets everything: the recorded calls and the state of every
// process. A long test calls it so that what it measures is the governor and
// not this record.
func (f *Fake) Clear() {
	f.mu.Lock()
	f.calls, f.suspended, f.lowered, f.killed = nil, nil, nil, nil
	f.mu.Unlock()
}

// Reset forgets the recorded calls (not the state of the processes).
func (f *Fake) Reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}
