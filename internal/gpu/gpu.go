// Package gpu reads what the graphics cards of this machine are doing: how
// busy each one is, how much of its memory is in use, and how much of both
// each process accounts for.
//
// It only reads. Nothing is queued, slowed or paused because of a graphics
// card: the governor governs by main memory. The numbers are there to be
// seen beside the memory and the processor of every agent.
//
// Where they come from:
//
//   - Windows: the system's own counters ("GPU Engine", "GPU Process Memory",
//     "GPU Adapter Memory"), the ones Task Manager shows. They cover every
//     maker's card and every process, need no extra program and no rights,
//     and reading them does not wake a sleeping card. They do not count
//     compute work (CUDA) as time a card of NVIDIA's is busy, so for such a
//     card that is in use the driver's own `nvidia-smi` is asked as well,
//     and the larger figure counts.
//   - Linux: `nvidia-smi`, where it is installed (NVIDIA cards). It is only
//     run while someone is looking at a view, because every run wakes the
//     card.
//   - Elsewhere: nothing.
package gpu

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

// ErrNone is returned by Open on a machine where nothing can be read: no
// graphics card the system reports on, or no tool to ask.
var ErrNone = errors.New("no graphics card to read")

// Adapter is one graphics card.
type Adapter struct {
	Name string
	// Total is the card's own memory in bytes (dedicated memory); 0 when the
	// system does not say. Used is how much of it is in use.
	Total uint64
	Used  uint64
	// Shared is main memory the card uses besides its own (Windows).
	Shared uint64
	// Busy is how busy the card is, 0 to 100: the share of time its busiest
	// engine (3D, compute, video...) was at work, as Task Manager shows it.
	Busy float64
}

// Free is the part of the card's own memory that is not in use.
func (a Adapter) Free() uint64 {
	if a.Total <= a.Used {
		return 0
	}
	return a.Total - a.Used
}

// UsedPct is the share of the card's own memory in use, 0 to 100 (0 when the
// total is not known).
func (a Adapter) UsedPct() float64 {
	if a.Total == 0 {
		return 0
	}
	return 100 * float64(min(a.Used, a.Total)) / float64(a.Total)
}

// Use is what one process, or a group of processes, accounts for.
type Use struct {
	// Busy is the share of time the group kept its busiest engine at work,
	// 0 to 100. Processes on the same engine add up; different engines do
	// not (a card that decodes video and draws at the same time is as busy
	// as the busier of the two), so a group is never busier than its card.
	Busy float64
	// Mem is the cards' own memory the group holds, Shared the main memory
	// it holds for them besides.
	Mem    uint64
	Shared uint64
}

// Shown reports whether the use is worth a line or a column of its own.
func (u Use) Shown() bool { return u.Mem >= 8<<20 || u.Busy >= 0.5 }

// engUse is the time one process kept one engine busy.
type engUse struct {
	eng int // index of the engine in this reading
	pct float64
}

type procUse struct {
	mem, shared uint64
	eng         []engUse
}

// Reading is one look at the cards.
type Reading struct {
	At       time.Time
	Adapters []Adapter // the largest card first
	// PerProcess says the source knows what each process uses. Without it
	// only the cards' own totals are known.
	PerProcess bool

	procs   map[uint32]*procUse
	engines int // how many engines the reading has
}

// Use adds up what the given processes account for. It is safe on a nil
// reading, which knows of no use at all.
func (r *Reading) Use(pids ...uint32) Use {
	var u Use
	if r == nil || len(r.procs) == 0 {
		return u
	}
	var acc []float64
	for _, pid := range pids {
		p := r.procs[pid]
		if p == nil {
			continue
		}
		u.Mem += p.mem
		u.Shared += p.shared
		for _, e := range p.eng {
			if acc == nil {
				acc = make([]float64, r.engines)
			}
			acc[e.eng] += e.pct
		}
	}
	for _, v := range acc {
		u.Busy = max(u.Busy, v)
	}
	u.Busy = tenth(min(u.Busy, 100))
	return u
}

// tenth rounds a share to one place: more is not measured.
func tenth(pct float64) float64 { return math.Round(pct*10) / 10 }

// PIDs lists the processes that use a card, the one holding the most of the
// cards' memory first.
func (r *Reading) PIDs() []uint32 {
	if r == nil {
		return nil
	}
	var out []uint32
	for pid := range r.procs {
		if r.Use(pid).Shown() {
			out = append(out, pid)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := r.procs[out[i]], r.procs[out[j]]
		if a.mem != b.mem {
			return a.mem > b.mem
		}
		return out[i] < out[j]
	})
	return out
}

// Made returns a reading with the given cards and the given use per process,
// for tests and for views of invented data. Every process is on the same
// engine, so their busy shares add up.
func Made(adapters []Adapter, procs map[uint32]Use) *Reading {
	r := &Reading{At: time.Now(), Adapters: append([]Adapter{}, adapters...), PerProcess: true, engines: 1}
	for pid, u := range procs {
		p := r.proc(pid)
		p.mem, p.shared = u.Mem, u.Shared
		if u.Busy > 0 {
			p.eng = []engUse{{0, u.Busy}}
		}
	}
	return r
}

// proc returns the entry of a process, making it when it is new.
func (r *Reading) proc(pid uint32) *procUse {
	if r.procs == nil {
		r.procs = map[uint32]*procUse{}
	}
	p := r.procs[pid]
	if p == nil {
		p = &procUse{}
		r.procs[pid] = p
	}
	return p
}

// sortAdapters puts the card with the most memory of its own first, and
// among equals the one that was found first.
func (r *Reading) sortAdapters() {
	sort.SliceStable(r.Adapters, func(i, j int) bool { return r.Adapters[i].Total > r.Adapters[j].Total })
}

// Reader reads the cards. A Reader is used by one goroutine at a time.
type Reader interface {
	Read() (*Reading, error)
	Close()
}

// Short is a card's name without the words that say nothing: the maker's
// name in front and the trademark signs. "NVIDIA GeForce RTX 3050 Laptop GPU"
// becomes "GeForce RTX 3050 Laptop GPU", "AMD Radeon(TM) Graphics" becomes
// "Radeon Graphics".
func Short(name string) string {
	for _, cut := range []string{"(TM)", "(R)", "(tm)", "(r)", "\u2122", "\u00ae"} {
		name = strings.ReplaceAll(name, cut, "")
	}
	name = strings.Join(strings.Fields(name), " ")
	for _, pre := range []string{"NVIDIA ", "AMD ", "Intel ", "Advanced Micro Devices, Inc. ", "Intel Corporation "} {
		if len(name) > len(pre) && strings.EqualFold(name[:len(pre)], pre) {
			name = name[len(pre):]
			break
		}
	}
	if name == "" {
		return "GPU"
	}
	return name
}
