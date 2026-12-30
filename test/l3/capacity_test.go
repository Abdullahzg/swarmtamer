//go:build l3 && capacity

package l3

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// T-CAP-01: how far this machine goes, measured safely. With the governor on
// and reading the machine's real memory, idle sim agents of 300 MB each are
// added one every 10 s until the level leaves GREEN. Then everything stops.
// The count is the result.
//
// It is not part of the ordinary integration run: it needs 6 GB available
// (safety rule S2) and loads the real machine up to its YELLOW line (S5).
// Run it with `go run ./tools/dev cap`.
//
// Safety: the agents live in a cage sized to what is available less 2.5 GB
// (S1), the watchdog runs (S3), and the test stops at the first reading that
// is not GREEN. One agent is at most 300 MB past that line.

type capStep struct {
	AtSecs  float64 `json:"at_secs"`
	Agents  int     `json:"agents"`
	Level   string  `json:"level"`
	AvailMB int     `json:"avail_mb"`
	Room    int     `json:"room_for_more"` // the governor's own estimate at that moment
}

type capResult struct {
	OS         string    `json:"os"`
	When       string    `json:"when"`
	TotalMB    int       `json:"total_mb"`
	StartMB    int       `json:"avail_start_mb"`
	CageMB     int       `json:"cage_mb"`
	EachMB     int       `json:"agent_mb"`
	LeftGreen  bool      `json:"left_green"`
	Agents     int       `json:"agents_when_it_stopped"`
	EndMB      int       `json:"avail_when_it_stopped_mb"`
	FirstGuess int       `json:"room_estimate_with_one_agent"` // what `capacity` said when one agent was up
	Steps      []capStep `json:"steps"`
}

func TestHostCapacity(t *testing.T) {
	const each, every, most = 300, 10 * time.Second, 40
	s, err := rig.NewSession(rig.SessionOptions{Prefix: "cap1", Capacity: true, MaxLife: 9 * time.Minute, Log: tlog{t}})
	if err != nil {
		t.Fatalf("cannot start the capacity test: %v", err)
	}
	closed := false
	var env []string // set once the governor is started
	closeNow := func() {
		if closed {
			return
		}
		closed = true
		// The memory comes back first: the cage and everything in it. Then the
		// governor, which runs outside the cage, is stopped. Only then is the
		// session closed: closing checks that nothing of this run is alive
		// (S8), and the first run of this test (2026-12-29) failed because the
		// check found the test's own governor still running.
		rig.CloseCage(s.Cage)
		if env != nil {
			stopGovernor(t, s, env)
		}
		st, err := s.Close()
		if err != nil {
			t.Errorf("session close: %v", err)
		}
		t.Logf("watchdog: %d ticks, lowest available %d MB, worst tick gap %d ms, tripped=%v",
			st.Ticks, st.LowestAvailMB, st.WorstTickGapMs, st.Tripped)
	}
	t.Cleanup(closeNow)
	// As many agents as the cage can hold, each with a little room for its
	// own runtime.
	n := min(most, s.CageMB/(each+20))
	t.Logf("run %s: cage %d MB, up to %d agents of %d MB, one every %s", s.Run, s.CageMB, n, each, every)

	err = s.StartCage(n+8, s.SimExe, "swarm", "--n", itoa(n), "--stagger", every.String(), "--idle-mb", itoa(each), "--jobs", "0",
		"--gate", "none", "--run", s.Run, "--heartbeat", s.Heartbeat, "--linger", "8m", "--max-life", "9m")
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.CageInfo()
	if err != nil {
		t.Fatal(err)
	}
	// The governor runs outside the cage, sees only what is in it, and reads
	// the machine's real memory against the product's own lines: no budget
	// and no config file.
	env = append(s.Env(), brand.Env("SCOPE_ROOT")+"="+itoa(int(info.PID)))
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}

	res := capResult{OS: runtime.GOOS, When: time.Now().Format(time.RFC3339), CageMB: s.CageMB, EachMB: each, FirstGuess: -1}
	t0 := time.Now()
	deadline := t0.Add(time.Duration(n)*every + 40*time.Second)
	last := -1
	fullSince := time.Time{}
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		if ab, ok := s.Guard.Tripped(); ok {
			t.Fatalf("the watchdog ended the run: %s", ab.Reason)
		}
		snap := trySnapshot(s)
		if snap == nil {
			continue
		}
		avail := int(snap.Mem.Avail >> 20)
		if res.TotalMB == 0 {
			res.TotalMB, res.StartMB = int(snap.Mem.Total>>20), avail
			if snap.Level != state.Green {
				t.Fatalf("the machine is at %s before the first agent (%d MB available): nothing to measure", snap.Level, avail)
			}
		}
		count := len(snap.Agents)
		if count != last || snap.Level != state.Green {
			res.Steps = append(res.Steps, capStep{time.Since(t0).Seconds(), count, string(snap.Level), avail, snap.Capacity.Room})
			t.Logf("%5.0f s  %2d agents  %-6s  %5d MB available  room for about %d more", time.Since(t0).Seconds(), count, snap.Level, avail, snap.Capacity.Room)
			last = count
		}
		if count == 1 && res.FirstGuess < 0 {
			res.FirstGuess = snap.Capacity.Room
		}
		res.Agents, res.EndMB = count, avail
		if snap.Level != state.Green {
			res.LeftGreen = true
			break // S5: stop at YELLOW
		}
		if count >= n {
			if fullSince.IsZero() {
				fullSince = time.Now()
			} else if time.Since(fullSince) > 15*time.Second {
				break // the cage holds no more and the level is still GREEN
			}
		}
	}
	// Stop and clean up at once: the cage and everything in it.
	closeNow()

	if tmp, err := rig.RepoTmp(); err == nil {
		os.MkdirAll(filepath.Join(tmp, "perf"), 0o755)
		b, _ := json.MarshalIndent(res, "", "  ")
		os.WriteFile(filepath.Join(tmp, "perf", "host-capacity-"+runtime.GOOS+".json"), b, 0o644)
	}
	if res.TotalMB == 0 {
		t.Fatal("the governor never answered")
	}
	if res.LeftGreen {
		t.Logf("RESULT: the level left GREEN with %d idle agents of %d MB running (%d MB available then, %d MB at the start, %d MB machine). With one agent up, `capacity` had said: room for about %d more.",
			res.Agents, each, res.EndMB, res.StartMB, res.TotalMB, res.FirstGuess)
	} else {
		t.Logf("RESULT: still GREEN with all %d agents of %d MB the %d MB cage can hold (%d MB available then, %d MB at the start). The machine goes further than this test may push it.",
			res.Agents, each, s.CageMB, res.EndMB, res.StartMB)
	}
	if res.Agents == 0 {
		t.Error("no agent was ever seen")
	}

	// The memory comes back: within 20 s the machine has at least what it
	// had at the start, less what one agent holds.
	var back int
	eventually(t, 20*time.Second, "the machine's memory to come back", func() bool {
		h, err := rig.ReadHeadroom()
		if err != nil {
			return false
		}
		back = h.AvailMB
		return back >= res.StartMB-each
	})
	t.Logf("after cleanup: %d MB available", back)
}
