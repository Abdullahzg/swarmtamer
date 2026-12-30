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
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// The Govern job on real processes: priority, freezing and thawing under
// pressure, heavy trees nobody asked a slot for, leftovers, and recovery
// after the governor dies. Everything runs inside a small cage and the
// governor works on a made-up budget, so "memory pressure" here is pressure
// on that budget, never on the machine.

var osProcs = sample.New()

// procNow reads one process from the operating system.
func procNow(t *testing.T, pid uint32) (sample.Proc, *sample.Snapshot, bool) {
	t.Helper()
	snap, err := osProcs.Sample()
	if err != nil {
		t.Fatalf("process table: %v", err)
	}
	for i := range snap.Procs {
		if snap.Procs[i].PID == pid {
			return snap.Procs[i], snap, true
		}
	}
	return sample.Proc{}, snap, false
}

// cpuOf is the CPU time a process has used so far.
func cpuOf(t *testing.T, pid uint32) time.Duration {
	t.Helper()
	p, _, ok := procNow(t, pid)
	if !ok {
		t.Fatalf("pid %d is gone", pid)
	}
	return p.CPU
}

func alive(t *testing.T, pid uint32) bool {
	t.Helper()
	_, _, ok := procNow(t, pid)
	return ok
}

// fileEvents reads the governor's event log from disk. It is the durable
// record: it survives the governor and needs no governor to read.
func fileEvents(t *testing.T, s *rig.Session) []ipc.Event {
	t.Helper()
	f, err := os.Open(filepath.Join(s.Home, "events.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []ipc.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var e ipc.Event
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Kind != "" {
			out = append(out, e)
		}
	}
	return out
}

func ofKind(evs []ipc.Event, kind string) []ipc.Event {
	var out []ipc.Event
	for _, e := range evs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// listsPID reports whether a table printed by the governor has a row for pid.
func listsPID(out string, pid uint32) bool {
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == itoa(int(pid)) {
			return true
		}
	}
	return false
}

func journalExists(s *rig.Session) bool {
	_, err := os.Stat(filepath.Join(s.Home, actuate.JournalFile))
	return err == nil
}

// jobProcs lists the processes of heavy jobs in a view.
func jobProcs(snap *state.Snapshot) (frozen, running []state.Proc) {
	for _, a := range snap.Agents {
		for _, m := range a.Members {
			if m.Cat != "job" {
				continue
			}
			if m.Frozen {
				frozen = append(frozen, m)
			} else {
				running = append(running, m)
			}
		}
	}
	return frozen, running
}

func daemonLogTail(t *testing.T, s *rig.Session) {
	if b, err := os.ReadFile(filepath.Join(s.Home, "daemon.log")); err == nil {
		if len(b) > 4000 {
			b = b[len(b)-4000:]
		}
		t.Logf("end of daemon.log:\n%s", b)
	}
	for _, e := range fileEvents(t, s) {
		t.Logf("event %s %-8s job %d pid %d level %s mb %d wait %d ms: %s", e.T.Format("15:04:05.000"), e.Kind, e.Job, e.PID, e.Level, e.MB, e.WaitMs, e.Note)
	}
}

// pressure is the scene most of these tests play in: two agents, each with
// one heavy job. One job fits the budget comfortably; two put it at ORANGE.
type pressure struct {
	s       *rig.Session
	results string
	budget  int
	job     int
}

// startPressure opens a session and starts the two agents. The second agent
// starts 2.5 s after the first, so its job is the newer one. extra is added
// to the top of the config file.
func startPressure(t *testing.T, prefix, extra, work string) *pressure {
	t.Helper()
	// The sims scale with the cage; all four pressure tests have run clean
	// in 366 MB.
	s := startAtLeast(t, prefix, 760, 340)
	p := &pressure{s: s, results: filepath.Join(s.Dir, "results.jsonl"), budget: s.MB(600), job: s.MB(180)}
	// Tracked memory with both jobs running is about 2 x (job + 10) + 25 MB, so
	// about 195 MB of a 600 MB budget stays free: under the ORANGE line (240)
	// and far above RED. With one job about 385 MB is free: GREEN (270 + margin).
	t.Setenv(brand.Env("BUDGET_MB"), itoa(p.budget))
	body := extra + "\nslots = 3\nadmission_floor_mb = 1\n[[classes]]\nname = \"build\"\nestimate_mb = 8\n" +
		fmt.Sprintf("[thresholds]\nyellow_free_mb = %d\norange_free_mb = %d\nred_free_mb = 4\n", p.budget*45/100, p.budget*40/100)
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "2", "--stagger", "2500ms", "--idle-mb", "4", "--jobs", "1",
		"--job-mb", itoa(p.job), "--job-work", work, "--job-cpu", "1", "--think-min", "300ms", "--think-max", "300ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--results", p.results,
		"--governor", s.GovExe, "--linger", "6s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			daemonLogTail(t, s)
		}
	})
	return p
}

// waitFrozen waits until one of the two jobs is frozen and returns the view,
// the older (running) job, the newer (frozen) job and their processes.
func (p *pressure) waitFrozen(t *testing.T) (snap *state.Snapshot, older, newer state.Job, frozenProc, runningProc state.Proc) {
	t.Helper()
	eventually(t, 40*time.Second, "one of the two jobs to be frozen", func() bool {
		snap = trySnapshot(p.s)
		return snap != nil && len(snap.Jobs) == 2 && snap.Frozen == 1
	})
	older, newer = snap.Jobs[0], snap.Jobs[1]
	if older.ID > newer.ID {
		older, newer = newer, older
	}
	if newer.State != "frozen" || older.State != "running" {
		t.Fatalf("job %d (older) is %s and job %d (newer) is %s; want the newer one frozen and the older running",
			older.ID, older.State, newer.ID, newer.State)
	}
	fr, run := jobProcs(snap)
	if len(fr) != 1 || len(run) != 1 {
		t.Fatalf("view shows %d frozen and %d running job processes, want 1 and 1", len(fr), len(run))
	}
	return snap, older, newer, fr[0], run[0]
}

// stopped checks that a process uses no CPU over a stretch of time while
// another keeps working.
func stopped(t *testing.T, frozenPID, runningPID uint32, over time.Duration) {
	t.Helper()
	f0, r0 := cpuOf(t, frozenPID), cpuOf(t, runningPID)
	time.Sleep(over)
	f1, r1 := cpuOf(t, frozenPID), cpuOf(t, runningPID)
	if d := f1 - f0; d > 30*time.Millisecond {
		t.Errorf("the frozen job (pid %d) used %v of CPU in %v: it is not stopped", frozenPID, d, over)
	}
	if d := r1 - r0; d < over/4 {
		t.Errorf("the running job (pid %d) used only %v of CPU in %v", runningPID, d, over)
	}
}

// runsAgain waits until a process uses CPU again and returns how long it took.
func runsAgain(t *testing.T, pid uint32, within time.Duration) time.Duration {
	t.Helper()
	t0 := time.Now()
	base := cpuOf(t, pid)
	for {
		if cpuOf(t, pid)-base > 20*time.Millisecond {
			return time.Since(t0)
		}
		if time.Since(t0) > within {
			t.Fatalf("pid %d did not run again within %v", pid, within)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (p *pressure) finish(t *testing.T) {
	t.Helper()
	code, err := p.s.WaitCage(120 * time.Second)
	if info, ierr := p.s.CageInfo(); ierr == nil {
		t.Logf("cage peak %d MB of %d MB", info.PeakMB, info.LimitMB)
	}
	if err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
	rs := results(t, p.results)
	if len(rs) != 2 {
		t.Fatalf("%d job results, want 2", len(rs))
	}
	for _, r := range rs {
		if !r.OK || r.Exit != 0 {
			t.Errorf("job of %s: exit %d (alloc_fail=%v), want exit code 0", r.Agent, r.Exit, r.AllocFail)
		}
	}
}

// T-PRI-01: work processes get lowered priority; the agent itself, its
// harness and the governor do not.
func TestWorkPriorityIsLoweredOnRealProcesses(t *testing.T) {
	s := start(t, "pri1", 300)
	writeConfig(t, s, "slots = 2", 8)
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "1", "--idle-mb", "4", "--jobs", "1",
		"--job-mb", itoa(s.MB(24)), "--job-work", "8s", "--job-cpu", "1", "--think-min", "300ms", "--think-max", "300ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--governor", s.GovExe, "--linger", "3s")
	if err != nil {
		t.Fatal(err)
	}
	var snap *state.Snapshot
	var work []state.Proc
	eventually(t, 20*time.Second, "the job to run with lowered priority", func() bool {
		snap = trySnapshot(s)
		if snap == nil || len(snap.Agents) != 1 {
			return false
		}
		work = nil
		for _, m := range snap.Agents[0].Members {
			if m.Cat == "job" || m.Cat == "work" {
				work = append(work, m)
			}
		}
		if len(snap.Jobs) != 1 || len(work) == 0 {
			return false
		}
		for _, m := range work {
			if got, err := priorityOf(m.PID); err != nil || got != "below" {
				return false
			}
		}
		return true
	})
	t.Logf("%d work processes at lowered priority", len(work))
	// The agent and what started it are left where they were: at the priority
	// this test has, which is normal unless the test itself was started lower
	// (GitHub's Windows machines run everything at below normal).
	base, err := priorityOf(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	if base != "normal" {
		t.Logf("this test itself runs at priority %q, so that is what every process here starts with", base)
	}
	for _, m := range snap.Agents[0].Members {
		if m.Cat != "root" && m.Cat != "harness" {
			continue
		}
		if got, err := priorityOf(m.PID); err != nil || got != base {
			t.Errorf("%s process %d (%s) has priority %q (%v), want it left at %s", m.Cat, m.PID, m.Name, got, err, base)
		}
	}
	// The governor is the exception: it puts itself at normal even when it
	// was started lower, so that it can still act when the machine is busy.
	if got, err := priorityOf(uint32(snap.Daemon.PID)); err != nil || got != "normal" {
		t.Errorf("the governor's own priority is %q (%v), want normal", got, err)
	}
	if info, err := s.CageInfo(); err == nil {
		// The cage is this test's stand-in for "whatever started the agent".
		if got, err := priorityOf(info.PID); err != nil || got != base {
			t.Errorf("the agent's parent has priority %q (%v), want %s", got, err, base)
		}
	}
	if code, err := s.WaitCage(60 * time.Second); err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
}

// T-FRZ-01: under budget pressure the newest job tree is frozen (its CPU time
// stops advancing) and later thawed, and it completes with exit code 0.
func TestNewestJobIsFrozenUnderPressureAndFinishes(t *testing.T) {
	p := startPressure(t, "frz1", "", "20s")
	s := p.s
	snap, older, newer, fr, run := p.waitFrozen(t)
	t.Logf("budget %d MB, %d MB free: job %d (pid %d) frozen, job %d (pid %d) running", p.budget, snap.Mem.Avail>>20,
		newer.ID, fr.PID, older.ID, run.PID)
	if !journalExists(s) {
		t.Error("a process is frozen and there is no freeze journal on disk")
	}
	stopped(t, fr.PID, run.PID, 2*time.Second)
	// Both jobs are work: lowered priority, frozen or not.
	for _, pr := range []state.Proc{fr, run} {
		if got, err := priorityOf(pr.PID); err != nil || got != "below" {
			t.Errorf("job process %d has priority %q (%v), want below normal", pr.PID, got, err)
		}
	}

	// The older job finishes; the frozen one is thawed and runs to the end.
	eventually(t, 60*time.Second, "the frozen job to be thawed", func() bool {
		v := trySnapshot(s)
		return v != nil && v.Frozen == 0 && len(v.Jobs) == 1 && v.Jobs[0].ID == newer.ID && v.Jobs[0].State == "running"
	})
	if took := runsAgain(t, fr.PID, 3*time.Second); took > time.Second {
		t.Logf("the thawed job used CPU again after %v", took)
	}
	eventually(t, 5*time.Second, "the freeze journal to be removed", func() bool { return !journalExists(s) })
	p.finish(t)

	evs := fileEvents(t, s)
	freezes, thaws := ofKind(evs, "freeze"), ofKind(evs, "thaw")
	if len(freezes) != 1 || freezes[0].Job != newer.ID || freezes[0].Level != state.Orange {
		t.Errorf("freeze events %+v: want exactly one, of the newer job %d, at ORANGE", freezes, newer.ID)
	}
	if len(thaws) != 1 || thaws[0].Job != newer.ID || thaws[0].WaitMs < 3000 {
		t.Errorf("thaw events %+v: want exactly one, of job %d, after several seconds frozen", thaws, newer.ID)
	}
	if n := len(ofKind(evs, "kill")); n != 0 {
		t.Errorf("%d kill events: nothing may be ended by default", n)
	}
	rs := results(t, p.results)
	for _, r := range rs {
		if r.Agent == "a02" && r.RunMs < 20000+3000 {
			t.Errorf("the frozen job's tool call took %d ms: it cannot have been frozen for long", r.RunMs)
		}
	}
	// The agent whose command was paused is told so next to the command's
	// result, in words it can act on; the other agent is told nothing (D-036).
	told := 0
	for _, r := range rs {
		switch r.Agent {
		case "a02":
			told++
			if !strings.Contains(r.Note, "was paused for") || !strings.Contains(r.Note, "do not run it again") {
				t.Errorf("the agent whose command was paused was told %q; want the note about the pause", r.Note)
			} else {
				t.Logf("note to the agent: %s", r.Note)
			}
		case "a01":
			if r.Note != "" {
				t.Errorf("the agent whose command was never paused was told %q; want nothing", r.Note)
			}
		}
	}
	if told != 1 {
		t.Errorf("%d results from the agent whose command was paused, want 1", told)
	}
}

// T-FRZ-02: no job stays frozen past max_freeze_secs outside RED. The two
// jobs take turns instead.
func TestNoJobStaysFrozenPastTheLimitOnRealProcesses(t *testing.T) {
	const limit = 6 * time.Second
	p := startPressure(t, "frz2", "max_freeze_secs = 6", "14s")
	s := p.s
	p.waitFrozen(t)

	done := make(chan struct{})
	go func() {
		s.WaitCage(150 * time.Second)
		close(done)
	}()
	since := map[int]time.Time{}
	longest := map[int]time.Duration{}
	turns := map[int]int{}
	looks, red := 0, 0
watch:
	for {
		select {
		case <-done:
			break watch
		case <-time.After(200 * time.Millisecond):
		}
		v := trySnapshot(s)
		if v == nil {
			continue
		}
		now := time.Now()
		looks++
		if v.Level == state.Red {
			red++
		}
		nFrozen := 0
		for _, j := range v.Jobs {
			if j.State == "frozen" {
				nFrozen++
				if _, ok := since[j.ID]; !ok {
					since[j.ID] = now
					turns[j.ID]++
				}
				longest[j.ID] = max(longest[j.ID], now.Sub(since[j.ID]))
			} else {
				delete(since, j.ID)
			}
		}
		if len(v.Jobs) > 0 && nFrozen == len(v.Jobs) {
			t.Errorf("every heavy job is frozen (%d of %d): one must always run below RED", nFrozen, len(v.Jobs))
		}
	}
	p.finish(t)
	if red > 0 {
		t.Fatalf("the budget reached RED in %d of %d looks: this test is about the limit below RED", red, looks)
	}
	// What the test saw, with the slack of looking every 200 ms.
	for id, d := range longest {
		t.Logf("job %d: frozen %d times, longest %v", id, turns[id], d.Round(100*time.Millisecond))
		if d > limit+2*time.Second {
			t.Errorf("job %d was seen frozen for %v, limit %v", id, d, limit)
		}
	}
	if len(longest) != 2 {
		t.Errorf("%d jobs were ever frozen, want both to take a turn", len(longest))
	}
	// What the governor recorded, exactly.
	thaws := ofKind(fileEvents(t, s), "thaw")
	if len(thaws) < 2 {
		t.Errorf("%d thaw events, want the jobs to take turns", len(thaws))
	}
	for _, e := range thaws {
		if time.Duration(e.WaitMs)*time.Millisecond > limit+1500*time.Millisecond {
			t.Errorf("job %d was frozen for %d ms, limit %v", e.Job, e.WaitMs, limit)
		}
	}
}

// T-DET-01: an ungated hog under a sim agent is labelled heavy within 3 s and
// is governed: it holds a slot, runs at lowered priority, and a gated command
// waits behind it.
func TestUngatedHogIsDetectedAndGoverned(t *testing.T) {
	s := start(t, "det1", 420)
	hogMB := s.MB(150)
	writeConfig(t, s, fmt.Sprintf("slots = 1\nheavy_detect_mb = %d", hogMB/3), 8)
	// The agent starts a big process on the side, 3 s in, without asking.
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "1", "--idle-mb", "4", "--jobs", "0", "--gate", "hook",
		"--orphan-mb", itoa(hogMB), "--orphan-work", "14s", "--orphan-delay", "3s",
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--governor", s.GovExe, "--linger", "30s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			daemonLogTail(t, s)
		}
	})
	// Watch the log on disk, not the governor: asking it for its state would
	// make it look sooner than it does on its own.
	var det ipc.Event
	eventually(t, 25*time.Second, "a detect entry in the log", func() bool {
		if evs := ofKind(fileEvents(t, s), "detect"); len(evs) > 0 {
			det = evs[0]
			return true
		}
		return false
	})
	hog, table, ok := procNow(t, det.PID)
	if !ok {
		t.Fatalf("the detected process %d is not running", det.PID)
	}
	if !strings.Contains(hog.Cmdline, "hog") {
		t.Fatalf("pid %d is not the hog: %s", det.PID, hog.Cmdline)
	}
	took := det.T.Sub(table.StartTime(hog.Create))
	t.Logf("labelled heavy %v after the process started: %s", took.Round(10*time.Millisecond), det.Note)
	if took > 3*time.Second || took < 0 {
		t.Errorf("the hog was labelled heavy %v after it started, want within 3 s", took)
	}

	snap := snapshot(t, s, "top", "--json")
	if len(snap.Jobs) != 1 || !snap.Jobs[0].Detected || snap.Jobs[0].State != "running" || snap.Running != 1 {
		t.Fatalf("jobs %+v, %d holding a slot: want one detected, running job holding the slot", snap.Jobs, snap.Running)
	}
	eventually(t, 3*time.Second, "the detected job to run at lowered priority", func() bool {
		got, err := priorityOf(det.PID)
		return err == nil && got == "below"
	})
	// Governed: the only slot is taken, so a gated heavy command waits.
	hook := exec.Command(s.GovExe, "hook", "pre-tool-use")
	hook.Env = s.Env()
	hook.Stdin = bytes.NewReader(hookInput("outsider", "tool-1", "cargo build --release"))
	if err := hook.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- hook.Wait() }()
	eventually(t, 10*time.Second, "the gated command to queue behind the detected job", func() bool {
		v := trySnapshot(s)
		return v != nil && v.Queued == 1
	})
	select {
	case err := <-exited:
		t.Fatalf("the hook returned (%v) while the detected job held the only slot", err)
	default:
	}
	// The hog finishes; the waiting command gets the slot.
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("the waiting hook failed: %v", err)
		}
	case <-time.After(40 * time.Second):
		hook.Process.Kill()
		t.Fatal("the gated command was still waiting 40 s later")
	}
	if alive(t, det.PID) {
		t.Error("the gated command was let through while the detected job was still running")
	}
	post := exec.Command(s.GovExe, "hook", "post-tool-use")
	post.Env = s.Env()
	post.Stdin = bytes.NewReader(bytes.Replace(hookInput("outsider", "tool-1", "cargo build --release"), []byte("PreToolUse"), []byte("PostToolUse"), 1))
	post.Run()
}

// T-LEFT-01: a child that outlives its sim agent is listed as a leftover and
// `reap --yes` removes only it.
func TestLeftoverIsListedAndReaped(t *testing.T) {
	s := start(t, "left1", 420)
	writeConfig(t, s, "slots = 2", 8)
	side := s.MB(30)
	// Both agents start a process on the side. The first agent exits after its
	// one job; the second stays.
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "2", "--idle-mb", "4", "--jobs", "1", "--job-mb", "8", "--job-work", "2s",
		"--think-min", "300ms", "--think-max", "300ms", "--gate", "hook", "--class", "build",
		"--orphan-mb", itoa(side), "--orphan-work", "90s", "--linger", "45s", "--extra-first", "--linger 0s",
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--governor", s.GovExe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			daemonLogTail(t, s)
		}
	})
	var snap *state.Snapshot
	eventually(t, 30*time.Second, "one leftover to be listed", func() bool {
		snap = trySnapshot(s)
		return snap != nil && len(snap.Leftovers) == 1 && len(snap.Agents) == 1
	})
	left := snap.Leftovers[0]
	if !strings.Contains(left.Cmd, "hog") || snap.LeftoverMem>>20 < uint64(side) {
		t.Errorf("leftover %+v (%d MB): want the first agent's side process of at least %d MB", left, snap.LeftoverMem>>20, side)
	}
	// The second agent's own side process: same kind of thing, but its agent is alive.
	var kept uint32
	for _, m := range snap.Agents[0].Members {
		if m.Cat != "root" && m.Cat != "harness" && strings.Contains(m.Cmd, "hog") {
			kept = m.PID
		}
	}
	if kept == 0 || kept == left.PID {
		t.Fatalf("cannot find the live agent's side process (members %+v)", snap.Agents[0].Members)
	}
	agentPID := snap.Agents[0].RootPID

	// Without --yes: a list, and nothing ends.
	out, errOut, code := gov(t, s, "reap")
	if code != 0 || !listsPID(out, left.PID) || !strings.Contains(out, "Nothing was ended") || listsPID(out, kept) {
		t.Errorf("reap: exit %d\n%s%s", code, out, errOut)
	}
	time.Sleep(time.Second)
	if !alive(t, left.PID) {
		t.Fatal("reap without --yes ended the leftover")
	}
	// With --yes: exactly that process ends.
	out, errOut, code = gov(t, s, "reap", "--yes")
	if code != 0 || !strings.Contains(out, "Ended 1 of 1") {
		t.Errorf("reap --yes: exit %d\n%s%s", code, out, errOut)
	}
	eventually(t, 3*time.Second, "the leftover to be gone", func() bool { return !alive(t, left.PID) })
	if !alive(t, kept) || !alive(t, agentPID) {
		t.Errorf("reap --yes ended more than the leftover: live agent's process alive=%v, agent alive=%v", alive(t, kept), alive(t, agentPID))
	}
	eventually(t, 5*time.Second, "the list of leftovers to be empty", func() bool {
		v := trySnapshot(s)
		return v != nil && len(v.Leftovers) == 0 && len(v.Agents) == 1
	})
	if evs := ofKind(fileEvents(t, s), "reap"); len(evs) != 1 {
		t.Errorf("reap entries in the log: %+v", evs)
	}
	if out, _, code := gov(t, s, "reap"); code != 0 || !strings.Contains(out, "No leftovers") {
		t.Errorf("reap afterwards: exit %d: %s", code, out)
	}
}

// T-CHA-01: kill the governor while a job is frozen: the next command of any
// kind thaws it within 2 s.
func TestNextCommandThawsWhatADeadGovernorLeftFrozen(t *testing.T) {
	p := startPressure(t, "cha1", "", "20s")
	s := p.s
	snap, _, newer, fr, run := p.waitFrozen(t)
	daemonPID := uint32(snap.Daemon.PID)
	if err := rig.KillProc(sample.ProcID{PID: daemonPID}); err != nil {
		t.Fatalf("cannot kill the governor (pid %d): %v", daemonPID, err)
	}
	eventually(t, 5*time.Second, "the governor process to be gone", func() bool { return !alive(t, daemonPID) })
	// From here on no governor command may run until the one under test: any
	// of them would do the thawing.
	stopped(t, fr.PID, run.PID, 1500*time.Millisecond)
	if !journalExists(s) {
		t.Fatal("the governor died with a job frozen and left no journal")
	}

	t0 := time.Now()
	base := cpuOf(t, fr.PID)
	out, errOut, code := gov(t, s, "version")
	if code != 0 || out != brand.Name+" "+brand.Version+"\n" || errOut != "" {
		t.Errorf("version: exit %d, stdout %q, stderr %q (recovery must not change what a command prints)", code, out, errOut)
	}
	for cpuOf(t, fr.PID)-base <= 20*time.Millisecond {
		if time.Since(t0) > 2*time.Second {
			t.Fatalf("job %d (pid %d) is still frozen 2 s after the next command ran", newer.ID, fr.PID)
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Logf("the frozen job ran again %v after `%s version` started", time.Since(t0).Round(10*time.Millisecond), brand.Name)
	if journalExists(s) {
		t.Error("the journal is still on disk after recovery")
	}
	if evs := ofKind(fileEvents(t, s), "thaw-all"); len(evs) != 1 || !strings.Contains(evs[0].Note, "1 frozen process resumed") {
		t.Errorf("thaw-all entries in the log: %+v", evs)
	}
	// Life goes on: the next hook starts a new governor and both jobs finish.
	p.finish(t)
}

// `thaw --all` (safety rule S12): everything runs again at once and stays
// running, pressure or not.
func TestThawAllCommandOnRealProcesses(t *testing.T) {
	p := startPressure(t, "thaw1", "", "12s")
	s := p.s
	_, _, _, fr, run := p.waitFrozen(t)
	stopped(t, fr.PID, run.PID, time.Second)

	out, errOut, code := gov(t, s, "thaw", "--all")
	if code != 0 || !strings.Contains(out, "1 process is running again") {
		t.Errorf("thaw --all: exit %d\n%s%s", code, out, errOut)
	}
	took := runsAgain(t, fr.PID, 2*time.Second)
	t.Logf("running again %v after thaw --all", took.Round(10*time.Millisecond))
	// Both jobs now run side by side on a budget that is at ORANGE: the hold
	// keeps the governor from freezing anything again.
	end := time.Now().Add(6 * time.Second)
	for time.Now().Before(end) {
		if v := trySnapshot(s); v != nil && v.Frozen != 0 {
			t.Fatalf("frozen again %v after thaw --all (level %s)", (6*time.Second - time.Until(end)).Round(100*time.Millisecond), v.Level)
		}
		time.Sleep(300 * time.Millisecond)
	}
	if journalExists(s) {
		t.Error("the journal is still on disk after thaw --all")
	}
	p.finish(t)
	evs := fileEvents(t, s)
	if n := len(ofKind(evs, "thaw-all")); n != 1 {
		t.Errorf("%d thaw-all entries in the log, want 1", n)
	}
}
