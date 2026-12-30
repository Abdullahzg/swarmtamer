//go:build l3

package l3

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

// warmArgs is what tells the swarm to wait for the governor before its first
// agent starts.
var warmArgs = []string{"--warm", "30s"}

// A swarm that was told to wait for the governor starts no agent until the
// governor answers, so a governor that is slow to come up does not leave the
// first jobs unguarded (decision D-070).
//
// A hook never waits long for a governor that is not there: it lets the
// command run (the product fails open, and must). So when the governor needs
// seconds to start, on a machine that is busy with something else, the first
// heavy jobs of a swarm all run at once. That happened to the demo while
// Windows was installing an update: five jobs at once behind a limit of
// three, and three of them ran out of memory.
//
// The slow start is made on purpose here: this test holds the governor's
// lock for four seconds, and every governor started meanwhile ends at once.
func TestSwarmWaitsForAGovernorThatIsSlowToStart(t *testing.T) {
	s := startAtLeast(t, "warm", 640, 340)
	idle, job := 4, s.MB(24)
	writeConfig(t, s, "slots = 2", job)

	if err := os.MkdirAll(s.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := ipc.Lock(filepath.Join(s.Home, ipc.LockFile))
	if err != nil {
		t.Fatalf("cannot hold the governor's lock: %v", err)
	}
	released := make(chan time.Time, 1)
	go func() {
		time.Sleep(4 * time.Second)
		lock.Close()
		released <- time.Now()
	}()

	res := filepath.Join(s.Dir, "results.jsonl")
	args := []string{s.SimExe, "swarm", "--n", "6", "--stagger", "100ms", "--idle-mb", itoa(idle), "--jobs", "2",
		"--job-mb", itoa(job), "--job-work", "2500ms", "--job-cpu", "0", "--think-min", "200ms", "--think-max", "600ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--results", res, "--governor", s.GovExe}
	if err := s.StartCage(64, append(args, warmArgs...)...); err != nil {
		t.Fatal(err)
	}
	code, err := s.WaitCage(150 * time.Second)
	if err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
	free := <-released

	rs := results(t, res)
	if len(rs) != 12 {
		t.Fatalf("%d job results, want 12", len(rs))
	}
	early := 0
	for _, r := range rs {
		if !r.OK {
			t.Errorf("job %s/%d failed: exit %d (alloc_fail=%v)", r.Agent, r.Job, r.Exit, r.AllocFail)
		}
		if r.StartMs < free.UnixMilli() {
			early++
		}
	}
	if early > 0 {
		t.Errorf("%d jobs were asked for before a governor could be running: the swarm did not wait for it", early)
	}
	n := maxOverlap(rs)
	t.Logf("jobs alive at once: %d", n)
	if n > 2 {
		t.Errorf("%d heavy jobs ran at the same time behind a governor that came up late, want at most 2:%s", n, timeline(rs))
	}
}
