//go:build l3

package l3

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/sim"
)

// DECISIONS.md D-062, on real processes: six agents fire the same heavy
// command in a box where only a few fit at once. With the default settings
// the first one runs alone, because nobody knows its size yet. Once it has
// been measured the others run side by side, as many as the box has memory
// for: more than one, fewer than six, and none of them fails. This is the
// swarm case: work at once, without running out.
//
// The settings are the shipped ones (only the class of the pretend command
// is named): the default safety margin is part of what is tested. The first
// version of this test set the margin to 1 MB, as the queue tests do, and the
// box ran out of memory: its limit counts some 7 MB more for every process
// than the governor reads, and with no margin nothing covers that.
func TestMeasuredJobsRunSideBySideOnRealProcesses(t *testing.T) {
	const agents, jobsEach = 6, 3
	s := startAtLeast(t, "pack", 800, 600)
	// Three of these fit above the default margin, with room in the box for
	// what its limit counts and the governor does not.
	idle, job := 4, s.MB(150)
	body := fmt.Sprintf("[[classes]]\nname = \"build\"\nestimate_mb = %d\n", job)
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	res := filepath.Join(s.Dir, "results.jsonl")
	err := s.StartCage(64, s.SimExe, "swarm", "--n", itoa(agents), "--stagger", "100ms", "--idle-mb", itoa(idle), "--jobs", itoa(jobsEach),
		"--job-mb", itoa(job), "--job-work", "2500ms", "--job-cpu", "1", "--think-min", "200ms", "--think-max", "600ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--results", res, "--governor", s.GovExe,
		"--linger", "4s")
	if err != nil {
		t.Fatal(err)
	}

	// The governor's own view while the swarm runs.
	type seenT struct {
		maxRun, slots, pack     int
		guess, noMemory, others bool
		reasons                 map[string]bool
		rows                    []string
	}
	began := time.Now()
	stop := make(chan struct{})
	seen := make(chan seenT, 1)
	go func() {
		v := seenT{reasons: map[string]bool{}}
		for {
			select {
			case <-stop:
				seen <- v
				return
			case <-time.After(250 * time.Millisecond):
			}
			snap := trySnapshot(s)
			if snap == nil {
				continue
			}
			v.rows = append(v.rows, fmt.Sprintf("%5.1f s: running %d, queued %d, available %d MB of %d MB", time.Since(began).Seconds(),
				snap.Running, snap.Queued, snap.Mem.Avail>>20, snap.Mem.Total>>20))
			v.maxRun = max(v.maxRun, snap.Running)
			v.slots, v.pack = snap.Slots, max(v.pack, snap.Pack)
			for _, q := range snap.Queue {
				v.reasons[q.Reason] = true
				switch {
				case strings.Contains(q.Reason, "first run of this kind of command"):
					v.guess = true
				case strings.Contains(q.Reason, "not enough free memory yet"):
					v.noMemory = true
				}
			}
		}
	}()
	code, err := s.WaitCage(150 * time.Second)
	close(stop)
	view := <-seen
	info, ierr := s.CageInfo()
	if ierr == nil {
		t.Logf("cage peak %d MB of %d MB", info.PeakMB, info.LimitMB)
	}
	if err != nil || code != 0 {
		// What the governor decided, and on which readings.
		for _, e := range fileEvents(t, s) {
			if e.Kind == "admit" || e.Kind == "finish" || e.Kind == "level" {
				t.Logf("%5.1f s: %s job %d, %d MB, waited %d ms, ran %d ms %s", e.T.Sub(began).Seconds(), e.Kind, e.Job, e.MB, e.WaitMs, e.RunMs, e.Note)
			}
		}
		t.Logf("the governor's view:\n  %s", strings.Join(view.rows, "\n  "))
		t.Fatalf("swarm: exit %d, %v", code, err)
	}

	rs := results(t, res)
	if len(rs) != agents*jobsEach {
		t.Fatalf("%d job results, want %d", len(rs), agents*jobsEach)
	}
	for _, r := range rs {
		if !r.OK {
			t.Errorf("job %s/%d failed: exit %d (alloc_fail=%v)", r.Agent, r.Job, r.Exit, r.AllocFail)
		}
		if r.HogStartMs == 0 || r.HogEndMs-r.HogStartMs < 2400 {
			t.Errorf("job %s/%d reports a lifetime of %d ms (from %d): the overlap check cannot be trusted",
				r.Agent, r.Job, r.HogEndMs-r.HogStartMs, r.HogStartMs)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// The first job of a kind nobody has measured runs alone.
	byStart := append([]sim.JobResult(nil), rs...)
	sort.Slice(byStart, func(i, j int) bool { return byStart[i].HogStartMs < byStart[j].HogStartMs })
	if first, second := byStart[0], byStart[1]; second.HogStartMs < first.HogEndMs {
		t.Errorf("the second job started %d ms before the first had ended: a command of unknown size must run alone in a box this small:%s",
			first.HogEndMs-second.HogStartMs, timeline(rs))
	}
	if !view.guess {
		t.Errorf("no waiting job was ever told that the first run's size is a guess; reasons seen: %v", view.reasons)
	}

	// After that, memory decides.
	n := maxOverlap(rs)
	t.Logf("jobs alive at once: %d (governor saw up to %d running; slots %d, ceiling %d)", n, view.maxRun, view.slots, view.pack)
	if n < 2 {
		t.Errorf("only %d job ran at a time: measured jobs were not run side by side:%s", n, timeline(rs))
	}
	if n >= agents {
		t.Errorf("all %d agents ran their job at once in a box that cannot hold them: memory did not limit anything", n)
	}
	if view.slots != 1 || view.pack < 2 {
		t.Errorf("the governor reported %d slots and a ceiling of %d; want 1 slot (a small box) and a ceiling above it", view.slots, view.pack)
	}
	if view.maxRun < 2 {
		t.Errorf("the governor never showed more than %d job running", view.maxRun)
	}
	if !view.noMemory {
		t.Errorf("no waiting job was ever held back by memory; reasons seen: %v", view.reasons)
	}
	if ierr == nil && info.PeakMB >= info.LimitMB {
		t.Errorf("the box peaked at %d MB, its limit is %d MB: side by side must still fit", info.PeakMB, info.LimitMB)
	}

	var total, longest int64
	for _, r := range rs {
		total += r.WaitMs
		longest = max(longest, r.WaitMs)
	}
	span := byStart[len(byStart)-1].HogEndMs - byStart[0].HogStartMs
	inLine := float64(len(rs)) * 2.5
	t.Logf("%d jobs done in %.1f s (one at a time would take at least %.1f s); average wait %.1f s, longest %.1f s",
		len(rs), float64(span)/1000, inLine, float64(total)/float64(len(rs))/1000, float64(longest)/1000)
	// Side by side has to show on the clock.
	if float64(span)/1000 >= 0.85*inLine {
		t.Errorf("%d jobs took %.1f s: no faster than one at a time (%.1f s)", len(rs), float64(span)/1000, inLine)
	}
}
