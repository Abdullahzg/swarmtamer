package bench

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// FromResults fills the part of a row that comes from the agents' own
// result lines. A job with no line (its agent died first) counts as failed.
func FromResults(row *Row, rs []sim.JobResult) {
	type edge struct {
		at    int64
		delta int
	}
	var es []edge
	var waitSum int64
	row.Completed, row.AllocFailed, row.LongestWait, row.MaxAtOnce = 0, 0, 0, 0
	for _, j := range rs {
		if j.OK {
			row.Completed++
		}
		if j.AllocFail {
			row.AllocFailed++
		}
		waitSum += j.WaitMs
		row.LongestWait = max(row.LongestWait, float64(j.WaitMs)/1000)
		if j.HogStartMs > 0 && j.HogEndMs >= j.HogStartMs {
			es = append(es, edge{j.HogStartMs, 1}, edge{j.HogEndMs, -1})
		}
	}
	if len(rs) > 0 {
		row.MeanWait = float64(waitSum) / 1000 / float64(len(rs))
	}
	row.Failed = max(row.Jobs, len(rs)) - row.Completed
	sort.Slice(es, func(i, k int) bool {
		if es[i].at != es[k].at {
			return es[i].at < es[k].at
		}
		return es[i].delta < es[k].delta
	})
	cur := 0
	for _, e := range es {
		cur += e.delta
		row.MaxAtOnce = max(row.MaxAtOnce, cur)
	}
}

func readResults(path string) []sim.JobResult {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []sim.JobResult
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var j sim.JobResult
		if json.Unmarshal(sc.Bytes(), &j) == nil && j.Agent != "" {
			out = append(out, j)
		}
	}
	return out
}

// forcedAdmissions counts the jobs the governor let through because they had
// waited the maximum time, from its event log.
func forcedAdmissions(home string) int {
	n := 0
	for _, name := range []string{"events.jsonl.1", "events.jsonl"} {
		f, err := os.Open(filepath.Join(home, name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			var e ipc.Event
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.Kind == "admit" && strings.Contains(e.Note, "maximum time") {
				n++
			}
		}
		f.Close()
	}
	return n
}

// unsafeError marks a result after which nothing more may run (safety rule
// S4: stop at the first watchdog trip or failed step).
type unsafeError struct{ why string }

func (e unsafeError) Error() string { return e.why }

// noRoomError says a rehearsal run did not start because the machine could
// not spare its cage at that moment. Nothing ran; waiting and trying again
// is allowed.
type noRoomError struct{ why string }

func (e noRoomError) Error() string { return e.why }

// rehearsalRoom is the rehearsal's preflight: the small-cage rule must allow
// the whole planned cage. A smaller cage is refused, because rows from cages
// of different sizes cannot be compared.
func rehearsalRoom(h rig.Headroom, wantMB int) error {
	mb, why := rig.SmallCageMB(h, wantMB)
	switch {
	case mb >= wantMB:
		return nil
	case why != "":
		return noRoomError{why}
	}
	return noRoomError{fmt.Sprintf("%s has %d MB available: safe room for a %d MB cage, and the rehearsal needs %d MB.", h.Note, h.AvailMB, mb, wantMB)}
}

// RunOne does one run inside a guarded session and returns its row: a stress
// session for the benchmark and the ladder, a small-cage session for a
// rehearsal. The error is an unsafeError when the whole plan must stop, and
// a noRoomError when a rehearsal run could not start for lack of room.
func RunOne(c Config, sp Spec, rawDir string, log io.Writer) (Row, error) {
	row := Row{When: time.Now().Format("2006-01-02T15:04:05"), OS: runtime.GOOS, Arm: sp.Arm, N: sp.N, Repeat: sp.Repeat, Seed: sp.Seed,
		JobsEach: c.JobsEach, JobWorkS: c.JobWork.Seconds(), Jobs: sp.N * c.JobsEach}
	opts := rig.SessionOptions{Prefix: "bench", WantMB: c.CageMB, Stress: true, MaxLife: rig.MaxRunLife, Log: log}
	if c.Small {
		h, err := rig.ReadHeadroom()
		if err != nil {
			return row, unsafeError{"not started: " + err.Error()}
		}
		if err := rehearsalRoom(h, c.CageMB); err != nil {
			return row, err
		}
		opts.Prefix, opts.Stress = "mini", false
	}
	s, err := rig.NewSession(opts)
	if err != nil {
		if strings.Contains(err.Error(), "preflight refused") {
			// Not enough room right now. Nothing was started; the caller
			// waits and tries again, and never lowers the bar.
			return row, noRoomError{err.Error()}
		}
		return row, unsafeError{"not started: " + err.Error()}
	}
	if s.CageMB != c.CageMB {
		// The machine has less room than when the plan's cage was chosen.
		// Every run of a plan uses the same cage, so this one waits.
		got := s.CageMB
		s.Close()
		return row, noRoomError{fmt.Sprintf("safe room for a %d MB cage only; this plan's cage is %d MB.", got, c.CageMB)}
	}
	// The cage is exactly the planned one, so the planned sizes are used as
	// they are.
	row.CageMB, row.IdleMB, row.JobMB = s.CageMB, c.IdleMB, c.JobMB
	results := filepath.Join(s.Dir, "results.jsonl")
	args := []string{s.SimExe, "swarm", "--n", strconv.Itoa(sp.N), "--stagger", "300ms",
		"--idle-mb", strconv.Itoa(row.IdleMB), "--jobs", strconv.Itoa(c.JobsEach), "--job-mb", strconv.Itoa(row.JobMB),
		"--job-work", c.JobWork.String(), "--job-cpu", "0", "--think-min", c.ThinkMin.String(), "--think-max", c.ThinkMax.String(),
		"--gate", gateOf(sp.Arm), "--class", "build", "--seed", strconv.FormatUint(sp.Seed, 10), "--run", s.Run, "--heartbeat", s.Heartbeat,
		"--results", results, "--governor", s.GovExe, "--rate", strconv.Itoa(c.RateMB), "--max-life", rig.MaxRunLife.String()}
	if isRival(sp.Arm) {
		if args, err = rivalArgs(s, sp.Arm, row, args); err != nil {
			s.Close()
			return row, unsafeError{err.Error()}
		}
	}
	t0 := time.Now()
	if err := s.StartCage(max(64, 5*sp.N+24), args...); err != nil {
		s.Close()
		return row, unsafeError{"the cage did not start: " + err.Error()}
	}

	// The governor's own cost, read from the state file it publishes once a
	// second.
	stop := make(chan struct{})
	sampled := make(chan [2]float64, 1)
	go func() {
		var cpuSum, rssMax float64
		n := 0
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				if n > 0 {
					cpuSum /= float64(n)
				}
				sampled <- [2]float64{cpuSum, rssMax}
				return
			case <-tick.C:
				var snap state.Snapshot
				if b, err := os.ReadFile(filepath.Join(s.Home, "state.json")); err == nil && json.Unmarshal(b, &snap) == nil && snap.Daemon != nil {
					cpuSum += snap.Daemon.CPUPct
					rssMax = max(rssMax, float64(snap.Daemon.RSS)/(1<<20))
					n++
				}
			}
		}
	}()

	_, waitErr := s.WaitCage(c.Timeout)
	row.WallS = time.Since(t0).Seconds()
	close(stop)
	d := <-sampled
	row.DaemonCPU, row.DaemonRSSMB = d[0], d[1]

	var ci rig.CageInfo
	if rig.ReadJSON(filepath.Join(s.Dir, "cage.json"), &ci) == nil {
		row.PeakCageMB, row.OOMKills = ci.PeakMB, ci.OOMKill
	}
	rs := readResults(results)
	FromResults(&row, rs)
	if sp.Arm == ArmHook {
		row.Forced = forcedAdmissions(s.Home)
	}
	if rawDir != "" {
		// The agents' own lines, kept next to the CSV.
		if b, err := os.ReadFile(results); err == nil {
			os.MkdirAll(rawDir, 0o755)
			os.WriteFile(filepath.Join(rawDir, fmt.Sprintf("%s-n%02d-r%d.jsonl", sp.Arm, sp.N, sp.Repeat)), b, 0o644)
		}
	}
	st, closeErr := s.Close()
	row.Tripped, row.LowestAvail = st.Tripped, st.LowestAvailMB
	switch {
	case st.Tripped:
		row.Note = "watchdog trip: " + st.Reason
		return row, unsafeError{row.Note}
	case closeErr != nil:
		row.Note = closeErr.Error()
		return row, unsafeError{row.Note}
	case waitErr != nil:
		row.Note = "did not finish in " + c.Timeout.String()
		if c.Ladder {
			return row, unsafeError{row.Note}
		}
	}
	return row, nil
}

func ints(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", f)
		}
		out = append(out, n)
	}
	return out, nil
}

// Estimate is a rough upper figure for how long a plan takes, for the
// person deciding whether to start it.
func (c Config) Estimate() time.Duration {
	var total time.Duration
	perJob := c.JobWork + time.Duration(c.JobMB/c.RateMB+1)*time.Second
	for _, sp := range c.Plan() {
		run := 4*(perJob+c.ThinkMax) + 10*time.Second // ungoverned: the agents work side by side
		if sp.Arm == ArmHook {
			run = time.Duration(sp.N*c.JobsEach)*perJob + 10*time.Second // one after another at worst
		}
		total += min(run, c.Timeout) + c.CoolDown
	}
	return total
}

// Main is the harness's `bench` command.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "summary" {
		return summaryMain(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ladder := fs.Bool("ladder", false, "run the stress ladder (governed, 1 to 16 agents, stop at the first unsafe step) instead of the benchmark")
	rehearsal := fs.Bool("rehearsal", false, "rehearse in a small cage under the integration tests' rule: not the benchmark, and written to its own files")
	out := fs.String("out", "bench", "folder for the CSV, the raw result lines and the summary")
	ns := fs.String("n", "", "numbers of agents, rising, comma separated (default: the full ladder)")
	arms := fs.String("arms", "", "arms to run: none,hook (default: both)")
	repeats := fs.Int("repeats", 0, "runs per number of agents and arm (default 3)")
	first := fs.Int("first-repeat", 1, "number (and seed) of the first repeat, so repeats can be made on several machines")
	jobWork := fs.Duration("job-work", 0, "running time of one heavy job (default 6s)")
	fixed := fs.Int("cage", 0, "cage in MB for every run (default: 5120, or what the machine can spare now, rounded down to 256 MB)")
	dry := fs.Bool("dry-run", false, "print the plan and whether the machine has room; start nothing")
	if fs.Parse(args) != nil {
		return rig.ExitUsage
	}
	c := Default()
	file := "results.csv"
	switch {
	case *rehearsal && *ladder:
		c, file = LadderRehearsal(), "rehearsal-ladder.csv"
	case *rehearsal:
		c, file = Rehearsal(), "rehearsal.csv"
	case *ladder:
		c, file = LadderDefault(), "ladder.csv"
	}
	if *ns != "" {
		v, err := ints(*ns)
		if err != nil {
			fmt.Fprintln(stderr, "bench:", err)
			return rig.ExitUsage
		}
		c.Ns = v
	}
	if *arms != "" {
		c.Arms = strings.Split(*arms, ",")
	}
	if *repeats > 0 {
		c.Repeats = *repeats
	}
	if *jobWork > 0 {
		c.ThinkMin = time.Duration(float64(c.ThinkMin) * float64(*jobWork) / float64(c.JobWork))
		c.ThinkMax = time.Duration(float64(c.ThinkMax) * float64(*jobWork) / float64(c.JobWork))
		c.JobWork = *jobWork
	}
	if err := c.Check(); err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitUsage
	}
	plan := c.Plan()
	for i := range plan {
		plan[i].Repeat += *first - 1
		plan[i].Seed += uint64(*first - 1)
	}
	what := ""
	if c.Small {
		what = "REHEARSAL in a small cage, not the benchmark. "
	}
	fmt.Fprintf(stdout, "%s%d runs: agents %v, arms %v, %d repeats; jobs of %d MB for %s; cage %d MB wanted; seed %d. About %s at most.\n",
		what, len(plan), c.Ns, c.Arms, c.Repeats, c.JobMB, c.JobWork, c.CageMB, c.Seed, c.Estimate().Round(time.Minute))
	h, err := rig.ReadHeadroom()
	if err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitFail
	}
	// The watchdog's trip test must have passed in this boot session for the
	// stress runs (safety rule S3). A rehearsal asks for it too: it costs
	// nothing and the rehearsal fills its cage on purpose.
	if !rig.TripTestPassed() {
		fmt.Fprintln(stdout, "NOT started: the watchdog trip test has not passed in this boot session (safety rule S3). Run: go run ./tools/dev triptest")
		return rig.ExitUnsafe
	}
	if c.Small {
		if err := rehearsalRoom(h, c.CageMB); err != nil {
			// Not a refusal of the whole thing: each run waits for room.
			fmt.Fprintf(stdout, "Room: %s Each run waits up to %s for room.\n", err, c.Wait)
		} else {
			fmt.Fprintf(stdout, "Room: %d MB available, cage of %d MB allowed.\n", h.AvailMB, c.CageMB)
		}
	} else {
		cage, why := rig.StressCageMB(h, c.CageMB)
		if cage == 0 {
			fmt.Fprintln(stdout, "NOT started:", why)
			return rig.ExitUnsafe
		}
		// One cage for every run of the plan, chosen now.
		want := c.CageMB
		if cage < want {
			want = cage / CageStepMB * CageStepMB
		}
		if *fixed > 0 {
			if *fixed > cage {
				fmt.Fprintf(stdout, "NOT started: a cage of %d MB was asked for and the machine can spare %d MB now (safety rule S1).\n", *fixed, cage)
				return rig.ExitUnsafe
			}
			want = *fixed
		}
		if want < c.CageMB {
			full := c.CageMB
			c = c.ScaledTo(want)
			if err := c.Check(); err != nil {
				fmt.Fprintln(stderr, "bench:", err)
				return rig.ExitUsage
			}
			fmt.Fprintf(stdout, "Room: %d MB available. Cage for every run: %d MB instead of %d MB (safety rule S1); an agent holds %d MB and a job %d MB, scaled by the same factor (%.2f).\n",
				h.AvailMB, c.CageMB, full, c.IdleMB, c.JobMB, float64(c.CageMB)/float64(full))
		} else {
			fmt.Fprintf(stdout, "Room: %d MB available, cage of %d MB for every run.\n", h.AvailMB, c.CageMB)
		}
	}
	if *dry {
		for i, sp := range plan {
			fmt.Fprintf(stdout, "  %2d. %-4s %2d agents, repeat %d, seed %d\n", i+1, sp.Arm, sp.N, sp.Repeat, sp.Seed)
		}
		return rig.ExitOK
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitFail
	}
	csvPath := filepath.Join(*out, file)
	rawDir := filepath.Join(*out, "raw")
	// A rehearsal can be picked up where it stopped: its runs wait for room
	// and may give up. Runs already in its file are not repeated. The
	// benchmark and the ladder always start from the beginning (safety rule
	// S4: ramp, never jump).
	done := map[string]bool{}
	if c.Small {
		rawDir = filepath.Join(*out, "raw-"+strings.TrimSuffix(file, ".csv"))
		if f, err := os.Open(csvPath); err == nil {
			old, rerr := ReadCSV(f)
			f.Close()
			if rerr != nil {
				fmt.Fprintf(stderr, "bench: %s: %v\n", csvPath, rerr)
				return rig.ExitFail
			}
			for _, r := range old {
				if !c.Fits(r) || r.OS != runtime.GOOS {
					fmt.Fprintf(stderr, "bench: %s holds runs of another size or system; move it away first\n", csvPath)
					return rig.ExitFail
				}
				if r.Tripped {
					fmt.Fprintf(stderr, "bench: %s holds a run the watchdog ended; look at it and move the file away before starting again\n", csvPath)
					return rig.ExitUnsafe
				}
				done[r.Key()] = true
			}
		}
	}
	logFile, err := os.OpenFile(filepath.Join(*out, strings.TrimSuffix(file, ".csv")+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitFail
	}
	defer logFile.Close()
	for i, sp := range plan {
		if done[sp.Key()] {
			fmt.Fprintf(stdout, "[%d/%d] %-4s %2d agents r%d: already in %s\n", i+1, len(plan), sp.Arm, sp.N, sp.Repeat, file)
			continue
		}
		row, err := RunOne(c, sp, rawDir, logFile)
		for waited := time.Duration(0); err != nil && waited < c.Wait; waited += 20 * time.Second {
			if _, noRoom := err.(noRoomError); !noRoom {
				break
			}
			if waited == 0 {
				fmt.Fprintf(stdout, "[%d/%d] waiting for room: %v\n", i+1, len(plan), err)
			}
			time.Sleep(20 * time.Second)
			row, err = RunOne(c, sp, rawDir, logFile)
		}
		if _, noRoom := err.(noRoomError); noRoom {
			next := "start the same command again to go on"
			if !c.Small {
				next = "they are in " + file
			}
			fmt.Fprintf(stdout, "STOPPED before run %d of %d: no room for %s (%v). Nothing is wrong with the runs so far; %s.\n", i+1, len(plan), c.Wait, err, next)
			return rig.ExitUnsafe
		}
		if row.CageMB > 0 { // it ran, however it ended
			if werr := AppendCSV(csvPath, row); werr != nil {
				fmt.Fprintln(stderr, "bench:", werr)
				return rig.ExitFail
			}
		}
		fmt.Fprintf(stdout, "[%d/%d] %-4s %2d agents r%d: %d of %d jobs finished, %d crashed, %.0f s, longest wait %.0f s, peak %d MB, host low %d MB %s\n",
			i+1, len(plan), sp.Arm, sp.N, sp.Repeat, row.Completed, row.Jobs, row.Failed, row.WallS, row.LongestWait, row.PeakCageMB, row.LowestAvail, row.Note)
		if err != nil {
			fmt.Fprintf(stdout, "STOPPED after run %d of %d: %v\n", i+1, len(plan), err)
			if _, unsafe := err.(unsafeError); unsafe {
				return rig.ExitUnsafe
			}
			return rig.ExitFail
		}
		if i < len(plan)-1 {
			time.Sleep(c.CoolDown)
		}
	}
	if !*ladder {
		a := []string{"--out", *out}
		if c.Small {
			a = append(a, "--rehearsal")
		}
		if code := summaryMain(a, io.Discard, stderr); code != 0 {
			return code
		}
	}
	fmt.Fprintf(stdout, "Done: %s\n", csvPath)
	return rig.ExitOK
}

// summaryMain turns results.csv into summary.md and prints it; with
// --rehearsal, rehearsal.csv into rehearsal-summary.md.
func summaryMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bench summary", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "bench", "folder with results.csv")
	rehearsal := fs.Bool("rehearsal", false, "summarise the rehearsal instead of the benchmark")
	if fs.Parse(args) != nil {
		return rig.ExitUsage
	}
	in, to, words := "results.csv", "summary.md", Summary
	if *rehearsal {
		in, to, words = "rehearsal.csv", "rehearsal-summary.md", RehearsalSummary
	}
	f, err := os.Open(filepath.Join(*out, in))
	if err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitFail
	}
	defer f.Close()
	rows, err := ReadCSV(f)
	if err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitFail
	}
	text := words(rows)
	if err := os.WriteFile(filepath.Join(*out, to), []byte(text), 0o644); err != nil {
		fmt.Fprintln(stderr, "bench:", err)
		return rig.ExitFail
	}
	io.WriteString(stdout, text)
	return rig.ExitOK
}
