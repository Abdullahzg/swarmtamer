package rig

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// WatchdogOptions configures one watchdog process.
type WatchdogOptions struct {
	Run           string
	Dir           string // run directory: ABORTED.json, watchdog.json, watchdog.ready, stop
	Cage          string
	Heartbeat     string
	MinAvailMB    int           // trip when host available falls below this (0 = default line)
	MaxCommitPct  float64       // Windows: trip when commit passes this (0 = 90)
	MaxSwapGrowMB int           // Linux: trip when swap use grows by this (0 = 512)
	MaxLife       time.Duration // 0 = 10 minutes
	Tick          time.Duration // 0 = 250 ms
}

// Watchdog watches host memory and ends the run when it gets dangerous. It
// is a separate process, started before any load, and it shares nothing with
// the code under test.
func Watchdog(o WatchdogOptions, stderr io.Writer) int {
	if o.Run == "" || o.Dir == "" {
		fmt.Fprintln(stderr, "watchdog: --run and --dir are required")
		return ExitUsage
	}
	if o.Tick <= 0 {
		o.Tick = 250 * time.Millisecond
	}
	if o.MaxLife <= 0 || o.MaxLife > MaxRunLife {
		o.MaxLife = MaxRunLife
	}
	if o.MaxCommitPct <= 0 {
		o.MaxCommitPct = 90
	}
	if o.MaxSwapGrowMB <= 0 {
		o.MaxSwapGrowMB = 512
	}
	raisePriority()
	first, err := sample.ReadMem()
	if err != nil {
		fmt.Fprintln(stderr, "watchdog: cannot read memory:", err)
		return ExitFail
	}
	if o.MinAvailMB <= 0 {
		o.MinAvailMB = DefaultTripMB(first)
	}
	swap0 := int64(first.SwapTotal) - int64(first.SwapFree)
	smp := sample.New()
	smp.Sample() // warm the command line cache so a trip is fast

	st := WatchdogStatus{Run: o.Run, Started: time.Now(), MinAvailMB: o.MinAvailMB, MaxCommitPct: o.MaxCommitPct,
		LowestAvailMB: int(first.Avail >> 20)}
	finish := func(code int) int {
		st.Ended = time.Now()
		WriteJSON(filepath.Join(o.Dir, "watchdog.json"), st)
		return code
	}
	abort := func(reason string, m sample.SysMem, swapGrow int) int {
		t0 := time.Now()
		var before []uint32
		if snap, err := smp.Sample(); err == nil {
			for _, p := range Marked(snap, o.Run) {
				before = append(before, p.PID)
			}
		}
		closed := true
		if o.Cage != "" {
			closed = CloseCage(o.Cage) == nil
		}
		killed := KillMarked(smp, o.Run)
		seen := map[uint32]bool{}
		var all []uint32
		for _, pid := range append(before, killed...) {
			if !seen[pid] {
				seen[pid] = true
				all = append(all, pid)
			}
		}
		ab := Aborted{Run: o.Run, Reason: reason, At: t0, AvailMB: int(m.Avail >> 20), CommitPct: m.CommitPct(),
			SwapGrowthMB: swapGrow, Killed: all, CageClosed: closed, ReactMs: time.Since(t0).Milliseconds()}
		WriteJSON(filepath.Join(o.Dir, "ABORTED.json"), ab)
		fmt.Fprintf(stderr, "watchdog: ABORTED run %s: %s (available %d MB, commit %.0f%%)\n", o.Run, reason, ab.AvailMB, ab.CommitPct)
		st.Tripped, st.Reason = true, reason
		return finish(ExitTripped)
	}

	// Inside WSL the VM's memory comes out of Windows: watch the host too.
	var hostMu sync.Mutex
	var host *HostReading
	if needHost() {
		go func() {
			for {
				if hr, ok := readHost(); ok {
					hostMu.Lock()
					host = &hr
					hostMu.Unlock()
				}
				time.Sleep(2 * time.Second)
			}
		}()
	}

	stopFile := filepath.Join(o.Dir, "stop")
	t := time.NewTicker(o.Tick)
	defer t.Stop()
	last := time.Now()
	for {
		<-t.C
		now := time.Now()
		if gap := now.Sub(last).Milliseconds(); gap > st.WorstTickGapMs {
			st.WorstTickGapMs = gap
		}
		last = now
		st.Ticks++
		m, err := sample.ReadMem()
		if err != nil {
			return abort("cannot read host memory: "+err.Error(), m, 0)
		}
		availMB := int(m.Avail >> 20)
		st.LowestAvailMB = min(st.LowestAvailMB, availMB)
		if c := m.CommitPct(); c > st.HighestCommit {
			st.HighestCommit = c
		}
		swapGrow := int((int64(m.SwapTotal) - int64(m.SwapFree) - swap0) >> 20)
		st.MaxSwapGrowMB = max(st.MaxSwapGrowMB, swapGrow)

		switch {
		case availMB < o.MinAvailMB:
			return abort(fmt.Sprintf("host available memory %d MB fell below %d MB", availMB, o.MinAvailMB), m, swapGrow)
		case runtime.GOOS == "windows" && m.CommitPct() > o.MaxCommitPct:
			return abort(fmt.Sprintf("commit %.0f%% passed %.0f%%", m.CommitPct(), o.MaxCommitPct), m, swapGrow)
		case runtime.GOOS != "windows" && swapGrow >= o.MaxSwapGrowMB:
			return abort(fmt.Sprintf("swap use grew by %d MB", swapGrow), m, swapGrow)
		case now.Sub(st.Started) > o.MaxLife:
			return abort(fmt.Sprintf("time limit of %s reached", o.MaxLife), m, swapGrow)
		}
		hostMu.Lock()
		hr := host
		hostMu.Unlock()
		if hr != nil {
			st.LowestHostAvailMB = hr.AvailMB
			if st.LowestHostSeenMB == 0 || hr.AvailMB < st.LowestHostSeenMB {
				st.LowestHostSeenMB = hr.AvailMB
			}
			if hr.AvailMB < hr.LineMB() {
				return abort(fmt.Sprintf("the Windows host's available memory %d MB fell below %d MB", hr.AvailMB, hr.LineMB()), m, swapGrow)
			}
			if hr.CommitPct > o.MaxCommitPct {
				return abort(fmt.Sprintf("the Windows host's commit %.0f%% passed %.0f%%", hr.CommitPct, o.MaxCommitPct), m, swapGrow)
			}
		}
		if o.Heartbeat != "" && now.Sub(st.Started) > 5*time.Second {
			if fi, err := os.Stat(o.Heartbeat); err != nil || now.Sub(fi.ModTime()) > watchdogStale {
				return abort("the test runner is gone (heartbeat stale)", m, swapGrow)
			}
		}
		if _, err := os.Stat(stopFile); err == nil {
			return finish(ExitOK)
		}
		if st.Ticks == 1 {
			os.WriteFile(filepath.Join(o.Dir, "watchdog.ready"), []byte(fmt.Sprint(os.Getpid())), 0o644)
		}
		if st.Ticks%8 == 0 {
			smp.Sample()
		}
	}
}

// TripRecord is written when the watchdog's own trip test passes.
type TripRecord struct {
	Boot    int64     `json:"boot"`
	At      time.Time `json:"at"`
	OS      string    `json:"os"`
	ReactMs int64     `json:"react_ms"`
	TripMs  int64     `json:"trip_ms"`
	Run     string    `json:"run"`
}

func tripRecordPath() (string, error) {
	tmp, err := RepoTmp()
	if err != nil {
		return "", err
	}
	return filepath.Join(tmp, "watchdog-trip-"+runtime.GOOS+".json"), nil
}

// TripTestPassed reports whether the watchdog's trip test has passed in this
// boot session (safety rule S3).
func TripTestPassed() bool {
	p, err := tripRecordPath()
	if err != nil {
		return false
	}
	var r TripRecord
	if ReadJSON(p, &r) != nil {
		return false
	}
	d := r.Boot - BootTime()
	return d > -120 && d < 120
}
