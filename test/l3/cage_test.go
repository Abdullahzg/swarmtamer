//go:build l3

package l3

import (
	"path/filepath"
	"testing"
	"time"
)

// A memory cage must behave the same on every system: when one process inside
// asks for more than the cage holds, that one process fails and everything
// else in the cage goes on.
//
// On Linux with systemd 253 or newer it did not: a scope is stopped as a whole
// at the first out-of-memory kill unless it is told otherwise. That ended the
// demo's round without the governor before one job could report ("the pretend
// agents reported nothing"), and it would have made the benchmark's
// no-governor arm look worse on Linux than it is (D-061).
func TestCageOutlivesAnOutOfMemoryKillInsideIt(t *testing.T) {
	s := startAtLeast(t, "cage1", 320, 160)
	res := filepath.Join(s.Dir, "results.jsonl")
	// One agent runs three jobs one after another, each larger than the whole
	// cage. Every job must fail, and the agent must live to report all three.
	job := s.CageMB + 64
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "1", "--idle-mb", "4", "--jobs", "3",
		"--job-mb", itoa(job), "--job-work", "2s", "--job-cpu", "0", "--think-min", "200ms", "--think-max", "200ms",
		"--gate", "none", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--results", res)
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.WaitCage(90 * time.Second)
	if err != nil {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
	info, ierr := s.CageInfo()
	if ierr != nil {
		t.Fatal(ierr)
	}
	t.Logf("cage (%s): peak %d MB of %d MB, %d out-of-memory kills counted, swarm exit %d",
		info.Kind, info.PeakMB, info.LimitMB, info.OOMKill, code)
	// A Windows job counts the request it refused into its recorded peak, so
	// the peak can read above the limit by less than one request. The harness
	// asks for memory 8 MB at a time. (Seen here: 327 MB in a 320 MB cage
	// while every job failed at 256 to 264 MB; the benchmark's 3,334 MB in a
	// 3,328 MB cage is the same thing.)
	const stepMB = 8
	if info.PeakMB >= info.LimitMB+stepMB {
		t.Errorf("the cage peaked at %d MB, above its %d MB limit by a whole request or more", info.PeakMB, info.LimitMB)
	}

	rs := results(t, res)
	if len(rs) != 3 {
		t.Fatalf("the agent reported %d of its 3 jobs: the cage must end only the process that went over its limit, not the agent beside it", len(rs))
	}
	for _, r := range rs {
		if r.OK {
			t.Errorf("job %d (%d MB) finished inside a %d MB cage: the limit is not on", r.Job, r.MB, info.LimitMB)
		}
	}
}
