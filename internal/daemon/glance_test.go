package daemon_test

import (
	"os"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/overlay"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

const yellowMB = 2500 // between the YELLOW line (3277 MB) and the ORANGE line (1638 MB) of a 16 GB machine

// looksIn counts what the governor read in d: whole process tables (walks)
// and memory alone (glances). Nothing here asks the governor for anything,
// because every request makes it take a fresh look.
func looksIn(r *daemontest.Rig, d time.Duration) (walks, glances int) {
	w0, g0 := r.Table.Looks()
	time.Sleep(d)
	w1, g1 := r.Table.Looks()
	return w1 - w0, g1 - g0
}

// Reading the whole process table is nearly all the governor costs. Below
// ORANGE with nothing to follow it acts on nothing, so it reads memory at the
// level's rate and the processes less often: every other second in GREEN,
// once a second in YELLOW.
func TestCalmReadsMemoryAndTheProcessesLessOften(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")

	time.Sleep(3200 * time.Millisecond) // the last request for the state is forgotten
	walks, glances := looksIn(r, 6200*time.Millisecond)
	if walks < 2 || walks > 4 || glances < 2 || glances > 4 {
		t.Errorf("GREEN, nobody watching: %d process tables and %d memory readings in 6.2 s, want about 3 of each (every other second)", walks, glances)
	}

	// Someone watching (top, status) sees every process fresh each second.
	stop := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case <-stop:
				return
			case <-time.After(400 * time.Millisecond):
				var s state.Snapshot
				r.Client.Post("/v1/state", ipc.StateReq{}, &s, time.Second)
			}
		}
	}()
	time.Sleep(1200 * time.Millisecond)
	walks, glances = looksIn(r, 3200*time.Millisecond)
	close(stop)
	<-watched
	if walks < 2 || walks > 5 || glances > 1 {
		t.Errorf("GREEN, watched: %d process tables and %d memory readings in 3.2 s, want about 3 and none", walks, glances)
	}

	r.Table.SetAvail(yellowMB)
	r.Eventually(2*time.Second, "YELLOW", func(s *state.Snapshot) bool { return s.Level == state.Yellow })
	time.Sleep(300 * time.Millisecond)
	walks, glances = looksIn(r, 3200*time.Millisecond)
	if walks < 2 || walks > 5 {
		t.Errorf("YELLOW: %d process tables in 3.2 s, want about 3 (once a second)", walks)
	}
	if glances < 7 || glances > 11 {
		t.Errorf("YELLOW: %d memory readings in 3.2 s, want about 9 (the other three quarters of each second)", glances)
	}
	if s := r.State(); s.Daemon.Hz != 4 {
		t.Errorf("YELLOW: the state says %d looks a second, want 4", s.Daemon.Hz)
	}
}

// The stream overlay page reloads its data once a second. While it is
// installed, someone is watching: the processes are read every second and the
// page's data is never more than a second or so old.
func TestOverlayPageCountsAsSomeoneWatching(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	if _, err := overlay.Install(r.Paths.State); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3200 * time.Millisecond) // the last request for the state is forgotten; the page has been noticed
	// A window that reads wrong is taken again, up to three in all: a machine
	// that stalls (a shared test machine did: 2 looks of any kind in 4.2 s)
	// reads low in one window. A governor that does not count the page reads
	// 2 process tables and 2 memory readings in every window.
	var walks, glances int
	for try := 0; try < 3; try++ {
		walks, glances = looksIn(r, 4200*time.Millisecond)
		if walks >= 3 && walks <= 6 && glances <= 1 {
			break
		}
	}
	if walks < 3 || walks > 6 || glances > 1 {
		t.Errorf("GREEN with the overlay page installed: %d process tables and %d memory readings in 4.2 s, want about 4 and none", walks, glances)
	}
	st, err := os.Stat(r.Paths.File(overlay.DataFile))
	if err != nil {
		t.Fatalf("the page's data: %v", err)
	}
	if age := time.Since(st.ModTime()); age > 1500*time.Millisecond {
		t.Errorf("the page's data is %s old; the page reloads it every second", age.Round(10*time.Millisecond))
	}
}

// A memory reading that crosses a line is acted on at once: the governor
// does not wait for the next full second to find out what to freeze.
func TestYellowNoticesOrangeWithinAQuarterSecond(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	r.Table.SetAvail(yellowMB)
	r.Eventually(2*time.Second, "YELLOW", func(s *state.Snapshot) bool { return s.Level == state.Yellow })
	time.Sleep(300 * time.Millisecond)

	// Right after a look at the processes the next one is a second away.
	w0, _ := r.Table.Looks()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if w, _ := r.Table.Looks(); w > w0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no look at the processes in 3 s")
		}
	}
	r.Table.SetAvail(orangeMB)
	changed := time.Now()
	for {
		evs := events(t, r, "level")
		if n := len(evs); n > 0 && evs[n-1].Level == "ORANGE" {
			break
		}
		if time.Since(changed) > 600*time.Millisecond {
			t.Fatalf("ORANGE not noticed %s after memory dropped; level entries: %+v", time.Since(changed).Round(time.Millisecond), evs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("ORANGE noticed within %s", time.Since(changed).Round(time.Millisecond))

	// From ORANGE up every look is a full one: this is where it acts.
	walks, glances := looksIn(r, 2100*time.Millisecond)
	if walks < 6 || glances != 0 {
		t.Errorf("ORANGE: %d process tables and %d memory readings in 2.1 s, want about 8 and none", walks, glances)
	}
}

// With work to follow the process table is read at full rate in YELLOW too:
// a queue to run, a command to find, a process to resume.
func TestYellowWithWorkToFollowReadsTheProcesses(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	addAgent(r, 100, "a1")
	r.Table.SetAvail(yellowMB)
	r.Eventually(2*time.Second, "YELLOW", func(s *state.Snapshot) bool { return s.Level == state.Yellow })
	_, l := r.Acquire(heavy("s1", "t1"))
	if l.State == ipc.Queued {
		t.Fatalf("the first heavy command was queued: %+v", l)
	}
	time.Sleep(300 * time.Millisecond)
	walks, glances := looksIn(r, 2100*time.Millisecond)
	if walks < 6 || glances != 0 {
		t.Errorf("YELLOW with a command running: %d process tables and %d memory readings in 2.1 s, want about 8 and none", walks, glances)
	}
}

// A governor on a memory budget (tests, the benchmark) gets its reading from
// the processes themselves, so it always reads them.
func TestBudgetModeAlwaysReadsTheProcesses(t *testing.T) {
	r := daemontest.Start(t, govCfg(), func(o *daemon.Options) { o.BudgetMB = 4000 })
	addAgent(r, 100, "a1")
	r.Table.Add(110, 100, "node", "node server.js", 3300) // 680 MB left of the budget: YELLOW (the lines are 800 and 400)
	r.Eventually(2*time.Second, "YELLOW", func(s *state.Snapshot) bool { return s.Level == state.Yellow })
	time.Sleep(300 * time.Millisecond)
	walks, glances := looksIn(r, 2100*time.Millisecond)
	if walks < 6 || glances != 0 {
		t.Errorf("budget mode, YELLOW: %d process tables and %d memory readings in 2.1 s, want about 8 and none", walks, glances)
	}
}
