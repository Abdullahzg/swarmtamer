package sample

import (
	"sync"
	"time"
)

// Fake is a scripted sampler for tests. Set Procs and Mem, then call Sample.
type Fake struct {
	mu    sync.Mutex
	Now   time.Time
	Procs []Proc
	Mem   SysMem
	Cwds  map[uint32]string
	Err   error
}

// NewFake returns a fake with 16 GB total and 8 GB available.
func NewFake() *Fake {
	return &Fake{
		Now: time.Unix(1_800_000_000, 0),
		Mem: SysMem{Total: 16 << 30, Avail: 8 << 30, CommitLimit: 32 << 30, CommitUsed: 8 << 30},
	}
}

// Set replaces the process table.
func (f *Fake) Set(procs ...Proc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Procs = append([]Proc(nil), procs...)
}

// Advance moves the fake clock.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Now = f.Now.Add(d)
}

// Sample returns a copy of the scripted state.
func (f *Fake) Sample() (*Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	return &Snapshot{At: f.Now, Clock: f.Now.UnixNano(), Procs: append([]Proc(nil), f.Procs...), Mem: f.Mem}, nil
}

// Clock is the fake clock: scripted start stamps are unix nanoseconds.
func (f *Fake) Clock() (now, step int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Now.UnixNano(), 0
}

// Cwd returns the scripted working directory.
func (f *Fake) Cwd(pid uint32) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.Cwds[pid]; ok {
		return d, nil
	}
	return "", ErrUnsupported
}

// Track is a no-op.
func (f *Fake) Track([]ProcID) {}

// Memory implements Sampler.
func (f *Fake) Memory() (SysMem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Mem, f.Err
}
