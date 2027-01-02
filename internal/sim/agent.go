package sim

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// SelfPrefix is put in front of sim subcommands when they run through the
// main binary's hidden subcommand instead of the standalone harness.
var SelfPrefix []string

// JobResult is one line of the results file.
type JobResult struct {
	Agent     string `json:"agent"`
	Job       int    `json:"job"`
	Gate      string `json:"gate"`
	Class     string `json:"class"`
	MB        int    `json:"mb"`
	WaitMs    int64  `json:"wait_ms"`
	RunMs     int64  `json:"run_ms"`
	Exit      int    `json:"exit"`
	OK        bool   `json:"ok"`
	AllocFail bool   `json:"alloc_fail"`
	Blocked   int    `json:"blocked,omitempty"`
	StartMs   int64  `json:"start_ms"`
	EndMs     int64  `json:"end_ms"`
	// HogStartMs and HogEndMs bracket the job's own process: taken just
	// before it is started and the moment it has exited, before any post-tool
	// hook runs. "At most N jobs at once" is checked against these. (RunMs
	// and EndMs cover the whole tool call, post hook included.) Zero in
	// `run` mode, where the wrapper does the waiting and starts the job.
	//
	// They are readings of MonoMs, not dates: comparable between the sim
	// processes of one run and unaffected by the wall clock being set. The
	// tool call began at HogStartMs-WaitMs and ended at HogStartMs+RunMs.
	HogStartMs int64 `json:"hog_start_ms,omitempty"`
	HogEndMs   int64 `json:"hog_end_ms,omitempty"`
	// Note is what the post-tool hook told the agent about this command (the
	// agent tool puts it next to the command's result), or "".
	Note string `json:"note,omitempty"`
}

// hookNote reads what a post-tool hook printed for the agent: the
// additionalContext of its hookSpecificOutput, or "" when it printed nothing
// of the kind.
func hookNote(out []byte) string {
	var v struct {
		Out struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal(bytes.TrimSpace(out), &v) != nil {
		return ""
	}
	return v.Out.Context
}

var resultsMu sync.Mutex

func appendResult(path string, r JobResult) {
	if path == "" {
		return
	}
	resultsMu.Lock()
	defer resultsMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(r)
	f.Write(append(b, '\n'))
}

func quoteArg(a string) string {
	if a == "" || strings.ContainsAny(a, " \t\"") {
		return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
	}
	return a
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode() // -1 when killed by a signal
	}
	return -2
}

// governorPath finds the main binary: an explicit flag, a sibling of this
// executable, or PATH.
func governorPath(flagVal string) string {
	if flagVal != "" {
		return flagVal
	}
	self, err := os.Executable()
	if err == nil {
		name := brand.Name
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if len(SelfPrefix) > 0 {
			return self // we are the main binary
		}
		cand := filepath.Join(filepath.Dir(self), name)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return brand.Name
}

// AgentMain imitates one agent: it holds an idle footprint, then loops
// "think, then start a heavy job".
func AgentMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "sim", "agent name")
	idleMB := fs.Int("idle-mb", 250, "idle footprint in MB")
	jobs := fs.Int("jobs", 4, "heavy jobs to run")
	jobMB := fs.Int("job-mb", 1200, "memory of each heavy job in MB")
	jobWork := fs.Duration("job-work", 25*time.Second, "running time each job needs")
	jobCPU := fs.Int("job-cpu", 1, "CPU threads each job keeps busy")
	thinkMin := fs.Duration("think-min", 2*time.Second, "shortest think time")
	thinkMax := fs.Duration("think-max", 8*time.Second, "longest think time")
	gate := fs.String("gate", "none", "none | run | hook | wrap")
	wrap := fs.String("wrap", "", "with --gate wrap: the command put in front of every job, words separated by spaces")
	class := fs.String("class", "build", "heavy command class of the jobs")
	seed := fs.Uint64("seed", 1, "random seed")
	run := fs.String("run", "", "run id (marker)")
	hb := fs.String("heartbeat", "", "heartbeat file; exit when it goes stale")
	maxLife := fs.Duration("max-life", defaultMaxLife, "hard lifetime limit")
	results := fs.String("results", "", "append one JSON line per job to this file")
	governor := fs.String("governor", "", "path to the governor binary (default: next to this binary)")
	linger := fs.Duration("linger", 0, "stay idle this long after the last job")
	rate := fs.Int("rate", 400, "allocation speed in MB per second")
	startDelay := fs.Duration("start-delay", 0, "wait before the first job")
	promptDelay := fs.Duration("prompt-delay", 0, "wait between being let through and starting the job (a permission prompt)")
	orphanMB := fs.Int("orphan-mb", 0, "also start a process of this size without asking for a slot, and never wait for it")
	orphanWork := fs.Duration("orphan-work", 30*time.Second, "running time of that process")
	orphanDelay := fs.Duration("orphan-delay", 0, "wait this long before starting it")
	churnRate := fs.Int("churn-rate", 0, "after the jobs, start this many short-lived processes per minute (a watcher, a test runner)")
	churnFor := fs.Duration("churn-for", time.Minute, "how long to keep that up")
	churnReport := fs.String("churn-report", "", "write how many were started to this file")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	if *gate != "none" && *gate != "run" && *gate != "hook" && (*gate != "wrap" || *wrap == "") {
		fmt.Fprintln(stderr, "agent: --gate must be none, run, hook or wrap (with --wrap)")
		return ExitUsage
	}
	if *run != "" {
		os.Setenv(MarkerEnv(), *run)
	}
	(&Mortal{Heartbeat: *hb, MaxLife: *maxLife}).Watch(stderr)

	var idle Hold
	if err := idle.Grow(*idleMB, *rate); err != nil {
		fmt.Fprintf(stderr, "agent %s: idle allocation failed: %v\n", *name, err)
		return ExitAllocFail
	}
	go func() { // keep the idle footprint resident, like a live harness
		for s := byte(0); ; s++ {
			time.Sleep(3 * time.Second)
			idle.Retouch(s)
		}
	}()

	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, "agent:", err)
		return 1
	}
	gov := governorPath(*governor)
	cwd, _ := os.Getwd()
	session := "sim-" + *name
	h := fnv.New64a()
	h.Write([]byte(*name))
	rng := rand.New(rand.NewPCG(*seed, h.Sum64()))

	// hookOut is what the last hook printed, as an agent tool would read it.
	// (A governor that a hook starts writes to its own log file, never here.)
	var hookOut bytes.Buffer
	hook := func(event string, payload map[string]any) int {
		payload["session_id"] = session
		payload["transcript_path"] = ""
		payload["cwd"] = cwd
		payload["permission_mode"] = "default"
		b, _ := json.Marshal(payload)
		c := exec.Command(gov, "hook", event)
		c.Stdin = bytes.NewReader(b)
		hookOut.Reset()
		c.Stdout = &hookOut
		c.Stderr = stderr
		return exitCode(c.Run())
	}
	if *gate == "hook" {
		hook("session-start", map[string]any{"hook_event_name": "SessionStart", "source": "startup"})
	}
	if *orphanMB > 0 {
		// A dev server, a watcher: something the agent starts on the side,
		// never asks a slot for and leaves behind when it exits.
		go func() {
			time.Sleep(*orphanDelay)
			a := append(append([]string{}, SelfPrefix...), "hog", "--mb", strconv.Itoa(*orphanMB), "--work", orphanWork.String(),
				"--rate", strconv.Itoa(*rate), "--tag", *name+"-orphan")
			if *run != "" {
				a = append(a, "--run", *run)
			}
			if *hb != "" {
				a = append(a, "--heartbeat", *hb)
			}
			c := exec.Command(self, a...)
			if err := c.Start(); err != nil {
				fmt.Fprintf(stderr, "agent %s: side process did not start: %v\n", *name, err)
				return
			}
			c.Process.Release()
		}()
	}
	time.Sleep(*startDelay)
	if *gate == "hook" && *jobs > 0 {
		// Its user sends the prompt: from here until the last job is done the
		// agent is in the middle of a turn, as a real one would report it.
		hook("user-prompt-submit", map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": ""})
	}

	failed := 0
	for j := 1; j <= *jobs; j++ {
		think := *thinkMin
		if *thinkMax > *thinkMin {
			think += time.Duration(rng.Int64N(int64(*thinkMax - *thinkMin)))
		}
		time.Sleep(think)

		hogArgs := append(append([]string{}, SelfPrefix...), "hog",
			"--mb", strconv.Itoa(*jobMB), "--work", jobWork.String(), "--cpu", strconv.Itoa(*jobCPU),
			"--class", *class, "--rate", strconv.Itoa(*rate), "--tag", fmt.Sprintf("%s-j%d", *name, j))
		if *run != "" {
			hogArgs = append(hogArgs, "--run", *run)
		}
		if *hb != "" {
			hogArgs = append(hogArgs, "--heartbeat", *hb)
		}
		line := quoteArg(self)
		for _, a := range hogArgs {
			line += " " + quoteArg(a)
		}
		res := JobResult{Agent: *name, Job: j, Gate: *gate, Class: *class, MB: *jobMB}
		t0 := time.Now()
		res.StartMs = t0.UnixMilli()
		toolUse := fmt.Sprintf("%s-%d", session, j)
		pre := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_use_id": toolUse,
			"tool_input": map[string]any{"command": line, "timeout": 600000, "run_in_background": false}}

		var runErr error
		var tRun time.Time
		var monoRun, monoEnd int64
		switch *gate {
		case "none":
			tRun, monoRun = time.Now(), MonoMs()
			c := exec.Command(self, hogArgs...)
			c.Stderr = stderr
			runErr = c.Run()
			monoEnd = MonoMs()
		case "run":
			tRun = t0 // the wrapper does its own waiting; wait time is not separable here
			c := exec.Command(gov, append([]string{"run", "--class", *class, "--"}, append([]string{self}, hogArgs...)...)...)
			c.Stderr = stderr
			runErr = c.Run()
		case "wrap":
			// Another program does the waiting. The job writes down the moment it
			// really starts, so its wait can be told apart from its work.
			stamp := filepath.Join(os.TempDir(), fmt.Sprintf("stamp-%s-%s-%d", *run, *name, j))
			w := append(append(strings.Fields(*wrap), self), append(hogArgs, "--stamp", stamp)...)
			mono0 := MonoMs()
			c := exec.Command(w[0], w[1:]...)
			c.Stderr = stderr
			runErr = c.Run()
			monoEnd = MonoMs()
			tRun = time.Now() // never started: all of it was waiting
			if b, err := os.ReadFile(stamp); err == nil {
				if at, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
					monoRun = at
					tRun = t0.Add(time.Duration(at-mono0) * time.Millisecond)
				}
				os.Remove(stamp)
			}
			if monoRun == 0 {
				monoEnd = 0
			}
		case "hook":
			for {
				code := hook("pre-tool-use", pre)
				if code != 2 {
					break // 0 = go ahead; anything else is fail-open: go ahead too
				}
				// Mode B: the governor said "busy, retry". Wait and ask again.
				res.Blocked++
				time.Sleep(2 * time.Second)
			}
			time.Sleep(*promptDelay)
			tRun, monoRun = time.Now(), MonoMs()
			c := exec.Command(self, hogArgs...)
			c.Stderr = stderr
			runErr = c.Run()
			monoEnd = MonoMs()
			post := map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": toolUse,
				"tool_input": pre["tool_input"], "duration_ms": time.Since(tRun).Milliseconds()}
			if runErr != nil {
				post["hook_event_name"] = "PostToolUseFailure"
				post["error"] = runErr.Error()
				hook("post-tool-use-failure", post)
			} else {
				hook("post-tool-use", post)
			}
			res.Note = hookNote(hookOut.Bytes())
		}
		end := time.Now()
		res.WaitMs = tRun.Sub(t0).Milliseconds()
		res.RunMs = end.Sub(tRun).Milliseconds()
		res.EndMs = end.UnixMilli()
		res.HogStartMs, res.HogEndMs = monoRun, monoEnd
		res.Exit = exitCode(runErr)
		res.OK = res.Exit == 0
		res.AllocFail = res.Exit == ExitAllocFail
		if !res.OK {
			failed++
		}
		appendResult(*results, res)
	}
	if *gate == "hook" && *jobs > 0 {
		// The answer is finished: the agent waits for its user again.
		hook("stop", map[string]any{"hook_event_name": "Stop", "stop_hook_active": false})
	}
	if *churnRate > 0 {
		started, bad := churn(self, *name, *run, *churnRate, *churnFor)
		fmt.Fprintf(stdout, "agent %s: started %d short-lived processes in %s (%d did not start)\n", *name, started, *churnFor, bad)
		if *churnReport != "" {
			b, _ := json.Marshal(ChurnReport{Started: started, Failed: bad, Seconds: churnFor.Seconds()})
			os.WriteFile(*churnReport, b, 0o644)
		}
	}
	time.Sleep(*linger)
	if *gate == "hook" {
		hook("session-end", map[string]any{"hook_event_name": "SessionEnd", "reason": "other"})
	}
	fmt.Fprintf(stdout, "agent %s: %d jobs, %d failed\n", *name, *jobs, failed)
	if failed > 0 {
		return 1
	}
	return ExitOK
}

// ChurnReport is what an agent writes after churning.
type ChurnReport struct {
	Started int     `json:"started"`
	Failed  int     `json:"failed"`
	Seconds float64 `json:"seconds"`
}

// churn starts short-lived child processes at a steady rate, as a file
// watcher or a test runner does. Each lives about a tenth of a second and
// carries the run marker.
func churn(self, name, run string, perMinute int, d time.Duration) (started, failed int) {
	every := time.Minute / time.Duration(perMinute)
	var wg sync.WaitGroup
	t0 := time.Now()
	for i := 0; ; i++ {
		// Hold the rate whatever a single start costs.
		if wait := time.Duration(i)*every - time.Since(t0); wait > 0 {
			time.Sleep(wait)
		}
		if time.Since(t0) >= d {
			break
		}
		a := append(append([]string{}, SelfPrefix...), "nop", "--ms", "120", "--tag", fmt.Sprintf("%s-c%d", name, i))
		if run != "" {
			a = append(a, "--run", run)
		}
		c := exec.Command(self, a...)
		if err := c.Start(); err != nil {
			failed++
			continue
		}
		started++
		wg.Add(1)
		go func() { c.Wait(); wg.Done() }()
	}
	wg.Wait()
	return started, failed
}

// NopMain is a process that does nothing for a moment and exits.
func NopMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("nop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ms := fs.Int("ms", 100, "how long to exist, in milliseconds (at most 10 s)")
	run := fs.String("run", "", "run id (marker)")
	fs.String("tag", "", "free-form tag so the command line is unique")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	if *run != "" {
		os.Setenv(MarkerEnv(), *run)
	}
	time.Sleep(time.Duration(min(max(*ms, 0), 10000)) * time.Millisecond)
	return ExitOK
}

// Main dispatches the sim subcommands shared by the harness and the demo.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: hog|agent|swarm|nop [options]")
		return ExitUsage
	}
	switch args[0] {
	case "hog":
		return HogMain(args[1:], stdout, stderr)
	case "agent":
		return AgentMain(args[1:], stdout, stderr)
	case "swarm":
		return SwarmMain(args[1:], stdout, stderr)
	case "nop":
		return NopMain(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown sim command %q\n", args[0])
	return ExitUsage
}
