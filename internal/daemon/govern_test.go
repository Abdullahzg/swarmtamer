package daemon_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// These tests run a real daemon against an invented process table and a fake
// operating system (actuate.Fake): they prove what the governor decides and
// asks for. The real system calls are tested in internal/actuate, and the
// whole thing on real processes in test/l3.

const (
	orangeMB = 1200 // below the ORANGE line of a 16 GB machine (1638 MB)
	redMB    = 500  // below the RED line (819 MB)
	calmMB   = 8000
)

// quick shortens the 5 s waits of the ladder and of recovery.
func quick(o *daemon.Options) { o.Settle = 150 * time.Millisecond }

func govCfg() config.Config {
	c := cfgSlots(3)
	c.HeavyDetectMB = 100
	return c
}

// tree is a process tree under an agent, as the test put it in the table.
type tree struct {
	procs []sample.ProcID // parents before children
}

func (tr tree) all() []sample.ProcID { return tr.procs }

// addAgent puts a fake agent in the table and waits until it is tracked.
func addAgent(r *daemontest.Rig, pid uint32, name string) sample.ProcID {
	r.T.Helper()
	p := r.Table.Add(pid, 1, "swarmtamer-sim", "swarmtamer-sim agent --name "+name, 20)
	r.Eventually(2*time.Second, "agent "+name+" to be tracked", func(s *state.Snapshot) bool {
		for _, a := range s.Agents {
			if a.RootPID == pid {
				return true
			}
		}
		return false
	})
	return p.ID()
}

// addHeavy puts a two-process tree under an agent that is big enough to be
// labelled heavy, and waits for the label. Trees added later are newer.
func addHeavy(r *daemontest.Rig, agent, pid uint32, cmd string) tree {
	r.T.Helper()
	gap()
	sh := r.Table.Add(pid, agent, "bash", "bash -c "+cmd, 4)
	work := r.Table.Add(pid+1, pid, strings.Fields(cmd)[0], cmd, 300)
	r.Eventually(2*time.Second, cmd+" to be labelled heavy", func(s *state.Snapshot) bool {
		for _, a := range s.Agents {
			for _, m := range a.Members {
				if m.PID == pid+1 && m.Cat == "job" && m.Heavy {
					return true
				}
			}
		}
		return false
	})
	return tree{procs: []sample.ProcID{sh.ID(), work.ID()}}
}

func idOf(p sample.Proc) sample.ProcID { return p.ID() }

func suspended(r *daemontest.Rig, ids ...sample.ProcID) int {
	n := 0
	for _, id := range ids {
		if r.Fake.Suspended(id) {
			n++
		}
	}
	return n
}

func events(t *testing.T, r *daemontest.Rig, kind string) []ipc.Event {
	t.Helper()
	var all, out []ipc.Event
	if err := r.Client.Post("/v1/events", ipc.EventsReq{N: 500}, &all, 2*time.Second); err != nil {
		t.Fatalf("events: %v", err)
	}
	for _, e := range all {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func journalOnDisk(r *daemontest.Rig) bool {
	_, err := os.Stat(r.Paths.File(actuate.JournalFile))
	return err == nil
}

// order returns the position of each id in the list of calls of one kind.
func position(ids []sample.ProcID, id sample.ProcID) int {
	for i, x := range ids {
		if x == id {
			return i
		}
	}
	return -1
}

// T-PRI-01 at the decision level: work processes get lowered priority; the
// agent root, the harness, interactive shells and our own commands do not.
func TestWorkPriorityIsLowered(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	root := addAgent(r, 100, "a1")
	conhost := idOf(r.Table.Add(105, 100, "conhost.exe", "conhost.exe 0x4", 5))
	hook := idOf(r.Table.Add(110, 100, "swarmtamer", "swarmtamer hook pre-tool-use", 8))
	sh := idOf(r.Table.Add(120, 100, "bash", "bash -c sleep 100", 4))
	work := idOf(r.Table.Add(121, 120, "sleep", "sleep 100", 1))
	typed := idOf(r.Table.Add(130, 100, "bash", "bash", 4)) // a shell a person types in
	under := idOf(r.Table.Add(131, 130, "python", "python train.py", 50))

	r.Eventually(2*time.Second, "the work processes to be lowered", func(*state.Snapshot) bool {
		return r.Fake.Lowered(sh) && r.Fake.Lowered(work) && r.Fake.Lowered(under)
	})
	for i := 0; i < 5; i++ {
		r.State()
	}
	for name, id := range map[string]sample.ProcID{"the agent root": root, "the console host": conhost, "our own hook": hook, "the interactive shell": typed} {
		if r.Fake.Lowered(id) {
			t.Errorf("%s had its priority lowered", name)
		}
	}
	if n := len(r.Fake.Did(actuate.Lower)); n != 3 {
		t.Errorf("%d priority changes, want exactly 3 (each process once)", n)
	}
	for _, c := range r.Fake.Calls() {
		if c.Action != actuate.Lower {
			t.Errorf("unexpected %s on pid %d at GREEN", c.Action, c.ID.PID)
		}
		if c.Idle {
			t.Errorf("balanced mode must use below-normal, not idle (pid %d)", c.ID.PID)
		}
	}
}

func TestBackgroundModeUsesTheLowestPriority(t *testing.T) {
	c := govCfg()
	c.Mode = config.ModeBackground
	r := daemontest.Start(t, c, nil)
	addAgent(r, 100, "a1")
	sh := idOf(r.Table.Add(120, 100, "bash", "bash -c sleep 100", 4))
	r.Eventually(2*time.Second, "the work process to be lowered", func(*state.Snapshot) bool { return r.Fake.Lowered(sh) })
	if calls := r.Fake.Calls(); len(calls) != 1 || !calls[0].Idle {
		t.Fatalf("calls %+v, want one idle-priority change", calls)
	}
}

func TestLowerPriorityCanBeTurnedOff(t *testing.T) {
	c := govCfg()
	c.LowerPriority = false
	r := daemontest.Start(t, c, nil)
	addAgent(r, 100, "a1")
	r.Table.Add(120, 100, "bash", "bash -c sleep 100", 4)
	for i := 0; i < 5; i++ {
		r.State()
	}
	if calls := r.Fake.Calls(); len(calls) != 0 {
		t.Fatalf("lower_priority is off, yet: %+v", calls)
	}
}

// Observe mode shows everything and does nothing, whatever the pressure.
func TestObserveModeTouchesNothing(t *testing.T) {
	c := govCfg()
	c.Mode = config.ModeObserve
	r := daemontest.Start(t, c, quick)
	addAgent(r, 100, "a1")
	r.Table.Add(120, 100, "bash", "bash -c make", 4)
	r.Table.Add(121, 120, "make", "make", 900)
	r.Table.Add(130, 100, "bash", "bash -c cargo build", 4)
	r.Table.Add(131, 130, "cargo", "cargo build", 900)
	r.Table.SetAvail(redMB)
	r.Eventually(2*time.Second, "RED", func(s *state.Snapshot) bool { return s.Level == state.Red })
	for i := 0; i < 5; i++ {
		r.State()
	}
	if calls := r.Fake.Calls(); len(calls) != 0 {
		t.Fatalf("observe mode acted on processes: %+v", calls)
	}
	if s := r.State(); len(s.Jobs) != 0 || s.Frozen != 0 {
		t.Fatalf("observe mode: jobs %+v frozen %d", s.Jobs, s.Frozen)
	}
}

// T-DET-01 at the decision level: a tree nobody asked a slot for is labelled
// heavy once it is large, and from then on it is governed: it holds a slot.
func TestHeavyTreeIsDetected(t *testing.T) {
	r := daemontest.Start(t, func() config.Config { c := govCfg(); c.Slots = int64(1); return c }(), nil)
	addAgent(r, 100, "a1")
	r.Table.Add(120, 100, "bash", "bash -c python train.py", 4)
	r.Table.Add(121, 120, "python", "python train.py", 60)
	for i := 0; i < 3; i++ {
		if s := r.State(); len(s.Jobs) != 0 {
			t.Fatalf("a 64 MB tree is not heavy (threshold 100 MB): %+v", s.Jobs)
		}
	}
	t0 := time.Now()
	r.Table.SetMem(121, 400)
	s := r.Eventually(3*time.Second, "the tree to be labelled heavy", func(s *state.Snapshot) bool { return len(s.Jobs) == 1 })
	if took := time.Since(t0); took > 3*time.Second {
		t.Errorf("labelled after %v, want within 3 s", took)
	}
	j := s.Jobs[0]
	if !j.Detected || j.State != "running" || j.Procs != 2 || j.Class != "detected" || s.Running != 1 {
		t.Fatalf("job %+v, running %d: want one detected running job of 2 processes holding a slot", j, s.Running)
	}
	if strings.Contains(j.Cmd, "train.py") && !strings.HasPrefix(j.Cmd, "python") {
		t.Errorf("command label %q", j.Cmd)
	}
	if ev := events(t, r, "detect"); len(ev) != 1 || ev[0].Job != j.ID || ev[0].PID != 120 {
		t.Errorf("detect events: %+v", ev)
	}
	// It is governed: with one slot, a gated job waits behind it.
	st, l := r.Acquire(heavy("s1", "t1"))
	if l.State != ipc.Queued {
		t.Fatalf("a gated job should wait behind the detected one, got %+v", l)
	}
	r.Table.Remove(120, 121)
	if got := st.Wait(t, 3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("after the detected job ended: %+v", got)
	}
}

// A tree that belongs to an admitted ticket is matched with it, not
// "detected", however large it is.
func TestGatedTreeIsNotCalledDetected(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	req := heavy("s1", "t1")
	req.PID, req.Ancestors = 110, []uint32{100}
	if _, l := r.Acquire(req); l.State != ipc.Admitted {
		t.Fatalf("acquire: %+v", l)
	}
	gap()
	r.Table.Add(120, 100, "bash", "bash -c npm test", 4)
	r.Table.Add(121, 120, "node", "node npm test", 900)
	s := r.Eventually(3*time.Second, "the job to bind", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running"
	})
	if s.Jobs[0].Detected || s.Jobs[0].Class != "test" {
		t.Fatalf("job %+v: want the gated job, not a detected one", s.Jobs[0])
	}
}

// T-FRZ-01 and T-LAD-02 at the decision level: under ORANGE the newest heavy
// trees are frozen (children before parents, journal first) until one runs;
// when pressure eases they are thawed oldest first, one at a time.
func TestOrangeFreezesNewestAndRecoveryThawsOldest(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	a := addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	c := addHeavy(r, 100, 400, "pytest -n 8")
	if n := len(r.Fake.Did(actuate.Freeze)); n != 0 || journalOnDisk(r) {
		t.Fatalf("GREEN: %d freezes, journal on disk %v", n, journalOnDisk(r))
	}

	// The journal must name a process before it is frozen.
	r.Fake.Before = func(call actuate.Call) {
		if call.Action != actuate.Freeze {
			return
		}
		seen := actuate.New(actuate.Options{Journal: r.Paths.File(actuate.JournalFile), Backend: &actuate.Fake{}, Self: 1})
		if !seen.Frozen(call.ID) {
			t.Errorf("pid %d is being frozen and the journal on disk does not list it", call.ID.PID)
		}
	}
	r.Table.SetAvail(orangeMB)
	s := r.Eventually(2*time.Second, "the two newest jobs to be frozen", func(s *state.Snapshot) bool {
		return s.Level == state.Orange && s.Frozen == 2
	})
	if suspended(r, a.all()...) != 0 || suspended(r, b.all()...) != 2 || suspended(r, c.all()...) != 2 {
		t.Fatalf("frozen: a %d, b %d, c %d; want the oldest job running and the other two frozen",
			suspended(r, a.all()...), suspended(r, b.all()...), suspended(r, c.all()...))
	}
	froze := r.Fake.Did(actuate.Freeze)
	want := []sample.ProcID{c.procs[1], c.procs[0], b.procs[1], b.procs[0]}
	if len(froze) != 4 {
		t.Fatalf("freeze calls %v, want 4", froze)
	}
	for i := range want {
		if froze[i] != want[i] {
			t.Fatalf("freeze order %v, want newest job first and children before parents: %v", froze, want)
		}
	}
	if n := len(r.Fake.Did(actuate.Trim)); n != 4 {
		t.Errorf("%d trims, want the 4 frozen processes trimmed", n)
	}
	frozenJobs := 0
	for _, j := range s.Jobs {
		if j.State == "frozen" {
			frozenJobs++
		}
	}
	if frozenJobs != 2 || s.Running != 3 {
		t.Errorf("state: %d frozen jobs, %d holding slots; want 2 and 3 (a frozen job keeps its slot)", frozenJobs, s.Running)
	}
	for _, ag := range s.Agents {
		for _, m := range ag.Members {
			wantFrozen := m.PID >= 300 && m.PID <= 401
			if m.Frozen != wantFrozen {
				t.Errorf("state: pid %d frozen=%v, want %v", m.PID, m.Frozen, wantFrozen)
			}
		}
	}
	if ev := events(t, r, "freeze"); len(ev) != 2 || ev[0].Level != state.Orange {
		t.Errorf("freeze events: %+v", ev)
	}
	if !journalOnDisk(r) {
		t.Error("no journal on disk while processes are frozen")
	}

	// A process a frozen tree started just before it stopped is frozen too.
	late := idOf(r.Table.Add(402, 401, "python", "python -m pytest worker", 50))
	r.Eventually(2*time.Second, "the late child to be frozen", func(*state.Snapshot) bool { return r.Fake.Suspended(late) })

	// A frozen process that exits leaves the journal.
	r.Table.Remove(301)
	r.Eventually(2*time.Second, "the exited process to leave the journal", func(*state.Snapshot) bool {
		seen := actuate.New(actuate.Options{Journal: r.Paths.File(actuate.JournalFile), Backend: &actuate.Fake{}, Self: 1})
		return !seen.Frozen(b.procs[1]) && seen.Frozen(b.procs[0])
	})

	// Recovery.
	r.Fake.Reset()
	r.Table.SetAvail(calmMB)
	r.Eventually(5*time.Second, "everything to be thawed", func(s *state.Snapshot) bool { return s.Frozen == 0 })
	thawed := r.Fake.Did(actuate.Thaw)
	wantThaw := []sample.ProcID{b.procs[0], c.procs[0], c.procs[1], late}
	if len(thawed) != len(wantThaw) {
		t.Fatalf("thaw calls %v, want %v", thawed, wantThaw)
	}
	for i := range wantThaw {
		if thawed[i] != wantThaw[i] {
			t.Fatalf("thaw order %v, want the older job first and parents before children: %v", thawed, wantThaw)
		}
	}
	if n := len(r.Fake.AnySuspended()); n != 0 {
		t.Errorf("%d processes still frozen", n)
	}
	if journalOnDisk(r) {
		t.Error("the journal is still on disk after everything was thawed")
	}
	if n := len(r.Fake.Did(actuate.Freeze)) + len(r.Fake.Did(actuate.Kill)); n != 0 {
		t.Errorf("recovery froze or ended something (%d calls)", n)
	}
	ev := events(t, r, "thaw")
	if len(ev) != 2 {
		t.Fatalf("thaw events: %+v", ev)
	}
	if gapMs := ev[1].T.Sub(ev[0].T).Milliseconds(); gapMs < 140 {
		t.Errorf("the two thaws were %d ms apart, want them staggered by the settle time (150 ms here, 5 s shipped)", gapMs)
	}
}

// RED freezes every tree but the oldest heavy job, light trees included.
// Nothing is ended (kill_on_red is off) and interactive shells are left alone.
func TestRedFreezesEverythingButTheOldestJob(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	a := addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	gap()
	lightSh := idOf(r.Table.Add(500, 100, "bash", "bash -c git status", 4))
	light := idOf(r.Table.Add(501, 500, "git", "git status", 10))
	typed := idOf(r.Table.Add(600, 100, "bash", "bash", 4))
	under := idOf(r.Table.Add(601, 600, "vim", "vim notes.txt", 20))

	r.Table.SetAvail(redMB)
	r.Eventually(2*time.Second, "RED with everything else frozen", func(s *state.Snapshot) bool {
		return s.Level == state.Red && suspended(r, b.all()...) == 2 && r.Fake.Suspended(light) && r.Fake.Suspended(lightSh) && r.Fake.Suspended(under)
	})
	if suspended(r, a.all()...) != 0 {
		t.Error("the oldest heavy job was frozen at RED")
	}
	if r.Fake.Suspended(typed) {
		t.Error("an interactive shell was frozen")
	}
	if n := len(r.Fake.Did(actuate.Kill)); n != 0 {
		t.Fatalf("kill_on_red is off, yet %d processes were ended", n)
	}
	if s := r.State(); s.Frozen != 3 {
		t.Errorf("state says %d frozen, want 3 (one heavy job and two light trees)", s.Frozen)
	}

	// Back to ORANGE: light trees run again at once; the second job waits.
	r.Table.SetAvail(1400)
	r.Eventually(3*time.Second, "ORANGE with the light trees thawed", func(s *state.Snapshot) bool {
		return s.Level == state.Orange && !r.Fake.Suspended(light) && !r.Fake.Suspended(lightSh) && !r.Fake.Suspended(under)
	})
	if suspended(r, b.all()...) != 2 || suspended(r, a.all()...) != 0 {
		t.Errorf("at ORANGE: a %d frozen, b %d frozen; want job b still frozen", suspended(r, a.all()...), suspended(r, b.all()...))
	}
}

// Safety rule S11: with the owner's opt-in the newest heavy job is ended at
// RED, through the choke point, and nothing else is.
func TestKillOnRedEndsTheNewestHeavyJob(t *testing.T) {
	c := govCfg()
	c.KillOnRed = true
	r := daemontest.Start(t, c, quick)
	root := addAgent(r, 100, "a1")
	a := addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetAvail(redMB)
	r.Eventually(2*time.Second, "the newest job to be ended", func(*state.Snapshot) bool {
		return r.Fake.Killed(b.procs[0]) && r.Fake.Killed(b.procs[1])
	})
	if got := r.Fake.Did(actuate.Kill); len(got) != 2 || got[0] != b.procs[0] || got[1] != b.procs[1] {
		t.Errorf("kill calls %v, want the newest job's two processes, parent first", got)
	}
	if r.Fake.Killed(a.procs[0]) || r.Fake.Killed(a.procs[1]) || r.Fake.Killed(root) {
		t.Error("something other than the newest heavy job was ended")
	}
	if ev := events(t, r, "kill"); len(ev) != 1 || !strings.Contains(ev[0].Note, "kill_on_red") {
		t.Errorf("kill events: %+v", ev)
	}
	r.Table.Remove(300, 301)
	r.Eventually(2*time.Second, "the ended job to leave the list", func(s *state.Snapshot) bool { return len(s.Jobs) == 1 })
}

// T-FRZ-02 at the decision level: under lasting ORANGE no job stays frozen
// past max_freeze_secs; the jobs take turns.
func TestNoJobStaysFrozenPastTheLimit(t *testing.T) {
	c := govCfg()
	c.MaxFreezeSecs = 1
	r := daemontest.Start(t, c, quick)
	addAgent(r, 100, "a1")
	a := addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "one job frozen", func(s *state.Snapshot) bool { return s.Frozen == 1 })

	since := map[string]time.Time{}
	longest := map[string]time.Duration{}
	turns := map[string]int{}
	was := map[string]bool{}
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		r.D.Tick()
		now := time.Now()
		for name, tr := range map[string]tree{"a": a, "b": b} {
			fr := suspended(r, tr.all()...) > 0
			if fr && !was[name] {
				since[name] = now
			}
			if fr {
				if d := now.Sub(since[name]); d > longest[name] {
					longest[name] = d
				}
			}
			if !fr && was[name] {
				turns[name]++
			}
			was[name] = fr
		}
		if suspended(r, a.all()...) > 0 && suspended(r, b.all()...) > 0 {
			t.Fatal("both jobs frozen at ORANGE: one must always run")
		}
		time.Sleep(15 * time.Millisecond)
	}
	for _, name := range []string{"a", "b"} {
		if longest[name] >= time.Second {
			t.Errorf("job %s stayed frozen for %v, limit 1 s", name, longest[name])
		}
		if turns[name] < 2 {
			t.Errorf("job %s was thawed %d times in 4 s, want the jobs to take turns", name, turns[name])
		}
	}
}

// Freezing a job on Windows also trims it: its memory leaves RAM and the
// machine looks roomy again. That room is spoken for. A governor that forgot
// would thaw the job, watch its memory come back, and freeze it again, over
// and over, paging gigabytes out and in every few seconds.
func TestTrimmedMemoryIsHeldForTheFrozenJob(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	a := addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetMem(201, 3000)
	r.Table.SetMem(301, 3000)
	r.Eventually(2*time.Second, "the governor to see both jobs at 3 GB", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 2 && s.Jobs[0].Mem>>20 >= 3000 && s.Jobs[1].Mem>>20 >= 3000
	})
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "the newer job to be frozen", func(s *state.Snapshot) bool {
		return s.Frozen == 1 && suspended(r, b.all()...) == 2
	})

	// What the trim does: the frozen job's memory is out of RAM and counts as
	// available. Nothing has finished; the pressure is only hidden.
	r.Table.SetMem(300, 1)
	r.Table.SetMem(301, 2)
	r.Table.SetAvail(orangeMB + 3000)
	end := time.Now().Add(1500 * time.Millisecond) // ten settle times
	var last *state.Snapshot
	for time.Now().Before(end) {
		last = r.State()
		if suspended(r, b.all()...) != 2 || last.Frozen != 1 {
			t.Fatalf("the frozen job was thawed into memory that is not there (frozen %d, level %s, available %d MB)",
				last.Frozen, last.Level, last.Mem.Avail>>20)
		}
		if suspended(r, a.all()...) != 0 {
			t.Fatal("the running job was frozen")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if held := last.Mem.Held >> 20; held < 2900 || held > 3100 {
		t.Errorf("state says %d MB is held for frozen jobs, want about 3000", held)
	}
	if n := len(events(t, r, "thaw")); n != 0 {
		t.Errorf("%d thaws while nothing had finished", n)
	}
	// A new heavy command must not be handed the room either.
	st, l := r.Acquire(heavy("s1", "t1"))
	if l.State != ipc.Queued {
		t.Fatalf("a new heavy job was let through into held memory: %+v", l)
	}
	st.Cancel()

	// The older job finishes: now there is real room, and the frozen job runs.
	r.Table.Remove(200, 201)
	r.Table.SetAvail(orangeMB + 6000)
	r.Eventually(3*time.Second, "the frozen job to be thawed", func(s *state.Snapshot) bool {
		return s.Frozen == 0 && suspended(r, b.all()...) == 0
	})
	// Its memory comes back, and it is left alone.
	r.Table.SetMem(300, 4)
	r.Table.SetMem(301, 3000)
	r.Table.SetAvail(orangeMB + 3000)
	for i := 0; i < 20; i++ {
		if s := r.State(); s.Frozen != 0 || s.Level == state.Orange || s.Level == state.Red {
			t.Fatalf("after recovery: frozen %d, level %s", s.Frozen, s.Level)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s := r.State(); s.Mem.Held != 0 {
		t.Errorf("%d MB still held after the job got its memory back", s.Mem.Held>>20)
	}
}

// RED is always the real reading. Memory a just-thawed job is still taking
// back counts against the level, but only up to ORANGE: a figure the governor
// worked out must never freeze the whole machine's work or end a job.
func TestReturningMemoryNeverCausesRed(t *testing.T) {
	c := govCfg()
	c.KillOnRed = true
	r := daemontest.Start(t, c, func(o *daemon.Options) { o.Settle = 400 * time.Millisecond })
	addAgent(r, 100, "a1")
	addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetMem(301, 6000)
	r.Eventually(2*time.Second, "the governor to see the job at 6 GB", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 2 && s.Jobs[1].Mem>>20 >= 6000
	})
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "the newer job to be frozen", func(s *state.Snapshot) bool { return suspended(r, b.all()...) == 2 })
	r.Table.SetMem(301, 2) // trimmed
	r.Table.Remove(200, 201)
	r.Table.SetAvail(12000)
	r.Eventually(3*time.Second, "the job to be thawed once the other finished", func(s *state.Snapshot) bool { return s.Frozen == 0 })
	// It has not touched its memory yet, and something else takes the room:
	// 6 GB still to come back against 2 GB available.
	r.Table.SetAvail(2000)
	sawHeld := false
	for i := 0; i < 20; i++ {
		s := r.State()
		if s.Level == state.Red {
			t.Fatalf("pass %d: RED with %d MB really available", i, s.Mem.Avail>>20)
		}
		sawHeld = sawHeld || s.Mem.Held>>20 > 5000
		time.Sleep(10 * time.Millisecond)
	}
	if !sawHeld {
		t.Error("the returning memory was never counted")
	}
	if n := len(r.Fake.Did(actuate.Kill)); n != 0 {
		t.Fatalf("%d processes ended", n)
	}
	// The real reading does reach RED.
	r.Table.SetAvail(redMB)
	r.Eventually(2*time.Second, "RED on the real reading", func(s *state.Snapshot) bool { return s.Level == state.Red })
}

// Safety rule S12: a governor that stops leaves nothing frozen.
func TestStoppingThawsEverything(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "a job frozen", func(*state.Snapshot) bool { return suspended(r, b.all()...) == 2 })
	if !journalOnDisk(r) {
		t.Fatal("no journal while frozen")
	}
	r.Stop()
	if left := r.Fake.AnySuspended(); len(left) != 0 {
		t.Fatalf("the governor stopped and left %v frozen", left)
	}
	if journalOnDisk(r) {
		t.Fatal("the journal is still on disk after a clean stop")
	}
}

// `thaw --all`: everything runs again and nothing is frozen again for a while,
// even though the pressure is still there.
func TestThawAllRequest(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "a job frozen", func(*state.Snapshot) bool { return suspended(r, b.all()...) == 2 })

	var resp ipc.ThawResp
	if err := r.Client.Post("/v1/thaw", struct{}{}, &resp, 2*time.Second); err != nil {
		t.Fatalf("thaw: %v", err)
	}
	if resp.Thawed != 2 || resp.HoldSecs < 30 || len(resp.Errors) != 0 {
		t.Fatalf("response %+v, want 2 processes thawed and a hold", resp)
	}
	for i := 0; i < 20; i++ {
		s := r.State()
		if s.Frozen != 0 || len(r.Fake.AnySuspended()) != 0 {
			t.Fatalf("frozen again %d passes after thaw --all (state %d, processes %v)", i, s.Frozen, r.Fake.AnySuspended())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if journalOnDisk(r) {
		t.Error("journal still on disk")
	}
}

// T-CHA-01 at the decision level: a governor that starts and finds a journal
// from one that died thaws what it lists before doing anything else.
func TestNewGovernorThawsWhatTheLastOneLeft(t *testing.T) {
	left := `{"v":1,"frozen":[{"pid":300,"create":3000,"name":"bash"},{"pid":301,"create":3010,"name":"cargo"}]}`
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) {
		if err := o.Paths.EnsureState(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(o.Paths.File(actuate.JournalFile), []byte(left), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	got := r.Fake.Did(actuate.Thaw)
	if len(got) != 2 || got[0] != (sample.ProcID{PID: 300, Create: 3000}) || got[1] != (sample.ProcID{PID: 301, Create: 3010}) {
		t.Fatalf("thaw calls at start: %v, want the two processes the journal lists, parent first", got)
	}
	if journalOnDisk(r) {
		t.Fatal("the journal is still on disk")
	}
	if ev := events(t, r, "thaw-all"); len(ev) != 1 {
		t.Errorf("thaw-all events: %+v", ev)
	}
}

// A process the system will not let us freeze does not stop the rest of its
// tree from being frozen, and is not retried on every pass.
func TestRefusedProcessIsLeftAlone(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Fake.OtherUser[301] = true // say, started elevated
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "the rest of the job to be frozen", func(*state.Snapshot) bool { return r.Fake.Suspended(b.procs[0]) })
	for i := 0; i < 10; i++ {
		r.State()
	}
	if r.Fake.Suspended(b.procs[1]) {
		t.Fatal("another user's process was frozen")
	}
	seen := actuate.New(actuate.Options{Journal: r.Paths.File(actuate.JournalFile), Backend: &actuate.Fake{}, Self: 1})
	if seen.Frozen(b.procs[1]) || !seen.Frozen(b.procs[0]) {
		t.Fatalf("journal: refused process listed %v, frozen process listed %v", seen.Frozen(b.procs[1]), seen.Frozen(b.procs[0]))
	}
}

// T-LEFT-01 at the decision level: what outlives its agent is listed, and
// `reap --yes` ends exactly that.
func TestReapEndsOnlyLeftovers(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	addAgent(r, 200, "a2")
	orphanSh := idOf(r.Table.Add(120, 100, "bash", "bash -c npm run dev", 4))
	orphan := idOf(r.Table.Add(121, 120, "node", "node dev-server.js", 80))
	other := idOf(r.Table.Add(220, 200, "bash", "bash -c sleep 100", 4))
	r.Eventually(2*time.Second, "both trees to be tracked", func(s *state.Snapshot) bool {
		n := 0
		for _, a := range s.Agents {
			n += len(a.Members)
		}
		return n == 5
	})

	reap := func(yes bool) ipc.ReapResp {
		t.Helper()
		var resp ipc.ReapResp
		if err := r.Client.Post("/v1/reap", ipc.ReapReq{Yes: yes}, &resp, 2*time.Second); err != nil {
			t.Fatalf("reap: %v", err)
		}
		return resp
	}
	if resp := reap(true); len(resp.Procs) != 0 || resp.Ended != 0 {
		t.Fatalf("no agent has exited, yet reap lists %+v", resp)
	}

	r.Table.Remove(100) // the first agent exits; its dev server lives on
	s := r.Eventually(6*time.Second, "the survivors to be listed as leftovers", func(s *state.Snapshot) bool { return len(s.Leftovers) == 2 })
	if s.LeftoverMem>>20 != 84 {
		t.Errorf("leftover memory %d MB, want 84", s.LeftoverMem>>20)
	}
	list := reap(false)
	if len(list.Procs) != 2 || list.Ended != 0 || list.Procs[0].PID != 120 || list.Procs[1].PID != 121 {
		t.Fatalf("reap without --yes: %+v, want the two leftovers listed and nothing ended", list)
	}
	if n := len(r.Fake.Did(actuate.Kill)); n != 0 {
		t.Fatalf("listing ended %d processes", n)
	}
	done := reap(true)
	if done.Ended != 2 || !r.Fake.Killed(orphanSh) || !r.Fake.Killed(orphan) {
		t.Fatalf("reap --yes: %+v", done)
	}
	if got := r.Fake.Did(actuate.Kill); len(got) != 2 {
		t.Fatalf("kill calls %v, want exactly the two leftovers", got)
	}
	if r.Fake.Killed(other) {
		t.Fatal("reap ended a process of a live agent")
	}
}

// A person who answers yes to a list ends that list: not what turned up
// after it was printed, and not a newer process that got a listed pid.
func TestReapEndsOnlyWhatWasConfirmed(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	shell := idOf(r.Table.Add(120, 100, "bash", "bash -c npm run dev", 4))
	server := idOf(r.Table.Add(121, 120, "node", "node dev-server.js", 80))
	r.Eventually(2*time.Second, "the tree to be tracked", func(s *state.Snapshot) bool {
		return len(s.Agents) == 1 && len(s.Agents[0].Members) == 3
	})
	r.Table.Remove(100)
	r.Eventually(6*time.Second, "the survivors to be listed as leftovers", func(s *state.Snapshot) bool { return len(s.Leftovers) == 2 })

	reap := func(req ipc.ReapReq) ipc.ReapResp {
		t.Helper()
		var resp ipc.ReapResp
		if err := r.Client.Post("/v1/reap", req, &resp, 2*time.Second); err != nil {
			t.Fatalf("reap: %v", err)
		}
		return resp
	}
	list := reap(ipc.ReapReq{})
	if len(list.Procs) != 2 || list.Procs[1].PID != 121 || list.Procs[1].Create != server.Create || list.Procs[1].Create == 0 {
		t.Fatalf("the list must name each process by pid and start stamp: %+v", list)
	}

	reused := reap(ipc.ReapReq{Yes: true, Only: []ipc.ReapID{{PID: 121, Create: server.Create + 1}}})
	if reused.Ended != 0 || len(r.Fake.Did(actuate.Kill)) != 0 {
		t.Fatalf("a pid with another start stamp is another process, yet: %+v, kills %v", reused, r.Fake.Did(actuate.Kill))
	}
	if n := len(events(t, r, "reap")); n != 0 {
		t.Errorf("%d reap entries in the log after a round that ended nothing", n)
	}

	done := reap(ipc.ReapReq{Yes: true, Only: []ipc.ReapID{{PID: 121, Create: server.Create}}})
	if done.Ended != 1 || !r.Fake.Killed(server) || r.Fake.Killed(shell) {
		t.Fatalf("confirmed only the server: %+v, server ended %v, shell ended %v", done, r.Fake.Killed(server), r.Fake.Killed(shell))
	}
	if len(done.Procs) != 2 || done.Procs[0].PID != 120 || done.Procs[0].Ended || done.Procs[0].Reason == "" || !done.Procs[1].Ended {
		t.Errorf("the answer must still list the one that was not confirmed, with the reason: %+v", done.Procs)
	}
	evs := events(t, r, "reap")
	if len(evs) != 1 || !strings.Contains(evs[0].Note, "1 of 1") {
		t.Errorf("reap entries in the log: %+v, want one that says 1 of 1", evs)
	}
}
