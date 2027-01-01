package gpu

import (
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// The names Windows gives its counters say which process, which card and
// which engine a value is about.
func TestParseInst(t *testing.T) {
	cases := []struct {
		name string
		want inst
		ok   bool
	}{
		{"pid_10340_luid_0x00000000_0x000128A2_phys_0_eng_3_engtype_3D",
			inst{pid: 10340, luid: 0x128A2, eng: 3, hasPID: true, hasEng: true}, true},
		{"pid_1760_luid_0x00000001_0x00013e59_phys_1_eng_12_engtype_Compute_0",
			inst{pid: 1760, luid: 1<<32 | 0x13e59, phys: 1, eng: 12, hasPID: true, hasEng: true}, true},
		{"pid_4_luid_0x00000000_0x000128A2_phys_0_eng_0_engtype_", // an engine with no name
			inst{pid: 4, luid: 0x128A2, hasPID: true, hasEng: true}, true},
		{"pid_1804_luid_0x00000000_0x000128A2_phys_0", // memory of a process
			inst{pid: 1804, luid: 0x128A2, hasPID: true}, true},
		{"luid_0x00000000_0x00013E59_phys_0", // memory of a card
			inst{luid: 0x13E59}, true},
		{"_Total", inst{}, false},
		{"", inst{}, false},
		{"pid_12_luid_zz_0x1_phys_0", inst{pid: 12, hasPID: true}, false},
		{"pid_x_luid", inst{}, false},
	}
	for _, c := range cases {
		got, ok := parseInst(c.name)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%q: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

var (
	big   = card{luid: 0x13e59}
	small = card{luid: 0x128a2}
	soft  = card{luid: 0x13df1} // the software renderer: never added
)

func engineOf(pid uint32, c card, eng int) inst {
	return inst{pid: pid, luid: c.luid, phys: c.phys, eng: eng, hasPID: true, hasEng: true}
}

func memOf(pid uint32, c card) inst {
	return inst{pid: pid, luid: c.luid, phys: c.phys, hasPID: true}
}

// Two processes on the same engine add up. On different engines they do
// not: a card is as busy as its busiest engine, and so is any group of
// processes, so that no group is ever busier than its card.
func TestAGroupIsAsBusyAsItsBusiestEngine(t *testing.T) {
	b := newBuild()
	b.adapter(small, "AMD Radeon(TM) Graphics", 512<<20)
	b.adapter(big, "NVIDIA GeForce RTX 3050 Laptop GPU", 4<<30)
	b.engine(engineOf(10, big, 0), 30) // 3D
	b.engine(engineOf(11, big, 0), 25) // 3D
	b.engine(engineOf(10, big, 5), 40) // video decode
	b.engine(engineOf(12, small, 0), 10)
	b.engine(engineOf(13, soft, 0), 90) // a card that is left out
	b.engine(inst{luid: big.luid, eng: 0, hasEng: true}, 5)
	r := b.done()

	if len(r.Adapters) != 2 || r.Adapters[0].Name != "NVIDIA GeForce RTX 3050 Laptop GPU" {
		t.Fatalf("the largest card comes first: %+v", r.Adapters)
	}
	// 3D: 30 + 25 + 5 (no process named) = 60; video decode 40.
	if !near(r.Adapters[0].Busy, 60) || !near(r.Adapters[1].Busy, 10) {
		t.Errorf("cards: %.1f%% and %.1f%%, want 60%% and 10%%", r.Adapters[0].Busy, r.Adapters[1].Busy)
	}
	for _, c := range []struct {
		pids []uint32
		want float64
	}{
		{[]uint32{10}, 40},         // its busier engine
		{[]uint32{11}, 25},         //
		{[]uint32{10, 11}, 55},     // together on 3D: 30 + 25, more than 40
		{[]uint32{10, 11, 12}, 55}, // another card's engine does not add
		{[]uint32{13}, 0},          // on a card that is left out
		{[]uint32{99}, 0},          // not there
		{nil, 0},
	} {
		if got := r.Use(c.pids...).Busy; !near(got, c.want) {
			t.Errorf("processes %v: busy %.1f%%, want %.1f%%", c.pids, got, c.want)
		}
	}
	if !r.PerProcess {
		t.Error("the counters say what each process uses")
	}
}

// A share is never above 100, whatever the counters add up to.
func TestBusyIsNeverAbove100(t *testing.T) {
	b := newBuild()
	b.adapter(big, "card", 0)
	b.engine(engineOf(1, big, 0), 70)
	b.engine(engineOf(2, big, 0), 70)
	r := b.done()
	if r.Adapters[0].Busy != 100 || r.Use(1, 2).Busy != 100 {
		t.Errorf("card %.1f%%, both processes %.1f%%", r.Adapters[0].Busy, r.Use(1, 2).Busy)
	}
}

// Memory is the cards' own memory and adds up over processes and cards;
// main memory used for a card is counted apart.
func TestMemoryAddsUp(t *testing.T) {
	b := newBuild()
	b.adapter(big, "big", 4<<30)
	b.adapter(small, "small", 512<<20)
	b.adapterMem(big, 3<<30, 0, false)
	b.adapterMem(big, 0, 100<<20, true)
	b.adapterMem(soft, 1<<30, 0, false) // not a card that was added
	b.procMem(memOf(1, big), 2<<30, false)
	b.procMem(memOf(1, small), 50<<20, false)
	b.procMem(memOf(1, big), 10<<20, true)
	b.procMem(memOf(2, big), 1<<30, false)
	b.procMem(memOf(3, soft), 1<<30, false)
	b.procMem(memOf(4, big), 1<<20, false) // too little to be worth a line
	r := b.done()

	if a := r.Adapters[0]; a.Used != 3<<30 || a.Shared != 100<<20 || a.Free() != 1<<30 || !near(a.UsedPct(), 75) {
		t.Errorf("the big card: %+v", a)
	}
	if u := r.Use(1); u.Mem != 2<<30+50<<20 || u.Shared != 10<<20 {
		t.Errorf("process 1: %+v", u)
	}
	if u := r.Use(1, 2, 3, 99); u.Mem != 3<<30+50<<20 {
		t.Errorf("processes 1, 2, 3: %d MB", u.Mem>>20)
	}
	if got := r.PIDs(); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("who uses a card, the largest first: %v", got)
	}
}

// A reading that is not there knows of no use, and nothing breaks on it.
func TestNoReadingIsSafe(t *testing.T) {
	var r *Reading
	if u := r.Use(1, 2); u != (Use{}) || u.Shown() {
		t.Errorf("%+v", u)
	}
	if r.PIDs() != nil {
		t.Error("processes on no reading")
	}
	var s *Source
	if s.Fresh(time.Second) != nil || s.Latest(time.Second) != nil {
		t.Error("a reading from no source")
	}
	s.Prime()
	s.Close()
	if (Adapter{Used: 5}).UsedPct() != 0 || (Adapter{Total: 4, Used: 9}).Free() != 0 {
		t.Error("a card whose size is not known, or that holds more than its size")
	}
}

func TestShort(t *testing.T) {
	for name, want := range map[string]string{
		"NVIDIA GeForce RTX 3050 Laptop GPU": "GeForce RTX 3050 Laptop GPU",
		"AMD Radeon(TM) Graphics":            "Radeon Graphics",
		"Intel(R) UHD Graphics 620":          "UHD Graphics 620",
		"Intel(R) Arc(TM) A770 Graphics":     "Arc A770 Graphics",
		"Radeon RX 7800 XT":                  "Radeon RX 7800 XT",
		"Tesla T4":                           "Tesla T4",
		"NVIDIA":                             "NVIDIA",
		"":                                   "GPU",
	} {
		if got := Short(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// What nvidia-smi prints, as its own help describes the format.
func TestParseSmi(t *testing.T) {
	cards := parseSmiCards("NVIDIA GeForce RTX 3050 Laptop GPU, 12, 1130, 4096\nTesla T4, [N/A], 0, 15360\r\nQuadro, with a comma, 100, 8, 16\n\ngarbage\n")
	want := []Adapter{
		{Name: "NVIDIA GeForce RTX 3050 Laptop GPU", Busy: 12, Used: 1130 << 20, Total: 4096 << 20},
		{Name: "Tesla T4", Used: 0, Total: 15360 << 20},
		{Name: "Quadro, with a comma", Busy: 100, Used: 8 << 20, Total: 16 << 20},
	}
	if len(cards) != len(want) {
		t.Fatalf("got %+v", cards)
	}
	for i := range want {
		if cards[i] != want[i] {
			t.Errorf("card %d: %+v, want %+v", i, cards[i], want[i])
		}
	}
}

// The processes, as nvidia-smi prints them on Windows (this is what the
// driver of the laptop this was built on prints while a local model runs)
// and on Linux, where an older driver has fewer columns.
func TestParseSmiProcs(t *testing.T) {
	win := "# gpu         pid   type     sm    mem    enc    dec    jpg    ofa     fb   ccpm    command \r\n" +
		"# Idx           #    C/G      %      %      %      %      %      %     MB     MB    name \r\n" +
		"    0      10592     C     94     93      -      -      -      -      0      0    llama-server.ex\r\n" +
		"    0       4321     G      -      -      -      -      -      -      0      0    dwm.exe\r\n" +
		"    1       7777   C+G      3      1      -      -      -      -      0      0    a game.exe\r\n"
	procs, known := parseSmiProcs(win)
	want := []smiProc{
		{card: 0, pid: 10592, busy: 94, mem: 0},
		{card: 0, pid: 4321, busy: -1, mem: 0},
		{card: 1, pid: 7777, busy: 3, mem: 0},
	}
	if !known || len(procs) != len(want) {
		t.Fatalf("known %v, %+v", known, procs)
	}
	for i := range want {
		if procs[i] != want[i] {
			t.Errorf("process %d: %+v, want %+v", i, procs[i], want[i])
		}
	}

	linux := "# gpu        pid  type    sm   mem   enc   dec    fb   command\n" +
		"# Idx          #   C/G     %     %     %     %    MB   name\n" +
		"    0       1234     C    45    20     -     -  2048   python\n" +
		"    0       2345     G     -     -     -     -   120   Xorg\n"
	procs, known = parseSmiProcs(linux)
	want = []smiProc{
		{card: 0, pid: 1234, busy: 45, mem: 2048 << 20},
		{card: 0, pid: 2345, busy: -1, mem: 120 << 20},
	}
	if !known || len(procs) != len(want) {
		t.Fatalf("known %v, %+v", known, procs)
	}
	for i := range want {
		if procs[i] != want[i] {
			t.Errorf("process %d: %+v, want %+v", i, procs[i], want[i])
		}
	}

	// A card nobody uses, and a driver that names no process (inside WSL):
	// an answer, with no process in it.
	idle := "# gpu        pid  type    sm   mem   enc   dec    fb   command\n# Idx          #   C/G     %     %     %     %    MB   name\n    0          -     -     -     -     -     -     -   -\n"
	if procs, known := parseSmiProcs(idle); !known || len(procs) != 0 {
		t.Errorf("an idle card: known %v, %+v", known, procs)
	}
	// Not an answer at all.
	for _, out := range []string{"", "Failed to initialize NVML: Unknown Error\n", "    0      10592     C     94     93\n", "# Idx # C/G % %\n 0 1 C 1 1\n"} {
		if procs, known := parseSmiProcs(out); known || len(procs) != 0 {
			t.Errorf("%q: known %v, %+v", out, known, procs)
		}
	}
}

// A reading made from nvidia-smi alone (Linux): memory and busy time by
// process, the card at least as busy as the driver says it is.
func TestFromSmi(t *testing.T) {
	l := &smiLook{
		cards: []Adapter{
			{Name: "Small", Busy: 5, Used: 200 << 20, Total: 2048 << 20},
			{Name: "Big", Busy: 65, Used: 3100 << 20, Total: 24576 << 20},
		},
		procs: []smiProc{
			{card: 1, pid: 100, busy: 40, mem: 2048 << 20},
			{card: 1, pid: 200, busy: 30, mem: 1024 << 20},
			{card: 0, pid: 300, busy: -1, mem: 120 << 20},
		},
		procsKnown: true,
	}
	r := fromSmi(l)
	if !r.PerProcess || len(r.Adapters) != 2 || r.Adapters[0].Name != "Big" || r.Adapters[1].Name != "Small" {
		t.Fatalf("%+v", r.Adapters)
	}
	// Two processes kept the big card at work 40% and 30% of the time: it
	// was busy at least 70%, whatever the driver's own count of 65% says.
	if a := r.Adapters[0]; a.Busy != 70 || a.Used != 3100<<20 || a.Total != 24576<<20 {
		t.Errorf("the big card: %+v", a)
	}
	if a := r.Adapters[1]; a.Busy != 5 || a.Used != 200<<20 {
		t.Errorf("the small card: %+v", a)
	}
	if u := r.Use(100, 200); u.Busy != 70 || u.Mem != 3072<<20 {
		t.Errorf("the two processes on the big card: %+v", u)
	}
	if u := r.Use(300); u.Busy != 0 || u.Mem != 120<<20 {
		t.Errorf("the process on the small card: %+v", u)
	}

	// A driver that names no process: the cards alone.
	r = fromSmi(&smiLook{cards: []Adapter{{Name: "Card", Busy: 91, Used: 3923 << 20, Total: 4096 << 20}}, procsKnown: true})
	if r.PerProcess || len(r.Adapters) != 1 || r.Adapters[0].Busy != 91 || len(r.PIDs()) != 0 {
		t.Errorf("%+v, per process %v", r.Adapters, r.PerProcess)
	}
}

// On Windows the system's counters give the memory and the time spent
// drawing, and nvidia-smi adds the time spent computing. A local model that
// computes flat out must not read as an idle card.
func TestComputeWorkCountsAsBusy(t *testing.T) {
	nv := card{luid: 0x128A2}
	b := newBuild()
	b.adapter(nv, "NVIDIA GeForce RTX 3050 Laptop GPU", 4096<<20)
	b.adapterMem(nv, 3927<<20, 0, false)
	// What the system's counters say: the model holds the memory, and only
	// the desktop keeps an engine a little busy.
	b.procMem(inst{pid: 10592, luid: nv.luid, hasPID: true}, 3922<<20, false)
	b.engine(inst{pid: 10, luid: nv.luid, eng: 0, hasPID: true, hasEng: true}, 2)
	// What nvidia-smi says.
	b.smiProcs(nv, 0, []smiProc{{card: 0, pid: 10592, busy: 94, mem: 1 << 30}, {card: 1, pid: 55, busy: 80, mem: -1}}, false)
	b.adapterBusy(nv, 96)
	r := b.done()
	if a := r.Adapters[0]; a.Busy != 96 || a.Used != 3927<<20 {
		t.Errorf("the card: %+v", a)
	}
	if u := r.Use(10592); u.Busy != 94 || u.Mem != 3922<<20 {
		t.Errorf("the model: %+v (its memory is the system's count, not added to)", u)
	}
	if u := r.Use(10); u.Busy != 2 {
		t.Errorf("the desktop: %+v", u)
	}
	// Computing and drawing are two engines: together the two processes are
	// as busy as the busier engine, not the sum.
	if u := r.Use(10, 10592); u.Busy != 94 {
		t.Errorf("both: %+v", u)
	}
	if u := r.Use(55); u.Shown() {
		t.Errorf("a process on another card was counted: %+v", u)
	}
	// The driver's count of a card never lowers what the engines say.
	b = newBuild()
	b.adapter(nv, "Card", 0)
	b.engine(inst{pid: 1, luid: nv.luid, eng: 0, hasPID: true, hasEng: true}, 60)
	b.adapterBusy(nv, 10)
	if a := b.done().Adapters[0]; a.Busy != 60 {
		t.Errorf("busy %.0f%%", a.Busy)
	}
}

func TestMatchSmi(t *testing.T) {
	gb := func(n uint64) uint64 { return n << 30 }
	cases := []struct {
		what  string
		names []string
		used  []uint64
		look  []Adapter
		want  []int
	}{
		{"one card on each side, whatever it is called", []string{"NVIDIA GeForce RTX 3050 Laptop GPU"}, []uint64{gb(3)}, []Adapter{{Name: "GeForce RTX 3050"}}, []int{0}},
		{"by name", []string{"NVIDIA RTX A4000", "NVIDIA GeForce RTX 4090"}, []uint64{gb(1), gb(2)}, []Adapter{{Name: "NVIDIA GeForce RTX 4090"}, {Name: "NVIDIA RTX A4000"}}, []int{1, 0}},
		{"two of one name: by the memory in use", []string{"NVIDIA GeForce RTX 4090", "NVIDIA GeForce RTX 4090"}, []uint64{gb(20), gb(1)}, []Adapter{{Name: "NVIDIA GeForce RTX 4090", Used: gb(1)}, {Name: "NVIDIA GeForce RTX 4090", Used: gb(20)}}, []int{1, 0}},
		{"a card nvidia-smi does not list", []string{"NVIDIA GeForce RTX 4090", "NVIDIA Quadro P400"}, []uint64{gb(2), gb(1)}, []Adapter{{Name: "NVIDIA GeForce RTX 4090"}, {Name: "NVIDIA Tesla T4"}}, []int{0, -1}},
		{"nothing listed", []string{"NVIDIA GeForce RTX 4090"}, []uint64{gb(2)}, nil, []int{-1}},
	}
	for _, c := range cases {
		got := matchSmi(c.names, c.used, c.look)
		if len(got) != len(c.want) {
			t.Errorf("%s: %v", c.what, got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: %v, want %v", c.what, got, c.want)
				break
			}
		}
	}
}

// The governor asks for the last reading on every beat. A read that is
// under way (one that waits for a program) must not hold the beat up.
func TestLatestNeverWaitsForARead(t *testing.T) {
	first := Made([]Adapter{{Name: "Card", Total: 1 << 30}}, nil)
	hold, reading := make(chan struct{}), make(chan struct{}, 4)
	s := NewSourceOf(func() (Reader, error) { return &slowReader{r: first, hold: hold, reading: reading}, nil })
	if s.Fresh(0) == nil {
		t.Fatal("the first read gave nothing")
	}
	<-reading
	done := make(chan struct{})
	go func() {
		s.Fresh(0) // waits in the reader until hold is closed
		close(done)
	}()
	<-reading
	got := make(chan *Reading, 1)
	go func() { got <- s.Latest(time.Minute) }()
	select {
	case r := <-got:
		if r == nil || len(r.Adapters) != 1 {
			t.Errorf("Latest gave %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Error("Latest waited for the read that was under way")
	}
	close(hold)
	<-done
}

// slowReader gives its first reading at once and holds every later one
// until hold is closed. It says on reading when a read has started.
type slowReader struct {
	r       *Reading
	n       int
	hold    chan struct{}
	reading chan struct{}
}

func (s *slowReader) Read() (*Reading, error) {
	s.n++
	s.reading <- struct{}{}
	if s.n > 1 {
		<-s.hold
	}
	c := *s.r
	c.At = time.Now()
	return &c, nil
}
func (*slowReader) Close() {}

type countReader struct {
	reads, closed int
	fail          bool
}

func (c *countReader) Read() (*Reading, error) {
	c.reads++
	if c.fail {
		return nil, errors.New("no")
	}
	return &Reading{At: time.Now(), Adapters: []Adapter{{Name: "card"}}}, nil
}
func (c *countReader) Close() { c.closed++ }

// The cards are read when someone asks, and not again while the last
// reading is fresh enough for them.
func TestSourceReadsOnlyWhenAsked(t *testing.T) {
	cr := &countReader{}
	opened := 0
	s := NewSourceOf(func() (Reader, error) { opened++; return cr, nil })
	if s.Latest(time.Hour) != nil || opened != 0 {
		t.Fatal("nothing is opened or read before the first look")
	}
	if s.Fresh(time.Hour) == nil || s.Fresh(time.Hour) == nil || s.Latest(time.Hour) == nil {
		t.Fatal("no reading")
	}
	if opened != 1 || cr.reads != 1 {
		t.Errorf("opened %d times, read %d times, want once each", opened, cr.reads)
	}
	if s.Fresh(0) == nil || cr.reads != 2 {
		t.Errorf("a look that wants a new reading: %d reads", cr.reads)
	}
	s.Close()
	if cr.closed != 1 || s.Fresh(0) != nil {
		t.Error("a closed source reads nothing")
	}
}

// Where a read is costly the source keeps its own pace: a view that asks
// every second is given the last reading until it is old enough.
func TestSourceKeepsItsOwnPace(t *testing.T) {
	cr := &countReader{}
	s := NewSourceOf(func() (Reader, error) { return cr, nil })
	s.every = time.Hour
	if s.Fresh(0) == nil || s.Fresh(0) == nil || s.Fresh(time.Millisecond) == nil || cr.reads != 1 {
		t.Errorf("%d reads, want 1", cr.reads)
	}
	s.last.At = time.Now().Add(-2 * time.Hour)
	if s.Fresh(0) == nil || cr.reads != 2 {
		t.Errorf("an old reading: %d reads, want 2", cr.reads)
	}
}

// A machine with nothing to read is asked once. A reading that fails is
// tried again later, and after a few failures not at all.
func TestSourceGivesUp(t *testing.T) {
	opened := 0
	none := NewSourceOf(func() (Reader, error) { opened++; return nil, ErrNone })
	if none.Fresh(0) != nil || none.Fresh(0) != nil || opened != 1 {
		t.Errorf("opened %d times", opened)
	}

	cr := &countReader{fail: true}
	s := NewSourceOf(func() (Reader, error) { return cr, nil })
	if s.Fresh(0) != nil || s.Fresh(0) != nil || cr.reads != 1 {
		t.Errorf("after a failure it waits: %d reads", cr.reads)
	}
	for i := 0; i < 10; i++ {
		s.retry = time.Time{} // as if the wait were over
		s.Fresh(0)
	}
	if cr.reads != giveUpAt || cr.closed != 1 {
		t.Errorf("%d reads and %d closes, want %d and 1", cr.reads, cr.closed, giveUpAt)
	}
	// A reading that works again in between starts the count anew.
	cr2 := &countReader{fail: true}
	s2 := NewSourceOf(func() (Reader, error) { return cr2, nil })
	s2.Fresh(0)
	cr2.fail = false
	s2.retry = time.Time{}
	if s2.Fresh(0) == nil || s2.fails != 0 {
		t.Error("a reading that works again")
	}
}

// Made is how other packages' tests put a reading together.
func TestMade(t *testing.T) {
	r := Made([]Adapter{{Name: "card", Total: 4 << 30, Used: 1 << 30}}, map[uint32]Use{
		7: {Busy: 30, Mem: 1 << 30},
		8: {Busy: 20, Mem: 16 << 20},
		9: {},
	})
	if u := r.Use(7, 8, 9); !near(u.Busy, 50) || u.Mem != 1<<30+16<<20 {
		t.Errorf("%+v", u)
	}
	if got := Fixed(r).Fresh(0); got == nil || len(got.Adapters) != 1 || !got.PerProcess {
		t.Errorf("a fixed source: %+v", got)
	}
}

// A card that is slow to answer (one that sleeps takes a second or two)
// must not hold a view up: the first look waits only as long as it says,
// the read goes on by itself, and the next look has it.
func TestASlowCardDoesNotHoldTheViewUp(t *testing.T) {
	first := Made([]Adapter{{Name: "Card", Total: 1 << 30, Used: 1 << 20}}, nil)
	hold := make(chan struct{})
	sr := &stepReader{r: first, hold: hold}
	s := NewSourceOf(func() (Reader, error) { return sr, nil })
	const long = 20 * time.Second

	// Nothing to show yet: wait a moment, then do without.
	t0 := time.Now()
	if r := s.Look(0, 50*time.Millisecond, 0); r != nil {
		t.Fatalf("a read that has not ended gave %+v", r)
	}
	if took := time.Since(t0); took > long/4 {
		t.Fatalf("the look took %v", took)
	}
	// Another look while it is still under way starts no second read.
	s.Look(0, time.Millisecond, 0)
	hold <- struct{}{} // the card answers
	if r := s.Look(time.Minute, long, long); r == nil || len(r.Adapters) != 1 {
		t.Fatalf("the reading that came late was lost: %+v", r)
	}
	if n := sr.reads.Load(); n != 1 {
		t.Errorf("%d reads, want 1", n)
	}
	// With a recent reading to show, a slow read is not waited for.
	t0 = time.Now()
	if r := s.Look(0, long, time.Millisecond); r == nil {
		t.Error("the last reading did not stand in for the one under way")
	}
	if took := time.Since(t0); took > long/4 {
		t.Errorf("the look waited %v although it had something to show", took)
	}
	// Closed in the middle of a read: the reader is closed when that ends,
	// not under its feet, and nothing is read afterwards.
	s.Close()
	if sr.closed.Load() != 0 {
		t.Error("the reader was closed while it was reading")
	}
	hold <- struct{}{}
	for i := 0; i < 400 && sr.closed.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if n := sr.closed.Load(); n != 1 {
		t.Errorf("the reader was closed %d times", n)
	}
	s.Look(0, time.Millisecond, time.Millisecond)
	if n := sr.reads.Load(); n != 2 {
		t.Errorf("%d reads, want 2", n)
	}
}

// stepReader ends each read only when it is told to.
type stepReader struct {
	r             *Reading
	hold          chan struct{}
	reads, closed atomic.Int32
}

func (s *stepReader) Read() (*Reading, error) {
	s.reads.Add(1)
	<-s.hold
	c := *s.r
	c.At = time.Now()
	return &c, nil
}
func (s *stepReader) Close() { s.closed.Add(1) }

// noCards is a machine that can be asked about its cards and has none.
type noCards struct{}

func (noCards) Read() (*Reading, error) { return nil, ErrNone }
func (noCards) Close()                  {}

func TestAMachineThatKeepsCountersButHasNoCard(t *testing.T) {
	s := NewSourceOf(func() (Reader, error) { return noCards{}, nil })
	for i := 0; i < 3; i++ {
		if r := s.Look(0, time.Minute, time.Minute); r != nil {
			t.Fatalf("look %d gave %+v", i+1, r)
		}
	}
	if r := s.Latest(time.Minute); r != nil {
		t.Errorf("there is a last reading: %+v", r)
	}
}
