// Package bench is the stress ladder and the benchmark (spec 8.4, 8.5): the
// same simulated swarm with and without the governor inside a hard memory
// cage, for a growing number of agents. Every run goes through a guarded
// session (preflight, watchdog, cleanup check), so the safety rules cannot be
// skipped.
//
// This file has no processes in it: the plan, the result rows, the CSV and
// the summary. run.go starts things.
package bench

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Arms of the benchmark.
const (
	ArmNone = "none" // agents start their heavy jobs whenever they like
	ArmHook = "hook" // every heavy job asks the governor first
)

// Config is one benchmark or ladder.
type Config struct {
	CageMB   int           // wanted cage; the safety rig may give less, never more
	Ns       []int         // numbers of agents, rising
	Arms     []string      // which arms to run
	Repeats  int           // runs per (N, arm)
	IdleMB   int           // what an agent holds while idle, at the wanted cage size
	JobMB    int           // what one heavy job holds, at the wanted cage size
	JobsEach int           // heavy jobs per agent
	JobWork  time.Duration // running time one job needs
	ThinkMin time.Duration // shortest pause before a job
	ThinkMax time.Duration // longest pause before a job
	Seed     uint64        // the first repeat's seed; repeat r uses Seed+r-1
	RateMB   int           // how fast a process fills its memory, MB per second
	CoolDown time.Duration // rest between runs (safety rule S6: at least 20 s)
	Timeout  time.Duration // one run's time limit (safety rule S6: under 10 minutes)
	Ladder   bool          // the stress ladder: governed only, stop at the first unsafe step
	// Small marks a rehearsal: the same harness and plan in a small cage,
	// under the rule the integration tests use (a cage that leaves the machine
	// well above its watchdog line) instead of the stress rules. Its rows go
	// to their own files and are never called the benchmark.
	Small bool
	Wait  time.Duration // a run waits this long, at most, for the machine to have room for the plan's cage
}

// CageStepMB is the step a benchmark's cage is rounded down to when the
// machine cannot spare the wanted one, so that a few MB more or less available
// between two runs do not change it.
const CageStepMB = 256

// ScaledTo returns the configuration for a cage of cageMB instead of the
// wanted one: what an agent and a job hold shrink by the same factor (spec
// 8.5: a smaller cage scales the sizes and the fact is recorded), and so does
// the fill rate, so that filling takes as long as at full size. Every run of
// one plan uses this one cage; rows from cages of different sizes could not
// be compared.
func (c Config) ScaledTo(cageMB int) Config {
	if cageMB <= 0 || cageMB >= c.CageMB {
		return c
	}
	f := float64(cageMB) / float64(c.CageMB)
	c.IdleMB = max(1, int(float64(c.IdleMB)*f))
	c.JobMB = max(1, int(float64(c.JobMB)*f))
	c.RateMB = max(1, int(float64(c.RateMB)*f))
	c.CageMB = cageMB
	return c
}

// Default is the benchmark of spec 8.5, with one change: a heavy job runs
// for 6 seconds instead of 25, and the pauses shrink by the same factor.
// With 25 s jobs the larger governed runs (48 or 64 jobs one after another)
// would last 20 minutes and more, and safety rule S6 limits one continuous
// stress run to 10. Sizes, counts and the ladder are as specified.
func Default() Config {
	return Config{
		CageMB: 5120, Ns: []int{2, 4, 6, 8, 12, 16}, Arms: []string{ArmNone, ArmHook}, Repeats: 3,
		IdleMB: 250, JobMB: 1200, JobsEach: 4, JobWork: 6 * time.Second,
		ThinkMin: 480 * time.Millisecond, ThinkMax: 1920 * time.Millisecond,
		Seed: 20261229, RateMB: 1200, CoolDown: 20 * time.Second, Timeout: 9*time.Minute + 30*time.Second,
		Wait: 10 * time.Minute,
	}
}

// LadderDefault is the stress ladder of safety rule S4: 1, 2, 4, 6, 8, 12 and
// 16 agents with the governor on, one run each, stopping at the first step
// that is not safe.
func LadderDefault() Config {
	c := Default()
	c.Ns, c.Arms, c.Repeats, c.Ladder = []int{1, 2, 4, 6, 8, 12, 16}, []string{ArmHook}, 1, true
	return c
}

// RehearsalCageMaxMB is the largest cage a rehearsal may ask for: the size
// the integration tests are limited to. Anything larger is a stress run and
// needs the stress rules.
const RehearsalCageMaxMB = 1024

// Rehearsal is the benchmark's plan at one sixteenth of its size: a 320 MB
// cage, which a 16 GB machine with about 2.2 GB available can spare, and
// jobs of 2 s. It exists for two reasons: to prove the whole pipeline (runs,
// CSV, summary) before the real benchmark gets its one window, and to have
// something measured when the machine never has the 6 GB the benchmark needs.
//
// The sizes are not the benchmark's divided by 16, because a process costs
// about 13 MB before it holds anything (measured: 199 MB at the peak of two
// agents with two jobs and the two processes that start them), and at this
// size that is nearly all of an idle agent. An agent is told to hold 1 MB
// (about 14 MB with its own cost, 4% of the cage; the benchmark's 250 MB is
// 5% of its cage) and a job 56 MB (about 69 MB, 22% of the cage; the
// benchmark's 1,200 MB is 23%).
func Rehearsal() Config {
	return Config{
		CageMB: 320, Ns: []int{2, 4, 6, 8, 12, 16}, Arms: []string{ArmNone, ArmHook}, Repeats: 2,
		IdleMB: 1, JobMB: 56, JobsEach: 4, JobWork: 2 * time.Second,
		ThinkMin: 160 * time.Millisecond, ThinkMax: 640 * time.Millisecond,
		Seed: 20261229, RateMB: 170, CoolDown: 20 * time.Second, Timeout: 9*time.Minute + 30*time.Second,
		Small: true, Wait: 15 * time.Minute,
	}
}

// LadderRehearsal is the stress ladder's plan at the rehearsal's size.
func LadderRehearsal() Config {
	c := Rehearsal()
	c.Ns, c.Arms, c.Repeats, c.Ladder = []int{1, 2, 4, 6, 8, 12, 16}, []string{ArmHook}, 1, true
	return c
}

// Check refuses a configuration that breaks a safety rule or makes no sense.
func (c Config) Check() error {
	switch {
	case len(c.Ns) == 0 || len(c.Arms) == 0 || c.Repeats < 1:
		return fmt.Errorf("nothing to run")
	case !sort.IntsAreSorted(c.Ns) || c.Ns[0] < 1:
		return fmt.Errorf("the numbers of agents must rise (safety rule S4: ramp, never jump)")
	case c.Ns[len(c.Ns)-1] > 16:
		return fmt.Errorf("at most 16 simulated agents")
	case c.CoolDown < 20*time.Second:
		return fmt.Errorf("the rest between runs must be at least 20 s (safety rule S6)")
	case c.Timeout <= 0 || c.Timeout >= 10*time.Minute:
		return fmt.Errorf("one run must be limited to less than 10 minutes (safety rule S6)")
	case c.CageMB < 256 || c.IdleMB < 1 || c.JobMB < 1 || c.JobsEach < 1 || c.JobWork <= 0 || c.RateMB < 1:
		return fmt.Errorf("sizes and times must be positive")
	case c.ThinkMax < c.ThinkMin:
		return fmt.Errorf("the longest pause is shorter than the shortest")
	case c.Small && c.CageMB > RehearsalCageMaxMB:
		return fmt.Errorf("a rehearsal's cage is at most %d MB; anything larger is a stress run", RehearsalCageMaxMB)
	case c.Small && c.Wait <= 0:
		return fmt.Errorf("a rehearsal needs a limit on how long it waits for room")
	}
	for _, a := range c.Arms {
		if a != ArmNone && a != ArmHook && !isRival(a) {
			return fmt.Errorf("unknown arm %q (use %s or %s)", a, ArmNone, ArmHook)
		}
	}
	return nil
}

// Spec is one run.
type Spec struct {
	Arm    string
	N      int
	Repeat int
	Seed   uint64
}

// Plan lists the runs in the order they happen: the number of agents only
// ever rises, and at each number the arms alternate, so that both arms see
// the machine in the same state.
func (c Config) Plan() []Spec {
	var out []Spec
	for _, n := range c.Ns {
		for r := 1; r <= c.Repeats; r++ {
			for _, arm := range c.Arms {
				out = append(out, Spec{Arm: arm, N: n, Repeat: r, Seed: c.Seed + uint64(r-1)})
			}
		}
	}
	return out
}

// Row is the outcome of one run: one line of the CSV. The csv tags are the
// column names, in this order.
type Row struct {
	When        string  `csv:"when"`
	OS          string  `csv:"os"`
	Arm         string  `csv:"arm"`
	N           int     `csv:"agents"`
	Repeat      int     `csv:"repeat"`
	Seed        uint64  `csv:"seed"`
	CageMB      int     `csv:"cage_mb"`
	IdleMB      int     `csv:"idle_mb"`
	JobMB       int     `csv:"job_mb"`
	JobsEach    int     `csv:"jobs_per_agent"`
	JobWorkS    float64 `csv:"job_work_s"`
	Jobs        int     `csv:"jobs"`
	Completed   int     `csv:"completed"`
	Failed      int     `csv:"failed"`
	AllocFailed int     `csv:"alloc_failed"`
	MaxAtOnce   int     `csv:"max_at_once"`
	PeakCageMB  int     `csv:"peak_cage_mb"`
	OOMKills    int     `csv:"oom_kills"`
	WallS       float64 `csv:"wall_s"`
	LongestWait float64 `csv:"longest_wait_s"`
	MeanWait    float64 `csv:"mean_wait_s"`
	Forced      int     `csv:"forced_admissions"`
	DaemonCPU   float64 `csv:"daemon_cpu_pct"`
	DaemonRSSMB float64 `csv:"daemon_rss_mb"`
	Tripped     bool    `csv:"watchdog_tripped"`
	LowestAvail int     `csv:"lowest_host_avail_mb"`
	Note        string  `csv:"note"`
}

// Header returns the CSV column names.
func Header() []string {
	t := reflect.TypeOf(Row{})
	out := make([]string, t.NumField())
	for i := range out {
		out[i] = t.Field(i).Tag.Get("csv")
	}
	return out
}

// Record returns the row as CSV fields.
func (r Row) Record() []string {
	v := reflect.ValueOf(r)
	out := make([]string, v.NumField())
	for i := range out {
		switch f := v.Field(i); f.Kind() {
		case reflect.String:
			out[i] = f.String()
		case reflect.Int:
			out[i] = strconv.FormatInt(f.Int(), 10)
		case reflect.Uint64:
			out[i] = strconv.FormatUint(f.Uint(), 10)
		case reflect.Float64:
			out[i] = strconv.FormatFloat(f.Float(), 'f', 1, 64)
		case reflect.Bool:
			out[i] = strconv.FormatBool(f.Bool())
		}
	}
	return out
}

// AppendCSV adds rows to the file, writing the header first when the file
// is new. A file with a different header is refused, not mixed.
func AppendCSV(path string, rows ...Row) error {
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	head := strings.Join(Header(), ",")
	if len(old) > 0 {
		first, _, _ := strings.Cut(strings.ReplaceAll(string(old), "\r\n", "\n"), "\n")
		if first != head {
			return fmt.Errorf("%s has other columns than this version writes; move it away first", path)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if len(old) == 0 {
		w.Write(Header())
	}
	for _, r := range rows {
		w.Write(r.Record())
	}
	w.Flush()
	return w.Error()
}

// ReadCSV reads rows written by AppendCSV.
func ReadCSV(r io.Reader) ([]Row, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, nil
	}
	if strings.Join(recs[0], ",") != strings.Join(Header(), ",") {
		return nil, fmt.Errorf("unexpected columns")
	}
	var out []Row
	for li, rec := range recs[1:] {
		var row Row
		v := reflect.ValueOf(&row).Elem()
		for i, s := range rec {
			var err error
			switch f := v.Field(i); f.Kind() {
			case reflect.String:
				f.SetString(s)
			case reflect.Int:
				var n int64
				n, err = strconv.ParseInt(s, 10, 64)
				f.SetInt(n)
			case reflect.Uint64:
				var n uint64
				n, err = strconv.ParseUint(s, 10, 64)
				f.SetUint(n)
			case reflect.Float64:
				var x float64
				x, err = strconv.ParseFloat(s, 64)
				f.SetFloat(x)
			case reflect.Bool:
				var b bool
				b, err = strconv.ParseBool(s)
				f.SetBool(b)
			}
			if err != nil {
				return nil, fmt.Errorf("line %d, column %s: %v", li+2, Header()[i], err)
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// Key names one run of a plan, for telling which runs a file already holds.
func (r Row) Key() string { return fmt.Sprintf("%s/%d/%d/%d", r.Arm, r.N, r.Repeat, r.Seed) }

// Key is the same name for a planned run.
func (sp Spec) Key() string { return fmt.Sprintf("%s/%d/%d/%d", sp.Arm, sp.N, sp.Repeat, sp.Seed) }

// Fits reports whether a row was made by this configuration: the same cage,
// sizes and job time. Rows that do not fit must not share a file with rows
// that do.
func (c Config) Fits(r Row) bool {
	return r.CageMB == c.CageMB && r.IdleMB == c.IdleMB && r.JobMB == c.JobMB && r.JobsEach == c.JobsEach && r.JobWorkS == c.JobWork.Seconds()
}

// Cell is every run of one arm at one number of agents.
type Cell struct {
	Arm         string
	N           int
	Runs        int
	CleanRuns   int // runs in which every job finished
	Jobs        int
	Completed   int
	Failed      int
	MedianWallS float64
	LongestWait float64
	PeakCageMB  int
	MaxAtOnce   int
	Forced      int
	DaemonCPU   float64 // mean over runs
	DaemonRSSMB float64 // highest
	Tripped     int
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// Cells groups rows by arm and number of agents, smallest first.
func Cells(rows []Row) []Cell {
	type key struct {
		arm string
		n   int
	}
	walls := map[key][]float64{}
	cells := map[key]*Cell{}
	var order []key
	for _, r := range rows {
		k := key{r.Arm, r.N}
		c := cells[k]
		if c == nil {
			c = &Cell{Arm: r.Arm, N: r.N}
			cells[k] = c
			order = append(order, k)
		}
		c.Runs++
		if r.Failed == 0 && r.Completed == r.Jobs && !r.Tripped {
			c.CleanRuns++
		}
		c.Jobs += r.Jobs
		c.Completed += r.Completed
		c.Failed += r.Failed
		c.LongestWait = max(c.LongestWait, r.LongestWait)
		c.PeakCageMB = max(c.PeakCageMB, r.PeakCageMB)
		c.MaxAtOnce = max(c.MaxAtOnce, r.MaxAtOnce)
		c.Forced += r.Forced
		c.DaemonCPU += r.DaemonCPU
		c.DaemonRSSMB = max(c.DaemonRSSMB, r.DaemonRSSMB)
		if r.Tripped {
			c.Tripped++
		}
		walls[k] = append(walls[k], r.WallS)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].n != order[j].n {
			return order[i].n < order[j].n
		}
		return order[i].arm > order[j].arm // "none" before "hook"
	})
	out := make([]Cell, 0, len(order))
	for _, k := range order {
		c := cells[k]
		c.MedianWallS = median(walls[k])
		c.DaemonCPU /= float64(c.Runs)
		out = append(out, *c)
	}
	return out
}

// LargestClean is the largest number of agents at which every run of the arm
// finished every job, and at every smaller number tested as well. 0 means
// not even the smallest was clean (or the arm was not run).
func LargestClean(cells []Cell, arm string) int {
	best := 0
	for _, c := range cells { // rising N
		if c.Arm != arm {
			continue
		}
		if c.CleanRuns != c.Runs {
			break
		}
		best = c.N
	}
	return best
}

func armName(arm string) string {
	if arm == ArmHook {
		return "with the governor"
	}
	if isRival(arm) {
		return plainArm(arm)
	}
	return "no governor"
}

// Summary is the benchmark in words and one table, generated from the CSV
// rows and from nothing else. The README shows exactly this text.
func Summary(rows []Row) string {
	if len(rows) == 0 {
		return "No benchmark has been run yet.\n"
	}
	cells := Cells(rows)
	first := rows[0]
	var b strings.Builder
	fmt.Fprintf(&b, "Simulated agents in a %s memory cage (%s): each holds %d MB while idle and runs %d heavy jobs of %d MB for %s.",
		gb(first.CageMB), first.OS, first.IdleMB, first.JobsEach, first.JobMB, strings.TrimSuffix(strconv.FormatFloat(first.JobWorkS, 'f', 1, 64), ".0")+" s")
	// Spec 8.5: a smaller cage scales the sizes, and the fact is recorded.
	if full := Default(); first.CageMB < full.CageMB {
		if sc := full.ScaledTo(first.CageMB); sc.IdleMB == first.IdleMB && sc.JobMB == first.JobMB {
			fmt.Fprintf(&b, " The plan is written for a %s cage (agents of %d MB, jobs of %d MB); the test machine could spare %s, so every size is scaled by the same factor (%.2f).",
				gb(full.CageMB), full.IdleMB, full.JobMB, gb(first.CageMB), float64(first.CageMB)/float64(full.CageMB))
		}
	}
	b.WriteString("\n\n")
	b.WriteString("| Agents | Arm | Runs | Jobs finished | Jobs crashed | Runs with no crash | Median time | Longest wait | Most jobs at once | Peak memory |\n")
	b.WriteString("|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, c := range cells {
		fmt.Fprintf(&b, "| %d | %s | %d | %d of %d | %d | %d of %d | %.0f s | %.0f s | %d | %s |\n",
			c.N, armName(c.Arm), c.Runs, c.Completed, c.Jobs, c.Failed, c.CleanRuns, c.Runs, c.MedianWallS, c.LongestWait, c.MaxAtOnce, gb(c.PeakCageMB))
	}
	b.WriteString("\n")
	none, hook := LargestClean(cells, ArmNone), LargestClean(cells, ArmHook)
	has := func(arm string) bool {
		for _, c := range cells {
			if c.Arm == arm {
				return true
			}
		}
		return false
	}
	say := func(arm string, n int) {
		if !has(arm) {
			return
		}
		if n == 0 {
			fmt.Fprintf(&b, "- %s: jobs crashed even at the smallest number of agents tested.\n", capital(armName(arm)))
			return
		}
		fmt.Fprintf(&b, "- %s: every job finished in every run up to **%d agents**.\n", capital(armName(arm)), n)
	}
	say(ArmNone, none)
	say(ArmHook, hook)
	// Where the governed arm stops being clean: could the cage have held that
	// step at all? By the plan's own sizes, the idle agents plus a single job.
	for _, c := range cells {
		if c.Arm != ArmHook || c.CleanRuns == c.Runs {
			continue
		}
		if c.N*first.IdleMB+first.JobMB > first.CageMB {
			fmt.Fprintf(&b, "- At %d agents the idle agents (%d x %d MB) and one job (%d MB) are together more than the cage holds, so jobs fail there with or without the governor.\n",
				c.N, c.N, first.IdleMB, first.JobMB)
		}
		break
	}
	// The price, where both arms can be compared fairly: the largest number
	// of agents at which neither arm lost a job.
	if both := min(none, hook); both > 0 {
		var tn, th float64
		for _, c := range cells {
			if c.N == both && c.Arm == ArmNone {
				tn = c.MedianWallS
			}
			if c.N == both && c.Arm == ArmHook {
				th = c.MedianWallS
			}
		}
		if tn > 0 && th > 0 {
			switch {
			case th > tn*1.05:
				fmt.Fprintf(&b, "- The price of waiting: at %d agents, where neither arm lost a job, the governed run took %.0f s against %.0f s (%.1f times as long).\n", both, th, tn, th/tn)
			case th < tn*0.95:
				fmt.Fprintf(&b, "- At %d agents, where neither arm lost a job, the governed run took %.0f s against %.0f s.\n", both, th, tn)
			default:
				fmt.Fprintf(&b, "- At %d agents, where neither arm lost a job, both arms took about the same time (%.0f s and %.0f s).\n", both, tn, th)
			}
		}
	}
	forced, trips := 0, 0
	var cpu, rss float64
	hookRuns := 0
	for _, c := range cells {
		trips += c.Tripped
		if c.Arm == ArmHook {
			forced += c.Forced
			cpu += c.DaemonCPU * float64(c.Runs)
			rss = max(rss, c.DaemonRSSMB)
			hookRuns += c.Runs
		}
	}
	if hookRuns > 0 {
		fmt.Fprintf(&b, "- The governor itself used %.1f%% of one CPU core on average and at most %.0f MB of memory.\n", cpu/float64(hookRuns), rss)
	}
	late := map[string]int{}
	for _, r := range rows {
		if strings.HasPrefix(r.Note, "did not finish") {
			late[r.Arm]++
		}
	}
	for _, arm := range []string{ArmNone, ArmHook} {
		switch n := late[arm]; {
		case n == 1:
			fmt.Fprintf(&b, "- 1 run (%s) did not end by itself and was stopped at the time limit; its row in the CSV says so.\n", armName(arm))
		case n > 1:
			fmt.Fprintf(&b, "- %d runs (%s) did not end by themselves and were stopped at the time limit; their rows in the CSV say so.\n", n, armName(arm))
		}
	}
	switch {
	case forced == 1:
		b.WriteString("- 1 job waited the maximum time and was let through without a free slot.\n")
	case forced > 1:
		fmt.Fprintf(&b, "- %d jobs waited the maximum time and were let through without a free slot.\n", forced)
	}
	switch {
	case trips == 1:
		b.WriteString("- The safety watchdog ended 1 run because the machine itself ran low on memory.\n")
	case trips > 1:
		fmt.Fprintf(&b, "- The safety watchdog ended %d runs because the machine itself ran low on memory.\n", trips)
	}
	b.WriteString("\nThis is a simulation inside a memory cage, not a measurement of real agents: real jobs differ in size and length, and a real machine swaps before it fails.\n")
	return b.String()
}

// Lead holds the counts the headline rests on. They are worked out from the
// rows in one place, so that the README's first line and its banner cannot
// say different things.
//
// The comparison is against the most agents that can finish every job
// without the governor, and the rows only bound that number: it is at least
// the largest clean size and less than the smallest size that lost a job.
// Sizes in between that were not run are counted as if they had passed, which
// can only make the governor look smaller; Exact is false then.
type Lead struct {
	With    int  // the most agents that finished every job in every run with the governor
	Without int  // the most that can finish every job without it; 0 when even the smallest size lost a job
	Exact   bool // Without was run and lost no job
	Clean   int  // the largest size that was run without the governor and lost no job
	CrashAt int  // the smallest size at which a job was lost without the governor
	Lost    int  // jobs lost without the governor at With agents; 0 when that size was not run without it
	Jobs    int  // of how many
	Done    int  // jobs that finished without the governor at With agents
	More    int  // how much more work finished with the governor there, in percent (More); 0 when the rows do not give it
	CageMB  int
}

// LeadOf gives the headline's counts. It reports false when the rows do not
// show the governed arm ahead: every job must have finished with the governor
// at a size where jobs are known to crash without it. No rows, no claim.
func LeadOf(rows []Row) (Lead, bool) {
	if len(rows) == 0 {
		return Lead{}, false
	}
	cells := Cells(rows)
	l := Lead{With: LargestClean(cells, ArmHook), Clean: LargestClean(cells, ArmNone), CageMB: rows[0].CageMB}
	for _, c := range cells { // rising N
		if c.Arm == ArmNone && c.CleanRuns != c.Runs {
			l.CrashAt = c.N
			break
		}
	}
	if l.CrashAt == 0 || l.With < l.CrashAt {
		return Lead{}, false
	}
	if l.Clean > 0 {
		l.Without = l.CrashAt - 1
		l.Exact = l.Without == l.Clean
	}
	for _, c := range cells {
		if c.Arm == ArmNone && c.N == l.With && c.Failed > 0 {
			l.Lost, l.Jobs, l.Done = c.Failed, c.Jobs, c.Completed
		}
	}
	// The percentage compares jobs finished, so both arms must have been
	// given the same number of jobs at that size.
	for _, c := range cells {
		if c.Arm == ArmHook && c.N == l.With && l.Lost > 0 && c.Jobs == l.Jobs {
			l.More = More(c.Completed, l.Done)
		}
	}
	return l, true
}

// Percent is a part of a whole as a whole percentage. It never says 100
// unless it is all of it, and never 0 unless it is none of it.
func Percent(part, whole int) int {
	if whole <= 0 {
		return 0
	}
	p := (200*part + whole) / (2 * whole)
	if p == 100 && part < whole {
		p = 99
	}
	if p == 0 && part > 0 {
		p = 1
	}
	return p
}

// Headline is the benchmark in one line, for the top of the README. When the
// rows give it, its bold part is how much more work finished with the
// governor at the largest size it keeps clean (the owner asked for the
// percentage, twice), and the two counts it is worked out from follow at
// once. Otherwise the bold part gives the counts alone. It is empty when the
// rows do not show the governed arm ahead (LeadOf).
func Headline(rows []Row) string {
	l, ok := LeadOf(rows)
	if !ok {
		return ""
	}
	cells := Cells(rows)
	none, hook := l.Clean, l.With
	var b strings.Builder
	if l.More > 0 {
		fmt.Fprintf(&b, "**%d%% more work finished on the same memory.** With %d pretend agents in a %s box, %d of %d heavy jobs finished with the governor and %d of %d without it; the other %d crashed (%d%%).",
			l.More, hook, gb(l.CageMB), l.Jobs, l.Jobs, l.Done, l.Jobs, l.Lost, Percent(l.Lost, l.Jobs))
		switch {
		case l.Without == 0:
			fmt.Fprintf(&b, " Without the governor jobs already crash at %d agents.", l.CrashAt)
		case l.Exact:
			fmt.Fprintf(&b, " Without the governor %d %s the most that finish every job; with it, %d do.",
				l.Without, map[bool]string{true: "agent is", false: "agents are"}[l.Without == 1], hook)
		default:
			fmt.Fprintf(&b, " Without the governor every job finishes at %d %s and jobs crash at %d; the sizes in between were not run, so they are counted as if they had passed. With it every job finishes at %d.",
				none, map[bool]string{true: "agent", false: "agents"}[none == 1], l.CrashAt, hook)
		}
	} else if l.Without == 0 {
		fmt.Fprintf(&b, "**%d agents with no crashed job, where jobs already crash at %d without it.**", hook, l.CrashAt)
	} else {
		against := strconv.Itoa(l.Without)
		if !l.Exact {
			against = "at most " + against
		}
		fmt.Fprintf(&b, "**%d agents instead of %s on the same memory", hook, against)
		if l.Lost > 0 {
			fmt.Fprintf(&b, ". 0 crashed jobs instead of %d.**", l.Lost)
		} else {
			b.WriteString(", with no crashed job.**")
		}
		if l.Exact {
			fmt.Fprintf(&b, " In a %s box, %d pretend agents %s the most that finish every job without the governor. With it, %d do.",
				gb(l.CageMB), none, map[bool]string{true: "is", false: "are"}[none == 1], hook)
		} else {
			fmt.Fprintf(&b, " In a %s box, every job finishes at %d pretend %s without the governor and jobs crash at %d; the sizes in between were not run, so they are counted as if they had passed. With the governor every job finishes at %d.",
				gb(l.CageMB), none, map[bool]string{true: "agent", false: "agents"}[none == 1], l.CrashAt, hook)
		}
	}
	// What the same swarm loses without it (the percentage line has said it).
	if l.Lost > 0 && l.More == 0 {
		fmt.Fprintf(&b, " Without it, at %d agents, %d of %d jobs crashed (%d%%).", hook, l.Lost, l.Jobs, Percent(l.Lost, l.Jobs))
	}
	// And the price, where both can be compared.
	if both := min(none, hook); both > 0 {
		var tn, th float64
		for _, c := range cells {
			if c.N == both && c.Arm == ArmNone {
				tn = c.MedianWallS
			}
			if c.N == both && c.Arm == ArmHook {
				th = c.MedianWallS
			}
		}
		if tn > 0 && th > 0 {
			fmt.Fprintf(&b, " At %d agents, where nothing crashes either way, the governed run took %.0f s against %.0f s.", both, th, tn)
		}
	}
	b.WriteString(" Simulated agents in a memory cage, on one machine: [every number](#benchmark).\n")
	return b.String()
}

// RehearsalSummary is Summary for the rows of a rehearsal, under the words
// that keep anyone from reading it as the benchmark. Like Summary, it says
// only what the rows say. No rows: no text.
func RehearsalSummary(rows []Row) string {
	if len(rows) == 0 {
		return ""
	}
	first, full := rows[0], Default()
	var b strings.Builder
	fmt.Fprintf(&b, "**A rehearsal, not the benchmark.** The same harness and the same plan, in a cage of %s instead of %s (1/%d of the size) and with jobs of %s s instead of %s s, because that is what the test machine could spare at the time. ",
		gb(first.CageMB), gb(full.CageMB), int(float64(full.CageMB)/float64(first.CageMB)+0.5),
		strconv.FormatFloat(first.JobWorkS, 'f', -1, 64), strconv.FormatFloat(full.JobWork.Seconds(), 'f', -1, 64))
	b.WriteString("At this size, what a process costs before it holds anything is a large part of the cage (the sizes below are what each process was told to hold on top of that), and jobs this short make every fixed delay around a job look large. Read it for what happens, not for how much.\n\n")
	b.WriteString(Summary(rows))
	return b.String()
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// gb writes a size the way a person would: "5.0 GB", and "320 MB" under 1 GB.
func gb(mb int) string {
	if mb < 1024 {
		return strconv.Itoa(mb) + " MB"
	}
	if mb*10%1024 != 0 {
		return strconv.FormatFloat(float64(mb)/1024, 'f', 2, 64) + " GB" // 3,328 MB is 3.25 GB, not "3.2"
	}
	return strconv.FormatFloat(float64(mb)/1024, 'f', 1, 64) + " GB"
}
