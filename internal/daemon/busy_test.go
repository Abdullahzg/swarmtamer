package daemon_test

import (
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// busyNow reads the governor's stopwatch without asking it for a fresh look,
// which would itself be work.
func busyNow(t *testing.T, r *daemontest.Rig) float64 {
	t.Helper()
	var s state.Snapshot
	if err := r.Client.Post("/v1/state", ipc.StateReq{}, &s, 2*time.Second); err != nil {
		t.Fatalf("state: %v", err)
	}
	return s.Daemon.BusyPct
}

// calmest reads the stopwatch for up to four of its windows, a little over a
// second apart, and returns the lowest reading; it stops at the first one
// that is not above good. The stopwatch counts time on the clock, so one slow
// moment on a busy machine (a file call that waits for the disk, a thread
// that is not scheduled) lands in one window and makes that window read
// high. It never makes one read low. A governor that really works too much
// reads high in every window. (Decision D-069: one window read 9% in a fresh
// clone while everything next to it was being compiled.)
//
// Only for a governor on a budget, which reads the processes at every look:
// asking for the state must not change how often it works.
func calmest(t *testing.T, r *daemontest.Rig, good float64) float64 {
	t.Helper()
	low := busyNow(t, r)
	for i := 1; i < 4 && low > good; i++ {
		time.Sleep(1100 * time.Millisecond)
		low = min(low, busyNow(t, r))
	}
	return low
}

// One slow look is seen by a single reading and does not decide the calmest
// one: the way the stopwatch tests are judged, tried on a slow moment made
// on purpose.
func TestOneSlowLookDoesNotDecideTheStopwatchReading(t *testing.T) {
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) { o.BudgetMB = 4000 })
	addAgent(r, 100, "a1")

	time.Sleep(2200 * time.Millisecond)
	r.Table.SetWalkCost(120 * time.Millisecond) // the slow moment
	time.Sleep(2300 * time.Millisecond)
	r.Table.SetWalkCost(0) // and it has passed
	high := busyNow(t, r)
	if high < 5 {
		t.Fatalf("a 120 ms read of the processes did not show in the window after it: %.2f%%", high)
	}
	// What is judged here is that the slow moment is gone from the calmest
	// window, not how fast the machine is: a shared test machine read 1.99%
	// in its calmest window with no slow moment in it. So the line is 3%, and
	// well under the window that held the slow moment.
	if low := calmest(t, r, 1.5); low <= 0 || low > 3 || low > high/2 {
		t.Errorf("calmest window after the slow moment: %.3f%% (the slow one read %.2f%%), want more than nothing, under 3%% and under half the slow one", low, high)
	}
}

// The governor says how much of the time its loop is working, by its own
// stopwatch: the operating system's count of its CPU time is too coarse to
// judge a budget of 1% of one core (see worked). One read of the processes a
// second that takes 30 ms is 3% of the time.
func TestGovernorTimesItsOwnWork(t *testing.T) {
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) { o.BudgetMB = 4000 }) // on a budget every look reads the processes
	addAgent(r, 100, "a1")

	time.Sleep(3300 * time.Millisecond)
	cheap := calmest(t, r, 1.5)
	if cheap <= 0 || cheap > 1.5 {
		t.Errorf("reading a scripted table: working %.3f%% of the time, want more than nothing and far below 1.5%%", cheap)
	}

	r.Table.SetWalkCost(30 * time.Millisecond)
	time.Sleep(4300 * time.Millisecond)
	dear := calmest(t, r, 7)
	// A sleep of 30 ms can take 45 on Windows; with the rest of the look that
	// is 3% to 5.5%.
	if dear < 2.7 || dear > 7 {
		t.Errorf("one 30 ms read of the processes a second: working %.2f%% of the time, want about 3%% to 5%%", dear)
	}
	t.Logf("scripted table %.3f%%; with a 30 ms read %.2f%%", cheap, dear)
}

// The stopwatch counts the looks that read memory alone as well.
func TestGovernorTimesMemoryReadingsToo(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	r.Table.SetWalkCost(30 * time.Millisecond)

	// A reading above the range is taken again, up to three times in all: one
	// slow moment on a busy machine reads high in one window (see calmest).
	// Asking for the state makes the governor read the processes every second
	// for a while, so every reading waits for that to be forgotten first.
	var busy float64
	for try := 0; try < 3; try++ {
		time.Sleep(3200 * time.Millisecond) // the last request for the state is forgotten

		// GREEN with nobody watching: the processes are read every other second.
		time.Sleep(4200 * time.Millisecond)
		busy = busyNow(t, r)
		if busy <= 3.6 {
			break
		}
	}
	if busy < 1.2 || busy > 3.6 {
		t.Errorf("one 30 ms read every other second: working %.2f%% of the time, want about 1.5%% to 2.5%%", busy)
	}
}
