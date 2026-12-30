//go:build l3

package l3

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// config writes the config file of the governor under test. The thresholds
// are set far down so the level stays GREEN: these tests are about the queue,
// not about memory pressure.
func writeConfig(t *testing.T, s *rig.Session, top string, buildMB int) {
	t.Helper()
	body := top + "\nadmission_floor_mb = 1\n" +
		fmt.Sprintf("[[classes]]\nname = \"build\"\nestimate_mb = %d\n", buildMB) +
		"[thresholds]\nyellow_free_mb = 3\norange_free_mb = 2\nred_free_mb = 1\n"
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func results(t *testing.T, path string) []sim.JobResult {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("no results file: %v", err)
	}
	defer f.Close()
	var out []sim.JobResult
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r sim.JobResult
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// overlap is the largest number of intervals that cover one instant. An
// interval that ends at the same millisecond another starts does not overlap.
func overlap(rs []sim.JobResult, span func(sim.JobResult) (from, to int64)) int {
	type edge struct {
		at    int64
		delta int
	}
	var es []edge
	for _, r := range rs {
		from, to := span(r)
		es = append(es, edge{from, 1}, edge{to, -1})
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i].at != es[j].at {
			return es[i].at < es[j].at
		}
		return es[i].delta < es[j].delta
	})
	cur, best := 0, 0
	for _, e := range es {
		cur += e.delta
		best = max(best, cur)
	}
	return best
}

// maxOverlap is the largest number of jobs whose own process was alive at
// one instant: from just before each agent started its job to the moment
// that process had exited. This is what "at most N at once" promises.
func maxOverlap(rs []sim.JobResult) int {
	return overlap(rs, func(r sim.JobResult) (int64, int64) { return r.HogStartMs, r.HogEndMs })
}

// toolCallOverlap counts over whole tool calls instead. In hook mode a tool
// call ends only after the agent's post-tool hook has run, and the governor
// frees the slot as soon as the job's process is gone, so the next job may
// start inside that tail. It is reported for information, never asserted.
func toolCallOverlap(rs []sim.JobResult) int {
	return overlap(rs, func(r sim.JobResult) (int64, int64) { return r.HogStartMs - r.WaitMs, r.HogStartMs + r.RunMs })
}

// timeline prints every job's real lifetime, for a failed overlap check.
func timeline(rs []sim.JobResult) string {
	sorted := append([]sim.JobResult(nil), rs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].HogStartMs < sorted[j].HogStartMs })
	var b strings.Builder
	if len(sorted) == 0 {
		return ""
	}
	t0 := sorted[0].HogStartMs
	for _, r := range sorted {
		fmt.Fprintf(&b, "\n  %s job %d: process %6d to %6d ms, tool call ended %6d ms", r.Agent, r.Job,
			r.HogStartMs-t0, r.HogEndMs-t0, r.HogStartMs+r.RunMs-t0)
	}
	return b.String()
}
func events(t *testing.T, s *rig.Session) []ipc.Event {
	t.Helper()
	out, _, _ := gov(t, s, "log", "--json", "-n", "400")
	var evs []ipc.Event
	for _, line := range strings.Split(out, "\n") {
		var e ipc.Event
		if json.Unmarshal([]byte(line), &e) == nil && e.Kind != "" {
			evs = append(evs, e)
		}
	}
	return evs
}

// T-QUE-01: 8 sim agents fire heavy jobs together with 2 slots: at most 2
// run at once, all finish, order is fair.
func TestQueueEightAgentsTwoSlots(t *testing.T) {
	// Around 27 processes share this cage at the busiest moment and each costs
	// about 12 MB before it does anything, so the sims themselves stay small.
	// It has run clean in 366 MB and run out of memory in 216 MB.
	s := startAtLeast(t, "que1", 640, 340)
	idle, job := 4, s.MB(24)
	writeConfig(t, s, "slots = 2", job)
	res := filepath.Join(s.Dir, "results.jsonl")
	err := s.StartCage(64, s.SimExe, "swarm", "--n", "8", "--stagger", "100ms", "--idle-mb", itoa(idle), "--jobs", "2",
		"--job-mb", itoa(job), "--job-work", "2500ms", "--job-cpu", "1", "--think-min", "200ms", "--think-max", "600ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--results", res, "--governor", s.GovExe,
		"--linger", "4s")
	if err != nil {
		t.Fatal(err)
	}

	// While the swarm runs, the governor's own view must agree: never more
	// than two jobs holding a slot, and a real queue behind them. The agents
	// linger a few seconds at the end so the last look sees the queue empty.
	stop := make(chan struct{})
	seen := make(chan [3]int, 1)
	var last *state.Snapshot
	go func() {
		maxRun, maxQueue, waitingRows := 0, 0, 0
		for {
			select {
			case <-stop:
				seen <- [3]int{maxRun, maxQueue, waitingRows}
				return
			case <-time.After(300 * time.Millisecond):
			}
			snap := trySnapshot(s)
			if snap == nil {
				continue
			}
			last = snap
			maxRun, maxQueue = max(maxRun, snap.Running), max(maxQueue, snap.Queued)
			for _, a := range snap.Agents {
				if a.State == state.StateWaiting {
					waitingRows++
				}
			}
		}
	}()
	code, err := s.WaitCage(150 * time.Second)
	close(stop)
	view := <-seen
	if info, ierr := s.CageInfo(); ierr == nil {
		t.Logf("cage peak %d MB of %d MB", info.PeakMB, info.LimitMB)
	}
	if err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}

	rs := results(t, res)
	if len(rs) != 16 {
		t.Fatalf("%d job results, want 16", len(rs))
	}
	var longest int64
	for _, r := range rs {
		if !r.OK {
			t.Errorf("job %s/%d failed: exit %d (alloc_fail=%v)", r.Agent, r.Job, r.Exit, r.AllocFail)
		}
		longest = max(longest, r.WaitMs)
	}
	// The check is only worth something if every job reported its real
	// lifetime, and that lifetime is at least the work it had to do.
	for _, r := range rs {
		if r.HogStartMs == 0 || r.HogEndMs-r.HogStartMs < 2400 {
			t.Errorf("job %s/%d reports a lifetime of %d ms (from %d): the overlap check cannot be trusted",
				r.Agent, r.Job, r.HogEndMs-r.HogStartMs, r.HogStartMs)
		}
	}
	n := maxOverlap(rs)
	t.Logf("jobs alive at once: %d (counting whole tool calls, post hook included: %d)", n, toolCallOverlap(rs))
	if n > 2 {
		t.Errorf("%d heavy jobs ran at the same time, want at most 2:%s", n, timeline(rs))
	} else if n < 2 {
		t.Errorf("only %d job ran at a time: the second slot was never used", n)
	}
	if longest < 2000 {
		t.Errorf("the longest wait was %d ms: nothing really queued", longest)
	}
	t.Logf("16 jobs done; longest wait %.1f s; governor saw up to %d running, %d queued", float64(longest)/1000, view[0], view[1])
	if view[0] > 2 {
		t.Errorf("the governor reported %d jobs holding a slot", view[0])
	}
	if view[1] < 2 {
		t.Errorf("the governor's view never showed a queue (max %d)", view[1])
	}
	if view[2] == 0 {
		t.Error("no agent was ever shown as waiting for a slot")
	}

	// Fair order: every agent has one job at a time, so tickets must be
	// admitted exactly in the order they arrived.
	evs := events(t, s)
	var admits []int
	finished := 0
	for _, e := range evs {
		switch e.Kind {
		case "admit":
			admits = append(admits, e.Job)
		case "finish":
			finished++
		}
	}
	if len(admits) != 16 || finished != 16 {
		t.Errorf("log shows %d admissions and %d finishes, want 16 and 16", len(admits), finished)
	}
	if !sort.IntsAreSorted(admits) {
		t.Errorf("tickets were not admitted in arrival order: %v", admits)
	}
	// First come, first served also means nobody waits much longer than the
	// rest: with 8 agents and 2 slots a full round is about 4 jobs long.
	if longest > 20000 {
		t.Errorf("one job waited %d ms; a fair queue keeps it near 4 job lengths", longest)
	}

	// Nothing is left in the queue at the end.
	if last == nil || last.Running != 0 || last.Queued != 0 || len(last.Jobs) != 0 {
		t.Errorf("the last view before the swarm ended still showed work: %+v", last)
	}
}

// hookInput is a PreToolUse payload for a heavy command.
func hookInput(session, toolUse, command string) []byte {
	b, _ := json.Marshal(map[string]any{
		"session_id": session, "cwd": ".", "hook_event_name": "PreToolUse", "tool_name": "Bash",
		"tool_use_id": toolUse, "tool_input": map[string]any{"command": command},
	})
	return b
}

// T-QUE-02: a waiting hook that is killed leaves no ticket behind.
func TestKilledHookLeavesNoTicket(t *testing.T) {
	s := start(t, "que2", 420)
	job := s.MB(40)
	writeConfig(t, s, "slots = 1", job)
	// One agent holds the only slot for a while.
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "1", "--idle-mb", itoa(s.MB(10)), "--jobs", "1",
		"--job-mb", itoa(job), "--job-work", "12s", "--job-cpu", "1", "--think-min", "200ms", "--think-max", "200ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--governor", s.GovExe)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "the agent's job to hold the slot", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Running == 1 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "running"
	})

	// A second heavy command arrives through the hook and has to wait.
	hook := exec.Command(s.GovExe, "hook", "pre-tool-use")
	hook.Env = s.Env()
	hook.Stdin = bytes.NewReader(hookInput("outsider", "tool-1", "cargo build --release"))
	if err := hook.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- hook.Wait() }()
	eventually(t, 10*time.Second, "the second command to queue", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Queued == 1
	})
	select {
	case err := <-exited:
		t.Fatalf("the hook returned (%v) while the slot was taken", err)
	default:
	}

	// The waiting hook is killed, as when a user interrupts the agent.
	t0 := time.Now()
	hook.Process.Kill()
	<-exited
	eventually(t, 5*time.Second, "the abandoned ticket to disappear", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Queued == 0
	})
	t.Logf("ticket gone %d ms after the hook was killed", time.Since(t0).Milliseconds())
	snap := snapshot(t, s, "top", "--json")
	if snap.Running != 1 || len(snap.Jobs) != 1 {
		t.Errorf("the running job was disturbed: running %d, jobs %d", snap.Running, len(snap.Jobs))
	}
	found := false
	for _, e := range events(t, s) {
		if e.Kind == "cancel" && strings.Contains(e.Note, "went away") {
			found = true
		}
	}
	if !found {
		t.Error("the log has no cancel entry for the abandoned ticket")
	}
	if code, err := s.WaitCage(60 * time.Second); err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
}

func trySnapshot(s *rig.Session) *state.Snapshot {
	c := exec.Command(s.GovExe, "top", "--json")
	c.Env = s.Env()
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

// T-QUE-03: soft admission. An admitted ticket whose process does not appear
// (the agent sits at a permission prompt) gives its slot back within the
// grace period, keeps its ticket, and takes a slot again when the command
// finally starts.
func TestSoftAdmissionWithRealProcesses(t *testing.T) {
	s := start(t, "que3", 420)
	job := s.MB(40)
	writeConfig(t, s, "slots = 1\nsoft_grace_secs = 2", job)
	res := filepath.Join(s.Dir, "results.jsonl")
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "1", "--idle-mb", itoa(s.MB(10)), "--jobs", "1",
		"--job-mb", itoa(job), "--job-work", "4s", "--job-cpu", "1", "--think-min", "200ms", "--think-max", "200ms",
		"--prompt-delay", "6s", "--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat,
		"--results", res, "--governor", s.GovExe, "--linger", "5s")
	if err != nil {
		t.Fatal(err)
	}
	// 1. Admitted, holding the slot, no process yet.
	eventually(t, 20*time.Second, "the ticket to be admitted and hold the slot", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Running == 1 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "soft"
	})
	t0 := time.Now()
	// 2. Slot given back within the grace period; the ticket stays.
	eventually(t, 5*time.Second, "the slot to be given back", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Running == 0 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "soft"
	})
	if d := time.Since(t0); d > 3500*time.Millisecond {
		t.Errorf("the slot came back after %s, want within the 2 s grace period (plus sampling)", d)
	}
	// Someone else can use the slot meanwhile.
	hook := exec.Command(s.GovExe, "hook", "pre-tool-use")
	hook.Env = s.Env()
	hook.Stdin = bytes.NewReader(hookInput("outsider", "tool-1", "cargo build --release"))
	t1 := time.Now()
	if out, err := hook.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("a second command should be let through at once: err %v, output %q", err, out)
	}
	if d := time.Since(t1); d > 2*time.Second {
		t.Errorf("the second command waited %s for a slot that was free", d)
	}
	post := exec.Command(s.GovExe, "hook", "post-tool-use")
	post.Env = s.Env()
	post.Stdin = bytes.NewReader(bytes.Replace(hookInput("outsider", "tool-1", "cargo build --release"), []byte("PreToolUse"), []byte("PostToolUse"), 1))
	post.Run()
	// 3. The prompt is answered: the command starts and takes a slot again.
	eventually(t, 15*time.Second, "the late command to be bound and running", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Running == 1 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "running" && snap.Jobs[0].Mem > 0
	})
	// 4. It ends normally (the agent lingers so the governor is still there to ask).
	eventually(t, 20*time.Second, "the job to end and leave nothing behind", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Running == 0 && len(snap.Jobs) == 0
	})
	if code, err := s.WaitCage(60 * time.Second); err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
	if rs := results(t, res); len(rs) != 1 || !rs[0].OK {
		t.Errorf("job results: %+v", rs)
	}
}
