package bench

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
)

// Safety rule S4: the number of agents only ever rises, and the plan covers
// every arm and repeat at each step before the next.
func TestPlanRampsAndAlternates(t *testing.T) {
	c := Default()
	plan := c.Plan()
	if len(plan) != len(c.Ns)*len(c.Arms)*c.Repeats {
		t.Fatalf("%d runs, want %d", len(plan), len(c.Ns)*len(c.Arms)*c.Repeats)
	}
	last := 0
	for i, sp := range plan {
		if sp.N < last {
			t.Fatalf("run %d goes back from %d to %d agents", i, last, sp.N)
		}
		last = sp.N
		if want := c.Arms[i%len(c.Arms)]; sp.Arm != want {
			t.Errorf("run %d is arm %q, want %q (arms alternate)", i, sp.Arm, want)
		}
		if sp.Seed != c.Seed+uint64(sp.Repeat-1) {
			t.Errorf("run %d: seed %d for repeat %d", i, sp.Seed, sp.Repeat)
		}
	}
	// Both arms of one repeat get the same seed: the same swarm.
	if plan[0].Seed != plan[1].Seed || plan[0].Arm == plan[1].Arm {
		t.Errorf("the two arms of a repeat must run the same swarm: %+v %+v", plan[0], plan[1])
	}

	l := LadderDefault()
	if got := l.Plan(); len(got) != 7 || got[0].N != 1 || got[6].N != 16 || got[3].Arm != ArmHook {
		t.Errorf("the stress ladder is %+v, want 1, 2, 4, 6, 8, 12, 16 agents with the governor", got)
	}
}

// The safety rules are part of the configuration check, not a habit.
func TestCheckRefusesUnsafeConfigurations(t *testing.T) {
	ok := Default()
	if err := ok.Check(); err != nil {
		t.Fatalf("the default is refused: %v", err)
	}
	if err := LadderDefault().Check(); err != nil {
		t.Fatalf("the ladder is refused: %v", err)
	}
	// The default's 8.5 sizes (spec): 250 MB idle, four jobs of 1,200 MB, the
	// ladder 2 to 16, three repeats, a 5 GB cage.
	if ok.IdleMB != 250 || ok.JobMB != 1200 || ok.JobsEach != 4 || ok.Repeats != 3 || ok.CageMB != 5120 || fmt.Sprint(ok.Ns) != "[2 4 6 8 12 16]" {
		t.Errorf("the default is not the specified benchmark: %+v", ok)
	}
	bad := map[string]func(*Config){
		"jump down":      func(c *Config) { c.Ns = []int{8, 4} },
		"too many":       func(c *Config) { c.Ns = []int{2, 32} },
		"no rest":        func(c *Config) { c.CoolDown = 5 * time.Second },
		"ten minutes":    func(c *Config) { c.Timeout = 10 * time.Minute },
		"no limit":       func(c *Config) { c.Timeout = 0 },
		"unknown arm":    func(c *Config) { c.Arms = []string{"magic"} },
		"nothing to run": func(c *Config) { c.Repeats = 0 },
		"zero agents":    func(c *Config) { c.Ns = []int{0, 2} },
	}
	for name, change := range bad {
		c := Default()
		change(&c)
		if c.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFromResults(t *testing.T) {
	j := func(ok, alloc bool, waitMs, from, to int64) sim.JobResult {
		return sim.JobResult{Agent: "a", OK: ok, AllocFail: alloc, WaitMs: waitMs, HogStartMs: from, HogEndMs: to}
	}
	row := Row{Jobs: 6}
	FromResults(&row, []sim.JobResult{
		j(true, false, 0, 100, 700),
		j(true, false, 2000, 300, 900),
		j(false, true, 0, 400, 450),
		j(true, false, 4000, 700, 1300), // starts as another ends: not an overlap
	})
	if row.Completed != 3 || row.Failed != 3 || row.AllocFailed != 1 || row.MaxAtOnce != 3 || row.LongestWait != 4 || row.MeanWait != 1.5 {
		t.Errorf("%+v (two jobs never reported: they count as failed)", row)
	}
}

func TestCSVRoundTripAndHeaderGuard(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "results.csv")
	a := Row{When: "2026-12-29T10:00:00", OS: "windows", Arm: ArmNone, N: 4, Repeat: 1, Seed: 7, CageMB: 5120, IdleMB: 250, JobMB: 1200,
		JobsEach: 4, JobWorkS: 6, Jobs: 16, Completed: 11, Failed: 5, AllocFailed: 5, MaxAtOnce: 4, PeakCageMB: 5118, WallS: 41.5,
		Note: "a note, with a comma and a \"quote\""}
	b := Row{When: "2026-12-29T10:02:00", OS: "windows", Arm: ArmHook, N: 4, Repeat: 1, Seed: 7, CageMB: 5120, IdleMB: 250, JobMB: 1200,
		JobsEach: 4, JobWorkS: 6, Jobs: 16, Completed: 16, MaxAtOnce: 1, PeakCageMB: 2301, WallS: 131.2, LongestWait: 98.4, MeanWait: 40.1,
		DaemonCPU: 0.4, DaemonRSSMB: 14.2, LowestAvail: 6100, Tripped: false}
	if err := AppendCSV(p, a); err != nil {
		t.Fatal(err)
	}
	if err := AppendCSV(p, b); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if n := strings.Count(string(raw), "when,os,arm"); n != 1 {
		t.Errorf("the header appears %d times", n)
	}
	rows, err := ReadCSV(bytes.NewReader(raw))
	if err != nil || len(rows) != 2 || rows[0] != a || rows[1] != b {
		t.Errorf("round trip: %v\n%+v", err, rows)
	}
	// A file from another version is not mixed into.
	other := filepath.Join(dir, "old.csv")
	os.WriteFile(other, []byte("a,b,c\n1,2,3\n"), 0o644)
	if err := AppendCSV(other, a); err == nil {
		t.Error("rows were appended to a file with other columns")
	}
	if _, err := ReadCSV(strings.NewReader("a,b,c\n1,2,3\n")); err == nil {
		t.Error("a file with other columns was read")
	}
}

func rows(arm string, n int, failed []int, wall float64) []Row {
	var out []Row
	for i, f := range failed {
		jobs := n * 4
		out = append(out, Row{OS: "windows", Arm: arm, N: n, Repeat: i + 1, CageMB: 5120, IdleMB: 250, JobMB: 1200, JobsEach: 4, JobWorkS: 6,
			Jobs: jobs, Completed: jobs - f, Failed: f, WallS: wall + float64(i), MaxAtOnce: map[string]int{ArmNone: n, ArmHook: 1}[arm],
			PeakCageMB: 3000 + 100*n, LongestWait: map[string]float64{ArmNone: 0, ArmHook: wall - 10}[arm],
			DaemonCPU: map[string]float64{ArmNone: 0, ArmHook: 0.5}[arm], DaemonRSSMB: map[string]float64{ArmNone: 0, ArmHook: 15}[arm]})
	}
	return out
}

// The summary states only what the rows show: where each arm stops being
// clean, and what the waiting costs where both arms are clean.
func TestSummary(t *testing.T) {
	var all []Row
	all = append(all, rows(ArmNone, 2, []int{0, 0, 0}, 40)...)
	all = append(all, rows(ArmHook, 2, []int{0, 0, 0}, 60)...)
	all = append(all, rows(ArmNone, 4, []int{3, 0, 5}, 38)...) // one lucky run does not make it clean
	all = append(all, rows(ArmHook, 4, []int{0, 0, 0}, 120)...)
	all = append(all, rows(ArmNone, 8, []int{20, 22, 19}, 30)...)
	all = append(all, rows(ArmHook, 8, []int{0, 0, 0}, 250)...)
	all = append(all, rows(ArmHook, 12, []int{0, 2, 0}, 380)...)
	all = append(all, rows(ArmNone, 12, []int{0, 0, 0}, 20)...) // clean, but after an unclean step: does not count

	cells := Cells(all)
	if got := LargestClean(cells, ArmNone); got != 2 {
		t.Errorf("no governor: clean up to %d, want 2", got)
	}
	if got := LargestClean(cells, ArmHook); got != 8 {
		t.Errorf("governor: clean up to %d, want 8", got)
	}
	s := Summary(all)
	for _, want := range []string{
		"5.0 GB memory cage (windows)", "250 MB while idle", "4 heavy jobs of 1200 MB for 6 s",
		"| 2 | no governor | 3 | 24 of 24 | 0 | 3 of 3 | 41 s |",
		"| 4 | no governor | 3 | 40 of 48 | 8 | 1 of 3 |",
		"| 8 | with the governor | 3 | 96 of 96 | 0 | 3 of 3 | 251 s |",
		"No governor: every job finished in every run up to **2 agents**.",
		"With the governor: every job finished in every run up to **8 agents**.",
		"at 2 agents, where neither arm lost a job, the governed run took 61 s against 41 s (1.5 times as long)",
		"The governor itself used 0.5% of one CPU core on average and at most 15 MB of memory.",
		"This is a simulation inside a memory cage, not a measurement of real agents",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the summary does not say %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "watchdog") || strings.Contains(s, "maximum time") {
		t.Errorf("the summary mentions trips or forced admissions that did not happen:\n%s", s)
	}
	// Trips and forced admissions are said when they happened.
	all[len(all)-1].Tripped = true
	all[5].Forced = 2
	s = Summary(all)
	if !strings.Contains(s, "The safety watchdog ended 1 run because") || !strings.Contains(s, "2 jobs waited the maximum time") {
		t.Errorf("trips or forced admissions are missing:\n%s", s)
	}
	if strings.Contains(s, "scaled") {
		t.Errorf("a full-size benchmark is called scaled:\n%s", s)
	}
	// A smaller cage (spec 8.5): the summary says the plan was scaled, and by
	// how much. The first real benchmark ran in 3,328 MB.
	sc := Default().ScaledTo(3328)
	small := rows(ArmNone, 2, []int{0}, 40)
	for i := range small {
		small[i].CageMB, small[i].IdleMB, small[i].JobMB = sc.CageMB, sc.IdleMB, sc.JobMB
	}
	s = Summary(small)
	for _, want := range []string{
		"each holds 162 MB while idle and runs 4 heavy jobs of 780 MB for 6 s.",
		"The plan is written for a 5.0 GB cage (agents of 250 MB, jobs of 1200 MB)",
		"so every size is scaled by the same factor (0.65).",
		"3.25 GB memory cage", // not "3.2 GB": the cage is 3,328 MB
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the summary of a scaled benchmark does not say %q:\n%s", want, s)
		}
	}
	// Both of these happened at 16 agents in the first real benchmark. Where
	// the governed arm stops being clean and the cage could not hold that
	// step at all (the idle agents plus a single job), the summary says so.
	// And a run that did not end by itself is named.
	var big []Row
	big = append(big, rows(ArmNone, 12, []int{40, 41, 42}, 30)...)
	big = append(big, rows(ArmHook, 12, []int{0, 0, 0}, 350)...)
	big = append(big, rows(ArmNone, 16, []int{55, 56, 55}, 33)...)
	big = append(big, rows(ArmHook, 16, []int{12, 12, 12}, 374)...)
	for i := range big {
		big[i].CageMB, big[i].IdleMB, big[i].JobMB = sc.CageMB, sc.IdleMB, sc.JobMB
	}
	big[8].Note = "did not finish in 9m30s" // the third run of 16 agents with no governor
	s = Summary(big)
	for _, want := range []string{
		"With the governor: every job finished in every run up to **12 agents**.",
		"At 16 agents the idle agents (16 x 162 MB) and one job (780 MB) are together more than the cage holds, so jobs fail there with or without the governor.",
		"1 run (no governor) did not end by itself and was stopped at the time limit",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the summary does not say %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "At 12 agents the idle agents") {
		t.Errorf("12 agents fit the cage and lost no job, yet the summary says otherwise:\n%s", s)
	}
	if got := Summary(nil); got != "No benchmark has been run yet.\n" {
		t.Errorf("no rows: %q", got)
	}
	// An arm that was never clean says so; an arm that was not run says nothing.
	s = Summary(rows(ArmNone, 2, []int{1}, 40))
	if !strings.Contains(s, "No governor: jobs crashed even at the smallest number of agents tested.") || strings.Contains(s, "With the governor:") {
		t.Errorf("never clean / not run:\n%s", s)
	}
}

// The plan must fit the limits it will be run under: each run under ten
// minutes by construction, and the whole thing in an afternoon.
func TestEstimate(t *testing.T) {
	c := Default()
	if e := c.Estimate(); e < 30*time.Minute || e > 3*time.Hour {
		t.Errorf("the full benchmark is estimated at %s", e)
	}
	if e := LadderDefault().Estimate(); e < 5*time.Minute || e > time.Hour {
		t.Errorf("the ladder is estimated at %s", e)
	}
}

// A rehearsal is the same plan in a small cage, and can never be mistaken
// for a stress run or grow into one.
func TestRehearsalIsTheSamePlanInASmallCage(t *testing.T) {
	r, full := Rehearsal(), Default()
	if err := r.Check(); err != nil {
		t.Fatalf("the rehearsal is refused: %v", err)
	}
	if err := LadderRehearsal().Check(); err != nil {
		t.Fatalf("the rehearsal ladder is refused: %v", err)
	}
	if !r.Small || r.CageMB > RehearsalCageMaxMB || r.Wait <= 0 || full.Small {
		t.Errorf("rehearsal %+v, benchmark small=%v", r, full.Small)
	}
	if fmt.Sprint(r.Ns) != fmt.Sprint(full.Ns) || fmt.Sprint(r.Arms) != fmt.Sprint(full.Arms) || r.JobsEach != full.JobsEach || r.Seed != full.Seed {
		t.Errorf("the rehearsal's plan differs from the benchmark's: %+v", r)
	}
	if got := LadderRehearsal().Plan(); len(got) != 7 || got[0].N != 1 || got[6].N != 16 || got[2].Arm != ArmHook || !LadderRehearsal().Ladder {
		t.Errorf("the rehearsal ladder is %+v", got)
	}
	// The shape is the benchmark's, counting what a process costs before it
	// holds anything (about 13 MB): an idle agent near 5% of the cage, a job
	// near 23%.
	const own = 13.0
	idle, job := (float64(r.IdleMB)+own)/float64(r.CageMB), (float64(r.JobMB)+own)/float64(r.CageMB)
	wantIdle, wantJob := float64(full.IdleMB)/float64(full.CageMB), float64(full.JobMB)/float64(full.CageMB)
	if idle < wantIdle-0.01 || idle > wantIdle+0.01 || job < wantJob-0.03 || job > wantJob+0.03 {
		t.Errorf("shape: an idle agent is %.3f of the cage (benchmark %.3f), a job %.3f (benchmark %.3f)", idle, wantIdle, job, wantJob)
	}
	big := Rehearsal()
	big.CageMB = 2048
	if big.Check() == nil {
		t.Error("a rehearsal in a 2 GB cage was accepted: that is a stress run")
	}
	noWait := Rehearsal()
	noWait.Wait = 0
	if noWait.Check() == nil {
		t.Error("a rehearsal with no limit on waiting was accepted")
	}
	if e := r.Estimate(); e < 10*time.Minute || e > time.Hour {
		t.Errorf("the rehearsal is estimated at %s", e)
	}
}

// The rehearsal starts only in a cage of exactly the planned size, and says
// "no room" (try again later), never "unsafe", when the machine is short.
func TestRehearsalRoom(t *testing.T) {
	// A 16 GB Windows machine: the watchdog line is 1,571 MB and a full cage
	// must stay 300 MB above it.
	at := func(avail int) rig.Headroom {
		return rig.Headroom{AvailMB: avail, RoomMB: avail - 1571, Note: "this machine"}
	}
	if err := rehearsalRoom(at(2191), 320); err != nil {
		t.Errorf("2,191 MB available is exactly enough for a 320 MB cage: %v", err)
	}
	if err := rehearsalRoom(at(4000), 320); err != nil {
		t.Errorf("plenty of room: %v", err)
	}
	for _, avail := range []int{2190, 2100, 1900, 900} {
		err := rehearsalRoom(at(avail), 320)
		if _, ok := err.(noRoomError); !ok {
			t.Errorf("%d MB available: %v, want a no-room answer", avail, err)
			continue
		}
		if !strings.Contains(err.Error(), fmt.Sprint(avail)) {
			t.Errorf("%d MB available: the answer does not say what the machine has: %v", avail, err)
		}
	}
}

func TestKeysAndFits(t *testing.T) {
	c := Rehearsal()
	sp := c.Plan()[3]
	row := Row{Arm: sp.Arm, N: sp.N, Repeat: sp.Repeat, Seed: sp.Seed, CageMB: c.CageMB, IdleMB: c.IdleMB, JobMB: c.JobMB, JobsEach: c.JobsEach, JobWorkS: c.JobWork.Seconds()}
	if row.Key() != sp.Key() || !c.Fits(row) {
		t.Errorf("a row of the plan is not recognised: %q %q fits=%v", row.Key(), sp.Key(), c.Fits(row))
	}
	seen := map[string]bool{}
	for _, s := range c.Plan() {
		if seen[s.Key()] {
			t.Errorf("two runs of the plan share the name %q", s.Key())
		}
		seen[s.Key()] = true
	}
	other := row
	other.CageMB = 300
	if c.Fits(other) || Default().Fits(row) {
		t.Error("a row from a cage of another size was taken as the same configuration")
	}
}

// The rehearsal's summary can never be read as the benchmark, and says only
// what its rows say.
func TestRehearsalSummary(t *testing.T) {
	if got := RehearsalSummary(nil); got != "" {
		t.Errorf("no rows: %q", got)
	}
	mk := func(arm string, n, failed int, wall float64) Row {
		jobs := n * 4
		return Row{OS: "windows", Arm: arm, N: n, Repeat: 1, CageMB: 320, IdleMB: 1, JobMB: 56, JobsEach: 4, JobWorkS: 2,
			Jobs: jobs, Completed: jobs - failed, Failed: failed, WallS: wall, PeakCageMB: 300, MaxAtOnce: 1}
	}
	s := RehearsalSummary([]Row{mk(ArmNone, 2, 0, 12), mk(ArmHook, 2, 0, 25), mk(ArmNone, 4, 5, 14), mk(ArmHook, 4, 0, 50)})
	for _, want := range []string{
		"**A rehearsal, not the benchmark.**", "a cage of 320 MB instead of 5.0 GB (1/16 of the size)", "jobs of 2 s instead of 6 s",
		"Simulated agents in a 320 MB memory cage (windows): each holds 1 MB while idle and runs 4 heavy jobs of 56 MB for 2 s.",
		"| 4 | no governor | 1 | 11 of 16 | 5 | 0 of 1 |", "| 300 MB |",
		"With the governor: every job finished in every run up to **4 agents**.",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the rehearsal summary does not say %q:\n%s", want, s)
		}
	}
}

// A machine that cannot spare the wanted cage gets a smaller one, and the
// sizes shrink by the same factor (spec 8.5). The plan itself does not change.
func TestScaledTo(t *testing.T) {
	full := Default()
	if full.Wait <= 0 {
		t.Errorf("the benchmark must wait a limited time for room, not zero")
	}
	c := full.ScaledTo(3584) // 0.70 of 5120
	if c.CageMB != 3584 || c.IdleMB != 175 || c.JobMB != 840 || c.RateMB != 840 {
		t.Errorf("scaled to 3584 MB: cage %d, idle %d, job %d, rate %d; want 3584, 175, 840, 840", c.CageMB, c.IdleMB, c.JobMB, c.RateMB)
	}
	if len(c.Plan()) != len(full.Plan()) || c.JobWork != full.JobWork || c.JobsEach != full.JobsEach || c.Seed != full.Seed {
		t.Errorf("scaling changed the plan")
	}
	if err := c.Check(); err != nil {
		t.Errorf("the scaled plan is refused: %v", err)
	}
	if !c.Fits(Row{CageMB: 3584, IdleMB: 175, JobMB: 840, JobsEach: 4, JobWorkS: 6}) || full.Fits(Row{CageMB: 3584, IdleMB: 175, JobMB: 840, JobsEach: 4, JobWorkS: 6}) {
		t.Errorf("a row of the scaled plan must fit the scaled plan and not the full one")
	}
	for _, mb := range []int{0, -1, 5120, 6000} {
		if got := full.ScaledTo(mb); got.CageMB != full.CageMB || got.JobMB != full.JobMB {
			t.Errorf("ScaledTo(%d) changed the plan: cage %d, job %d", mb, got.CageMB, got.JobMB)
		}
	}
}

// The one line at the top of the README: a number only when the rows show
// it, and never more than they show.
func TestHeadline(t *testing.T) {
	if got := Headline(nil); got != "" {
		t.Errorf("no rows, and a headline: %q", got)
	}
	var all []Row
	all = append(all, rows(ArmNone, 2, []int{0, 0, 0}, 40)...)
	all = append(all, rows(ArmHook, 2, []int{0, 0, 0}, 44)...)
	all = append(all, rows(ArmNone, 4, []int{3, 0, 5}, 38)...) // one lucky run does not make it clean
	all = append(all, rows(ArmHook, 4, []int{0, 0, 0}, 120)...)
	all = append(all, rows(ArmNone, 12, []int{40, 42, 44}, 30)...)
	all = append(all, rows(ArmHook, 12, []int{0, 0, 0}, 350)...)
	all = append(all, rows(ArmNone, 16, []int{50, 50, 50}, 30)...)
	all = append(all, rows(ArmHook, 16, []int{9, 0, 0}, 380)...) // not clean: 16 does not count
	// Without the governor 2 agents are clean and 4 are not, and 3 was never
	// run. The rows do not show that 2 is the most: 3 might pass as well. The
	// comparison is made against 3, and the line says so. (The first headline
	// said "6 times" and "2 are the most" from rows like these.)
	got := Headline(all)
	for _, want := range []string{
		"**700% more work finished on the same memory.**",
		"With 12 pretend agents in a 5.0 GB box, 144 of 144 heavy jobs finished with the governor and 18 of 144 without it; the other 126 crashed (88%).",
		"Without the governor every job finishes at 2 agents and jobs crash at 4; the sizes in between were not run, so they are counted as if they had passed. With it every job finishes at 12.",
		"At 2 agents, where nothing crashes either way, the governed run took 45 s against 41 s.",
		"Simulated agents in a memory cage, on one machine",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the headline does not say %q:\n%s", want, got)
		}
	}
	if l, ok := LeadOf(all); !ok || l != (Lead{With: 12, Without: 3, Exact: false, Clean: 2, CrashAt: 4, Lost: 126, Jobs: 144, Done: 18, More: 700, CageMB: 5120}) {
		t.Errorf("the counts under the headline: %+v, %v", l, ok)
	}
	// The bold part is the percentage, and the two counts it is worked out
	// from stand right behind it. Nothing says that 2 or 3 is the most.
	for _, not := range []string{"times as many", "instead of 2 ", "are the most", "Without it, at 12 agents"} {
		if strings.Contains(got, not) {
			t.Errorf("the headline says %q, which the rows do not show:\n%s", not, got)
		}
	}
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
		t.Errorf("the headline is not one line:\n%q", got)
	}

	// With 3 agents run as well, and clean, 3 is the most: the size above it
	// loses jobs. Now the line may say so, without "at most".
	exact := append([]Row{}, all...)
	exact = append(exact, rows(ArmNone, 3, []int{0, 0, 0}, 40)...)
	exact = append(exact, rows(ArmHook, 3, []int{0, 0, 0}, 50)...)
	got = Headline(exact)
	for _, want := range []string{
		"**700% more work finished on the same memory.**",
		"With 12 pretend agents in a 5.0 GB box, 144 of 144 heavy jobs finished with the governor and 18 of 144 without it; the other 126 crashed (88%).",
		"Without the governor 3 agents are the most that finish every job; with it, 12 do.",
		"At 3 agents, where nothing crashes either way, the governed run took 51 s against 41 s.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the headline does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "at most") {
		t.Errorf("3 is known to be the most, and the headline hedges:\n%s", got)
	}
	if l, ok := LeadOf(exact); !ok || l != (Lead{With: 12, Without: 3, Exact: true, Clean: 3, CrashAt: 4, Lost: 126, Jobs: 144, Done: 18, More: 700, CageMB: 5120}) {
		t.Errorf("the counts under the headline: %+v, %v", l, ok)
	}

	// Counts that do not divide evenly are given as they are.
	var odd []Row
	odd = append(odd, rows(ArmNone, 4, []int{0}, 40)...)
	odd = append(odd, rows(ArmHook, 4, []int{0}, 60)...)
	odd = append(odd, rows(ArmNone, 5, []int{7}, 40)...)
	odd = append(odd, rows(ArmHook, 5, []int{0}, 70)...)
	odd = append(odd, rows(ArmNone, 7, []int{9}, 40)...)
	odd = append(odd, rows(ArmHook, 7, []int{0}, 90)...)
	if got := Headline(odd); !strings.Contains(got, "**47% more work finished on the same memory.**") ||
		!strings.Contains(got, "With 7 pretend agents in a 5.0 GB box, 28 of 28 heavy jobs finished with the governor and 19 of 28 without it; the other 9 crashed (32%).") ||
		!strings.Contains(got, "Without the governor 4 agents are the most that finish every job; with it, 7 do.") {
		t.Errorf("7 against 4: %s", got)
	}

	// The governed arm's largest clean size was never run without the
	// governor: nothing is said about jobs lost there, and no percentage is
	// worked out. The line gives the counts.
	var unrun []Row
	unrun = append(unrun, rows(ArmNone, 2, []int{0}, 40)...)
	unrun = append(unrun, rows(ArmHook, 2, []int{0}, 60)...)
	unrun = append(unrun, rows(ArmNone, 3, []int{2}, 40)...)
	unrun = append(unrun, rows(ArmHook, 3, []int{0}, 70)...)
	unrun = append(unrun, rows(ArmHook, 4, []int{0}, 90)...)
	if got := Headline(unrun); !strings.Contains(got, "**4 agents instead of 2 on the same memory, with no crashed job.**") || strings.Contains(got, "jobs crashed") || strings.Contains(got, "% more") {
		t.Errorf("4 against 2, and 4 never run without the governor: %s", got)
	}

	// Without the governor not even the smallest step was clean: no comparison.
	var none []Row
	none = append(none, rows(ArmNone, 2, []int{1}, 40)...)
	none = append(none, rows(ArmHook, 2, []int{0}, 60)...)
	if got := Headline(none); !strings.Contains(got, "**14% more work finished on the same memory.**") ||
		!strings.Contains(got, "8 of 8 heavy jobs finished with the governor and 7 of 8 without it") ||
		!strings.Contains(got, "Without the governor jobs already crash at 2 agents.") || strings.Contains(got, "instead of") || strings.Contains(got, "the most") {
		t.Errorf("no clean step without the governor: %s", got)
	}
	if l, ok := LeadOf(none); !ok || l.Without != 0 || l.Exact {
		t.Errorf("no clean step without the governor: %+v, %v", l, ok)
	}

	for _, c := range []struct{ part, whole, want int }{
		{0, 0, 0}, {0, 48, 0}, {48, 48, 100}, {127, 144, 88}, {126, 144, 88},
		{191, 192, 99}, // never 100 with one missing
		{1, 400, 1},    // never 0 with one there
	} {
		if got := Percent(c.part, c.whole); got != c.want {
			t.Errorf("Percent(%d, %d) = %d, want %d", c.part, c.whole, got, c.want)
		}
	}

	// The governed arm is clean at a size the other arm was never run at, and
	// below the size where the other arm loses jobs: nothing is shown.
	var gap []Row
	gap = append(gap, rows(ArmNone, 2, []int{0}, 40)...)
	gap = append(gap, rows(ArmHook, 2, []int{0}, 60)...)
	gap = append(gap, rows(ArmHook, 4, []int{0}, 60)...)
	gap = append(gap, rows(ArmNone, 8, []int{3}, 40)...)
	gap = append(gap, rows(ArmHook, 8, []int{2}, 60)...)
	if got := Headline(gap); got != "" {
		t.Errorf("clean at 4 with the governor, and the other arm only known to fail at 8: %q", got)
	}

	// The governed arm is not ahead: nothing to say.
	var same []Row
	same = append(same, rows(ArmNone, 2, []int{0}, 40)...)
	same = append(same, rows(ArmHook, 2, []int{0}, 60)...)
	same = append(same, rows(ArmNone, 4, []int{3}, 40)...)
	same = append(same, rows(ArmHook, 4, []int{2}, 60)...)
	if got := Headline(same); got != "" {
		t.Errorf("both arms clean up to the same size, and a headline: %q", got)
	}
}
