package daemon_test

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// gap waits longer than one step of the system clock (up to 16 ms on Windows),
// so that "before" and "after" in a test are different instants.
func gap() { time.Sleep(40 * time.Millisecond) }

func cfgSlots(n int) config.Config {
	c := config.Default()
	c.Slots = int64(n)
	return c
}

func heavy(session, toolUse string) ipc.AcquireReq {
	return ipc.AcquireReq{Caller: ipc.Caller{Session: session}, Source: "hook", ToolUseID: toolUse,
		Class: "test", Cmd: "npm test", Sig: "npm test", EstMB: 1024, Tokens: []string{"npm"}}
}

func release(t *testing.T, r *daemontest.Rig, req ipc.ReleaseReq) ipc.OK {
	t.Helper()
	var ok ipc.OK
	if err := r.Client.Post("/v1/release", req, &ok, 2*time.Second); err != nil {
		t.Fatalf("release: %v", err)
	}
	return ok
}

func TestAcquireAdmitsAtOnceWhenFree(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	t0 := time.Now()
	_, l := r.Acquire(heavy("s1", "t1"))
	if l.State != ipc.Admitted || l.Ticket == 0 {
		t.Fatalf("first line %+v, want admitted with a ticket", l)
	}
	if d := time.Since(t0); d > 500*time.Millisecond {
		t.Errorf("an uncontended command waited %s for its slot", d)
	}
	s := r.State()
	if s.Running != 1 || len(s.Jobs) != 1 || s.Jobs[0].Class != "test" || s.Jobs[0].State != "soft" {
		t.Errorf("state after admission: running %d, jobs %+v", s.Running, s.Jobs)
	}
}

func TestSecondJobWaitsForTheSlot(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	_, a := r.Acquire(heavy("s1", "t1"))
	if a.State != ipc.Admitted {
		t.Fatalf("first job: %+v", a)
	}
	st, b := r.Acquire(heavy("s2", "t2"))
	if b.State != ipc.Queued || b.Pos != 1 || b.Reason == "" {
		t.Fatalf("second job should queue with a position and a reason, got %+v", b)
	}
	s := r.State()
	if s.Running != 1 || s.Queued != 1 || len(s.Queue) != 1 || s.Queue[0].Reason == "" {
		t.Errorf("state: running %d queued %d queue %+v", s.Running, s.Queued, s.Queue)
	}
	if ok := release(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"}); ok.Note != "finished" {
		t.Errorf("release note %q", ok.Note)
	}
	got := st.Wait(t, 3*time.Second)
	if got.State != ipc.Admitted || got.Ticket != b.Ticket {
		t.Fatalf("after the slot was freed: %+v", got)
	}
	if s := r.State(); s.Running != 1 || s.Queued != 0 {
		t.Errorf("after hand-over: running %d queued %d", s.Running, s.Queued)
	}
}

// T-QUE-02 at the contract level: a waiter that goes away leaves no ticket.
func TestWaiterThatLeavesGivesUpItsPlace(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Acquire(heavy("s1", "t1"))
	st, b := r.Acquire(heavy("s2", "t2"))
	if b.State != ipc.Queued {
		t.Fatalf("second job: %+v", b)
	}
	st.Cancel() // the hook process was killed: its connection drops
	r.Eventually(3*time.Second, "the abandoned ticket to disappear", func(s *state.Snapshot) bool { return s.Queued == 0 })
	// The slot holder is untouched and the queue still works.
	if s := r.State(); s.Running != 1 {
		t.Errorf("running %d after a waiter left, want 1", s.Running)
	}
	st3, c := r.Acquire(heavy("s3", "t3"))
	if c.State != ipc.Queued || c.Pos != 1 {
		t.Fatalf("a new waiter should be first in line, got %+v", c)
	}
	release(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"})
	if got := st3.Wait(t, 3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("new waiter: %+v", got)
	}
}

// Gate mode B: a parked ticket keeps its place while the agent is away and
// is found again by the retry.
func TestParkedTicketKeepsItsPlace(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Acquire(heavy("s1", "t1"))
	req := heavy("s2", "t2")
	req.Park = true
	st, b := r.Acquire(req)
	if b.State != ipc.Queued {
		t.Fatalf("parked request: %+v", b)
	}
	st.Cancel()
	time.Sleep(150 * time.Millisecond)
	if s := r.State(); s.Queued != 1 {
		t.Fatalf("a parked ticket must stay queued when its caller leaves; queued = %d", s.Queued)
	}
	// Someone else arrives later: it must line up behind the parked ticket.
	_, c := r.Acquire(heavy("s3", "t3"))
	if c.State != ipc.Queued || c.Pos != 2 {
		t.Fatalf("later arrival: %+v, want position 2", c)
	}
	release(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"})
	// The retry (a new tool call of the same session and command) gets the
	// same ticket, already admitted.
	retry := heavy("s2", "t2-retry")
	retry.Park = true
	_, d := r.Acquire(retry)
	if d.State != ipc.Admitted || d.Ticket != b.Ticket {
		t.Fatalf("retry: %+v, want ticket %d admitted", d, b.Ticket)
	}
	// And it is released by the retry's tool call id.
	if ok := release(t, r, ipc.ReleaseReq{Session: "s2", ToolUseID: "t2-retry"}); ok.Note != "finished" {
		t.Errorf("release of the retried call: %q", ok.Note)
	}
}

// DECISIONS.md D-010: the admitted command is recognised by a word of the
// command in a new process tree of the same agent, and the hook process is
// never mistaken for it.
func TestTicketBindsToItsProcessTree(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(110, 100, "swarmtamer", "swarmtamer hook pre-tool-use", 8)
	r.Eventually(2*time.Second, "the agent to be detected", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })

	req := heavy("s1", "t1")
	req.PID, req.Ancestors = 110, []uint32{100}
	_, l := r.Acquire(req)
	if l.State != ipc.Admitted {
		t.Fatalf("acquire: %+v", l)
	}
	// The tool starts the command hidden inside a wrapper shell.
	gap()
	r.Table.Add(120, 100, "cmd.exe", "cmd.exe /d /s /c chcp 65001 & powershell -EncodedCommand AAAA", 4)
	r.Table.Add(121, 120, "powershell.exe", "powershell -EncodedCommand AAAA", 60)
	r.Table.Add(122, 121, "node.exe", `node "C:\Program Files\nodejs\node_modules\npm\bin\npm-cli.js" test`, 400)
	s := r.Eventually(2*time.Second, "the job to bind to the npm tree", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running" && s.Jobs[0].Procs == 3
	})
	j := s.Jobs[0]
	if j.Agent != s.Agents[0].N || j.Mem>>20 != 464 {
		t.Errorf("job %+v: want agent %d and 464 MB", j, s.Agents[0].N)
	}
	for _, m := range s.Agents[0].Members {
		switch m.PID {
		case 110:
			if m.Cat == "job" {
				t.Error("the hook process was bound as the job")
			}
		case 120, 121, 122:
			if m.Cat != "job" || !m.Heavy {
				t.Errorf("pid %d: cat %q heavy %v, want a heavy job member", m.PID, m.Cat, m.Heavy)
			}
		}
	}
	// A process the job starts later belongs to the job too.
	r.Table.Add(123, 122, "node.exe", "node jest-worker", 300)
	r.Eventually(2*time.Second, "the new child to be counted", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].Procs == 4 && s.Jobs[0].Mem>>20 == 764
	})
	// When the tree is gone the job ends by itself and its peak is learned.
	r.Table.Remove(120, 121, 122, 123)
	r.Eventually(2*time.Second, "the job to end with its processes", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 0 && s.Running == 0
	})
	_, again := r.Acquire(heavy("s1", "t2"))
	if again.State != ipc.Admitted {
		t.Fatalf("second run: %+v", again)
	}
	s = r.State()
	if len(s.Jobs) != 1 || s.Jobs[0].EstMB < 764 || s.Jobs[0].EstMB > 900 {
		t.Errorf("the second run should use the learned peak (about 840 MB), got %+v", s.Jobs)
	}
}

func TestUnrecognisedCommandBindsToTheFirstNewTree(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(105, 100, "bash", "bash -c sleep 100", 5) // already running before the ticket
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	gap()
	req := heavy("s1", "t1")
	req.PID, req.Ancestors, req.Tokens = 110, []uint32{100}, []string{"gradle"}
	if _, l := r.Acquire(req); l.State != ipc.Admitted {
		t.Fatalf("acquire: %+v", l)
	}
	gap()
	r.Table.Add(130, 100, "java", "java -jar wrapper.jar", 700)
	s := r.State()
	if len(s.Jobs) != 1 || s.Jobs[0].State != "soft" {
		t.Fatalf("an unrecognised tree must not be bound at once: %+v", s.Jobs)
	}
	s = r.Eventually(3*time.Second, "the fallback bind", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running"
	})
	if s.Jobs[0].Mem>>20 != 700 || s.Jobs[0].Procs != 1 {
		t.Errorf("bound to the wrong tree: %+v", s.Jobs[0])
	}
}

// T-QUE-03 at the contract level.
func TestSoftAdmissionGivesTheSlotBack(t *testing.T) {
	c := cfgSlots(1)
	c.SoftGraceSecs = 1
	r := daemontest.Start(t, c, nil)
	_, a := r.Acquire(heavy("s1", "t1"))
	if a.State != ipc.Admitted {
		t.Fatalf("%+v", a)
	}
	st, b := r.Acquire(heavy("s2", "t2"))
	if b.State != ipc.Queued {
		t.Fatalf("%+v", b)
	}
	// No process ever appears for the first ticket (a permission prompt).
	got := st.Wait(t, 3*time.Second)
	if got.State != ipc.Admitted {
		t.Fatalf("the waiting job should get the returned slot: %+v", got)
	}
	s := r.State()
	if s.Running != 1 || len(s.Jobs) != 2 {
		t.Fatalf("running %d, jobs %+v: want the first ticket still valid without a slot", s.Running, s.Jobs)
	}
	// The first ticket is still there and ends normally when the tool reports back.
	if ok := release(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"}); ok.Note != "finished" {
		t.Errorf("release: %q", ok.Note)
	}
}

func TestBudgetReplacesMachineMemory(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) { o.BudgetMB = 1000 })
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 300)
	r.Table.Add(999, 1, "chrome", "chrome", 5000) // not ours: does not count
	s := r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	if !s.Mem.Budget || s.Mem.Total>>20 != 1000 || s.Mem.Avail>>20 != 700 {
		t.Errorf("budget view: %+v, want 1000 MB total and 700 MB available", s.Mem)
	}
	if s.Level != state.Green {
		t.Errorf("level %s with 70%% of the budget free", s.Level)
	}
	r.Table.SetMem(100, 960)
	s = r.Eventually(2*time.Second, "RED when the budget is nearly used up", func(s *state.Snapshot) bool { return s.Level == state.Red })
	if s.Mem.Avail>>20 != 40 {
		t.Errorf("available %d MB, want 40", s.Mem.Avail>>20)
	}
}

func TestSpawnGateFollowsTheLevel(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	ask := func() ipc.SpawnResp {
		r.D.Tick()
		var resp ipc.SpawnResp
		if err := r.Client.Post("/v1/spawn", ipc.SpawnReq{Type: "general-purpose"}, &resp, 2*time.Second); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp := ask(); !resp.Allow {
		t.Errorf("GREEN: %+v", resp)
	}
	r.Table.SetAvail(1200) // below the ORANGE line of a 16 GB machine
	if resp := ask(); !resp.Wait || resp.Allow || resp.Block {
		t.Errorf("ORANGE: %+v, want wait", resp)
	}
	r.Table.SetAvail(500)
	if resp := ask(); !resp.Block || resp.Reason == "" {
		t.Errorf("RED: %+v, want block with a reason", resp)
	}
}

func TestSpawnIsNotBlockedWhenTurnedOff(t *testing.T) {
	c := cfgSlots(2)
	c.BlockSpawnAtRed = false
	r := daemontest.Start(t, c, nil)
	r.Table.SetAvail(500)
	r.D.Tick()
	var resp ipc.SpawnResp
	if err := r.Client.Post("/v1/spawn", ipc.SpawnReq{}, &resp, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if resp.Block || !resp.Wait {
		t.Errorf("RED with blocking off: %+v, want wait and no block", resp)
	}
}

func TestObserveModeQueuesNothing(t *testing.T) {
	c := cfgSlots(1)
	c.Mode = config.ModeObserve
	r := daemontest.Start(t, c, nil)
	for i := 0; i < 3; i++ {
		_, l := r.Acquire(heavy("s1", "t"))
		if l.State != ipc.Admitted || !l.Observe {
			t.Fatalf("observe mode: %+v", l)
		}
	}
	if s := r.State(); s.Running != 0 || s.Queued != 0 || s.Mode != "observe" {
		t.Errorf("observe mode state: running %d queued %d mode %s", s.Running, s.Queued, s.Mode)
	}
}

func TestSessionEndDropsItsTickets(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Acquire(heavy("s1", "t1"))
	st, b := r.Acquire(heavy("s2", "t2"))
	if b.State != ipc.Queued {
		t.Fatalf("%+v", b)
	}
	if err := r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: "s2"}, Event: "end"}, nil, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := st.Wait(t, 3*time.Second); got.State != ipc.Gone {
		t.Errorf("the waiter of an ended session should be told its ticket is gone, got %+v", got)
	}
	if s := r.State(); s.Queued != 0 || s.Running != 1 {
		t.Errorf("after session end: queued %d running %d", s.Queued, s.Running)
	}
}

// `run` outside any agent: the runner is adopted so its job is tracked.
func TestRunOutsideAnAgentIsAdopted(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	r.Table.Add(200, 1, "swarmtamer", "swarmtamer run -- cargo build", 10)
	req := ipc.AcquireReq{Caller: ipc.Caller{PID: 200}, Source: "run", Class: "build", Cmd: "cargo build", Sig: "cargo build", EstMB: 1536}
	_, l := r.Acquire(req)
	if l.State != ipc.Admitted {
		t.Fatalf("%+v", l)
	}
	gap()
	r.Table.Add(201, 200, "cargo", "cargo build", 900)
	if err := r.Client.Post("/v1/bind", ipc.BindReq{Ticket: l.Ticket, PID: 201, Runner: 200}, nil, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	s := r.Eventually(3*time.Second, "the run job to bind", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running" && s.Jobs[0].Mem>>20 == 900
	})
	if len(s.Agents) != 1 || s.Agents[0].Kind != "adopted" || !strings.HasPrefix(s.Agents[0].Label, "run") {
		t.Errorf("the runner should show as an adopted entry: %+v", s.Agents)
	}
	r.Table.Remove(201)
	release(t, r, ipc.ReleaseReq{Ticket: l.Ticket})
	r.Eventually(2*time.Second, "the job to end", func(s *state.Snapshot) bool { return len(s.Jobs) == 0 })
}

// A tool call that returns while something it started keeps running gives
// its slot back but stays counted.
func TestReleaseWithLiveProcessesReturnsTheSlotOnly(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	req := heavy("s1", "t1")
	req.PID, req.Ancestors = 110, []uint32{100}
	r.Acquire(req)
	gap()
	r.Table.Add(120, 100, "node", "node npm-cli.js run dev", 300)
	r.Eventually(2*time.Second, "bind", func(s *state.Snapshot) bool { return len(s.Jobs) == 1 && s.Jobs[0].State == "running" })
	if ok := release(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"}); !strings.Contains(ok.Note, "still running") {
		t.Errorf("release note %q", ok.Note)
	}
	s := r.State()
	if s.Running != 0 || len(s.Jobs) != 1 || s.Jobs[0].State != "warm" {
		t.Errorf("after release: running %d jobs %+v, want one warm job without a slot", s.Running, s.Jobs)
	}
	r.Table.Remove(120)
	r.Eventually(2*time.Second, "the warm job to end", func(s *state.Snapshot) bool { return len(s.Jobs) == 0 })
}

func TestOnlyOneDaemonPerStateDirectory(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	_, err := daemon.New(daemon.Options{Paths: r.Paths, Cfg: config.Default(), Sampler: daemontest.NewTable()})
	if err != daemon.ErrAlreadyRunning {
		t.Fatalf("a second daemon on the same state directory: err = %v, want ErrAlreadyRunning", err)
	}
	// The first one is unharmed: its endpoint still answers.
	if _, err := ipc.Dial(r.Paths); err != nil {
		t.Errorf("the running daemon stopped answering: %v", err)
	}
}

func TestStateFilesAreWrittenAndCleanedUp(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(r.Paths.File("state.json")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("state.json was not published within 4 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	var ev []ipc.Event
	if err := r.Client.Post("/v1/shutdown", ipc.ShutdownReq{Reason: "test"}, nil, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(4 * time.Second)
	for {
		_, e1 := os.Stat(r.Paths.File(ipc.EndpointFile))
		_, e2 := os.Stat(r.Paths.File("state.json"))
		if os.IsNotExist(e1) && os.IsNotExist(e2) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after shutdown: endpoint.json err=%v state.json err=%v, want both removed", e1, e2)
		}
		time.Sleep(50 * time.Millisecond)
	}
	b, err := os.ReadFile(r.Paths.File("events.jsonl"))
	if err != nil || !strings.Contains(string(b), `"ev":"start"`) || !strings.Contains(string(b), `"ev":"stop"`) {
		t.Errorf("events.jsonl should record start and stop: %v\n%s", err, b)
	}
	_ = ev
}

// sinceBoot is a process clock like the one Linux has: it counts from the
// machine's start, not from 1970.
func sinceBoot() func() int64 {
	boot := time.Now().Add(-37 * time.Hour)
	return func() int64 { return int64(time.Since(boot)) }
}

// Regression (DECISIONS.md D-021): on Linux a start stamp counts from boot in
// steps of 10 ms. Read against the wall clock, every job looked older than its
// own admission, so no ticket ever bound and no job was ever shown running
// (T-QUE-02 on WSL, gate attempt 3).
func TestBindingUsesTheProcessClock(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) {
		o.Sampler.(*daemontest.Table).SetClock(sinceBoot(), 10*time.Millisecond)
	})
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	s := r.Eventually(2*time.Second, "the agent to be detected", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	if age := time.Now().Unix() - s.Agents[0].Started; age < 0 || age > 10 {
		t.Errorf("the agent is shown as started %d s ago; it was started just now", age)
	}
	req := heavy("s1", "t1")
	req.PID, req.Ancestors = 110, []uint32{100}
	if _, l := r.Acquire(req); l.State != ipc.Admitted {
		t.Fatalf("acquire: %+v", l)
	}
	// No pause: the command starts in the same 10 ms step as its admission.
	r.Table.Add(120, 100, "node", "node npm-cli.js test", 400)
	r.Eventually(2*time.Second, "the job to bind to the npm process", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running" && s.Jobs[0].Procs == 1
	})
}

// Regression (D-021): a start stamp is rounded down, so a command started
// right after its admission can carry a stamp just below the admission's
// reading. It is still the command; anything a whole step older is not.
func TestBindingAllowsForCoarseStartStamps(t *testing.T) {
	const step = int64(10 * time.Millisecond)
	for _, tc := range []struct {
		name   string
		tokens []string
		wait   time.Duration
	}{
		{"recognised command", []string{"npm"}, 2 * time.Second},
		{"unrecognised command", []string{"gradle"}, 4 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var clock atomic.Int64
			clock.Store(500*step + 7) // 7 ns into a step
			r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) {
				o.Sampler.(*daemontest.Table).SetClock(clock.Load, time.Duration(step))
			})
			r.Table.AddAt(100*step, 100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
			// Started two steps before the admission: too old to be the command.
			r.Table.AddAt(498*step, 105, 100, "node", "node npm-cli.js run watch", 30)
			r.Eventually(2*time.Second, "the agent to be detected", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })

			req := heavy("s1", "t1")
			req.PID, req.Ancestors, req.Tokens = 110, []uint32{100}, tc.tokens
			if _, l := r.Acquire(req); l.State != ipc.Admitted {
				t.Fatalf("acquire: %+v", l)
			}
			clock.Add(2) // the command starts 2 ns later and is stamped 7+2 ns early
			if p := r.Table.Add(120, 100, "node", "node npm-cli.js test", 400); p.Create != 500*step {
				t.Fatalf("test setup: start stamp %d, want %d", p.Create, 500*step)
			}
			s := r.Eventually(tc.wait, "the job to bind", func(s *state.Snapshot) bool {
				return len(s.Jobs) == 1 && s.Jobs[0].State == "running"
			})
			if s.Jobs[0].Procs != 1 || s.Jobs[0].Mem>>20 != 400 {
				t.Errorf("bound to the wrong process: %+v", s.Jobs[0])
			}
			for _, m := range s.Agents[0].Members {
				if m.PID == 105 && m.Cat == "job" {
					t.Error("a process that started before the admission was taken for the command")
				}
			}
		})
	}
}
