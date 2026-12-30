package govern

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// freezeSim applies a Freezer's plans to a set of units on a fake clock.
type freezeSim struct {
	t       *testing.T
	f       *Freezer
	units   []Unit
	now     time.Time
	redLeft time.Time
	wasRed  bool
	killed  []int
}

func newFreezeSim(t *testing.T, cfg FreezeConfig) *freezeSim {
	return &freezeSim{t: t, f: NewFreezer(cfg), now: time.Unix(1_000_000, 0)}
}

func (s *freezeSim) add(id int, heavy bool) {
	s.units = append(s.units, Unit{ID: id, Heavy: heavy, Started: s.now})
	s.now = s.now.Add(time.Second) // every unit has its own age
}

func (s *freezeSim) remove(id int) {
	for i := range s.units {
		if s.units[i].ID == id {
			s.units = append(s.units[:i], s.units[i+1:]...)
			return
		}
	}
}

func (s *freezeSim) unit(id int) *Unit {
	for i := range s.units {
		if s.units[i].ID == id {
			return &s.units[i]
		}
	}
	return nil
}

func (s *freezeSim) frozen() []int {
	var out []int
	for _, u := range s.units {
		if u.Frozen {
			out = append(out, u.ID)
		}
	}
	return out
}

func (s *freezeSim) running(heavyOnly bool) []int {
	var out []int
	for _, u := range s.units {
		if !u.Frozen && (u.Heavy || !heavyOnly) {
			out = append(out, u.ID)
		}
	}
	return out
}

// step moves the clock, asks for a plan, checks it is well formed and
// applies it.
func (s *freezeSim) step(dt time.Duration, level Level) Plan {
	s.t.Helper()
	s.now = s.now.Add(dt)
	if s.wasRed && level < Red {
		s.redLeft = s.now
	}
	s.wasRed = level >= Red
	p := s.f.Plan(s.now, level, append([]Unit(nil), s.units...))
	seen := map[int]bool{}
	for _, id := range p.Freeze {
		u := s.unit(id)
		if u == nil || u.Frozen || seen[id] {
			s.t.Fatalf("%s: plan freezes %d, which is unknown, already frozen or listed twice: %+v", level, id, p)
		}
		seen[id] = true
		u.Frozen, u.FrozenSince = true, s.now
	}
	for _, id := range p.Thaw {
		u := s.unit(id)
		if u == nil || !u.Frozen || seen[id] {
			s.t.Fatalf("%s: plan thaws %d, which is unknown, not frozen or listed twice: %+v", level, id, p)
		}
		seen[id] = true
		u.Frozen = false
	}
	for _, id := range p.Kill {
		if s.unit(id) == nil || !s.unit(id).Heavy {
			s.t.Fatalf("%s: plan ends %d, which is not a heavy job: %+v", level, id, p)
		}
		s.killed = append(s.killed, id)
		s.remove(id)
	}
	return p
}

func unitIDs(v ...int) []int { return v }

func sameIDs(a, b []int) bool { return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b)) }

// T-LAD-02: ORANGE freezes the newest first; recovery thaws the oldest
// first, one at a time, staggered.
func TestOrangeFreezesNewestFirstAndRecoveryThawsOldestFirst(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{})
	for id := 1; id <= 4; id++ {
		s.add(id, true)
	}
	s.add(101, false) // a light tree is left alone at ORANGE

	for _, lv := range []Level{Green, Yellow} {
		if p := s.step(time.Second, lv); len(p.Freeze)+len(p.Thaw)+len(p.Kill) != 0 {
			t.Fatalf("%s: nothing should happen, got %+v", lv, p)
		}
	}
	p := s.step(time.Second, Orange)
	if !sameIDs(p.Freeze, unitIDs(4, 3, 2)) || len(p.Thaw)+len(p.Kill) != 0 {
		t.Fatalf("ORANGE: want freeze 4,3,2 (newest first), got %+v", p)
	}
	if !sameIDs(s.running(true), unitIDs(1)) {
		t.Fatalf("ORANGE: want only the oldest job running, got %v", s.running(true))
	}
	for i := 0; i < 20; i++ { // 5 s more at ORANGE: stable
		if p := s.step(250*time.Millisecond, Orange); len(p.Freeze)+len(p.Thaw) != 0 {
			t.Fatalf("ORANGE, settled: unexpected plan %+v", p)
		}
	}

	// Recovery. Record when each job is thawed, relative to reaching YELLOW.
	calm := s.now.Add(250 * time.Millisecond)
	thawedAt := map[int]time.Duration{}
	var order []int
	for i := 0; i < 100; i++ {
		lv := Yellow
		if i >= 30 {
			lv = Green
		}
		p := s.step(250*time.Millisecond, lv)
		if len(p.Freeze) != 0 || len(p.Thaw) > 1 {
			t.Fatalf("recovery: want at most one thaw and no freeze per pass, got %+v", p)
		}
		for _, id := range p.Thaw {
			thawedAt[id] = s.now.Sub(calm)
			order = append(order, id)
		}
	}
	if !sameIDs(order, unitIDs(2, 3, 4)) {
		t.Fatalf("recovery order %v, want 2,3,4 (oldest first)", order)
	}
	want := map[int]time.Duration{2: 5 * time.Second, 3: 10 * time.Second, 4: 15 * time.Second}
	if !reflect.DeepEqual(thawedAt, want) {
		t.Fatalf("recovery times %v, want %v", thawedAt, want)
	}
	if len(s.frozen()) != 0 {
		t.Fatalf("still frozen: %v", s.frozen())
	}
}

// A dip back to ORANGE during recovery restarts the 5 s wait.
func TestRecoveryWaitsForACalmStretch(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{})
	s.add(1, true)
	s.add(2, true)
	s.step(time.Second, Orange)
	for i := 0; i < 5; i++ {
		// 4 s calm, then 1 s ORANGE, over and over: never 5 s in a row.
		for j := 0; j < 16; j++ {
			if p := s.step(250*time.Millisecond, Yellow); len(p.Thaw) != 0 {
				t.Fatalf("thawed after only %v of calm", time.Duration(j+1)*250*time.Millisecond)
			}
		}
		s.step(time.Second, Orange)
	}
}

func TestRedFreezesEverythingButTheOldest(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{})
	s.add(101, false)
	s.add(1, true)
	s.add(102, false)
	s.add(2, true)
	s.add(103, false)

	p := s.step(time.Second, Red)
	if !sameIDs(p.Freeze, unitIDs(103, 2, 102, 101)) || len(p.Kill) != 0 {
		t.Fatalf("RED: want freeze 103,2,102,101 (newest first, oldest heavy job kept), got %+v", p)
	}
	for i := 0; i < 1200; i++ { // ten minutes at RED: nothing is thawed, nothing is ended
		if p := s.step(500*time.Millisecond, Red); len(p.Thaw)+len(p.Kill)+len(p.Freeze) != 0 {
			t.Fatalf("RED, settled: unexpected plan %+v", p)
		}
	}
	// A tree that appears at RED is frozen too.
	s.add(104, false)
	if p := s.step(250*time.Millisecond, Red); !sameIDs(p.Freeze, unitIDs(104)) {
		t.Fatalf("RED, new tree: got %+v", p)
	}

	// Down to ORANGE: the light trees run again at once, the second heavy job
	// stays frozen, and nothing is thawed just because RED lasted long.
	p = s.step(250*time.Millisecond, Orange)
	if !sameIDs(p.Thaw, unitIDs(101, 102, 103, 104)) || len(p.Freeze) != 0 {
		t.Fatalf("RED to ORANGE: want the light trees thawed, got %+v", p)
	}
	if !sameIDs(s.frozen(), unitIDs(2)) {
		t.Fatalf("RED to ORANGE: frozen %v, want only job 2", s.frozen())
	}
	if p := s.step(time.Second, Orange); len(p.Thaw)+len(p.Freeze) != 0 {
		t.Fatalf("ORANGE after RED: unexpected plan %+v", p)
	}
}

func TestRedWithOnlyLightTreesKeepsTheOldest(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{})
	s.add(101, false)
	s.add(102, false)
	s.add(103, false)
	if p := s.step(time.Second, Red); !sameIDs(p.Freeze, unitIDs(103, 102)) {
		t.Fatalf("got %+v", p)
	}
	if p := s.step(time.Second, Yellow); !sameIDs(p.Thaw, unitIDs(102, 103)) {
		t.Fatalf("got %+v", p)
	}
}

// A lone heavy job is never frozen, whatever the level.
func TestALoneJobIsNeverFrozen(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{})
	s.add(1, true)
	for _, lv := range []Level{Orange, Red, Orange, Yellow, Red, Green} {
		for i := 0; i < 8; i++ {
			if p := s.step(250*time.Millisecond, lv); len(p.Freeze)+len(p.Kill) != 0 {
				t.Fatalf("%s: %+v", lv, p)
			}
		}
	}
}

// Safety rule S11: only with kill_on_red, only at RED, the newest heavy job,
// and not faster than the gap.
func TestKillOnRed(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{KillOnRed: true})
	for id := 1; id <= 3; id++ {
		s.add(id, true)
	}
	s.add(101, false)
	if p := s.step(time.Second, Orange); len(p.Kill) != 0 {
		t.Fatalf("ORANGE must never end anything: %+v", p)
	}
	p := s.step(time.Second, Red)
	if !sameIDs(p.Kill, unitIDs(3)) {
		t.Fatalf("RED: want the newest heavy job (3) ended, got %+v", p)
	}
	for i := 0; i < 39; i++ { // 9.75 s
		if p := s.step(250*time.Millisecond, Red); len(p.Kill) != 0 {
			t.Fatalf("a second job ended %v after the first", time.Duration(i+1)*250*time.Millisecond)
		}
	}
	if p := s.step(250*time.Millisecond, Red); !sameIDs(p.Kill, unitIDs(2)) {
		t.Fatalf("after the gap: want job 2 ended, got %+v", p)
	}
	if !sameIDs(s.running(true), unitIDs(1)) {
		t.Fatalf("the oldest job should still be running, got %v", s.running(true))
	}

	off := newFreezeSim(t, FreezeConfig{})
	off.add(1, true)
	off.add(2, true)
	for i := 0; i < 100; i++ {
		off.step(time.Second, Red)
	}
	if len(off.killed) != 0 {
		t.Fatalf("kill_on_red is off, yet jobs were ended: %v", off.killed)
	}
}

// When the running job finishes under pressure the next one is thawed at
// once: below RED there is always a heavy job running.
func TestNextJobRunsWhenTheRunningOneFinishes(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{})
	for id := 1; id <= 3; id++ {
		s.add(id, true)
	}
	s.step(time.Second, Orange)
	s.remove(1)
	if p := s.step(250*time.Millisecond, Orange); !sameIDs(p.Thaw, unitIDs(2)) || len(p.Freeze) != 0 {
		t.Fatalf("want job 2 thawed, got %+v", p)
	}
	s.remove(2)
	if p := s.step(250*time.Millisecond, Yellow); !sameIDs(p.Thaw, unitIDs(3)) {
		t.Fatalf("at YELLOW the last frozen job must run at once when nothing else does, got %+v", p)
	}
}

// T-FRZ-02 at the unit level: no job stays frozen past the maximum while the
// level is below RED, every job gets its turn, and one job runs at a time.
func TestNoJobStaysFrozenPastTheMaximum(t *testing.T) {
	for _, n := range []int{2, 3, 5, 8} {
		t.Run(fmt.Sprintf("%d jobs", n), func(t *testing.T) {
			max := 180 * time.Second
			s := newFreezeSim(t, FreezeConfig{MaxFreeze: max})
			for id := 1; id <= n; id++ {
				s.add(id, true)
			}
			ran := map[int]time.Duration{}
			tick := 250 * time.Millisecond
			for i := 0; i < 4*60*30; i++ { // half an hour at ORANGE
				s.step(tick, Orange)
				run := s.running(true)
				if len(run) != 1 {
					t.Fatalf("at %v: %d jobs running, want 1", time.Duration(i)*tick, len(run))
				}
				ran[run[0]] += tick
				for _, u := range s.units {
					if u.Frozen && s.now.Sub(u.FrozenSince) >= max {
						t.Fatalf("at %v: job %d frozen for %v", time.Duration(i)*tick, u.ID, s.now.Sub(u.FrozenSince))
					}
				}
			}
			for id := 1; id <= n; id++ {
				if share := ran[id].Seconds() / (30 * 60); share < 0.5/float64(n) {
					t.Errorf("job %d ran %.0f%% of the time, want about %.0f%%", id, 100*share, 100/float64(n))
				}
			}
		})
	}
}

// The maximum wins over "one at a time": jobs that reach it are thawed even
// when that leaves more than one running.
func TestMaximumFreezeBeatsOneAtATime(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{MaxFreeze: 60 * time.Second})
	for id := 1; id <= 3; id++ {
		s.add(id, true)
	}
	s.step(time.Second, Orange)
	// Jump the clock: both frozen jobs are over the maximum at the same time.
	p := s.step(61*time.Second, Orange)
	if !sameIDs(p.Thaw, unitIDs(2, 3)) {
		t.Fatalf("want both overdue jobs thawed, got %+v", p)
	}
	if len(s.frozen()) != 1 {
		t.Fatalf("frozen %v, want one job", s.frozen())
	}
	// Soon after, one job runs at a time again and nobody is overdue.
	for i := 0; i < 4*120; i++ {
		s.step(250*time.Millisecond, Orange)
		for _, u := range s.units {
			if u.Frozen && s.now.Sub(u.FrozenSince) >= 60*time.Second {
				t.Fatalf("job %d frozen for %v", u.ID, s.now.Sub(u.FrozenSince))
			}
		}
	}
	if len(s.running(true)) != 1 {
		t.Fatalf("running %v, want one job", s.running(true))
	}
}

// Random levels, arrivals and exits: the rules that must hold whatever
// happens.
func TestFreezerInvariants(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		max := time.Duration(20+rng.Intn(200)) * time.Second
		cfg := FreezeConfig{MaxFreeze: max, KillOnRed: seed%4 == 0}
		s := newFreezeSim(t, cfg)
		next, level := 1, Green
		tick := 250 * time.Millisecond
		for i := 0; i < 3000; i++ {
			switch r := rng.Intn(100); {
			case r < 3 && len(s.units) < 12:
				s.add(next, rng.Intn(3) != 0)
				next++
			case r < 5 && len(s.units) > 0:
				s.remove(s.units[rng.Intn(len(s.units))].ID)
			case r < 9:
				level = Level(rng.Intn(4))
			}
			before := len(s.killed)
			p := s.step(tick, level)
			at := fmt.Sprintf("seed %d step %d level %s plan %+v", seed, i, level, p)

			if len(p.Kill) > 0 && (!cfg.KillOnRed || level != Red) {
				t.Fatalf("%s: ended a job without kill_on_red at RED", at)
			}
			if len(s.killed)-before > 1 {
				t.Fatalf("%s: more than one job ended in a pass", at)
			}
			if level <= Yellow && len(p.Freeze) != 0 {
				t.Fatalf("%s: froze something at GREEN or YELLOW", at)
			}
			if level == Red && len(p.Thaw) != 0 {
				t.Fatalf("%s: thawed something at RED", at)
			}
			heavy, heavyRunning := 0, 0
			for _, u := range s.units {
				if u.Heavy {
					heavy++
					if !u.Frozen {
						heavyRunning++
					}
				}
				if level < Red && !u.Heavy && u.Frozen {
					t.Fatalf("%s: light tree %d frozen below RED", at, u.ID)
				}
				if level < Red && u.Frozen {
					since := u.FrozenSince
					if s.redLeft.After(since) {
						since = s.redLeft
					}
					if s.now.Sub(since) >= max {
						t.Fatalf("%s: job %d frozen for %v below RED (max %v)", at, u.ID, s.now.Sub(since), max)
					}
				}
			}
			if level < Red && heavy > 0 && heavyRunning == 0 {
				t.Fatalf("%s: %d heavy jobs and none running below RED", at, heavy)
			}
			if level == Red && len(p.Kill) == 0 && len(s.running(false)) > 1 {
				t.Fatalf("%s: %d trees running at RED", at, len(s.running(false)))
			}
		}
	}
}

// A frozen job whose memory left RAM is thawed only when there is room for
// it to come back; a smaller job behind it does not jump the line; and the
// MaxFreeze limit still holds.
func TestRecoveryWaitsForRoom(t *testing.T) {
	s := newFreezeSim(t, FreezeConfig{MaxFreeze: 60 * time.Second})
	for id := 1; id <= 3; id++ {
		s.add(id, true)
	}
	if p := s.step(time.Second, Orange); !sameIDs(p.Freeze, unitIDs(3, 2)) {
		t.Fatalf("ORANGE: %+v", p)
	}
	// Trimmed: the level reads calm, and nothing has finished.
	s.unit(2).NoRoom, s.unit(3).NoRoom = true, false
	for i := 0; i < 80; i++ { // 20 s
		if p := s.step(250*time.Millisecond, Green); len(p.Thaw)+len(p.Freeze) != 0 {
			t.Fatalf("after %d passes at GREEN with no room: %+v", i, p)
		}
	}
	// Room appears for a moment and goes again: nothing is thawed.
	s.unit(2).NoRoom = false
	for i := 0; i < 12; i++ { // 3 s
		if p := s.step(250*time.Millisecond, Green); len(p.Thaw) != 0 {
			t.Fatalf("room for only %d ms: %+v", (i+1)*250, p)
		}
	}
	s.unit(2).NoRoom = true
	s.step(250*time.Millisecond, Green)
	// Room appears and stays: the first in line is thawed once it has been
	// there for the settle time (5 s), counted from when it came back.
	s.unit(2).NoRoom = false
	var got []int
	waited := time.Duration(0)
	for i := 0; i < 40 && len(got) == 0; i++ {
		got = s.step(250*time.Millisecond, Green).Thaw
		waited += 250 * time.Millisecond
	}
	if !sameIDs(got, unitIDs(2)) || waited < 5*time.Second || waited > 5500*time.Millisecond {
		t.Fatalf("with lasting room: thawed %v after %v, want job 2 after about 5 s", got, waited)
	}
	// Job 3 follows after the gap, as before.
	got = nil
	for i := 0; i < 24 && len(got) == 0; i++ {
		got = s.step(250*time.Millisecond, Green).Thaw
	}
	if !sameIDs(got, unitIDs(3)) {
		t.Fatalf("want job 3 thawed next, got %v", got)
	}

	// No room for a long time: the limit still thaws the job.
	s2 := newFreezeSim(t, FreezeConfig{MaxFreeze: 60 * time.Second})
	s2.add(1, true)
	s2.add(2, true)
	s2.step(time.Second, Orange)
	s2.unit(2).NoRoom = true
	frozenAt := s2.now
	for s2.unit(2).Frozen {
		s2.step(250*time.Millisecond, Green)
		if s2.now.Sub(frozenAt) > 61*time.Second {
			t.Fatalf("job 2 still frozen after %v with a 60 s limit", s2.now.Sub(frozenAt))
		}
	}
	if d := s2.now.Sub(frozenAt); d < 59*time.Second {
		t.Fatalf("job 2 was thawed after %v with no room and no limit reached", d)
	}
}
