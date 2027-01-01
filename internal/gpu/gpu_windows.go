//go:build windows

package gpu

import (
	"errors"
	"fmt"
	"sort"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The system's performance counters, read through pdh.dll. These are the
// numbers Task Manager shows; the graphics kernel keeps them for every card
// of every maker, and reading them starts nothing on a card.
var (
	pdh                    = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQuery       = pdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglish      = pdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollect         = pdh.NewProc("PdhCollectQueryData")
	procPdhGetArray        = pdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery      = pdh.NewProc("PdhCloseQuery")
	errCountersKeepGrowing = errors.New("the list of counters kept growing while it was read")
)

const (
	pdhFmtDouble   = 0x00000200
	pdhFmtLarge    = 0x00000400
	pdhFmtNoCap100 = 0x00008000
	pdhMoreData    = 0x800007D2

	pdhValid = 0 // PDH_CSTATUS_VALID_DATA
	pdhNew   = 1 // PDH_CSTATUS_NEW_DATA
)

// pdhItem is PDH_FMT_COUNTERVALUE_ITEM_W on a 64-bit system: the instance's
// name, then the value with its status. value holds a double or a 64-bit
// integer, whichever format was asked for.
type pdhItem struct {
	name   *uint16
	status uint32
	_      uint32
	value  uint64
}

// readEvery: a look at the counters takes about a millisecond, so every
// look a view asks for is taken.
const readEvery = 0

const (
	// A busy share is the change between two readings of a counter. After a
	// long pause the first of the two is taken anew, this long before the
	// second, so the share is of the last moment and not of the whole pause.
	stalePause = 5 * time.Second
	primeGap   = 250 * time.Millisecond
	// The names and sizes of the cards are asked again when a card shows up
	// that is not known, but not more often than this.
	cardsEvery = 30 * time.Second
)

type winReader struct {
	query                          uintptr
	cEngine, cProcDed, cProcShared uintptr
	cCardDed, cCardShared          uintptr
	collected                      time.Time
	buf                            []uint64
	cards                          map[uint64]cardInfo // by the card's id
	cardsAt                        time.Time
	cardsKnown                     bool

	// nvidia-smi, for NVIDIA cards (see smi below).
	smiPath    string    // "" where it is not installed
	smiLast    *smiLook  // its last answer
	smiAt      time.Time // when that was given
	smiRetry   time.Time // after a failure: not asked before this
	smiNoProcs time.Time // after a failure to name the processes: not asked for them before this
}

type cardInfo struct {
	name     string
	total    uint64
	software bool
	nvidia   bool
}

// Windows does not count compute work (CUDA: a local model, a training run)
// as time a card of NVIDIA's is busy: its counters read 0% while the card
// runs flat out. So NVIDIA's own nvidia-smi, which comes with the driver, is
// asked as well, and the larger figure counts.
const (
	// It is asked only about a card that holds at least this much memory.
	// A laptop's second card that sleeps holds next to nothing, and a
	// program that computes on a card holds far more, so a sleeping card is
	// not woken by the question.
	smiInUse = 64 << 20
	// One answer takes about a tenth of a second and is kept this long.
	smiEvery = 3 * time.Second
	// After a failure the tool is left alone this long.
	smiBackOff = time.Minute
)

// smi returns what nvidia-smi says, asking it when the last answer is old.
func (w *winReader) smi() *smiLook {
	if w.smiPath == "" {
		return nil
	}
	now := time.Now()
	if w.smiLast != nil && now.Sub(w.smiAt) < smiEvery {
		return w.smiLast
	}
	if now.Before(w.smiRetry) {
		return nil
	}
	l, err := smiTool{path: w.smiPath}.look(!now.Before(w.smiNoProcs))
	if err != nil {
		w.smiLast, w.smiRetry = nil, time.Now().Add(smiBackOff)
		return nil
	}
	if l.procsFailed {
		w.smiNoProcs = time.Now().Add(smiBackOff)
	}
	w.smiLast, w.smiAt = l, time.Now()
	return l
}

// Open starts reading this machine's cards. It returns ErrNone where
// Windows keeps no such counters or knows of no card.
func Open() (Reader, error) {
	if pdh.Load() != nil {
		return nil, ErrNone
	}
	w := &winReader{}
	if r, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&w.query))); r != 0 {
		return nil, ErrNone
	}
	add := func(path string) uintptr {
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return 0
		}
		var c uintptr
		if r, _, _ := procPdhAddEnglish.Call(w.query, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&c))); r != 0 {
			return 0
		}
		return c
	}
	w.cEngine = add(`\GPU Engine(*)\Utilization Percentage`)
	w.cProcDed = add(`\GPU Process Memory(*)\Dedicated Usage`)
	w.cProcShared = add(`\GPU Process Memory(*)\Shared Usage`)
	w.cCardDed = add(`\GPU Adapter Memory(*)\Dedicated Usage`)
	w.cCardShared = add(`\GPU Adapter Memory(*)\Shared Usage`)
	if w.cCardDed == 0 || w.cEngine == 0 {
		w.Close()
		return nil, ErrNone
	}
	if err := w.collect(); err != nil {
		w.Close()
		return nil, ErrNone
	}
	w.smiPath = findSmi()
	return w, nil
}

func (w *winReader) Close() {
	if w.query != 0 {
		procPdhCloseQuery.Call(w.query)
		w.query = 0
	}
}

func (w *winReader) collect() error {
	if r, _, _ := procPdhCollect.Call(w.query); r != 0 {
		return fmt.Errorf("reading the graphics counters failed (0x%08X)", uint32(r))
	}
	w.collected = time.Now()
	return nil
}

// array calls each for every instance of a counter that has a value.
func (w *winReader) array(counter uintptr, format uint32, each func(name string, value uint64)) error {
	if counter == 0 {
		return nil
	}
	for try := 0; try < 4; try++ {
		var size, count uint32
		r, _, _ := procPdhGetArray.Call(counter, uintptr(format), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
		if uint32(r) != pdhMoreData {
			// No instance, or no value yet: the counter has nothing to say.
			return nil
		}
		// Room for what showed up between the two calls.
		need := int(size)/8 + 1 + 512
		if cap(w.buf) < need {
			w.buf = make([]uint64, need)
		}
		buf := w.buf[:need]
		size = uint32(len(buf) * 8)
		r, _, _ = procPdhGetArray.Call(counter, uintptr(format), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0])))
		if uint32(r) == pdhMoreData {
			continue
		}
		if r != 0 {
			return nil
		}
		items := unsafe.Slice((*pdhItem)(unsafe.Pointer(&buf[0])), count)
		for i := range items {
			it := &items[i]
			if (it.status != pdhValid && it.status != pdhNew) || it.name == nil {
				continue
			}
			each(windows.UTF16PtrToString(it.name), it.value)
		}
		return nil
	}
	return errCountersKeepGrowing
}

func (w *winReader) Read() (*Reading, error) {
	switch gap := time.Since(w.collected); {
	case gap > stalePause:
		if err := w.collect(); err != nil {
			return nil, err
		}
		time.Sleep(primeGap)
	case gap < primeGap:
		time.Sleep(primeGap - gap)
	}
	if err := w.collect(); err != nil {
		return nil, err
	}
	at := w.collected

	type mem struct{ used, shared uint64 }
	cardMem := map[card]*mem{}
	note := func(name string) *mem {
		in, ok := parseInst(name)
		if !ok {
			return nil
		}
		m := cardMem[in.card()]
		if m == nil {
			m = &mem{}
			cardMem[in.card()] = m
		}
		return m
	}
	if err := w.array(w.cCardDed, pdhFmtLarge, func(name string, v uint64) {
		if m := note(name); m != nil {
			m.used = v
		}
	}); err != nil {
		return nil, err
	}
	if err := w.array(w.cCardShared, pdhFmtLarge, func(name string, v uint64) {
		if m := note(name); m != nil {
			m.shared = v
		}
	}); err != nil {
		return nil, err
	}

	// The cards' names and sizes, asked again when one is not known.
	unknown := !w.cardsKnown
	for c := range cardMem {
		if _, ok := w.cards[c.luid]; !ok {
			unknown = true
		}
	}
	if unknown && (w.cardsAt.IsZero() || time.Since(w.cardsAt) >= cardsEvery) {
		w.cardsAt = time.Now()
		if cards, err := listCards(); err == nil {
			w.cards, w.cardsKnown = cards, true
		}
	}

	b := newBuild()
	n := 0
	var nvidia []card // NVIDIA cards that are in use
	for c, m := range cardMem {
		info, ok := w.cards[c.luid]
		switch {
		case ok && info.software:
			continue
		case !ok && w.cardsKnown:
			continue // a card that came and went, or one Windows does not list
		case !ok && m.used == 0 && m.shared < 64<<20:
			continue // nothing known about it and nothing on it
		}
		name := info.name
		if name == "" {
			n++
			name = fmt.Sprintf("GPU %d", n)
		}
		b.adapter(c, name, info.total)
		b.adapterMem(c, m.used, 0, false)
		b.adapterMem(c, 0, m.shared, true)
		if info.nvidia && m.used >= smiInUse {
			nvidia = append(nvidia, c)
		}
	}
	if len(b.r.Adapters) == 0 {
		return nil, ErrNone
	}
	if len(nvidia) > 0 {
		if look := w.smi(); look != nil {
			sort.Slice(nvidia, func(i, j int) bool {
				if nvidia[i].luid != nvidia[j].luid {
					return nvidia[i].luid < nvidia[j].luid
				}
				return nvidia[i].phys < nvidia[j].phys
			})
			names, used := make([]string, len(nvidia)), make([]uint64, len(nvidia))
			for i, c := range nvidia {
				names[i], used[i] = w.cards[c.luid].name, cardMem[c].used
			}
			for i, number := range matchSmi(names, used, look.cards) {
				if number >= 0 {
					b.smiProcs(nvidia[i], number, look.procs, false)
					b.adapterBusy(nvidia[i], look.cards[number].Busy)
				}
			}
		}
	}
	if err := w.array(w.cProcDed, pdhFmtLarge, func(name string, v uint64) {
		if in, ok := parseInst(name); ok {
			b.procMem(in, v, false)
		}
	}); err != nil {
		return nil, err
	}
	if err := w.array(w.cProcShared, pdhFmtLarge, func(name string, v uint64) {
		if in, ok := parseInst(name); ok {
			b.procMem(in, v, true)
		}
	}); err != nil {
		return nil, err
	}
	if err := w.array(w.cEngine, pdhFmtDouble|pdhFmtNoCap100, func(name string, v uint64) {
		if in, ok := parseInst(name); ok {
			b.engine(in, float64frombits(v))
		}
	}); err != nil {
		return nil, err
	}
	r := b.done()
	r.At = at
	return r, nil
}

func float64frombits(v uint64) float64 { return *(*float64)(unsafe.Pointer(&v)) }

// The list of cards comes from DXGI, the part of Windows every program asks
// for its graphics cards. It is loaded for the question and let go again.

type comObject struct{ vtbl *[16]uintptr }

func (o *comObject) release() {
	syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
}

// DXGI_ADAPTER_DESC1.
type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	LuidLow               uint32
	LuidHigh              int32
	Flags                 uint32
}

// IID_IDXGIFactory1.
var iidDXGIFactory1 = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}

const (
	vtFactoryEnumAdapters1 = 12
	vtAdapterGetDesc1      = 10
	dxgiAdapterSoftware    = 2
	vendorMicrosoft        = 0x1414
	vendorNVIDIA           = 0x10DE
)

func listCards() (map[uint64]cardInfo, error) {
	h, err := windows.LoadLibraryEx("dxgi.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	defer windows.FreeLibrary(h)
	create, err := windows.GetProcAddress(h, "CreateDXGIFactory1")
	if err != nil {
		return nil, err
	}
	var factory *comObject
	if hr, _, _ := syscall.SyscallN(create, uintptr(unsafe.Pointer(&iidDXGIFactory1)), uintptr(unsafe.Pointer(&factory))); int32(hr) < 0 || factory == nil {
		return nil, fmt.Errorf("the list of graphics cards could not be asked for (0x%08X)", uint32(hr))
	}
	defer factory.release()
	out := map[uint64]cardInfo{}
	for i := 0; i < 32; i++ {
		var ad *comObject
		if hr, _, _ := syscall.SyscallN(factory.vtbl[vtFactoryEnumAdapters1], uintptr(unsafe.Pointer(factory)), uintptr(i), uintptr(unsafe.Pointer(&ad))); int32(hr) < 0 || ad == nil {
			break // no more cards
		}
		var d dxgiAdapterDesc1
		hr, _, _ := syscall.SyscallN(ad.vtbl[vtAdapterGetDesc1], uintptr(unsafe.Pointer(ad)), uintptr(unsafe.Pointer(&d)))
		ad.release()
		if int32(hr) < 0 {
			continue
		}
		out[uint64(uint32(d.LuidHigh))<<32|uint64(d.LuidLow)] = cardInfo{
			name:     windows.UTF16ToString(d.Description[:]),
			total:    uint64(d.DedicatedVideoMemory),
			software: d.Flags&dxgiAdapterSoftware != 0 || d.VendorID == vendorMicrosoft,
			nvidia:   d.VendorID == vendorNVIDIA,
		}
	}
	return out, nil
}
