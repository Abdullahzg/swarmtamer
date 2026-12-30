package demo

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

// Options are the demo command's choices.
type Options struct {
	Agents  int
	Compare bool // run the round without the governor first
	JSON    bool // print the result as JSON and nothing else
	Stdout  io.Writer
	Stderr  io.Writer
}

// Result is what --json prints.
type Result struct {
	BoxMB     int    `json:"box_mb"`
	Agents    int    `json:"agents"`
	JobMB     int    `json:"job_mb"`
	Without   *Round `json:"without_governor,omitempty"`
	With      Round  `json:"with_governor"`
	Leftovers int    `json:"leftovers"`
	OK        bool   `json:"ok"`
}

// roundLimit ends a round that does not finish. A healthy one takes well
// under a minute.
const roundLimit = 3 * time.Minute

// warmLimit is how long the governed round waits for its governor to answer
// before it starts the first agent. It answers in well under a second on a
// machine that has nothing else to do.
const warmLimit = 20 * time.Second

// Exit codes of the command.
const (
	exitOK      = 0
	exitFailed  = 1
	exitUsage   = 2
	exitRefused = 4
	exitStopped = 130
)

type runner struct {
	o     Options
	plan  Plan
	self  string
	dir   string
	run   string
	hb    string
	live  bool
	stop  chan os.Signal
	round int
}

// headroom reads the machine's memory. Tests replace it.
var headroom = rig.ReadHeadroom

// Run is the demo command. Everything it starts lives inside a box with a
// hard memory limit, carries a label, dies when this process stops touching
// its heartbeat file, and is checked to be gone at the end.
func Run(o Options) int {
	if o.Agents < 2 || o.Agents > 8 {
		fmt.Fprintln(o.Stderr, "demo: --agents must be between 2 and 8")
		return exitUsage
	}
	h, err := headroom()
	if err != nil {
		fmt.Fprintln(o.Stderr, "demo: cannot read this machine's memory:", err)
		return exitFailed
	}
	box, _ := rig.SmallCageMB(h, FullBoxMB)
	if box < MinBoxMB {
		fmt.Fprintln(o.Stderr, Refusal(box, h.AvailMB))
		return exitRefused
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(o.Stderr, "demo:", err)
		return exitFailed
	}
	dir, err := os.MkdirTemp("", brand.Name+"-demo-")
	if err != nil {
		fmt.Fprintln(o.Stderr, "demo:", err)
		return exitFailed
	}
	r := &runner{o: o, plan: NewPlan(box, o.Agents), self: self, dir: dir, run: rig.NewRunID("demo"),
		hb: filepath.Join(dir, "heartbeat"), stop: make(chan os.Signal, 1)}
	if f, ok := o.Stdout.(*os.File); ok && !o.JSON {
		r.live = ui.EnableANSI(f)
	}
	stopBeat := rig.Heartbeat(r.hb)
	signal.Notify(r.stop, os.Interrupt)
	defer func() {
		signal.Stop(r.stop)
		stopBeat()
		for i := 0; i < 20 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(100 * time.Millisecond) // Windows: a file may still be open for a moment
		}
	}()

	r.say(Intro(r.plan, o.Compare))
	if r.plan.Agents < o.Agents {
		r.say(fmt.Sprintf("(%d agents instead of %d: this machine can spare only a small box right now.)\n", r.plan.Agents, o.Agents))
	}
	res := Result{BoxMB: r.plan.BoxMB, Agents: r.plan.Agents, JobMB: r.plan.JobMB}
	rounds := []bool{true}
	if o.Compare {
		rounds = []bool{false, true}
	}
	for i, governed := range rounds {
		r.round = i + 1
		title := "with the governor"
		if !governed {
			title = "no governor"
		}
		r.say(fmt.Sprintf("\nRound %d of %d: %s\n", i+1, len(rounds), title))
		rd, err := r.runRound(governed)
		res.Leftovers += r.settle(governed)
		if err != nil {
			if err == errStopped {
				r.say("\nStopped. Nothing is left running.\n")
				return exitStopped
			}
			fmt.Fprintln(o.Stderr, "demo:", err)
			return exitFailed
		}
		if governed {
			res.With = rd
		} else {
			res.Without = &rd
		}
	}
	res.OK = res.With.Crashed == 0 && res.With.Finished == r.plan.Jobs() && res.Leftovers == 0
	if o.JSON {
		enc := json.NewEncoder(o.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(res)
	} else {
		r.say("\n" + Report(r.plan, res.Without, res.With, res.Leftovers))
	}
	if !res.OK {
		return exitFailed
	}
	return exitOK
}

func (r *runner) say(s string) {
	if !r.o.JSON {
		io.WriteString(r.o.Stdout, s)
	}
}

func (r *runner) cage() string { return "swt-" + r.run + "-" + strconv.Itoa(r.round) }
func (r *runner) home() string { return filepath.Join(r.dir, "home"+strconv.Itoa(r.round)) }

var errStopped = fmt.Errorf("stopped")

// env is the environment of everything a round starts: its own state
// folder (so a real governor on this machine is left alone), the run label
// and the heartbeat. The kill switch is taken out: the point of the governed
// round is that the governor is on.
func (r *runner) env() []string {
	drop := map[string]bool{}
	for _, k := range []string{"HOME", "SIM_RUN", "HEARTBEAT", "DISABLE", "BUDGET_MB", "SCOPE_ROOT", "FAKE_VERSION"} {
		drop[strings.ToUpper(brand.Env(k))] = true
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[strings.ToUpper(k)] {
			out = append(out, kv)
		}
	}
	return append(out, brand.Env("HOME")+"="+r.home(), brand.Env("SIM_RUN")+"="+r.run, brand.Env("HEARTBEAT")+"="+r.hb)
}

func (r *runner) runRound(governed bool) (Round, error) {
	p := r.plan
	if err := os.MkdirAll(r.home(), 0o700); err != nil {
		return Round{}, err
	}
	gate := "none"
	if governed {
		gate = "hook"
		// As on a 16 GB machine: up to three heavy jobs at once, if memory
		// allows. The governor is told how large the pretend jobs are, the
		// way it knows real build tools.
		cfg := fmt.Sprintf("slots = 3\n\n[[classes]]\nname = \"build\"\nestimate_mb = %d\n", p.JobMB)
		if err := os.WriteFile(filepath.Join(r.home(), "config.toml"), []byte(cfg), 0o600); err != nil {
			return Round{}, err
		}
	}
	results := filepath.Join(r.dir, fmt.Sprintf("results%d.jsonl", r.round))
	info := filepath.Join(r.dir, fmt.Sprintf("box%d.json", r.round))
	logPath := filepath.Join(r.dir, fmt.Sprintf("round%d.log", r.round))
	logFile, err := os.Create(logPath)
	if err != nil {
		return Round{}, err
	}
	defer logFile.Close()

	args := []string{"__cage", "--name", r.cage(), "--mb", strconv.Itoa(p.BoxMB), "--procs", "96", "--info", info, "--run", r.run, "--",
		r.self, "__sim", "swarm", "--n", strconv.Itoa(p.Agents), "--stagger", "250ms",
		"--idle-mb", strconv.Itoa(p.IdleMB), "--jobs", strconv.Itoa(p.JobsEach), "--job-mb", strconv.Itoa(p.JobMB),
		"--job-work", p.JobWork.String(), "--job-cpu", "0", "--think-min", p.ThinkMin.String(), "--think-max", p.ThinkMax.String(),
		"--gate", gate, "--class", "build", "--seed", strconv.FormatUint(p.Seed, 10), "--run", r.run, "--heartbeat", r.hb,
		"--max-life", roundLimit.String(), "--results", results, "--rate", "400"}
	if governed {
		// The governor is started inside the box and has answered before the
		// first agent starts. Left to the agents' first hooks it can come up
		// too late on a busy machine, and then the first jobs run unguarded
		// in a round that is called "with the governor" (decision D-070).
		args = append(args, "--warm", warmLimit.String())
	}
	c := exec.Command(r.self, args...)
	c.Env = r.env()
	c.Stdout, c.Stderr = logFile, logFile
	t0 := time.Now()
	if err := c.Start(); err != nil {
		return Round{}, err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()

	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	lastPrint := time.Time{}
	show := func(final bool) {
		pr := r.progress(results, governed, time.Since(t0))
		switch {
		case r.live:
			fmt.Fprint(r.o.Stdout, "\r"+pr.Line()+"\x1b[K")
			if final {
				fmt.Fprintln(r.o.Stdout)
			}
		case final || time.Since(lastPrint) >= 5*time.Second:
			lastPrint = time.Now()
			r.say(pr.Line() + "\n")
		}
	}
	for {
		select {
		case <-done:
			wall := time.Since(t0)
			show(true)
			var ci rig.CageInfo
			if rig.ReadJSON(info, &ci) != nil || ci.PID == 0 {
				return Round{}, fmt.Errorf("the box did not start. %s", tail(logPath))
			}
			rs := readResults(results)
			if len(rs) == 0 {
				if b, err := os.ReadFile(logPath); err == nil && strings.Contains(string(b), "the governor did not answer") {
					return Round{}, fmt.Errorf("the governor did not start inside the box within %s, so the round with it was not run. "+
						"A very busy machine can do this. Try again in a minute. Nothing is left running.", warmLimit)
				}
				return Round{}, fmt.Errorf("the pretend agents reported nothing. %s", tail(logPath))
			}
			return Summarize(rs, p.Jobs(), wall, ci.PeakMB, governed), nil
		case <-r.stop:
			c.Process.Kill()
			<-done
			if r.live {
				fmt.Fprintln(r.o.Stdout)
			}
			return Round{}, errStopped
		case <-tick.C:
			if time.Since(t0) > roundLimit {
				c.Process.Kill()
				<-done
				return Round{}, fmt.Errorf("the round did not finish in %s and was ended. %s", roundLimit, tail(logPath))
			}
			show(false)
		}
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

func (r *runner) progress(results string, governed bool, elapsed time.Duration) Progress {
	pr := Progress{Elapsed: elapsed, Jobs: r.plan.Jobs()}
	for _, j := range readResults(results) {
		if j.OK {
			pr.Finished++
		} else {
			pr.Crashed++
		}
	}
	if governed {
		var s state.Snapshot
		if b, err := os.ReadFile(filepath.Join(r.home(), "state.json")); err == nil && json.Unmarshal(b, &s) == nil && s.Level != "" {
			pr.Known, pr.Running, pr.Queued, pr.Level = true, s.Running, s.Queued, s.Level
		}
	}
	return pr
}

// tail returns the last lines of a round's log, for an error message.
func tail(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return "It printed nothing."
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	return "Its last words:\n  " + strings.Join(lines, "\n  ")
}

// settle ends whatever a round left behind and reports how many processes
// had to be ended by force. The governor of the governed round is asked to
// stop first; then the box is closed, which ends everything inside it; then
// anything still carrying this run's label is ended one by one.
func (r *runner) settle(governed bool) int {
	if governed {
		paths := config.Paths{State: r.home(), Config: filepath.Join(r.home(), "config.toml")}
		if c, err := ipc.Dial(paths); err == nil {
			c.Post("/v1/shutdown", ipc.ShutdownReq{Reason: "the demo is over"}, nil, 2*time.Second)
		}
	}
	s := sample.New()
	left := func() []sample.Proc {
		snap, err := s.Sample()
		if err != nil {
			return nil
		}
		return rig.Marked(snap, r.run)
	}
	// Give the governor a moment to leave by itself: that is the clean way.
	for i := 0; i < 15 && len(left()) > 0; i++ {
		time.Sleep(200 * time.Millisecond)
	}
	rig.CloseCage(r.cage())
	forced := 0
	for i := 0; i < 25; i++ {
		l := left()
		if len(l) == 0 {
			break
		}
		if i == 5 {
			forced = len(l)
		}
		if i >= 5 {
			for j := range l {
				rig.KillProc(l[j].ID())
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return forced
}
