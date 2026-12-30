package govern

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func testEngine(slots, floorMB int) *Engine {
	return NewEngine(EngineConfig{Slots: slots, FloorMB: floorMB, SoftGrace: 20 * time.Second, MaxWait: 480 * time.Second,
		Lease: 10 * time.Minute, ServerWarm: 20 * time.Second, AgeBoost: 60 * time.Second}, nil)
}

func req(session string, est int) Request {
	return Request{Session: session, Class: "build", Sig: "npm run build", Repo: "/r", EstMB: est, Cmd: "npm run build"}
}

func ids(js []*Job) []int {
	var out []int
	for _, j := range js {
		out = append(out, j.ID)
	}
	return out
}

// With one slot the reason a job waits is said in plain words. (The first
// benchmark printed "all 1 slots are busy".)
func TestReasonWithOneSlot(t *testing.T) {
	e := testEngine(1, 2400)
	e.Enqueue(req("s1", 1500), t0)
	b := e.Enqueue(req("s2", 1500), t0)
	if got, _ := e.Step(t0, Green, 12000); len(got) != 1 || b.State != JobQueued {
		t.Fatalf("want one admitted and one queued, got %v, b=%s", ids(got), b.State)
	}
	if b.Reason != "the one slot is busy" {
		t.Errorf("reason = %q", b.Reason)
	}
}

// The point of a swarm is work done side by side. A heavy command whose size
// the governor has measured on an earlier run is let in whenever its memory
// fits, however many are already running; a command it knows only by a guess
// is held to the cautious count. Memory is what crashes a machine, so memory
// is what decides.
func TestMeasuredJobsArePackedByMemory(t *testing.T) {
	e := NewEngine(EngineConfig{Slots: 1, Pack: 12, FloorMB: 400, SoftGrace: 20 * time.Second, MaxWait: 480 * time.Second,
		Lease: 10 * time.Minute, ServerWarm: 20 * time.Second, AgeBoost: 60 * time.Second}, nil)

	// First run of this kind of command: its size is a guess, so one at a time.
	a := e.Enqueue(req("s1", 800), t0)
	b := e.Enqueue(req("s2", 800), t0)
	if got, _ := e.Step(t0, Green, 3000); len(got) != 1 || got[0] != a || b.State != JobQueued {
		t.Fatalf("want the first job admitted and the second queued, got %v, b=%s", ids(got), b.State)
	}
	if !strings.Contains(b.Reason, "first run of this kind of command") {
		t.Errorf("reason = %q", b.Reason)
	}

	// It ends with a peak of 700 MB. From here on the size is known: 770 MB
	// with the margin. Three more want to run and 2,600 MB are available over
	// a 400 MB floor: two fit side by side, the third does not.
	e.Bind(a.ID, t0)
	e.Usage(a.ID, 700, 100, 1)
	later := t0.Add(6 * time.Second)
	e.Finish(a.ID, later)
	c := e.Enqueue(req("s3", 800), later)
	d := e.Enqueue(req("s4", 800), later)
	got, _ := e.Step(later, Green, 2600)
	if len(got) != 2 || got[0] != b || got[1] != c || e.Running() != 2 || d.State != JobQueued {
		t.Fatalf("want b and c admitted side by side and d queued, got %v, running %d, d=%s", ids(got), e.Running(), d.State)
	}
	if !b.Learned || b.EstMB != 770 {
		t.Errorf("the job that waited through the first run must take the measured size: learned=%v, estimate %d MB", b.Learned, b.EstMB)
	}
	if d.Reason != "not enough free memory yet (job needs about 770 MB)" {
		t.Errorf("reason = %q", d.Reason)
	}

	// Under pressure nothing new starts beside a running job, measured or not.
	if got, _ = e.Step(later.Add(time.Second), Yellow, 12000); len(got) != 0 {
		t.Fatalf("YELLOW admitted %v beside running jobs", ids(got))
	}
	// Memory comes back: the third goes in beside the other two.
	if got, _ = e.Step(later.Add(2*time.Second), Green, 12000); len(got) != 1 || got[0] != d || e.Running() != 3 {
		t.Fatalf("want d admitted beside two others, got %v, running %d", ids(got), e.Running())
	}
}

// A number in the settings is a promise: never more heavy jobs at once than
// that, measured or not.
func TestAnExplicitCountHoldsForMeasuredJobsToo(t *testing.T) {
	e := testEngine(2, 400)
	e.Est.Observe("/r", "build", "npm run build", 100, t0)
	var last *Job
	for i := 0; i < 4; i++ {
		last = e.Enqueue(req(fmt.Sprintf("s%d", i), 800), t0)
	}
	if got, _ := e.Step(t0, Green, 12000); len(got) != 2 || e.Running() != 2 {
		t.Fatalf("want 2 admitted, got %v, running %d", ids(got), e.Running())
	}
	if !last.Learned || last.Reason != "behind an earlier job in the queue" {
		t.Errorf("last: learned=%v, reason %q", last.Learned, last.Reason)
	}
	if head := e.Queue(t0)[0]; head.Reason != "all 2 slots are busy" {
		t.Errorf("reason = %q", head.Reason)
	}
}

func TestAdmissionRules(t *testing.T) {
	e := testEngine(3, 2400)
	a := e.Enqueue(req("s1", 1500), t0)
	b := e.Enqueue(req("s2", 1500), t0)
	c := e.Enqueue(req("s3", 1500), t0)
	d := e.Enqueue(req("s4", 1500), t0)

	// GREEN with plenty of memory: three slots, so three are admitted.
	got, _ := e.Step(t0, Green, 12000)
	if len(got) != 3 || e.Running() != 3 || d.State != JobQueued {
		t.Fatalf("want 3 admitted and one queued, got %v, running %d, d=%s", ids(got), e.Running(), d.State)
	}
	if d.Reason != "all 3 slots are busy" {
		t.Errorf("reason = %q", d.Reason)
	}
	// A job finishes, memory is short: the floor rule holds the next one back.
	e.Bind(a.ID, t0)
	e.Bind(b.ID, t0)
	e.Bind(c.ID, t0)
	e.Finish(a.ID, t0.Add(time.Second))
	if got, _ = e.Step(t0.Add(time.Second), Green, 3000); len(got) != 0 {
		t.Fatalf("3000 MB available minus reservations cannot fit a 1500 MB job over a 2400 MB floor, admitted %v", ids(got))
	}
	// YELLOW: nothing new while a job runs.
	if got, _ = e.Step(t0.Add(2*time.Second), Yellow, 12000); len(got) != 0 {
		t.Fatalf("YELLOW admitted %v while jobs run", ids(got))
	}
	if d.Reason != "memory pressure (YELLOW): one heavy job at a time" {
		t.Errorf("reason = %q", d.Reason)
	}
	// Everything finishes. YELLOW (and ORANGE) still let one job run: no deadlock.
	e.Finish(b.ID, t0.Add(3*time.Second))
	e.Finish(c.ID, t0.Add(3*time.Second))
	if got, _ = e.Step(t0.Add(3*time.Second), Orange, 100); len(got) != 1 || got[0] != d {
		t.Fatalf("one job must always be allowed below RED, got %v", ids(got))
	}
	// RED admits nothing, even with an empty machine.
	e.Finish(d.ID, t0.Add(4*time.Second))
	f := e.Enqueue(req("s1", 100), t0.Add(4*time.Second))
	if got, _ = e.Step(t0.Add(4*time.Second), Red, 100); len(got) != 0 {
		t.Fatalf("RED admitted %v", ids(got))
	}
	if got, _ = e.Step(t0.Add(5*time.Second), Yellow, 100); len(got) != 1 || got[0] != f {
		t.Fatalf("after RED clears the ticket is admitted, got %v", ids(got))
	}
}

func TestFairnessAcrossSessions(t *testing.T) {
	e := testEngine(2, 0)
	a1 := e.Enqueue(req("A", 100), t0)
	a2 := e.Enqueue(req("A", 100), t0.Add(time.Millisecond))
	a3 := e.Enqueue(req("A", 100), t0.Add(2*time.Millisecond))
	b1 := e.Enqueue(req("B", 100), t0.Add(3*time.Millisecond))
	got, _ := e.Step(t0.Add(time.Second), Green, 10000)
	// A's first job, then B's (B has none running), not A's second.
	if len(got) != 2 || got[0] != a1 || got[1] != b1 {
		t.Fatalf("want a1 then b1, got %v", ids(got))
	}
	if p := e.Position(a2.ID, t0.Add(time.Second)); p != 1 {
		t.Errorf("a2 position = %d, want 1", p)
	}
	if p := e.Position(a3.ID, t0.Add(time.Second)); p != 2 {
		t.Errorf("a3 position = %d, want 2", p)
	}
	// A human with --now goes first.
	h := e.Enqueue(Request{Session: "human", Class: "test", EstMB: 100, Now: true}, t0.Add(2*time.Second))
	if p := e.Position(h.ID, t0.Add(2*time.Second)); p != 1 {
		t.Errorf("--now ticket position = %d, want 1", p)
	}
}

func TestAgedTicketIgnoresSessionRule(t *testing.T) {
	e := testEngine(1, 0)
	run := e.Enqueue(req("A", 100), t0)
	e.Step(t0, Green, 10000)
	e.Bind(run.ID, t0)
	old := e.Enqueue(req("A", 100), t0)
	fresh := e.Enqueue(req("B", 100), t0.Add(50*time.Second))
	if q := e.Queue(t0.Add(55 * time.Second)); q[0] != fresh {
		t.Fatalf("before aging, the idle session goes first")
	}
	if q := e.Queue(t0.Add(61 * time.Second)); q[0] != old {
		t.Fatalf("a ticket that waited 60 s must go first, got %v", ids(q))
	}
}

// T-QUE-03 at engine level: an admitted ticket whose process never appears
// gives its slot back within the grace period, and stays valid.
func TestSoftAdmission(t *testing.T) {
	e := testEngine(1, 0)
	a := e.Enqueue(req("s1", 100), t0)
	b := e.Enqueue(req("s2", 100), t0)
	e.Step(t0, Green, 10000)
	if a.State != JobSoft || !a.HoldsSlot || b.State != JobQueued {
		t.Fatalf("a should be soft-admitted, b queued")
	}
	if got, _ := e.Step(t0.Add(19*time.Second), Green, 10000); len(got) != 0 {
		t.Fatalf("slot returned before the grace period ended")
	}
	got, _ := e.Step(t0.Add(20*time.Second), Green, 10000)
	if a.HoldsSlot || len(got) != 1 || got[0] != b {
		t.Fatalf("after 20 s the slot goes to b; a.HoldsSlot=%v admitted=%v", a.HoldsSlot, ids(got))
	}
	// The user finally approves the first command: it runs and counts again.
	e.Bind(a.ID, t0.Add(40*time.Second))
	if !a.HoldsSlot || a.State != JobRunning {
		t.Fatalf("a late bind takes a slot")
	}
	// A job that never shows up at all is dropped on its lease.
	c := e.Enqueue(req("s3", 100), t0.Add(41*time.Second))
	e.Finish(a.ID, t0.Add(42*time.Second))
	e.Finish(b.ID, t0.Add(42*time.Second))
	e.Step(t0.Add(42*time.Second), Green, 10000)
	_, expired := e.Step(t0.Add(42*time.Second+10*time.Minute), Green, 10000)
	if len(expired) != 1 || expired[0] != c || e.Get(c.ID) != nil {
		t.Fatalf("unbound job must expire on its lease, got %v", ids(expired))
	}
}

func TestCancel(t *testing.T) {
	e := testEngine(1, 0)
	a := e.Enqueue(req("s1", 100), t0)
	b := e.Enqueue(req("s2", 100), t0)
	e.Step(t0, Green, 10000)
	if !e.Cancel(b.ID) || e.Queued() != 0 {
		t.Fatal("a queued ticket can be cancelled")
	}
	if !e.Cancel(a.ID) || e.Running() != 0 {
		t.Fatal("an admitted, unbound job can be cancelled and frees its slot")
	}
	c := e.Enqueue(req("s1", 100), t0)
	e.Step(t0, Green, 10000)
	e.Bind(c.ID, t0)
	if e.Cancel(c.ID) {
		t.Fatal("a bound job is not cancelled by a dropped connection")
	}
}

func TestExclusiveAndServer(t *testing.T) {
	e := testEngine(3, 0)
	a := e.Enqueue(req("s1", 100), t0)
	eng := e.Enqueue(Request{Session: "s2", Class: "engine", EstMB: 4096, Exclusive: true}, t0.Add(time.Millisecond))
	c := e.Enqueue(req("s3", 100), t0.Add(2*time.Millisecond))
	got, _ := e.Step(t0.Add(time.Second), Green, 20000)
	if len(got) != 1 || got[0] != a {
		t.Fatalf("the exclusive job waits for the machine and blocks the queue behind it, got %v", ids(got))
	}
	e.Bind(a.ID, t0.Add(time.Second))
	e.Finish(a.ID, t0.Add(2*time.Second))
	got, _ = e.Step(t0.Add(2*time.Second), Green, 20000)
	if len(got) != 1 || got[0] != eng {
		t.Fatalf("the exclusive job runs alone, got %v", ids(got))
	}
	if c.Reason != "an exclusive build has the whole machine" {
		t.Errorf("reason = %q", c.Reason)
	}
	e.Bind(eng.ID, t0.Add(2*time.Second))
	e.Finish(eng.ID, t0.Add(3*time.Second))

	// A dev server gives its slot back after warm-up but stays a job.
	srv := e.Enqueue(Request{Session: "s1", Class: "server", EstMB: 512, Server: true}, t0.Add(3*time.Second))
	e.Step(t0.Add(3*time.Second), Green, 20000)
	e.Bind(srv.ID, t0.Add(3*time.Second))
	e.Bind(c.ID, t0.Add(3*time.Second))
	if e.Running() != 2 {
		t.Fatalf("running = %d, want 2", e.Running())
	}
	e.Step(t0.Add(24*time.Second), Green, 20000)
	if srv.HoldsSlot || srv.State != JobWarm || e.Running() != 1 {
		t.Fatalf("server should be warm without a slot: %+v, running %d", srv.State, e.Running())
	}
}

func TestForcedAtMaxWait(t *testing.T) {
	e := testEngine(1, 0)
	a := e.Enqueue(req("s1", 100), t0)
	e.Step(t0, Green, 10000)
	e.Bind(a.ID, t0)
	b := e.Enqueue(req("s2", 100), t0)
	if got, _ := e.Step(t0.Add(479*time.Second), Red, 0); len(got) != 0 {
		t.Fatal("not yet")
	}
	got, _ := e.Step(t0.Add(480*time.Second), Red, 0)
	if len(got) != 1 || got[0] != b || !b.Forced {
		t.Fatalf("a ticket is let through at max wait (fail-open), got %v", ids(got))
	}
}

func TestReservationsShrink(t *testing.T) {
	e := testEngine(3, 0)
	a := e.Enqueue(req("s1", 1000), t0)
	e.Step(t0, Green, 10000)
	if r := e.Reserved(t0); r != 1000 {
		t.Fatalf("unbound job reserves its whole estimate, got %d", r)
	}
	e.Bind(a.ID, t0)
	e.Usage(a.ID, 400, 100, 1)
	if r := e.Reserved(t0.Add(5 * time.Second)); r != 600 {
		t.Fatalf("reservation shrinks as usage appears, got %d", r)
	}
	if r := e.Reserved(t0.Add(35 * time.Second)); r != 300 {
		t.Fatalf("reservation decays with age, got %d", r)
	}
	if r := e.Reserved(t0.Add(60 * time.Second)); r != 0 {
		t.Fatalf("no reservation after the job has settled, got %d", r)
	}
}

func TestEstimatesLearn(t *testing.T) {
	e := testEngine(1, 0)
	a := e.Enqueue(req("s1", 1500), t0)
	e.Step(t0, Green, 10000)
	e.Bind(a.ID, t0)
	e.Usage(a.ID, 600, 100, 1)
	e.Finish(a.ID, t0.Add(time.Minute))
	b := e.Enqueue(req("s1", 1500), t0.Add(time.Minute))
	if !b.Learned || b.EstMB != 660 {
		t.Fatalf("second run uses the learned peak plus 10%%: est %d learned %v", b.EstMB, b.Learned)
	}
	// Quick to rise: one bigger run replaces the average.
	e.Step(t0.Add(time.Minute), Green, 10000)
	e.Bind(b.ID, t0.Add(time.Minute))
	e.Usage(b.ID, 1000, 100, 1)
	e.Finish(b.ID, t0.Add(2*time.Minute))
	if mb, _ := e.Est.Get("/r", "build", "npm run build"); mb != 1100 {
		t.Fatalf("estimate after a bigger run = %d, want 1100", mb)
	}
	// Slow to fall: a smaller run changes nothing while the bigger one is
	// among the recent runs.
	e.Est.Observe("/r", "build", "npm run build", 500, t0)
	if mb, _ := e.Est.Get("/r", "build", "npm run build"); mb != 1100 {
		t.Fatalf("estimate after a smaller run = %d, want 1100 still", mb)
	}
	// Another repository borrows the estimate until it has its own.
	if mb, ok := e.Est.Get("/other", "build", "npm run build"); !ok || mb != 1100 {
		t.Fatalf("cross-repo fallback = %d %v", mb, ok)
	}
	// Round trip.
	b2, err := e.Est.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := LoadEstimates(b2)
	if err != nil || back.Len() != e.Est.Len() {
		t.Fatalf("round trip: %v, %d keys", err, back.Len())
	}
	if junk, err := LoadEstimates([]byte("{not json")); err == nil || junk.Len() != 0 {
		t.Fatal("corrupt estimates must give an empty table and an error")
	}
}

// T-ADM-01: for random arrival sequences, running heavy jobs never exceed the
// slots, reserved memory never exceeds headroom when more than one job runs,
// and every ticket is eventually admitted (no starvation, no deadlock).
func TestAdmissionProperties(t *testing.T) {
	seeds := 300
	if testing.Short() {
		seeds = 40
	}
	for seed := 0; seed < seeds; seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(uint64(seed), 99))
			totalMB := []int{8192, 16384, 32768}[rng.IntN(3)]
			th := DefaultThresholds(uint64(totalMB) << 20)
			cfg := DefaultEngineConfig(uint64(totalMB)<<20, th)
			cfg.Slots = 1 + rng.IntN(4)
			if seed%2 == 1 {
				// Half the histories pack measured jobs by memory, as the
				// default settings do.
				cfg.Pack = cfg.Slots + 1 + rng.IntN(8)
			}
			most := max(cfg.Slots, cfg.Pack)
			cfg.MaxWait = 0 // never force: the rules alone must admit everything
			e := NewEngine(cfg, nil)
			lad := Ladder{Th: th}
			baseMB := totalMB/4 + rng.IntN(totalMB/4) // other programs

			type sim struct {
				j              *Job
				arrive         time.Time
				bind, end      time.Time
				peak           int
				bound, started bool
				r              Request
			}
			n := 5 + rng.IntN(40)
			sims := make([]*sim, n)
			for i := range sims {
				est := 200 + rng.IntN(1800)
				r := Request{Session: fmt.Sprintf("s%d", rng.IntN(5)), Class: "build", Sig: fmt.Sprintf("job%d", rng.IntN(6)),
					Repo: "/r", EstMB: est, Exclusive: rng.IntN(25) == 0, Now: rng.IntN(30) == 0}
				sims[i] = &sim{arrive: t0.Add(time.Duration(rng.IntN(120000)) * time.Millisecond), r: r}
			}
			done, admittedTotal := 0, 0
			horizon := t0.Add(6 * time.Hour)
			for now := t0; done < n; now = now.Add(250 * time.Millisecond) {
				if now.After(horizon) {
					t.Fatalf("after 6 simulated hours only %d of %d jobs finished (admitted %d): starvation or deadlock", done, n, admittedTotal)
				}
				used := baseMB
				for _, s := range sims {
					if s.j == nil && !now.Before(s.arrive) {
						s.j = e.Enqueue(s.r, now)
					}
					if !s.started || s.end.IsZero() {
						continue
					}
					if !s.bound && !now.Before(s.bind) {
						e.Bind(s.j.ID, now)
						s.bound = true
					}
					if s.bound {
						if !now.Before(s.end) {
							e.Finish(s.j.ID, now)
							s.end = time.Time{}
							done++
							continue
						}
						mem := s.peak
						if age := now.Sub(s.bind).Seconds(); age < 4 {
							mem = int(float64(s.peak) * age / 4)
						}
						e.Usage(s.j.ID, mem, 100, 1)
						used += mem
					}
				}
				avail := max(0, totalMB-used)
				level := lad.Step(now, Signals{Avail: uint64(avail) << 20})
				before := e.Running()
				admitted, _ := e.Step(now, level, avail)
				for _, j := range admitted {
					admittedTotal++
					if j.AdmitOthers > 0 {
						if j.AdmitLevel != Green {
							t.Fatalf("job %d admitted at %s while %d jobs ran", j.ID, j.AdmitLevel, j.AdmitOthers)
						}
						if j.AdmitAvailMB-j.AdmitReservedMB-j.EstMB < cfg.FloorMB {
							t.Fatalf("job %d admitted with %d MB available, %d reserved, estimate %d: under the %d MB floor",
								j.ID, j.AdmitAvailMB, j.AdmitReservedMB, j.EstMB, cfg.FloorMB)
						}
						if j.Req.Exclusive {
							t.Fatalf("exclusive job %d admitted while %d jobs ran", j.ID, j.AdmitOthers)
						}
						// Only a job of a measured size may go past the count.
						limit := cfg.Slots
						if j.Learned {
							limit = most
						}
						if j.AdmitOthers >= limit {
							t.Fatalf("job %d (size measured: %v) admitted beside %d others; its limit is %d at once",
								j.ID, j.Learned, j.AdmitOthers, limit)
						}
					}
					if j.AdmitLevel >= Red {
						t.Fatalf("job %d admitted at RED", j.ID)
					}
					for _, s := range sims {
						if s.j == j {
							s.started = true
							s.bind = now.Add(time.Duration(rng.IntN(3000)) * time.Millisecond)
							s.end = s.bind.Add(time.Duration(5000+rng.IntN(30000)) * time.Millisecond)
							s.peak = int(float64(s.r.EstMB) * (0.4 + rng.Float64()*0.9))
						}
					}
				}
				if r := e.Running(); r > most {
					t.Fatalf("%d jobs hold slots, limit is %d", r, most)
				}
				excl := 0
				for _, j := range e.Jobs() {
					if j.HoldsSlot && j.Req.Exclusive {
						excl++
					}
				}
				if excl > 0 && e.Running() > 1 {
					t.Fatalf("an exclusive job shares the machine with %d others", e.Running()-1)
				}
				if before == 0 && len(admitted) == 0 && e.Queued() > 0 && level < Red {
					t.Fatalf("deadlock: %d tickets wait, nothing runs, level %s", e.Queued(), level)
				}
			}
		})
	}
}

// Found on real processes (test/l3 TestMeasuredJobsRunSideBySideOnRealProcesses,
// first runs): jobs that died early, because memory had run out, each reported
// a small peak, and the estimate fell from 107 MB to 49 MB in a second. With
// measured jobs admitted by memory fit, that let even more in. The estimate is
// the largest of the recent runs: it rises at once and falls only when every
// larger run is no longer among them.
func TestARunThatDiedEarlyDoesNotShrinkTheEstimate(t *testing.T) {
	est := NewEstimates()
	get := func() int {
		mb, ok := est.Get("/r", "build", "npm run build")
		if !ok {
			t.Fatal("no estimate")
		}
		return mb
	}
	est.Observe("/r", "build", "npm run build", 98, t0)
	if got := get(); got != 107 {
		t.Fatalf("after one run of 98 MB: %d, want 107", got)
	}
	for _, peak := range []int{42, 42, 34, 74, 25} {
		est.Observe("/r", "build", "npm run build", peak, t0)
		if got := get(); got != 107 {
			t.Fatalf("after a run that reached only %d MB the estimate is %d, want 107 still", peak, got)
		}
	}
	// It does come down when the command really got smaller: once the big
	// run is older than the last eight.
	for i := 0; i < 8; i++ {
		est.Observe("/r", "build", "npm run build", 60, t0)
	}
	if got := get(); got != 66 {
		t.Errorf("after eight runs of 60 MB: %d, want 66", got)
	}
	// And one bigger run counts at once.
	est.Observe("/r", "build", "npm run build", 200, t0)
	if got := get(); got != 220 {
		t.Errorf("after a run of 200 MB: %d, want 220", got)
	}
	// What is kept survives a restart of the governor.
	b, err := est.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := LoadEstimates(b)
	if err != nil {
		t.Fatal(err)
	}
	back.Observe("/r", "build", "npm run build", 50, t0)
	if mb, _ := back.Get("/r", "build", "npm run build"); mb != 220 {
		t.Errorf("after a restart and one small run: %d, want 220 still", mb)
	}
}

// A job the governor ended itself never got to its real size.
func TestAKilledJobTeachesNothing(t *testing.T) {
	e := testEngine(1, 0)
	a := e.Enqueue(req("s1", 1500), t0)
	e.Step(t0, Green, 10000)
	e.Bind(a.ID, t0)
	e.Usage(a.ID, 300, 100, 1)
	e.MarkKilled(a.ID)
	e.Finish(a.ID, t0.Add(time.Minute))
	if mb, ok := e.Est.Get("/r", "build", "npm run build"); ok {
		t.Errorf("a killed job left an estimate of %d MB", mb)
	}
}

// A job of a measured size is expected to reach that size, whenever it gets
// there. What it has not taken yet stays set aside until it ends, so jobs
// let in beside it never count on memory it will still need. A job known only
// by a guess gives its reservation up with time (TestReservationsShrink): the
// guess may be far too high.
func TestAMeasuredJobKeepsItsReservationUntilItEnds(t *testing.T) {
	e := testEngine(3, 0)
	e.Est.Observe("/r", "build", "npm run build", 600, t0)
	a := e.Enqueue(req("s1", 1500), t0)
	e.Step(t0, Green, 10000)
	if !a.Learned || a.EstMB != 660 {
		t.Fatalf("est %d, learned %v; want 660 and true", a.EstMB, a.Learned)
	}
	e.Bind(a.ID, t0)
	e.Usage(a.ID, 400, 100, 1)
	for _, after := range []time.Duration{5 * time.Second, 35 * time.Second, time.Minute, 10 * time.Minute} {
		if r := e.Reserved(t0.Add(after)); r != 260 {
			t.Errorf("%s after it started, 400 MB of 660 MB taken: reserved %d MB, want 260", after, r)
		}
	}
	e.Usage(a.ID, 640, 100, 1)
	e.Usage(a.ID, 500, 100, 1) // it gave some back: the peak is what counts
	if r := e.Reserved(t0.Add(10 * time.Minute)); r != 20 {
		t.Errorf("after a peak of 640 MB: reserved %d MB, want 20", r)
	}
	e.Finish(a.ID, t0.Add(11*time.Minute))
	if r := e.Reserved(t0.Add(11 * time.Minute)); r != 0 {
		t.Errorf("after it ended: reserved %d MB", r)
	}
}
