package daemon_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// DECISIONS.md D-062. A count only holds back commands whose size is a guess.
// Once a command of the same kind has run and been measured, memory decides
// how many run side by side, up to one per processor thread. A swarm is there
// to run things at once: the governor must not turn it into a line of one.

func queueReason(want string) func(s *state.Snapshot) bool {
	return func(s *state.Snapshot) bool {
		return len(s.Queue) > 0 && strings.Contains(s.Queue[0].Reason, want)
	}
}

func TestMeasuredCommandsRunSideBySideAsFarAsMemoryAllows(t *testing.T) {
	r := daemontest.Start(t, config.Default(), func(o *daemon.Options) { quick(o); o.Threads = 8 })
	if s := r.State(); s.Slots != 3 || s.Pack != 8 {
		t.Fatalf("start: %d slots and a ceiling of %d for measured jobs, want 3 and 8", s.Slots, s.Pack)
	}

	// Never run before: the size is the class default (1,024 MB), so the
	// cautious count holds, with memory to spare (8 GB available).
	for i := 1; i <= 3; i++ {
		n := strconv.Itoa(i)
		if _, l := r.Acquire(heavy("s"+n, "t"+n)); l.State != ipc.Admitted {
			t.Fatalf("job %d of a kind never run before: %+v, want admitted", i, l)
		}
	}
	st4, q := r.Acquire(heavy("s4", "t4"))
	if q.State != ipc.Queued {
		t.Fatalf("a fourth job of a kind never measured should wait for the count, got %+v", q)
	}
	r.Eventually(2*time.Second, "the waiting job to say its size is a guess", queueReason("first run of this kind of command"))
	for i := 1; i <= 3; i++ {
		n := strconv.Itoa(i)
		release(t, r, ipc.ReleaseReq{Session: "s" + n, ToolUseID: "t" + n})
	}
	if got := st4.Wait(t, 3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("the fourth job after the others ended: %+v", got)
	}
	release(t, r, ipc.ReleaseReq{Session: "s4", ToolUseID: "t4"})
	r.Eventually(2*time.Second, "nothing running", func(s *state.Snapshot) bool { return s.Running == 0 && s.Queued == 0 })

	// One run is watched from start to end: 600 MB at its peak.
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(110, 100, "swarmtamer", "swarmtamer hook pre-tool-use", 8)
	r.Eventually(2*time.Second, "the agent to be detected", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	req := heavy("s1", "measure")
	req.PID, req.Ancestors = 110, []uint32{100}
	if _, l := r.Acquire(req); l.State != ipc.Admitted {
		t.Fatalf("the measured run: %+v", l)
	}
	gap()
	r.Table.Add(120, 100, "node", "node /usr/lib/node_modules/npm/bin/npm-cli.js test", 600)
	r.Eventually(2*time.Second, "the job to bind to its process", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running" && s.Jobs[0].Mem>>20 == 600
	})
	r.Table.Remove(120)
	r.Eventually(2*time.Second, "the job to end with its process", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 0 && s.Running == 0
	})

	// Now the size is known (600 MB plus a tenth). With 6,000 MB available
	// and 2,457 MB to stay free on a 16 GB machine, five fit and a sixth does
	// not: 5 x 660 = 3,300 leaves 2,700; a sixth would leave 2,040.
	r.Table.SetAvail(6000)
	r.Eventually(2*time.Second, "the new memory reading", func(s *state.Snapshot) bool { return s.Mem.Avail>>20 == 6000 })
	for i := 1; i <= 5; i++ {
		n := strconv.Itoa(i)
		if _, l := r.Acquire(heavy("m"+n, "m"+n)); l.State != ipc.Admitted {
			t.Fatalf("measured job %d should run beside the others (memory fits), got %+v", i, l)
		}
	}
	s := r.State()
	if s.Running != 5 {
		t.Fatalf("running %d, want 5 side by side, past the count of 3", s.Running)
	}
	for _, j := range s.Jobs {
		if j.EstMB < 650 || j.EstMB > 670 {
			t.Errorf("job %d is counted as %d MB, want the measured size (about 660 MB)", j.ID, j.EstMB)
		}
	}
	st6, six := r.Acquire(heavy("m6", "m6"))
	if six.State != ipc.Queued {
		t.Fatalf("a sixth measured job does not fit in memory and should wait, got %+v", six)
	}
	r.Eventually(2*time.Second, "the sixth job to wait for memory", queueReason("not enough free memory yet"))

	// Background mode is one at a time, measured or not.
	if err := setMode(t, r, "background"); err != nil {
		t.Fatalf("mode background: %v", err)
	}
	r.Eventually(2*time.Second, "background mode", func(s *state.Snapshot) bool {
		return s.Mode == "background" && s.Slots == 1 && s.Pack == 0
	})
	r.Table.SetAvail(12000)
	r.Eventually(2*time.Second, "the sixth job to wait for the one slot", queueReason("the one slot is busy"))
	if s := r.State(); s.Running != 5 || s.Queued != 1 {
		t.Fatalf("background mode with memory to spare: running %d, queued %d; want the queue to hold", s.Running, s.Queued)
	}

	// Back to balanced: memory decides again, and there is plenty now.
	if err := setMode(t, r, "balanced"); err != nil {
		t.Fatalf("mode balanced: %v", err)
	}
	if got := st6.Wait(t, 3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("the sixth job with memory to spare: %+v", got)
	}
	for i := 7; i <= 8; i++ {
		n := strconv.Itoa(i)
		if _, l := r.Acquire(heavy("m"+n, "m"+n)); l.State != ipc.Admitted {
			t.Fatalf("measured job %d: %+v, want admitted", i, l)
		}
	}
	// The ceiling: one heavy job per processor thread (8 in this test).
	if _, nine := r.Acquire(heavy("m9", "m9")); nine.State != ipc.Queued {
		t.Fatalf("a ninth job on 8 threads should wait, got %+v", nine)
	}
	r.Eventually(2*time.Second, "the ninth job to wait for a processor thread", queueReason("one for each processor thread"))
	if s := r.State(); s.Running != 8 || s.Pack != 8 {
		t.Errorf("running %d with a ceiling of %d, want 8 and 8", s.Running, s.Pack)
	}
}

// A number in the settings is a promise: it holds for measured jobs too, and
// the views keep showing "running/slots".
func TestANumberInTheSettingsStaysTheLimit(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) { quick(o); o.Threads = 8 })
	if s := r.State(); s.Slots != 2 || s.Pack != 0 {
		t.Fatalf("slots = 2 in the settings: %d slots, ceiling %d; want 2 and none", s.Slots, s.Pack)
	}
}
