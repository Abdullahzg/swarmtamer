package gpu

import (
	"strconv"
	"strings"
)

// inst is what the name of one Windows counter instance says, for example
// "pid_10340_luid_0x00000000_0x000128A2_phys_0_eng_0_engtype_3D": which
// process, which card (the card's id and which physical card of a linked
// set) and which engine of the card.
type inst struct {
	pid    uint32
	luid   uint64 // the card's id: high part << 32 | low part
	phys   int
	eng    int
	hasPID bool
	hasEng bool
}

// card is the key of one physical card.
type card struct {
	luid uint64
	phys int
}

func (i inst) card() card { return card{i.luid, i.phys} }

// parseInst reads an instance name. ok is false when the name does not name
// a card.
func parseInst(name string) (in inst, ok bool) {
	f := strings.Split(name, "_")
	for k := 0; k < len(f); k++ {
		switch f[k] {
		case "pid":
			if k+1 < len(f) {
				if n, err := strconv.ParseUint(f[k+1], 10, 32); err == nil {
					in.pid, in.hasPID = uint32(n), true
				}
				k++
			}
		case "luid":
			if k+2 < len(f) {
				hi, err1 := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(f[k+1]), "0x"), 16, 32)
				lo, err2 := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(f[k+2]), "0x"), 16, 32)
				if err1 == nil && err2 == nil {
					in.luid, ok = hi<<32|lo, true
				}
				k += 2
			}
		case "phys":
			if k+1 < len(f) {
				in.phys, _ = strconv.Atoi(f[k+1])
				k++
			}
		case "eng":
			if k+1 < len(f) {
				if n, err := strconv.Atoi(f[k+1]); err == nil {
					in.eng, in.hasEng = n, true
				}
				k++
			}
		case "engtype":
			return in, ok // the rest is the engine's name, which may hold "_"
		}
	}
	return in, ok
}

// build puts the pieces read from the counters together. It is apart from
// the reading itself so that it can be tested with invented values.
type build struct {
	r       Reading
	cards   map[card]int // index in r.Adapters
	engines map[engKey]int
	busy    map[engKey]float64 // every process together, by engine
}

type engKey struct {
	c   card
	eng int
}

func newBuild() *build {
	return &build{cards: map[card]int{}, engines: map[engKey]int{}, busy: map[engKey]float64{}}
}

// adapter adds a card. Cards that were not added are left out of everything
// that follows (the software renderer every Windows has, for one).
func (b *build) adapter(c card, name string, total uint64) {
	if _, ok := b.cards[c]; ok {
		return
	}
	b.cards[c] = len(b.r.Adapters)
	b.r.Adapters = append(b.r.Adapters, Adapter{Name: name, Total: total})
}

func (b *build) adapterMem(c card, used, shared uint64, isShared bool) {
	i, ok := b.cards[c]
	if !ok {
		return
	}
	if isShared {
		b.r.Adapters[i].Shared = shared
	} else {
		b.r.Adapters[i].Used = used
	}
}

func (b *build) procMem(in inst, bytes uint64, isShared bool) {
	if _, ok := b.cards[in.card()]; !ok || !in.hasPID || bytes == 0 {
		return
	}
	p := b.r.proc(in.pid)
	if isShared {
		p.shared += bytes
	} else {
		p.mem += bytes
	}
}

func (b *build) engine(in inst, pct float64) {
	if _, ok := b.cards[in.card()]; !ok || !in.hasEng || pct <= 0 {
		return
	}
	k := engKey{in.card(), in.eng}
	e, ok := b.engines[k]
	if !ok {
		e = len(b.engines)
		b.engines[k] = e
	}
	b.busy[k] += pct
	if !in.hasPID {
		return
	}
	p := b.r.proc(in.pid)
	for i := range p.eng {
		if p.eng[i].eng == e {
			p.eng[i].pct += pct
			return
		}
	}
	p.eng = append(p.eng, engUse{e, pct})
}

// done returns the finished reading: every card as busy as its busiest
// engine, the largest card first.
func (b *build) done() *Reading {
	for k, v := range b.busy {
		a := &b.r.Adapters[b.cards[k.c]]
		a.Busy = max(a.Busy, min(v, 100))
	}
	for i := range b.r.Adapters {
		b.r.Adapters[i].Busy = tenth(b.r.Adapters[i].Busy)
	}
	b.r.engines = len(b.engines)
	b.r.PerProcess = true
	b.r.sortAdapters()
	return &b.r
}

// adapterBusy says how busy a card is by its maker's own count. The larger
// of this and the busiest engine counts.
func (b *build) adapterBusy(c card, pct float64) {
	if i, ok := b.cards[c]; ok && pct > 0 {
		b.r.Adapters[i].Busy = max(b.r.Adapters[i].Busy, min(pct, 100))
	}
}

// smiEngine is the engine number under which what nvidia-smi says stands:
// the share of time a process kept a card at work, compute work included.
// No engine the system counts has this number.
const smiEngine = 1 << 20

// smiProcs puts what nvidia-smi says about the processes of one card, the
// card it knows by number, into the build. withMem also takes the memory it
// names (Linux; on Windows the system's own counters have that, and
// nvidia-smi does not).
func (b *build) smiProcs(c card, number int, procs []smiProc, withMem bool) {
	for _, p := range procs {
		if p.card != number {
			continue
		}
		in := inst{pid: p.pid, luid: c.luid, phys: c.phys, eng: smiEngine, hasPID: true, hasEng: true}
		if p.busy > 0 {
			b.engine(in, p.busy)
		}
		if withMem && p.mem > 0 {
			b.procMem(in, uint64(p.mem), false)
		}
	}
}

// fromSmi makes a reading from what nvidia-smi says alone (Linux).
func fromSmi(l *smiLook) *Reading {
	b := newBuild()
	for i, a := range l.cards {
		c := card{luid: uint64(i)}
		b.adapter(c, a.Name, a.Total)
		b.adapterMem(c, a.Used, 0, false)
		// The card's own figure counts too: it holds the work of processes
		// the driver does not name.
		b.adapterBusy(c, a.Busy)
		b.smiProcs(c, i, l.procs, true)
	}
	r := b.done()
	r.PerProcess = len(l.procs) > 0
	return r
}
