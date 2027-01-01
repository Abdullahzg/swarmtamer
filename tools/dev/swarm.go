package main

// The real swarm (examples/swarm/README.md): real Claude Code sessions, each
// with a small real coding task, all at work at the same time on this machine,
// with the governor watching them. The terminal screenshots in the README are
// taken of this run, and its records are what the README says about it.
//
// Nothing here is simulated: the sessions are real `claude -p` runs that read
// the task, write the code and run the tests, and each test run is a real `go
// test` that waits its turn like any other heavy command.
//
// It is a guarded run like the benchmark (safety rules S1 to S8): the sessions
// and everything they start live in a memory cage of the safety rig, the
// watchdog runs beside it, agents are added in steps and only while there is
// room, the run ends the moment the memory level leaves GREEN, and it never
// lasts longer than the rig's ten minutes.
//
// Every real session spends the owner's Claude usage. `--rehearse sim` runs the
// same plumbing with pretend agents, and `--rehearse nokey` with the real
// program, a made-up key and an empty settings folder: no account is used and
// nothing is spent.

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// swarmAgent is one session of the swarm.
type swarmAgent struct {
	Name    string // what the records call it
	Project string // the folder it works in, under the projects folder
	Prompt  string
	Lead    bool   // it hands its work to subagents
	Role    string // shared: one of several agents on one project; alone; lead
}

// swarmTools is what every session may use: reading and editing files in its
// folder, the commands that check Go code, and the small commands an agent
// puts around them (a pipe into head or grep, a cd into its folder). Nothing
// else runs.
var swarmTools = []string{"Read", "Edit", "Write", "Glob", "Grep",
	"Bash(go test:*)", "Bash(go test *)", "Bash(go vet:*)", "Bash(go vet *)", "Bash(go build:*)", "Bash(go build *)",
	"Bash(go version)", "Bash(go env:*)", "Bash(go env *)", "Bash(go list:*)", "Bash(go list *)",
	"Bash(gofmt:*)", "Bash(gofmt *)", "Bash(ls)", "Bash(ls:*)", "Bash(ls *)", "Bash(cat:*)", "Bash(cat *)",
	"Bash(head:*)", "Bash(head *)", "Bash(tail:*)", "Bash(tail *)", "Bash(grep:*)", "Bash(grep *)",
	"Bash(wc:*)", "Bash(wc *)", "Bash(cd:*)", "Bash(cd *)", "Bash(pwd)"}

const firstRunNote = "The first run has to compile and can take a minute or two, so give that Bash call a timeout of 300000 ms."

// shopAgent is one of the agents that share the shop project: same folder,
// same job, one package each.
func shopAgent(pkg string) swarmAgent {
	p := "You are one of six AI agents working in this folder at the same time. It is a small Go project (see README.md), " +
		"and each agent owns one of its packages. Yours is `" + pkg + "`.\n\n" +
		"Your task: read " + pkg + "/TASK.md and " + pkg + "/" + pkg + "_test.go, then write " + pkg + "/" + pkg + ".go so that its tests pass.\n\n" +
		"Rules:\n" +
		"- Edit only " + pkg + "/" + pkg + ".go. Never touch another package or any test file: the other agents are editing the other packages right now.\n" +
		"- Check your work with exactly this command: go test ./" + pkg + "/\n" +
		"  Never run `go test ./...`: the other packages are not finished. " + firstRunNote + "\n" +
		"- Run the tests first to see what fails, then write the code, then run them again until they pass.\n" +
		"- When they pass, answer with one line: DONE " + pkg + "\n"
	return swarmAgent{Name: "shop-" + pkg, Project: "shop", Prompt: p, Role: "shared"}
}

// soloAgent works alone in its own project.
func soloAgent(project, task string) swarmAgent {
	p := "You are an AI agent working alone in this folder. Other agents are busy in other folders on the same computer.\n\n" +
		"Your task: read " + task + " and do what it says.\n\n" +
		"Rules:\n" +
		"- Change only what the task tells you to change. Never edit a test file.\n" +
		"- Check your work with exactly this command: go test ./...\n  " + firstRunNote + "\n" +
		"- Run the tests first to see what fails, then do the work, then run them again until they pass.\n" +
		"- When they pass, answer with one line: DONE " + project + "\n"
	return swarmAgent{Name: project, Project: project, Prompt: p, Role: "alone"}
}

// leadAgent hands the two independent packages of its project to two
// subagents that work at the same time.
func leadAgent(project, a, b string) swarmAgent {
	sub := func(pkg string) string {
		return "\"In this folder, read " + pkg + "/TASK.md and " + pkg + "/" + pkg + "_test.go, then write " + pkg + "/" + pkg + ".go so that its tests pass. " +
			"Edit only " + pkg + "/" + pkg + ".go. Check with exactly this command: go test ./" + pkg + "/ (never `go test ./...`). " + firstRunNote +
			" Run the tests first to see what fails, then write the code, then run them again until they pass.\""
	}
	p := "You are an AI agent leading the work in this folder. The project (see README.md) has two independent packages, `" + a + "` and `" + b + "`, each with its own TASK.md.\n\n" +
		"Hand them to two subagents that work at the same time: make both Agent tool calls in one single message, so that they run in parallel.\n" +
		"- Subagent 1: " + sub(a) + "\n" +
		"- Subagent 2: " + sub(b) + "\n\n" +
		"Do not write the code yourself. When both subagents have finished, run this once yourself: go test ./...\n" +
		"Then answer with one line: DONE " + project + "\n"
	return swarmAgent{Name: project, Project: project, Prompt: p, Lead: true, Role: "lead"}
}

// swarmPlan lists the sessions in the order they are started. The order mixes
// the kinds of work, so that a run which has room for fewer than all of them
// still shows agents on one job, agents on different jobs and subagents.
func swarmPlan() []swarmAgent {
	return []swarmAgent{
		shopAgent("cart"),
		leadAgent("storefront", "handlers", "templates"),
		shopAgent("pricing"),
		soloAgent("blog", "TASK.md"),
		shopAgent("tax"),
		leadAgent("todo-api", "store", "api"),
		shopAgent("shipping"),
		soloAgent("logo", "TASK.md"),
		shopAgent("inventory"),
		soloAgent("csv-report", "TASK.md"),
		shopAgent("search"),
		soloAgent("docs", "TASK.md"),
	}
}

// How the run is paced and when it ends.
const (
	swarmMaxRun     = 9 * time.Minute // S6: the rig's limit is ten
	swarmPilotWait  = 45 * time.Second
	swarmPilotProof = 2 * time.Minute  // a real first session must have started a Go command by then
	swarmPilotHold  = 15 * time.Second // the first session alone, to measure it
	swarmStepEvery  = 8 * time.Second
	swarmLastStart  = 5 * time.Minute // no session is started later than this: it would not finish in time
	swarmLateStart  = 7 * time.Minute // ...or this, once the sessions that have ended show how short they are
	swarmFloorMB    = 3500            // never let this machine's available memory go below
	swarmBuildsMB   = 900             // room kept on the machine for the heavy commands that run at once
	swarmAgentMinMB = 250             // an agent is never counted smaller than this
	swarmCageMB     = 350             // what one agent, with the commands it runs, is counted as in the cage: the first real run held 340 MB an agent at its fullest moment
	swarmCageSpare  = 400             // kept free in the cage on top of that: a cold compile, and the runner itself
)

// swarmSteps are how many sessions are running after each step (S4).
var swarmSteps = []int{1, 2, 4, 6, 8, 12}

// swarmSession is the record of one session.
type swarmSession struct {
	Name     string  `json:"name"`
	Project  string  `json:"project"`
	Role     string  `json:"role"`
	StartS   float64 `json:"start_s"`
	EndS     float64 `json:"end_s,omitempty"`
	Exit     int     `json:"exit"`
	Ended    bool    `json:"ended"`
	Killed   bool    `json:"killed,omitempty"`
	CostUSD  float64 `json:"cost_usd,omitempty"`
	Turns    int     `json:"turns,omitempty"`
	Answer   string  `json:"answer,omitempty"`
	APIError bool    `json:"api_error,omitempty"`
}

// swarmTick is one look at the run, once a second.
type swarmTick struct {
	T        float64 `json:"t"`
	Agents   int     `json:"agents"`
	Working  int     `json:"working"`
	Waiting  int     `json:"waiting"`
	Idle     int     `json:"idle"`
	Frozen   int     `json:"frozen"`
	Subs     int     `json:"subagents"`
	Running  int     `json:"running"`
	Queued   int     `json:"queued"`
	Level    string  `json:"level"`
	AvailMB  int     `json:"avail_mb"`
	AgentsMB int     `json:"agents_mb"`
	CageMB   int     `json:"cage_peak_mb,omitempty"`
	CageNow  int     `json:"cage_now_mb,omitempty"`
	Started  int     `json:"started"`
	Ended    int     `json:"ended"`
}

// swarmInnerResult is what the part inside the cage leaves behind.
type swarmInnerResult struct {
	Kind     string         `json:"kind"`
	Planned  int            `json:"planned"`
	Started  int            `json:"started"`
	Seconds  float64        `json:"seconds"`
	Aborted  string         `json:"aborted,omitempty"`
	Stopped  string         `json:"stopped_adding,omitempty"`
	Sessions []swarmSession `json:"sessions"`
}

func taskSwarm(root string, args []string) int {
	fs := flag.NewFlagSet("swarm", flag.ContinueOnError)
	claude := fs.String("claude", os.Getenv(brand.Env("REAL_CLAUDE")), "path of the Claude Code program")
	agents := fs.Int("agents", 12, "how many sessions to start at most (1 to 12)")
	rehearse := fs.String("rehearse", "", "sim: pretend agents; nokey: the real program with a made-up key (nothing is spent)")
	model := fs.String("model", "sonnet", "the model the sessions use")
	budget := fs.String("budget", "1.00", "spending limit of each session in US dollars (twice that for a session that leads subagents)")
	projects := fs.String("projects", filepath.Join("examples", "swarm"), "the folder with the projects the agents work on")
	beside := fs.String("beside", "", "a command line to start beside the run, given the run folder as its last argument (the screenshots)")
	waitGov := fs.Bool("wait-governor", false, "do not start the governor: wait for the --beside program to start it (with the environment in pane-env.cmd)")
	cageMB := fs.Int("cage-mb", 1024, "cage size for a rehearsal in MB (a real run takes what the stress rules allow)")
	if fs.Parse(args) != nil {
		return 2
	}
	kind := "claude"
	switch *rehearse {
	case "":
	case "sim", "nokey":
		kind = *rehearse
	default:
		fmt.Fprintln(os.Stderr, "swarm: --rehearse must be sim or nokey")
		return 2
	}
	plan := swarmPlan()
	if *agents < 1 || *agents > len(plan) {
		fmt.Fprintf(os.Stderr, "swarm: --agents must be 1 to %d\n", len(plan))
		return 2
	}
	if kind != "sim" {
		if _, err := os.Stat(*claude); *claude == "" || err != nil {
			fmt.Fprintf(os.Stderr, "swarm: give the path of the Claude Code program with --claude (or in %s)\n", brand.Env("REAL_CLAUDE"))
			return 2
		}
	}
	src, err := filepath.Abs(*projects)
	if err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		return 1
	}
	for _, a := range plan[:*agents] {
		if _, err := os.Stat(filepath.Join(src, a.Project, "go.mod")); err != nil {
			fmt.Fprintf(os.Stderr, "swarm: no project %q under %s\n", a.Project, src)
			return 1
		}
	}

	// Compile first: nothing is built while the guarded run is open.
	if code := task(root, "build", nil); code != 0 {
		return code
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		return 1
	}
	time.Sleep(5 * time.Second) // the compiler's memory comes back

	when := time.Now()
	var startMem sample.SysMem
	if m, err := sample.ReadMem(); err == nil {
		startMem = m
	}
	opts := rig.SessionOptions{Prefix: "swarm", Stress: true, WantMB: rig.StressCageMaxMB, MaxLife: rig.MaxRunLife, Log: os.Stderr}
	if kind != "claude" {
		opts = rig.SessionOptions{Prefix: "swarm", WantMB: *cageMB, MaxLife: rig.MaxRunLife, Log: os.Stderr}
	}
	s, err := rig.NewSession(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		return rig.ExitUnsafe
	}
	closed := false
	closeRun := func() error {
		if closed {
			return nil
		}
		closed = true
		_, err := s.Close()
		return err
	}
	defer closeRun()
	fmt.Printf("== swarm: run %s, %s, up to %d agents, cage %d MB\n   folder: %s\n", s.Run, kind, *agents, s.CageMB, s.Dir)

	// The projects, under a home of the run's own: the views then show the
	// folders as ~/code/..., and nothing of the real home is named or touched.
	home := filepath.Join(s.Dir, "home")
	nohome := filepath.Join(s.Dir, "nohome")
	os.MkdirAll(nohome, 0o755)
	seen := map[string]bool{}
	for _, a := range plan[:*agents] {
		if seen[a.Project] {
			continue
		}
		seen[a.Project] = true
		dst := filepath.Join(home, "code", a.Project)
		if err := copyTree(filepath.Join(src, a.Project), dst); err != nil {
			fmt.Fprintln(os.Stderr, "swarm:", err)
			return 1
		}
		// Wire the folder with the program's own setup. Every user folder is
		// pointed at an empty one for this call, so only the project is written.
		c := exec.Command(s.GovExe, "setup", "--project", dst, "--yes", "--exe", s.GovExe)
		c.Env = append(s.Env(), "HOME="+nohome, "USERPROFILE="+nohome, "APPDATA="+nohome, "LOCALAPPDATA="+nohome,
			"CLAUDE_CONFIG_DIR="+filepath.Join(nohome, ".claude"))
		if out, err := c.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "swarm: setup --project %s: %v\n%s", a.Project, err, out)
			return 1
		}
	}
	if left, _ := os.ReadDir(nohome); len(left) != 0 {
		fmt.Fprintf(os.Stderr, "swarm: setup wrote outside the project folders (%d entries in the stand-in home)\n", len(left))
		return 1
	}

	inner := []string{self, "swarm-inner", "--dir", s.Dir, "--kind", kind, "--agents", strconv.Itoa(*agents), "--claude", *claude,
		"--model", *model, "--budget", *budget, "--cage-mb", strconv.Itoa(s.CageMB)}
	if *waitGov {
		inner = append(inner, "--wait-governor")
	}
	if err := s.StartCage(640, inner...); err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		return 1
	}
	var side *exec.Cmd
	if *beside != "" {
		// The inner part writes pane-env.cmd once it knows its own process id.
		for i := 0; i < 100; i++ {
			if _, err := os.Stat(filepath.Join(s.Dir, "pane-env.cmd")); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		words := strings.Fields(*beside)
		side = exec.Command(words[0], append(words[1:], s.Dir)...)
		side.Stdout, side.Stderr = os.Stderr, os.Stderr
		if err := side.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "swarm: --beside:", err)
			side = nil
		}
	}
	code, werr := s.WaitCage(rig.MaxRunLife)
	if werr != nil {
		fmt.Fprintln(os.Stderr, "swarm:", werr)
	}
	// The governor is stopped by name, then the rig checks nothing is left.
	down := exec.Command(s.GovExe, "down")
	down.Env = swarmGovEnv(s.Env(), s.Dir, os.Getpid())
	down.Run()
	os.WriteFile(filepath.Join(s.Dir, "swarm-done"), []byte("done\n"), 0o644)
	if side != nil {
		done := make(chan struct{})
		go func() { side.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			side.Process.Kill()
			fmt.Fprintln(os.Stderr, "swarm: the --beside program did not end within 30 s and was ended")
		}
	}
	cerr := closeRun()
	if cerr != nil {
		fmt.Fprintln(os.Stderr, "swarm:", cerr)
	}

	var res swarmInnerResult
	if err := rig.ReadJSON(filepath.Join(s.Dir, "inner.json"), &res); err != nil {
		fmt.Fprintln(os.Stderr, "swarm: the run left no record:", err)
		return 1
	}
	report := swarmReport(s, home, res, kind == "claude")
	report.When, report.OS = when.Format(time.RFC3339), runtime.GOOS
	report.TotalMB, report.StartMB = int(startMem.Total>>20), int(startMem.Avail>>20)
	if kind != "sim" {
		report.Model = *model
	}
	if err := rig.WriteJSON(filepath.Join(s.Dir, "result.json"), report); err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
	}
	printSwarmReport(report)
	if werr != nil || cerr != nil || code != 0 || res.Aborted != "" {
		return 1
	}
	return 0
}

// swarmGovEnv is the environment of the run's governor and of every command
// that talks to it: it looks only at the tree under root, and its home is the
// run's own, so folders read ~/code/...
//
// The cage hands its programs a memory budget (BUDGET_MB), which makes a
// governor treat the cage as the whole machine; the benchmark wants that. Here
// it is taken out: the governor of this run is the ordinary one, it reads the
// real machine's memory, and the cage is only the safety net around the run.
func swarmGovEnv(base []string, dir string, root int) []string {
	home := filepath.Join(dir, "home")
	return setEnv(base, map[string]string{
		brand.Env("SCOPE_ROOT"): strconv.Itoa(root), "USERPROFILE": home, "HOME": home, brand.Env("BUDGET_MB"): "",
	})
}

// setEnv returns env with the given variables set (an empty value removes
// one), each name once, whatever its case was.
func setEnv(env []string, set map[string]string) []string {
	up := map[string]string{}
	for k, v := range set {
		up[strings.ToUpper(k)] = v
	}
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if _, ok := up[strings.ToUpper(name)]; !ok {
			out = append(out, kv)
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if set[k] != "" {
			out = append(out, k+"="+set[k])
		}
	}
	return out
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o644)
	})
}

// swarmInner is the part of the run that lives inside the cage: it starts the
// sessions in steps, watches the machine and the governor once a second, and
// ends everything the moment a limit is reached.
func swarmInner(args []string) int {
	fs := flag.NewFlagSet("swarm-inner", flag.ContinueOnError)
	dir := fs.String("dir", "", "run folder")
	kind := fs.String("kind", "claude", "claude | nokey | sim")
	n := fs.Int("agents", 12, "")
	claude := fs.String("claude", "", "")
	model := fs.String("model", "sonnet", "")
	budget := fs.String("budget", "1.00", "")
	cageMB := fs.Int("cage-mb", 0, "")
	waitGov := fs.Bool("wait-governor", false, "")
	if fs.Parse(args) != nil || *dir == "" {
		return 2
	}
	gov, err := rig.Bin(brand.Name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		return 1
	}
	sim, _ := rig.Bin(brand.SimName)
	plan := swarmPlan()[:*n]
	govEnv := swarmGovEnv(os.Environ(), *dir, os.Getpid())
	logs := filepath.Join(*dir, "logs")
	os.MkdirAll(logs, 0o755)
	t0 := time.Now()
	since := func() float64 { return float64(time.Since(t0).Milliseconds()) / 1000 }
	say := func(format string, a ...any) {
		fmt.Printf("   %5.1fs  "+format+"\n", append([]any{since()}, a...)...)
	}
	res := swarmInnerResult{Kind: *kind, Planned: len(plan)}
	finish := func(code int) int {
		res.Seconds = since()
		rig.WriteJSON(filepath.Join(*dir, "inner.json"), res)
		return code
	}

	// The environment a terminal needs to start or watch this run's governor.
	if err := writePaneEnv(filepath.Join(*dir, "pane-env.cmd"), govEnv); err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		return finish(1)
	}
	snapshot := func() *state.Snapshot {
		c := exec.Command(gov, "top", "--json")
		c.Env = govEnv
		out, err := c.Output()
		if err != nil {
			return nil
		}
		var snap state.Snapshot
		if json.Unmarshal(out, &snap) != nil || snap.Daemon == nil {
			return nil
		}
		return &snap
	}
	if *waitGov {
		say("waiting for the terminal to start the governor")
		ok := false
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(os.Getenv(brand.Env("HOME")), "endpoint.json")); err == nil {
				ok = true
				break
			}
		}
		if !ok {
			res.Aborted = "nobody started the governor within 90 s; no session was started"
			say("%s", res.Aborted)
			return finish(3)
		}
	} else {
		c := exec.Command(gov, "up")
		c.Env = govEnv
		if out, err := c.CombinedOutput(); err != nil {
			res.Aborted = fmt.Sprintf("the governor did not start: %v: %s", err, out)
			say("%s", res.Aborted)
			return finish(3)
		}
	}
	if snapshot() == nil {
		res.Aborted = "the governor does not answer; no session was started"
		say("%s", res.Aborted)
		return finish(3)
	}
	say("the governor is up")

	type live struct {
		cmd  *exec.Cmd
		done chan struct{}
		rec  *swarmSession // set before done is closed
	}
	var sessions []*live
	res.Sessions = make([]swarmSession, 0, len(plan))
	startOne := func(i int) error {
		a := plan[i]
		c, err := swarmCommand(*kind, a, i, *dir, gov, sim, *claude, *model, *budget)
		if err != nil {
			return err
		}
		out, err := os.Create(filepath.Join(logs, fmt.Sprintf("%02d-%s.jsonl", i+1, a.Name)))
		if err != nil {
			return err
		}
		c.Stdout, c.Stderr = out, out
		c.Stdin = strings.NewReader("")
		if err := c.Start(); err != nil {
			out.Close()
			return err
		}
		res.Sessions = append(res.Sessions, swarmSession{Name: a.Name, Project: a.Project, Role: a.Role, StartS: since()})
		l := &live{cmd: c, done: make(chan struct{})}
		sessions = append(sessions, l)
		go func() {
			err := c.Wait()
			out.Close()
			l.rec = &swarmSession{Exit: exitOf(err), EndS: since(), Ended: true}
			close(l.done)
		}()
		res.Started = len(sessions)
		if now := cageNowMB(); now > 0 {
			say("started agent %d: %s (the cage holds %d MB)", i+1, a.Name, now)
		} else {
			say("started agent %d: %s", i+1, a.Name)
		}
		return nil
	}
	// collect copies what the waiting goroutines learned into the records.
	collect := func() (ended int) {
		for i, l := range sessions {
			select {
			case <-l.done:
				r := &res.Sessions[i]
				if !r.Ended {
					r.Exit, r.EndS, r.Ended = l.rec.Exit, l.rec.EndS, true
					say("agent %d (%s) ended with exit code %d after %.0f s", i+1, r.Name, r.Exit, r.EndS-r.StartS)
				}
				ended++
			default:
			}
		}
		return ended
	}
	endAll := func(why string) {
		res.Aborted = why
		say("ENDING THE RUN: %s", why)
		for i, l := range sessions {
			select {
			case <-l.done:
			default:
				killTree(l.cmd)
				res.Sessions[i].Killed = true
			}
		}
		for _, l := range sessions {
			select {
			case <-l.done:
			case <-time.After(10 * time.Second):
			}
		}
		collect()
	}

	timeline, _ := os.Create(filepath.Join(*dir, "timeline.jsonl"))
	defer timeline.Close()
	var last *state.Snapshot
	// A rehearsal's agents are small and build nothing (the pretend ones) or
	// end at once (the real program with a made-up key), so the room they are
	// counted with is smaller. The floor under the machine's memory is the same.
	buildsMB, agentMinMB, cageAgentMB, cageSpareMB := swarmBuildsMB, swarmAgentMinMB, swarmCageMB, swarmCageSpare
	switch *kind {
	case "sim":
		buildsMB, agentMinMB, cageAgentMB, cageSpareMB = 100, 40, 60, 150
	case "nokey":
		buildsMB = 0
	}
	perAgentMB := agentMinMB
	// look reads the machine and the governor, writes one line of the
	// timeline, and returns why the run must end now, if it must.
	look := func() string {
		tick := swarmTick{T: since(), Started: len(sessions), Ended: collect(), CageMB: cagePeakMB(), CageNow: cageNowMB()}
		if m, err := sample.ReadMem(); err == nil {
			tick.AvailMB = int(m.Avail >> 20)
		}
		if snap := snapshot(); snap != nil {
			last = snap
			tick.Level, tick.Running, tick.Queued, tick.Agents = snap.Level, snap.Running, snap.Queued, len(snap.Agents)
			for _, a := range snap.Agents {
				switch a.State {
				case state.StateWorking:
					tick.Working++
				case state.StateWaiting:
					tick.Waiting++
				case state.StateFrozen:
					tick.Frozen++
				default:
					tick.Idle++
				}
				tick.Subs += len(a.Subagents)
				mb := int(a.Mem >> 20)
				tick.AgentsMB += mb
				perAgentMB = max(perAgentMB, mb)
			}
		}
		if b, err := json.Marshal(tick); err == nil {
			timeline.Write(append(b, '\n'))
		}
		switch {
		case tick.Level != "" && tick.Level != state.Green:
			return fmt.Sprintf("the memory level left GREEN (%s, %d MB available): safety rule S5", tick.Level, tick.AvailMB)
		case tick.AvailMB != 0 && tick.AvailMB < swarmFloorMB:
			return fmt.Sprintf("%d MB of memory available, under the floor of %d MB", tick.AvailMB, swarmFloorMB)
		case time.Since(t0) > swarmMaxRun:
			return fmt.Sprintf("the run reached its time limit of %s (safety rule S6)", swarmMaxRun)
		}
		return ""
	}
	// room is how many more sessions fit right now: by the machine's memory,
	// and by the cage, whose limit is hard. In the cage an agent is counted at
	// a planning figure, or at what the running ones hold on average if that
	// is more, and room for the heavy commands that may run at once is kept
	// free on top (less of it while some of them are already running and so
	// already counted).
	room := func() (fit int, why string) {
		m, err := sample.ReadMem()
		if err != nil {
			return 0, "memory cannot be read"
		}
		each := perAgentMB * 3 / 2
		fit = (int(m.Avail>>20) - swarmFloorMB - buildsMB) / each
		why = fmt.Sprintf("%d MB available, an agent counted as %d MB", m.Avail>>20, each)
		if *cageMB > 0 {
			alive := len(sessions) - collect()
			if plan := (*cageMB-cageSpareMB)/cageAgentMB - alive; plan < fit {
				fit, why = plan, fmt.Sprintf("%d agents are running in a cage of %d MB, where an agent with its commands is counted as %d MB and %d MB are kept free",
					alive, *cageMB, cageAgentMB, cageSpareMB)
			}
			now := cageNowMB()
			if now == 0 {
				now = cagePeakMB() // the current use cannot be read: the peak is never too generous
			}
			running := 0
			if last != nil {
				running = min(last.Running, 3)
			}
			reserve := buildsMB - running*buildsMB/3
			per := cageAgentMB
			if alive > 0 {
				per = max(per, (now-running*buildsMB/3)/alive)
			}
			if byNow := (*cageMB - now - max(reserve, buildsMB/3)) / per; now > 0 && byNow < fit {
				fit, why = byNow, fmt.Sprintf("the cage holds %d of %d MB with %d agents running, an agent counted as %d MB", now, *cageMB, alive, per)
			}
		}
		return max(fit, 0), why
	}
	// wait keeps looking for d, or until every session has ended.
	wait := func(d time.Duration) string {
		for end := time.Now().Add(d); time.Now().Before(end); {
			if why := look(); why != "" {
				return why
			}
			if len(sessions) > 0 && collect() == len(sessions) {
				return ""
			}
			time.Sleep(time.Second)
		}
		return ""
	}

	// Step 1: one session alone. It must be seen as an agent with a session of
	// its own before anything else is started.
	if err := startOne(0); err != nil {
		res.Aborted = "the first session did not start: " + err.Error()
		say("%s", res.Aborted)
		return finish(1)
	}
	want := "claude-code"
	if *kind == "sim" {
		want = "sim-agent"
	}
	seen := false
	for end := time.Now().Add(swarmPilotWait); time.Now().Before(end) && !seen; time.Sleep(time.Second) {
		if why := look(); why != "" {
			endAll(why)
			return finish(1)
		}
		if last != nil {
			for _, a := range last.Agents {
				if a.Name == want && a.Session != "" {
					seen = true
					say("the governor sees it: %s in %s, %s, %d MB, now: %s", a.Name, a.Where, a.State, a.Mem>>20, a.Now)
				}
			}
		}
		if collect() == 1 {
			break
		}
	}
	if !seen && *kind != "nokey" {
		endAll("the governor did not see the first session as an agent with its hooks within " + swarmPilotWait.String())
		return finish(1)
	}
	// A real first session must also show that its work works here: its first
	// Go command leaves files in the project's build cache, which was empty.
	// Without that, eleven more sessions would be spent on a set-up that
	// cannot do the job.
	if *kind == "claude" {
		cache := filepath.Join(*dir, "cache", plan[0].Project)
		proof := false
		for !proof && time.Since(t0) < swarmPilotProof {
			if why := look(); why != "" {
				endAll(why)
				return finish(1)
			}
			if es, _ := os.ReadDir(cache); len(es) > 0 {
				proof = true
				say("the first agent has run a Go command (its build cache is in use)")
				break
			}
			if collect() == 1 {
				break
			}
			time.Sleep(time.Second)
		}
		if !proof {
			endAll("the first agent ran no Go command within " + swarmPilotProof.String() + "; no other session was started")
			return finish(1)
		}
	}
	if why := wait(swarmPilotHold - min(swarmPilotHold, time.Since(t0))); why != "" {
		endAll(why)
		return finish(1)
	}

	// The other steps: add what fits, wait, look. When nothing fits, the next
	// agent waits until one of the running ones has finished and left its
	// room, as a lead agent that asks `capacity` before each wave would. No
	// session is started after lastStart: it could not finish in time. That
	// moment is swarmLastStart, or later (up to swarmLateStart) when the
	// longest session so far would still fit one and a half times before the
	// run's limit.
	lastStart := func() time.Duration {
		longest := 0.0
		for _, r := range res.Sessions {
			if r.Ended {
				longest = max(longest, r.EndS-r.StartS)
			}
		}
		if longest == 0 {
			return swarmLastStart
		}
		need := time.Duration(longest * 1.5 * float64(time.Second))
		return max(swarmLastStart, min(swarmMaxRun-need, swarmLateStart))
	}
	for _, target := range swarmSteps[1:] {
		target = min(target, len(plan))
		for len(sessions) < target {
			fit, why := room()
			if fit == 0 {
				say("no room for agent %d yet: %s", len(sessions)+1, why)
			}
			for ; fit == 0 && time.Since(t0) < lastStart(); fit, why = room() {
				if bad := wait(3 * time.Second); bad != "" {
					endAll(bad)
					return finish(1)
				}
				time.Sleep(300 * time.Millisecond)
			}
			if fit == 0 || time.Since(t0) >= lastStart() {
				res.Stopped = fmt.Sprintf("no room for agent %d within the first %s of the run: %s", len(sessions)+1, lastStart().Round(time.Second), why)
				say("NOT ADDING MORE: %s", res.Stopped)
				break
			}
			for k := min(fit, target-len(sessions)); k > 0; k-- {
				if err := startOne(len(sessions)); err != nil {
					res.Stopped = "a session did not start: " + err.Error()
					say("NOT ADDING MORE: %s", res.Stopped)
					break
				}
				time.Sleep(700 * time.Millisecond)
			}
			if res.Stopped != "" {
				break
			}
		}
		if res.Stopped != "" || len(sessions) == len(plan) {
			break
		}
		if why := wait(swarmStepEvery); why != "" {
			endAll(why)
			return finish(1)
		}
	}
	say("%d of %d agents started; waiting for them to finish", len(sessions), len(plan))
	for collect() < len(sessions) {
		if why := look(); why != "" {
			endAll(why)
			return finish(1)
		}
		time.Sleep(time.Second)
	}
	look()
	say("every agent has finished")
	return finish(0)
}

// swarmCommand builds the command of one session.
func swarmCommand(kind string, a swarmAgent, i int, dir, gov, sim, claude, model, budget string) (*exec.Cmd, error) {
	work := filepath.Join(dir, "home", "code", a.Project)
	if kind == "sim" {
		c := exec.Command(sim, "agent", "--name", a.Name, "--idle-mb", "24", "--jobs", "2", "--job-mb", "40", "--job-work", "9s", "--job-cpu", "1",
			"--think-min", "4s", "--think-max", "12s", "--gate", "hook", "--class", "test", "--governor", gov, "--linger", "5s",
			"--seed", strconv.Itoa(i+1), "--run", os.Getenv(brand.Env("SIM_RUN")), "--heartbeat", os.Getenv(brand.Env("HEARTBEAT")))
		c.Dir = work
		return c, nil
	}
	tools := append([]string{}, swarmTools...)
	if a.Lead {
		// A lead pays for its two subagents out of its own limit.
		tools = append(tools, "Agent", "Task")
		if f, err := strconv.ParseFloat(budget, 64); err == nil {
			budget = strconv.FormatFloat(2*f, 'f', 2, 64)
		}
	}
	args := []string{"-p", a.Prompt, "--model", model, "--output-format", "stream-json", "--verbose", "--include-hook-events",
		"--setting-sources", "project,local", "--strict-mcp-config", "--no-session-persistence", "--max-budget-usd", budget, "--allowedTools"}
	c := exec.Command(claude, append(args, tools...)...)
	c.Dir = work
	goBin := ""
	if p, err := exec.LookPath("go"); err == nil {
		goBin = filepath.Dir(p)
	}
	// The session's own environment: none of the variables of a Claude session
	// this tool may itself run inside, and a Go set-up that cannot reach the
	// network or write outside the run's folder. Each project has its own build
	// cache, empty at the start, as on a fresh checkout: the first test run in
	// it compiles what it needs, and the agents that share a project share its
	// cache, as they would on one machine.
	for _, kv := range os.Environ() {
		name, val, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		switch {
		case strings.HasPrefix(up, "CLAUDE"), strings.HasPrefix(up, "ANTHROPIC"), strings.HasPrefix(up, "MCP_"),
			strings.HasPrefix(up, "GO"), up == brand.Env("SCOPE_ROOT"), up == brand.Env("BUDGET_MB"):
			continue
		case up == "PATH" && goBin != "":
			kv = name + "=" + goBin + string(os.PathListSeparator) + val
		}
		c.Env = append(c.Env, kv)
	}
	cache := filepath.Join(dir, "cache", a.Project)
	os.MkdirAll(cache, 0o755)
	// Should a hook ever have to start a governor (the run's own one is up
	// before the first session), it is scoped to this run like the first.
	c.Env = append(c.Env, "GOCACHE="+cache, "GOPATH="+filepath.Join(dir, "gopath"), "GOFLAGS=-p=1", "GOMAXPROCS=2",
		"GOTOOLCHAIN=local", "GOPROXY=off", "GOTELEMETRY=off", brand.Env("SCOPE_ROOT")+"="+strconv.Itoa(os.Getpid()),
		"DISABLE_AUTOUPDATER=1")
	if kind == "nokey" {
		empty := filepath.Join(dir, "nokey-config")
		os.MkdirAll(empty, 0o755)
		c.Env = append(c.Env, "ANTHROPIC_API_KEY=made-up-key-for-a-rehearsal", "CLAUDE_CONFIG_DIR="+empty)
	}
	return c, nil
}

// writePaneEnv writes a batch file that gives a terminal the governor's
// environment (Windows; elsewhere the same lines as a shell file).
func writePaneEnv(path string, env []string) error {
	var b strings.Builder
	for _, kv := range env {
		name, val, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		if !strings.HasPrefix(up, strings.ToUpper(brand.Env(""))) && up != "USERPROFILE" && up != "HOME" {
			continue
		}
		if runtime.GOOS == "windows" {
			fmt.Fprintf(&b, "set \"%s=%s\"\r\n", name, val)
		} else {
			fmt.Fprintf(&b, "export %s='%s'\n", name, val)
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func exitOf(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return -1
}

// killTree ends a session and everything it started.
func killTree(c *exec.Cmd) {
	if c.Process == nil {
		return
	}
	if runtime.GOOS == "windows" {
		exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
		return
	}
	c.Process.Kill()
}

// swarmResult is the record of the whole run (result.json).
type swarmResult struct {
	Run      string         `json:"run"`
	Kind     string         `json:"kind"`
	When     string         `json:"when"`
	OS       string         `json:"os"`
	Model    string         `json:"model,omitempty"`
	TotalMB  int            `json:"total_mb"`
	StartMB  int            `json:"avail_start_mb"`
	CageMB   int            `json:"cage_mb"`
	Planned  int            `json:"planned"`
	Started  int            `json:"started"`
	Seconds  float64        `json:"seconds"`
	Aborted  string         `json:"aborted,omitempty"`
	Stopped  string         `json:"stopped_adding,omitempty"`
	Sessions []swarmSession `json:"sessions"`

	// What the timeline shows, read once a second.
	MostAgents   int      `json:"most_agents_at_once"`
	MostWorking  int      `json:"most_working_at_once"`
	MostWaiting  int      `json:"most_waiting_for_a_slot"`
	MostRunning  int      `json:"most_heavy_commands_at_once"`
	MostQueued   int      `json:"most_queued"`
	MostSubs     int      `json:"most_subagents_at_once"`
	Levels       []string `json:"levels_seen"`
	LowestAvail  int      `json:"lowest_available_mb"`
	MostAgentsMB int      `json:"most_agent_memory_mb"`
	CagePeakMB   int      `json:"cage_peak_mb,omitempty"`
	HeavyRun     int      `json:"heavy_commands_run"`
	HeavyWaited  int      `json:"heavy_commands_that_waited"`
	LongestWaitS float64  `json:"longest_wait_s"`
	CostUSD      float64  `json:"cost_usd"`

	Tests []swarmTest `json:"tests,omitempty"`
}

// swarmTest is the outcome of one package's tests after the run.
type swarmTest struct {
	Project string `json:"project"`
	Package string `json:"package"`
	Pass    bool   `json:"pass"`
}

// swarmReport reads the run's records and, for a real run, checks the work:
// every package of every project the agents touched is tested once more, by
// this tool, after everything has ended.
func swarmReport(s *rig.Session, home string, in swarmInnerResult, check bool) swarmResult {
	r := swarmResult{Run: s.Run, Kind: in.Kind, CageMB: s.CageMB, Planned: in.Planned, Started: in.Started, Seconds: in.Seconds,
		Aborted: in.Aborted, Stopped: in.Stopped, Sessions: in.Sessions}
	levels := map[string]bool{}
	if f, err := os.Open(filepath.Join(s.Dir, "timeline.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var t swarmTick
			if json.Unmarshal(sc.Bytes(), &t) != nil {
				continue
			}
			r.MostAgents, r.MostWorking, r.MostWaiting = max(r.MostAgents, t.Agents), max(r.MostWorking, t.Working), max(r.MostWaiting, t.Waiting)
			r.MostRunning, r.MostQueued, r.MostSubs = max(r.MostRunning, t.Running), max(r.MostQueued, t.Queued), max(r.MostSubs, t.Subs)
			r.MostAgentsMB, r.CagePeakMB = max(r.MostAgentsMB, t.AgentsMB), max(r.CagePeakMB, t.CageMB)
			if t.Level != "" {
				levels[t.Level] = true
			}
			if t.AvailMB > 0 && (r.LowestAvail == 0 || t.AvailMB < r.LowestAvail) {
				r.LowestAvail = t.AvailMB
			}
		}
		f.Close()
	}
	for l := range levels {
		r.Levels = append(r.Levels, l)
	}
	sort.Strings(r.Levels)
	// The governor's own log: how many heavy commands ran and how long they waited.
	for _, name := range []string{"events.jsonl.1", "events.jsonl"} {
		f, err := os.Open(filepath.Join(s.Home, name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var e struct {
				Kind   string `json:"ev"`
				WaitMs int64  `json:"wait_ms"`
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil || e.Kind != "admit" {
				continue
			}
			r.HeavyRun++
			if e.WaitMs >= 1000 {
				r.HeavyWaited++
			}
			r.LongestWaitS = max(r.LongestWaitS, float64(e.WaitMs)/1000)
		}
		f.Close()
	}
	// What each session said at its end (the last "result" line of its stream).
	for i := range r.Sessions {
		se := &r.Sessions[i]
		b, err := os.ReadFile(filepath.Join(s.Dir, "logs", fmt.Sprintf("%02d-%s.jsonl", i+1, se.Name)))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			var x struct {
				Type    string  `json:"type"`
				Cost    float64 `json:"total_cost_usd"`
				Turns   int     `json:"num_turns"`
				IsError bool    `json:"is_error"`
				Result  string  `json:"result"`
			}
			if json.Unmarshal([]byte(line), &x) != nil || x.Type != "result" {
				continue
			}
			se.CostUSD, se.Turns, se.APIError = x.Cost, x.Turns, x.IsError
			se.Answer = strings.TrimSpace(x.Result)
			if len(se.Answer) > 200 {
				se.Answer = se.Answer[:200]
			}
		}
		r.CostUSD += se.CostUSD
	}
	if !check {
		return r
	}
	seen := map[string]bool{}
	for _, se := range r.Sessions {
		if seen[se.Project] {
			continue
		}
		seen[se.Project] = true
		r.Tests = append(r.Tests, swarmCheck(filepath.Join(home, "code", se.Project), se.Project)...)
	}
	return r
}

// swarmCheck runs a project's tests and reports each package.
func swarmCheck(dir, project string) []swarmTest {
	c := exec.Command("go", "test", "-count=1", "-json", "./...")
	c.Dir = dir
	c.Env = append(os.Environ(), "GOFLAGS=-p=1", "GOTOOLCHAIN=local", "GOPROXY=off")
	out, _ := c.Output()
	pass := map[string]bool{}
	var order []string
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var e struct {
			Action, Package, Test string
		}
		if dec.Decode(&e) != nil {
			break // the end, or text that is not JSON: what was read so far counts
		}
		if e.Test != "" || (e.Action != "pass" && e.Action != "fail") {
			continue
		}
		if _, ok := pass[e.Package]; !ok {
			order = append(order, e.Package)
		}
		pass[e.Package] = e.Action == "pass"
	}
	var res []swarmTest
	for _, p := range order {
		res = append(res, swarmTest{Project: project, Package: p, Pass: pass[p]})
	}
	if len(res) == 0 {
		res = append(res, swarmTest{Project: project, Package: "(did not build)", Pass: false})
	}
	return res
}

func printSwarmReport(r swarmResult) {
	fmt.Printf("\n== swarm %s (%s): %d of %d agents started, %.0f s\n", r.Run, r.Kind, r.Started, r.Planned, r.Seconds)
	if r.Aborted != "" {
		fmt.Printf("   ENDED EARLY: %s\n", r.Aborted)
	}
	if r.Stopped != "" {
		fmt.Printf("   stopped adding agents: %s\n", r.Stopped)
	}
	fmt.Printf("   at once, at most: %d agents (%d working, %d waiting for a slot), %d subagents, %d heavy commands running, %d queued\n",
		r.MostAgents, r.MostWorking, r.MostWaiting, r.MostSubs, r.MostRunning, r.MostQueued)
	fmt.Printf("   heavy commands: %d ran, %d of them waited a second or more, the longest wait %.0f s\n", r.HeavyRun, r.HeavyWaited, r.LongestWaitS)
	fmt.Printf("   memory: level %s, lowest available %d MB, agents at most %d MB, cage peak %d of %d MB\n",
		strings.Join(r.Levels, "/"), r.LowestAvail, r.MostAgentsMB, r.CagePeakMB, r.CageMB)
	for i, se := range r.Sessions {
		end := "still running at the end"
		if se.Ended {
			end = fmt.Sprintf("exit %d after %.0f s", se.Exit, se.EndS-se.StartS)
		}
		if se.Killed {
			end += " (ended by the run)"
		}
		fmt.Printf("   %2d %-16s %s, %d turns, $%.2f  %s\n", i+1, se.Name, end, se.Turns, se.CostUSD, strings.ReplaceAll(se.Answer, "\n", " "))
	}
	if len(r.Tests) > 0 {
		ok := 0
		for _, t := range r.Tests {
			if t.Pass {
				ok++
			}
		}
		fmt.Printf("   the work, tested after the run: %d of %d packages pass\n", ok, len(r.Tests))
		for _, t := range r.Tests {
			if !t.Pass {
				fmt.Printf("      FAIL %s %s\n", t.Project, t.Package)
			}
		}
	}
	fmt.Printf("   spent: $%.2f\n", r.CostUSD)
}
