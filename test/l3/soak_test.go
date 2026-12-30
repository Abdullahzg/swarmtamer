//go:build l3 && soak

package l3

// L7 soak (spec 8.1): thirty minutes of mixed simulated load, watching the
// governor for leaks. Run it with `go run ./tools/dev soak`; it is not part of
// the normal suite because of how long it takes.
//
// The safety rig ends every guarded session after ten minutes at most (rules
// S6 and S7), and a governor under test exits with its session. So the soak is
// rounds of about seven minutes, each in its own session with its own
// governor, with a rest in between, until thirty minutes of load have run.
//
// What "no leak" means here, exactly: within one life of the governor, its
// memory and its count of open handles do not keep growing while about 180
// heavy commands queue, run and finish, one process starts without asking,
// views are read every half minute and a burst of short-lived processes comes
// and goes. What a governor holds after hours or days is NOT measured.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

type soakSample struct {
	AtSecs  float64 `json:"at_secs"`
	RSSMB   float64 `json:"rss_mb"`
	Handles int     `json:"handles"`
	Running int     `json:"running"`
	Queued  int     `json:"queued"`
}

type soakRound struct {
	Round         int          `json:"round"`
	CageMB        int          `json:"cage_mb"`
	Jobs          int          `json:"jobs"`
	Finished      int          `json:"finished"`
	LoadSecs      float64      `json:"load_secs"`
	MaxAtOnce     int          `json:"max_at_once"`
	RSSEarlyMB    float64      `json:"rss_early_mb"` // median of the second minute
	RSSLateMB     float64      `json:"rss_late_mb"`  // median of the last minute
	RSSMaxMB      float64      `json:"rss_max_mb"`
	HandlesEarly  int          `json:"handles_early"`
	HandlesLate   int          `json:"handles_late"`
	EventsKB      int          `json:"events_kb"`
	LowestAvailMB int          `json:"host_lowest_avail_mb"`
	Samples       []soakSample `json:"samples"`
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// window is the median memory and handle count of the samples taken between
// from and to seconds after the round started.
func window(samples []soakSample, from, to float64) (rssMB float64, handles int, n int) {
	var rss, hs []float64
	for _, s := range samples {
		if s.AtSecs >= from && s.AtSecs <= to {
			rss = append(rss, s.RSSMB)
			if s.Handles >= 0 {
				hs = append(hs, float64(s.Handles))
			}
		}
	}
	handles = -1
	if len(hs) > 0 {
		handles = int(median(hs))
	}
	return median(rss), handles, len(rss)
}

const (
	soakAgents   = 6
	soakJobsEach = 30
	soakSlots    = 2
	soakLoad     = 30 * time.Minute
	soakRest     = 30 * time.Second // cool-down between rounds (rule S6 asks for 20 s)
	soakMaxRound = 7                // never more rounds than this, whatever the clock says
)

func TestSoak(t *testing.T) {
	var rounds []soakRound
	var load time.Duration
	for n := 1; load < soakLoad && n <= soakMaxRound; n++ {
		if n > 1 {
			time.Sleep(soakRest)
		}
		r := runSoakRound(t, n)
		rounds = append(rounds, r)
		load += time.Duration(r.LoadSecs * float64(time.Second))
		t.Logf("round %d: %d of %d jobs finished in %.0f s (at most %d at once); governor memory %.1f MB early, %.1f MB late, %.1f MB at most; handles %d early, %d late; events file %d KB; host lowest %d MB. Load so far: %s",
			n, r.Finished, r.Jobs, r.LoadSecs, r.MaxAtOnce, r.RSSEarlyMB, r.RSSLateMB, r.RSSMaxMB, r.HandlesEarly, r.HandlesLate, r.EventsKB, r.LowestAvailMB, load.Round(time.Second))
		if t.Failed() {
			break
		}
	}
	if tmp, err := rig.RepoTmp(); err == nil {
		os.MkdirAll(filepath.Join(tmp, "perf"), 0o755)
		b, _ := json.MarshalIndent(map[string]any{"os": runtime.GOOS, "when": time.Now().Format(time.RFC3339),
			"load_secs": load.Seconds(), "rounds": rounds}, "", "  ")
		os.WriteFile(filepath.Join(tmp, "perf", "soak-"+runtime.GOOS+".json"), b, 0o644)
	}
	if load < soakLoad && !t.Failed() {
		t.Errorf("only %s of load ran in %d rounds, want %s", load.Round(time.Second), len(rounds), soakLoad)
	}
}

func runSoakRound(t *testing.T, n int) soakRound {
	t.Helper()
	out := soakRound{Round: n, Jobs: soakAgents * soakJobsEach}
	s, err := rig.NewSession(rig.SessionOptions{Prefix: "soak" + itoa(n), WantMB: 640, MaxLife: 10 * time.Minute, Log: tlog{t}})
	if err != nil {
		t.Fatalf("round %d: cannot start a guarded session: %v", n, err)
	}
	closed := false
	closeSession := func() {
		if closed {
			return
		}
		closed = true
		st, err := s.Close()
		if err != nil {
			t.Errorf("round %d: session close: %v", n, err)
		}
		out.LowestAvailMB = st.LowestAvailMB
		if st.Tripped {
			t.Errorf("round %d: the watchdog tripped", n)
		}
	}
	defer closeSession()
	if s.CageMB < 340 {
		t.Fatalf("round %d: the machine has safe room for a %d MB cage only; the soak needs 340 MB. Not run. Close some apps and try again.", n, s.CageMB)
	}
	out.CageMB = s.CageMB

	idle, job := 4, s.MB(24)
	writeConfig(t, s, "slots = "+itoa(soakSlots), job)
	res := filepath.Join(s.Dir, "results.jsonl")
	t0 := time.Now()
	err = s.StartCage(64, s.SimExe, "swarm", "--n", itoa(soakAgents), "--stagger", "200ms", "--idle-mb", itoa(idle),
		// The jobs hold memory and do not spin a core: safety rule S6 allows
		// CPU burn for a minute at a time, and a round is seven.
		"--jobs", itoa(soakJobsEach), "--job-mb", itoa(job), "--job-work", "4s", "--job-cpu", "0",
		"--think-min", "500ms", "--think-max", "2s", "--gate", "hook", "--class", "build",
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--results", res, "--governor", s.GovExe,
		"--max-life", "9m30s", "--linger", "6s",
		// One agent also starts a process nobody asked a slot for, and after
		// its jobs a burst of short-lived processes.
		"--extra-first", "--orphan-mb "+itoa(s.MB(16))+" --orphan-work 20s --orphan-delay 60s --churn-rate 300 --churn-for 30s")
	if err != nil {
		t.Fatalf("round %d: %v", n, err)
	}

	// Watch the governor while the swarm works: its own figures from the
	// state file every five seconds, its handles from the system, and a view
	// read every half minute the way a person or an agent would.
	pid, restarts := 0, 0
	var last time.Time
	var end *state.Snapshot // the governor's last word before the swarm ended
	deadline := t0.Add(9*time.Minute + 50*time.Second)
	done := false
	for i := 0; !done; i++ {
		code, err := s.WaitCage(5 * time.Second)
		switch {
		case err == nil:
			done = true
			if code != 0 {
				t.Errorf("round %d: the swarm ended with exit code %d", n, code)
			}
		case time.Now().After(deadline):
			t.Fatalf("round %d: the swarm was still running after %s", n, time.Since(t0).Round(time.Second))
		default:
			if ab, ok := s.Guard.Tripped(); ok {
				t.Fatalf("round %d: watchdog trip: %s", n, ab.Reason)
			}
		}
		var snap state.Snapshot
		b, rerr := os.ReadFile(filepath.Join(s.Home, "state.json"))
		if rerr == nil && json.Unmarshal(b, &snap) == nil && snap.Daemon != nil && snap.At.After(last) {
			last = snap.At
			if pid != 0 && snap.Daemon.PID != pid {
				restarts++
			}
			pid = snap.Daemon.PID
			out.Samples = append(out.Samples, soakSample{AtSecs: time.Since(t0).Seconds(), RSSMB: float64(snap.Daemon.RSS) / (1 << 20),
				Handles: handleCount(pid), Running: snap.Running, Queued: snap.Queued})
			out.RSSMaxMB = max(out.RSSMaxMB, float64(snap.Daemon.RSS)/(1<<20))
			if !done {
				end = &snap
			}
		}
		if !done && i%6 == 5 {
			if tree, errOut, code := gov(t, s, "top", "--once", "--tree"); code != 0 || tree == "" {
				t.Errorf("round %d: the tree view failed while the swarm ran (exit %d): %s", n, code, errOut)
			}
			if _, errOut, code := gov(t, s, "status"); code != 0 {
				t.Errorf("round %d: status failed while the swarm ran (exit %d): %s", n, code, errOut)
			}
		}
	}
	out.LoadSecs = time.Since(t0).Seconds()

	// Every job ran to its end, never more at once than there are slots, and
	// the governor is left with nothing running, waiting or paused.
	rs := results(t, res)
	for _, r := range rs {
		if r.OK {
			out.Finished++
		}
	}
	out.MaxAtOnce = maxOverlap(rs)
	if out.Finished != out.Jobs {
		t.Errorf("round %d: %d of %d jobs finished", n, out.Finished, out.Jobs)
	}
	if out.MaxAtOnce > soakSlots {
		t.Errorf("round %d: %d heavy jobs ran at the same time, want at most %d%s", n, out.MaxAtOnce, soakSlots, timeline(rs))
	}
	if restarts > 0 {
		t.Errorf("round %d: the governor was replaced %d times during the round; it must be one process throughout", n, restarts)
	}
	// The governor lives in the cage and goes with it, so its last word is
	// the state it wrote while the agents sat idle after their last job.
	if end == nil || time.Since(end.At) > 15*time.Second {
		t.Errorf("round %d: no state from the governor in the last seconds of the round", n)
	} else if end.Running != 0 || end.Queued != 0 || end.Frozen != 0 {
		t.Errorf("round %d: with every job done: %d running, %d queued, %d paused; want none", n, end.Running, end.Queued, end.Frozen)
	}
	if fi, err := os.Stat(filepath.Join(s.Home, "events.jsonl")); err == nil {
		out.EventsKB = int(fi.Size() >> 10)
	}

	// The leak check: the second minute against the last minute of the round.
	var nEarly, nLate int
	out.RSSEarlyMB, out.HandlesEarly, nEarly = window(out.Samples, 60, 120)
	out.RSSLateMB, out.HandlesLate, nLate = window(out.Samples, out.LoadSecs-60, out.LoadSecs)
	switch {
	case nEarly < 5 || nLate < 5:
		t.Errorf("round %d: too few readings of the governor to judge a leak (%d early, %d late, %d in all, over %.0f s)", n, nEarly, nLate, len(out.Samples), out.LoadSecs)
	default:
		if grow := out.RSSLateMB - out.RSSEarlyMB; grow > 3 {
			t.Errorf("round %d: the governor's memory grew by %.1f MB (%.1f to %.1f MB) over %.0f s of load", n, grow, out.RSSEarlyMB, out.RSSLateMB, out.LoadSecs)
		}
		if out.HandlesEarly >= 0 && out.HandlesLate-out.HandlesEarly > 50 {
			t.Errorf("round %d: the governor's open handles grew from %d to %d over %d jobs", n, out.HandlesEarly, out.HandlesLate, out.Jobs)
		}
	}
	if out.RSSMaxMB > 40 {
		t.Errorf("round %d: the governor held %.1f MB at most; the budget is 40 MB", n, out.RSSMaxMB)
	}
	if out.LoadSecs < 300 {
		t.Errorf("round %d: the round took only %.0f s; the soak's sizes are wrong for this machine", n, out.LoadSecs)
	}
	closeSession()
	return out
}
