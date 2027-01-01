// Package collect builds a state.Snapshot directly from the process table,
// without a daemon. The views fall back to it when the governor is not running,
// and the daemon reuses Build for the parts that do not depend on the queue.
package collect

import (
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/govern"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Options for a standalone collection.
type Options struct {
	ScopeRoot uint32
	ShowArgs  bool
	Members   bool
	Extra     []detect.Signature
	Settle    time.Duration // time between the two passes used to measure CPU
	// GPU: also read the graphics cards. The views ask for it; what only
	// wants a count of agents does not.
	GPU bool
}

// InWSL reports whether we run inside a WSL virtual machine.
func InWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return false
	}
	s := strings.ToLower(string(b))
	return strings.Contains(s, "microsoft") || strings.Contains(s, "wsl")
}

// Home returns the user's home directory, or "".
func Home() string {
	h, _ := os.UserHomeDir()
	return h
}

// HostInfo describes this machine.
func HostInfo() state.Host {
	return state.Host{OS: runtime.GOOS, NumCPU: runtime.NumCPU(), InWSL: InWSL(), UptimeSecs: int64(sample.Uptime() / time.Second)}
}

// MemView converts a sampler reading to the published form.
func MemView(m sample.SysMem) state.Mem {
	v := state.Mem{Total: m.Total, Avail: m.Avail, UsedPct: m.UsedPct(), CommitPct: m.CommitPct(), Kernel: m.Kernel, KernelFixed: m.KernelFixed}
	if m.SwapTotal > m.SwapFree {
		v.SwapUsed = m.SwapTotal - m.SwapFree
	}
	if m.HasPSI {
		v.PSISome, v.PSIFull = m.PSISome10, m.PSIFull10
	}
	return v
}

// SignalsOf extracts ladder signals from a sampler reading.
func SignalsOf(m sample.SysMem) govern.Signals {
	return govern.Signals{Avail: m.Avail, CommitPct: m.CommitPct(), PSISome: m.PSISome10, PSIFull: m.PSIFull10, HasPSI: m.HasPSI}
}

// Build fills the parts of a snapshot that come from detection alone.
func Build(t *detect.Tracker, snap *sample.Snapshot, vo detect.ViewOptions) *state.Snapshot {
	s := &state.Snapshot{
		Schema: brand.SchemaVersion, Version: brand.Version, At: snap.At,
		Host: HostInfo(), Mem: MemView(snap.Mem),
	}
	s.Agents, s.Observed, s.Leftovers, s.LeftoverMem = t.View(vo)
	if s.Agents == nil {
		s.Agents = []state.Agent{}
	}
	if s.Observed == nil {
		s.Observed = []state.Agent{}
	}
	if s.Leftovers == nil {
		s.Leftovers = []state.Proc{}
	}
	s.Jobs, s.Queue = []state.Job{}, []state.Ticket{}
	if vo.Others && !t.Scoped() {
		s.Others, s.OtherMem, s.OtherProcs = Others(snap, func(id sample.ProcID) bool { return t.Member(id) != nil }, OthersShown)
	}
	s.GPUs = GPUView(vo.GPU)
	if vo.Others {
		s.GPUUsers = GPUUsers(t, snap, vo.GPU, GPUUsersShown)
	}
	return s
}

// GPUUsersShown is how many users of the graphics cards a view lists.
const GPUUsersShown = 8

// How long a view waits for the graphics cards: the first look for as long
// as a sleeping card can take to answer, a later one only a moment, with the
// last reading standing in.
const (
	gpuFirst = 5 * time.Second
	gpuNext  = 250 * time.Millisecond
)

// GPUView converts a look at the graphics cards to the published form.
func GPUView(g *gpu.Reading) []state.GPU {
	if g == nil {
		return nil
	}
	out := make([]state.GPU, 0, len(g.Adapters))
	for _, a := range g.Adapters {
		out = append(out, state.GPU{Name: a.Name, Total: a.Total, Used: a.Used, Shared: a.Shared, Busy: a.Busy})
	}
	return out
}

// GPUUsers lists who uses the graphics cards most: every agent as one line,
// and every other program by its name (never its command line), all its
// running copies together. The one that holds the most of the cards' memory
// comes first. A tracker that looks at a limited part of the machine lists
// its agents only. Nil when the cards do not say what each process uses.
func GPUUsers(t *detect.Tracker, snap *sample.Snapshot, g *gpu.Reading, top int) []state.GPUUser {
	if g == nil || !g.PerProcess {
		return nil
	}
	var list []state.GPUUser
	add := func(name string, agent int, pids []uint32) {
		u := g.Use(pids...)
		if !u.Shown() {
			return
		}
		n := 0
		for _, pid := range pids {
			if x := g.Use(pid); x.Mem > 0 || x.Shared > 0 || x.Busy > 0 {
				n++
			}
		}
		list = append(list, state.GPUUser{Name: name, Agent: agent, Procs: n, Mem: u.Mem, Shared: u.Shared, Busy: u.Busy})
	}
	for _, a := range t.Agents() {
		pids := make([]uint32, 0, len(a.Members))
		for id := range a.Members {
			pids = append(pids, id.PID)
		}
		name := a.Name
		if a.Label != "" {
			name = a.Label
		}
		add(name, a.N, pids)
	}
	if !t.Scoped() {
		using := map[uint32]bool{}
		for _, pid := range g.PIDs() {
			using[pid] = true
		}
		by := map[string][]uint32{}
		for i := range snap.Procs {
			p := &snap.Procs[i]
			if !using[p.PID] || t.Member(p.ID()) != nil {
				continue
			}
			by[programName(p.Name)] = append(by[programName(p.Name)], p.PID)
		}
		for name, pids := range by {
			add(name, 0, pids)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Mem != b.Mem {
			return a.Mem > b.Mem
		}
		if a.Busy != b.Busy {
			return a.Busy > b.Busy
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Agent < b.Agent
	})
	if len(list) > top {
		list = list[:top]
	}
	return list
}

// programName is a process name the way the views show it: without ".exe".
func programName(name string) string {
	if len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
		name = name[:len(name)-4]
	}
	if name == "" {
		name = "(no name)"
	}
	return name
}

// OthersShown is how many programs that are not agents a view lists, and
// OthersMinMem the size under which one is not worth a line.
const (
	OthersShown  = 6
	OthersMinMem = 64 << 20
)

// Others sums the processes that belong to no agent by program name and
// returns the largest ones, with the total over all of them. A program is
// named by its executable alone (never its command line), without ".exe".
// The system's own placeholder processes hold no memory of their own and
// are left out.
func Others(snap *sample.Snapshot, tracked func(sample.ProcID) bool, top int) (list []state.Other, mem uint64, procs int) {
	by := map[string]*state.Other{}
	for i := range snap.Procs {
		p := &snap.Procs[i]
		if p.PID == 0 || p.Mem == 0 || tracked(p.ID()) {
			continue
		}
		name := programName(p.Name)
		o := by[name]
		if o == nil {
			o = &state.Other{Name: name}
			by[name] = o
		}
		o.Procs++
		o.Mem += p.Mem
		mem += p.Mem
		procs++
	}
	for _, o := range by {
		if o.Mem >= OthersMinMem {
			list = append(list, *o)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Mem != list[j].Mem {
			return list[i].Mem > list[j].Mem
		}
		return list[i].Name < list[j].Name
	})
	if len(list) > top {
		list = list[:top]
	}
	return list, mem, procs
}

// Session samples the machine directly, with no daemon. The first Snapshot
// call takes two passes (to measure CPU); later calls take one.
type Session struct {
	o       Options
	Sampler sample.Sampler
	Tracker *detect.Tracker
	primed  bool
	gpu     *gpu.Source // nil: the graphics cards are not read
}

// NewSession prepares a standalone collection.
func NewSession(o Options) *Session {
	if o.Settle <= 0 {
		o.Settle = 500 * time.Millisecond
	}
	smp := sample.New()
	c := &Session{o: o, Sampler: smp,
		Tracker: detect.NewTracker(detect.Options{ScopeRoot: o.ScopeRoot, Cwd: smp.Cwd, Extra: o.Extra})}
	if o.GPU {
		c.gpu = gpu.NewSource()
	}
	return c
}

// Snapshot returns the current state with no governor data.
func (c *Session) Snapshot() (*state.Snapshot, error) {
	if !c.primed {
		// A busy share is measured between two looks, like CPU: the first
		// look at the cards is taken here, before the wait.
		c.gpu.Prime()
		first, err := c.Sampler.Sample()
		if err != nil {
			return nil, err
		}
		c.Tracker.Update(first)
		c.Sampler.Track(c.Tracker.TrackedIDs())
		time.Sleep(c.o.Settle)
		c.primed = true
	}
	snap, err := c.Sampler.Sample()
	if err != nil {
		return nil, err
	}
	c.Tracker.Update(snap)
	c.Sampler.Track(c.Tracker.TrackedIDs())
	s := Build(c.Tracker, snap, detect.ViewOptions{Home: Home(), ShowArgs: c.o.ShowArgs, Members: c.o.Members, Others: true, GPU: c.gpu.Look(0, gpuFirst, gpuNext)})
	th := govern.DefaultThresholds(snap.Mem.Total)
	s.Level = th.Instant(SignalsOf(snap.Mem), 0).String()
	s.Mode = "observe"
	s.Slots = govern.DefaultSlots(snap.Mem.Total)
	s.Capacity = govern.AtLevel(govern.EstimateCapacity(snap.Mem.Avail, th, s.Agents, 0, 1536<<20), s.Level)
	return s, nil
}

// Standalone samples twice and returns a snapshot with no governor data.
func Standalone(o Options) (*state.Snapshot, error) {
	return NewSession(o).Snapshot()
}
