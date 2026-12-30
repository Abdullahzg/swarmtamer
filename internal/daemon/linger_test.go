package daemon_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// RED lingers for a few seconds after the reading recovers, so that freezing
// and thawing do not flap. When the pressure came from our own last heavy job
// and that job has ended, those seconds must not be dead time for the next
// job in line: on a machine where the agents themselves fill most of the
// memory, every heavy job touches RED, and the queue would crawl.
func TestNextJobDoesNotWaitOutALingeringRed(t *testing.T) {
	const linger = 4 * time.Second
	r := daemontest.Start(t, cfgSlots(1), func(o *daemon.Options) { o.BudgetMB = 1000; o.Settle = linger })
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 700) // the agents hold 70% of the budget
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })

	_, a := r.Acquire(heavy("s1", "t1"))
	if a.State != ipc.Admitted {
		t.Fatalf("first job: %+v", a)
	}
	r.Table.Add(200, 100, "node.exe", "node npm test", 280) // the job takes what is left
	r.Eventually(2*time.Second, "RED while the job runs", func(s *state.Snapshot) bool { return s.Level == state.Red })
	st, b := r.Acquire(heavy("s2", "t2"))
	if b.State != ipc.Queued {
		t.Fatalf("second job should queue behind the first, got %+v", b)
	}

	// The job ends and its memory is back.
	r.Table.Remove(200)
	release(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"})
	t0 := time.Now()
	got := st.Wait(t, linger-time.Second)
	if got.State != ipc.Admitted {
		t.Fatalf("after the job ended: %+v", got)
	}
	t.Logf("the next job was admitted %d ms after the first ended (RED lingers %s)", time.Since(t0).Milliseconds(), linger)
}

// The other side of that rule: RED that our own work does not explain is
// still waited out. Memory that only just came back is not trusted while a
// heavy job is running.
func TestLingeringRedStillHoldsTheQueueWhileAJobRuns(t *testing.T) {
	const linger = 3 * time.Second
	r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) { o.BudgetMB = 1000; o.Settle = linger })
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 300)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	small := func(session, toolUse string) ipc.AcquireReq {
		q := heavy(session, toolUse)
		q.EstMB = 50
		return q
	}
	if _, a := r.Acquire(small("s1", "t1")); a.State != ipc.Admitted {
		t.Fatalf("first job: %+v", a)
	}
	r.Table.Add(200, 100, "node.exe", "node npm test", 100)
	r.Table.SetMem(100, 880) // something pushes memory to RED
	r.Eventually(2*time.Second, "RED", func(s *state.Snapshot) bool { return s.Level == state.Red })
	st, b := r.Acquire(small("s2", "t2"))
	if b.State != ipc.Queued || !strings.Contains(b.Reason, "RED") {
		t.Fatalf("second job at RED: %+v", b)
	}
	r.Table.SetMem(100, 300) // and it recovers, with the first job still running
	t0 := time.Now()
	select {
	case l := <-st.Lines:
		for l.State == ipc.Queued && time.Since(t0) < linger-1500*time.Millisecond {
			select {
			case l = <-st.Lines:
			case <-time.After(100 * time.Millisecond):
			}
		}
		if l.State != ipc.Queued {
			t.Fatalf("admitted %d ms after memory came back, while a heavy job was running and RED had not settled: %+v", time.Since(t0).Milliseconds(), l)
		}
	case <-time.After(linger - 1500*time.Millisecond):
	}
	if got := st.Wait(t, linger+3*time.Second); got.State != ipc.Admitted {
		t.Fatalf("after RED settled: %+v", got)
	}
}
