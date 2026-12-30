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
	return s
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
		name := p.Name
		if len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
			name = name[:len(name)-4]
		}
		if name == "" {
			name = "(no name)"
		}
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
}

// NewSession prepares a standalone collection.
func NewSession(o Options) *Session {
	if o.Settle <= 0 {
		o.Settle = 500 * time.Millisecond
	}
	smp := sample.New()
	return &Session{o: o, Sampler: smp,
		Tracker: detect.NewTracker(detect.Options{ScopeRoot: o.ScopeRoot, Cwd: smp.Cwd, Extra: o.Extra})}
}

// Snapshot returns the current state with no governor data.
func (c *Session) Snapshot() (*state.Snapshot, error) {
	if !c.primed {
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
	s := Build(c.Tracker, snap, detect.ViewOptions{Home: Home(), ShowArgs: c.o.ShowArgs, Members: c.o.Members, Others: true})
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
