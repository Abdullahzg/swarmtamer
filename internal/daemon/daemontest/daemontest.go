// Package daemontest runs a real daemon inside a test process against a
// scripted process table. Nothing is started on the machine and no real
// process is ever touched.
package daemontest

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Table is a scripted process table on the real clock.
type Table struct {
	mu    sync.Mutex
	procs map[uint32]sample.Proc
	Mem   sample.SysMem
	now   func() int64 // the process clock; nil means the wall clock
	step  int64        // start stamps are rounded down to this
	// How often the daemon read the whole table, and memory alone.
	walks, glances int
	// How long reading the whole table takes, to stand in for a real one.
	walkCost time.Duration
}

// SetWalkCost makes every read of the whole table take this long.
func (t *Table) SetWalkCost(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.walkCost = d
}

// Looks reports how often the daemon has read the whole table (walks) and
// memory alone (glances).
func (t *Table) Looks() (walks, glances int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.walks, t.glances
}

// Memory implements sample.Sampler.
func (t *Table) Memory() (sample.SysMem, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.glances++
	return t.Mem, nil
}

// SetClock replaces the clock that start stamps are taken from. Linux counts
// them from boot in steps of 10 ms; a test passes such a clock here to prove
// nothing compares a start stamp with the wall clock.
func (t *Table) SetClock(now func() int64, step time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now, t.step = now, int64(step)
}

func (t *Table) clock() int64 {
	if t.now != nil {
		return t.now()
	}
	return time.Now().UnixNano()
}

// Clock implements sample.Sampler.
func (t *Table) Clock() (now, step int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.clock(), t.step
}

// NewTable returns an empty table on a 16 GB machine with 8 GB available.
func NewTable() *Table {
	return &Table{procs: map[uint32]sample.Proc{},
		Mem: sample.SysMem{Total: 16 << 30, Avail: 8 << 30, CommitLimit: 32 << 30, CommitUsed: 8 << 30}}
}

// Add puts a process in the table, created now. memMB is its memory.
func (t *Table) Add(pid, ppid uint32, name, cmdline string, memMB int) sample.Proc {
	t.mu.Lock()
	defer t.mu.Unlock()
	create := t.clock()
	if t.step > 0 {
		create -= create % t.step
	}
	p := sample.Proc{PID: pid, PPID: ppid, Create: create, Name: name, Path: "/bin/" + name,
		Cmdline: cmdline, Mem: uint64(memMB) << 20}
	t.procs[pid] = p
	return p
}

// AddAt puts a process in the table with a given start stamp.
func (t *Table) AddAt(create int64, pid, ppid uint32, name, cmdline string, memMB int) sample.Proc {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := sample.Proc{PID: pid, PPID: ppid, Create: create, Name: name, Path: "/bin/" + name,
		Cmdline: cmdline, Mem: uint64(memMB) << 20}
	t.procs[pid] = p
	return p
}

// Remove takes a process out of the table (it exited).
func (t *Table) Remove(pids ...uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, pid := range pids {
		delete(t.procs, pid)
	}
}

// SetMem changes a process's memory.
func (t *Table) SetMem(pid uint32, memMB int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p, ok := t.procs[pid]; ok {
		p.Mem = uint64(memMB) << 20
		t.procs[pid] = p
	}
}

// SetCPU sets the processor time a process has used since it started.
func (t *Table) SetCPU(pid uint32, used time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p, ok := t.procs[pid]; ok {
		p.CPU = used
		t.procs[pid] = p
	}
}

// SetAvail changes the machine's available memory.
func (t *Table) SetAvail(mb int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Mem.Avail = uint64(mb) << 20
}

// Sample implements sample.Sampler.
func (t *Table) Sample() (*sample.Snapshot, error) {
	t.mu.Lock()
	cost := t.walkCost
	t.mu.Unlock()
	if cost > 0 {
		time.Sleep(cost)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.walks++
	s := &sample.Snapshot{At: time.Now(), Clock: t.clock(), Mem: t.Mem}
	for _, p := range t.procs {
		s.Procs = append(s.Procs, p)
	}
	return s, nil
}

// Cwd implements sample.Sampler.
func (t *Table) Cwd(uint32) (string, error) { return "", sample.ErrUnsupported }

// Track implements sample.Sampler.
func (t *Table) Track([]sample.ProcID) {}

// Rig is a daemon under test.
type Rig struct {
	T      *testing.T
	D      *daemon.Daemon
	Table  *Table
	Paths  config.Paths
	Client *ipc.Client
	// Fake stands in for the operating system: it records every priority
	// change, freeze, thaw and kill the daemon asks for and touches nothing.
	Fake *actuate.Fake

	done chan error
	once sync.Once
}

// Stop asks the daemon to exit and waits until it has cleaned up. The test's
// cleanup calls it too; calling it twice is fine.
func (r *Rig) Stop() {
	r.T.Helper()
	r.once.Do(func() {
		r.D.Stop("test ended")
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			r.T.Error("the daemon did not stop within 5 s")
		}
	})
}

// Start runs a daemon with its state in a temporary directory. The daemon is
// stopped when the test ends. edit may adjust the options before it starts.
func Start(t *testing.T, cfg config.Config, edit func(o *daemon.Options)) *Rig {
	t.Helper()
	home := t.TempDir()
	t.Setenv(brand.Env("HOME"), home)
	t.Setenv(brand.Env("DISABLE"), "")
	paths := config.Locate()
	// An auto-start from inside a test would run the test binary: never.
	old := ipc.Spawn
	ipc.Spawn = func(config.Paths, []string) error { return os.ErrNotExist }
	t.Cleanup(func() { ipc.Spawn = old })

	tab := NewTable()
	fake := &actuate.Fake{OtherUser: map[uint32]bool{}, Gone: map[uint32]bool{}, Fail: map[actuate.Action]error{}}
	o := daemon.Options{Paths: paths, Cfg: cfg, Sampler: tab, Stay: true, Backend: fake}
	if edit != nil {
		edit(&o)
	}
	if o.Sampler != tab {
		if tt, ok := o.Sampler.(*Table); ok {
			tab = tt
		}
	}
	d, err := daemon.New(o)
	if err != nil {
		t.Fatalf("daemon did not start: %v", err)
	}
	r := &Rig{T: t, D: d, Table: tab, Paths: paths, Fake: fake, done: make(chan error, 1)}
	go func() { r.done <- d.Serve() }()
	t.Cleanup(r.Stop)
	c, err := ipc.Dial(paths)
	if err != nil {
		t.Fatalf("cannot reach the daemon: %v", err)
	}
	r.Client = c
	return r
}

// State kicks the daemon to sample now and returns the fresh snapshot.
func (r *Rig) State() *state.Snapshot {
	r.T.Helper()
	r.D.Tick()
	var s state.Snapshot
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := r.Client.Call(ctx, "/v1/state", ipc.StateReq{Members: true, GPU: true}, &s); err != nil {
		r.T.Fatalf("state: %v", err)
	}
	return &s
}

// Eventually polls the state until ok returns true.
func (r *Rig) Eventually(d time.Duration, what string, ok func(s *state.Snapshot) bool) *state.Snapshot {
	r.T.Helper()
	deadline := time.Now().Add(d)
	for {
		s := r.State()
		if ok(s) {
			return s
		}
		if time.Now().After(deadline) {
			b, _ := json.MarshalIndent(s, "", " ")
			r.T.Fatalf("timed out after %s waiting for: %s\nlast state: %s", d, what, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Stream is one open /v1/acquire call.
type Stream struct {
	Lines  chan ipc.AcquireLine
	Err    chan error
	Cancel context.CancelFunc
}

// Acquire opens an acquire stream and returns after its first line.
func (r *Rig) Acquire(req ipc.AcquireReq) (*Stream, ipc.AcquireLine) {
	r.T.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st := &Stream{Lines: make(chan ipc.AcquireLine, 64), Err: make(chan error, 1), Cancel: cancel}
	r.T.Cleanup(cancel)
	go func() {
		st.Err <- r.Client.Stream(ctx, "/v1/acquire", req, 3*time.Second, 6*time.Second, func(b []byte) bool {
			var l ipc.AcquireLine
			if json.Unmarshal(b, &l) != nil {
				return true
			}
			st.Lines <- l
			return l.State == ipc.Queued
		})
	}()
	select {
	case l := <-st.Lines:
		return st, l
	case err := <-st.Err:
		r.T.Fatalf("acquire: %v", err)
	case <-time.After(5 * time.Second):
		r.T.Fatal("acquire: no first line within 5 s")
	}
	return nil, ipc.AcquireLine{}
}

// Wait returns the first line of the stream that is not "queued".
func (s *Stream) Wait(t *testing.T, d time.Duration) ipc.AcquireLine {
	t.Helper()
	deadline := time.After(d)
	for {
		select {
		case l := <-s.Lines:
			if l.State != ipc.Queued {
				return l
			}
		case err := <-s.Err:
			// The stream ends right after its last line: read what is buffered
			// before deciding nothing came.
			for {
				select {
				case l := <-s.Lines:
					if l.State != ipc.Queued {
						return l
					}
					continue
				default:
				}
				break
			}
			t.Fatalf("the acquire stream ended without an answer: %v", err)
		case <-deadline:
			t.Fatalf("still queued after %s", d)
		}
	}
}
