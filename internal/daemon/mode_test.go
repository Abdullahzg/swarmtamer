package daemon_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// The `mode` command changes a running governor: no restart, so nobody in
// the queue is dropped and nothing is left frozen by the switch.

func setMode(t *testing.T, r *daemontest.Rig, mode string) error {
	t.Helper()
	var ok ipc.OK
	return r.Client.Post("/v1/mode", ipc.ModeReq{Mode: mode}, &ok, 2*time.Second)
}

func TestBackgroundModeCanBeSwitchedOnAndOff(t *testing.T) {
	c := config.Default() // slots "auto": 3 on this 16 GB table, 1 in background
	c.HeavyDetectMB = 100
	r := daemontest.Start(t, c, quick)
	// 3,900 MB available is above the GREEN line (3,277 MB, and above the
	// 3,777 MB needed to step back down to GREEN) and below the line
	// background mode uses (a quarter higher: 4,096 MB).
	r.Table.SetAvail(3900)
	if s := r.State(); s.Mode != "balanced" || s.Slots != 3 || s.Level != state.Green {
		t.Fatalf("start: mode %s, slots %d, level %s", s.Mode, s.Slots, s.Level)
	}
	addAgent(r, 100, "a1")
	first := idOf(r.Table.Add(120, 100, "bash", "bash -c sleep 100", 4))
	r.Eventually(2*time.Second, "work to be lowered", func(*state.Snapshot) bool { return r.Fake.Lowered(first) })

	if err := setMode(t, r, "background"); err != nil {
		t.Fatalf("mode background: %v", err)
	}
	s := r.Eventually(2*time.Second, "background mode to take effect", func(s *state.Snapshot) bool {
		return s.Mode == "background" && s.Slots == 1 && s.Level == state.Yellow
	})
	if s.Level != state.Yellow {
		t.Errorf("background mode should react earlier: level %s at 3,900 MB available", s.Level)
	}
	// Work already lowered goes to the lowest class too, and new work starts there.
	second := idOf(r.Table.Add(130, 100, "bash", "bash -c sleep 200", 4))
	r.Eventually(2*time.Second, "both work processes at the lowest priority", func(*state.Snapshot) bool {
		idle := map[uint32]bool{}
		for _, c := range r.Fake.Calls() {
			if c.Action == actuate.Lower && c.Idle {
				idle[c.ID.PID] = true
			}
		}
		return idle[first.PID] && idle[second.PID]
	})
	// One slot now: a second heavy command waits, with plenty of memory free
	// so that the slot is the only reason.
	r.Table.SetAvail(calmMB)
	r.Eventually(2*time.Second, "GREEN with plenty of memory", func(s *state.Snapshot) bool { return s.Level == state.Green })
	if _, a := r.Acquire(heavy("s1", "t1")); a.State != ipc.Admitted {
		t.Fatalf("first job: %+v", a)
	}
	st, b := r.Acquire(heavy("s2", "t2"))
	if b.State != ipc.Queued {
		t.Fatalf("with one slot the second job should queue, got %+v", b)
	}

	// Back to balanced: three slots again, so the waiter goes ahead.
	if err := setMode(t, r, "balanced"); err != nil {
		t.Fatalf("mode balanced: %v", err)
	}
	if got := st.Wait(t, 3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("after switching back the queued job should be let through: %+v", got)
	}
	r.Eventually(2*time.Second, "balanced mode to take effect", func(s *state.Snapshot) bool {
		return s.Mode == "balanced" && s.Slots == 3 && s.Level == state.Green
	})
	// And the lines are back where they were: 3,900 MB is GREEN again.
	r.Table.SetAvail(3900)
	for i := 0; i < 6; i++ {
		if s := r.State(); s.Level != state.Green {
			t.Fatalf("balanced mode kept the earlier limits: level %s at 3,900 MB available", s.Level)
		}
		gap()
	}
	if got := events(t, r, "mode"); len(got) != 2 || got[0].Note != "background" || got[1].Note != "balanced" {
		t.Errorf("mode events %+v, want background then balanced", got)
	}
	if err := setMode(t, r, "turbo"); err == nil {
		t.Errorf("an unknown mode was accepted")
	}
	if s := r.State(); s.Mode != "balanced" {
		t.Errorf("an unknown mode changed the mode to %s", s.Mode)
	}
}

func TestObserveModeLetsEverythingRun(t *testing.T) {
	r := daemontest.Start(t, func() config.Config { c := govCfg(); c.Slots = int64(1); return c }(), quick)
	addAgent(r, 100, "a1")
	a := addHeavy(r, 100, 200, "make all")
	b := addHeavy(r, 100, 300, "cargo build")
	r.Table.SetAvail(orangeMB)
	r.Eventually(2*time.Second, "the newer job to be frozen", func(s *state.Snapshot) bool {
		return s.Level == state.Orange && suspended(r, b.all()...) == 2
	})
	// The slot is taken by detected work, so a gated command waits.
	st, q := r.Acquire(heavy("s1", "t1"))
	if q.State != ipc.Queued {
		t.Fatalf("the command should queue behind the running work, got %+v", q)
	}

	if err := setMode(t, r, "observe"); err != nil {
		t.Fatalf("mode observe: %v", err)
	}
	if got := st.Wait(t, 3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("observe mode should let the queued command through: %+v", got)
	}
	r.Eventually(2*time.Second, "the frozen job to run again", func(s *state.Snapshot) bool {
		return s.Mode == "observe" && s.Frozen == 0 && suspended(r, a.all()...)+suspended(r, b.all()...) == 0
	})
	freezes := len(r.Fake.Did(actuate.Freeze))
	// Still ORANGE, and nothing is done about it; new commands do not wait.
	for i := 0; i < 8; i++ {
		r.State()
		gap()
	}
	if s := r.State(); s.Level != state.Orange || s.Frozen != 0 || len(r.Fake.Did(actuate.Freeze)) != freezes {
		t.Errorf("observe mode acted: level %s, frozen %d, %d new freezes", s.Level, s.Frozen, len(r.Fake.Did(actuate.Freeze))-freezes)
	}
	if _, l := r.Acquire(heavy("s2", "t2")); l.State != ipc.Admitted || !l.Observe {
		t.Errorf("a new command in observe mode: %+v, want let through at once", l)
	}
	found := false
	for _, e := range events(t, r, "thaw-all") {
		found = found || strings.Contains(e.Note, "observe")
	}
	if !found {
		t.Errorf("no event says why the frozen job was resumed")
	}

	// Governing again: pressure is still there, so a job is frozen again.
	if err := setMode(t, r, "balanced"); err != nil {
		t.Fatalf("mode balanced: %v", err)
	}
	r.Eventually(3*time.Second, "governing to resume", func(s *state.Snapshot) bool {
		return s.Mode == "balanced" && s.Frozen == 1
	})
}
