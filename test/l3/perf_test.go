//go:build l3

package l3

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// T-PERF-01: what the governor itself costs. Budget (spec 5.11): under 1% of
// one core on average and under 40 MB of memory at 1 Hz.
//
// The governor reads the whole process table of the machine on every pass,
// whatever it is scoped to, so its cost here is its cost in real use. The
// figures are the governor's own: it finds itself in the table it samples and
// writes its CPU share and memory into the state file once a second.

type costRow struct {
	Name    string  `json:"name"`
	Hz      int     `json:"hz"`
	Samples int     `json:"samples"`
	Procs   int     `json:"system_processes"`
	Agents  int     `json:"agents"`
	CPUMean float64 `json:"cpu_pct_mean"` // the governor's own reading of the system's usual count: coarse
	CPUMax  float64 `json:"cpu_pct_max"`
	Busy    float64 `json:"busy_pct_mean"` // the governor's own stopwatch over its loop
	// The system's exact count of the governor's CPU time over the whole
	// window (processor cycles on Windows, scheduler nanoseconds on Linux).
	CPUExact float64 `json:"cpu_pct_exact"`
	Exact    bool    `json:"cpu_exact_measured"`
	RSSMB    float64 `json:"rss_mb_max"`
	TickMs   float64 `json:"pass_ms_mean"`
	// How often a second the whole process table was read, and memory alone.
	Walks   float64 `json:"process_tables_per_sec"`
	Glances float64 `json:"memory_readings_per_sec"`
}

// watchCost reads the state file once a second for d, after letting the
// governor settle.
func watchCost(t *testing.T, s *rig.Session, name string, settle, d time.Duration) costRow {
	t.Helper()
	time.Sleep(settle)
	row := costRow{Name: name}
	var cpu, tick, busy float64
	var last, first time.Time
	var walks0, glances0, walks1, glances1 uint64
	var cpu0 time.Duration
	var cpuAt time.Time
	var pid int
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		var snap state.Snapshot
		b, err := os.ReadFile(filepath.Join(s.Home, "state.json"))
		if err != nil || json.Unmarshal(b, &snap) != nil || snap.Daemon == nil || !snap.At.After(last) {
			continue // not written yet, or the same snapshot as last time
		}
		if first.IsZero() {
			first, walks0, glances0 = snap.At, snap.Daemon.Walks, snap.Daemon.Glances
			pid = snap.Daemon.PID
			if c, ok := cpuTime(pid); ok {
				cpu0, cpuAt, row.Exact = c, time.Now(), true
			}
		}
		last, walks1, glances1 = snap.At, snap.Daemon.Walks, snap.Daemon.Glances
		row.Samples++
		row.Hz, row.Procs, row.Agents = snap.Daemon.Hz, snap.Daemon.ProcsSeen, len(snap.Agents)
		cpu += snap.Daemon.CPUPct
		busy += snap.Daemon.BusyPct
		tick += snap.Daemon.TickMs
		row.CPUMax = max(row.CPUMax, snap.Daemon.CPUPct)
		row.RSSMB = max(row.RSSMB, float64(snap.Daemon.RSS)/(1<<20))
	}
	if row.Samples == 0 {
		t.Fatalf("%s: the governor wrote no state file in %s", name, d)
	}
	row.CPUMean, row.TickMs, row.Busy = cpu/float64(row.Samples), tick/float64(row.Samples), busy/float64(row.Samples)
	if secs := last.Sub(first).Seconds(); secs > 0 {
		row.Walks, row.Glances = float64(walks1-walks0)/secs, float64(glances1-glances0)/secs
	}
	if row.Exact {
		c, ok := cpuTime(pid)
		if took := time.Since(cpuAt); ok && took > time.Second {
			row.CPUExact = 100 * float64(c-cpu0) / float64(took)
		} else {
			row.Exact = false
		}
	}
	exact := "no exact count on this system"
	if row.Exact {
		exact = fmt.Sprintf("%.2f%% of one core, counted exactly", row.CPUExact)
	}
	t.Logf("%-34s %d Hz  %3d system processes  %2d agents   CPU: %s; its loop worked %.2f%% of the time by its own stopwatch; the coarse count read %.2f%% (max %.2f%%)   memory %.1f MB   one pass %.2f ms   (%d samples; %.2f process tables and %.2f memory readings a second)",
		name, row.Hz, row.Procs, row.Agents, exact, row.Busy, row.CPUMean, row.CPUMax, row.RSSMB, row.TickMs, row.Samples, row.Walks, row.Glances)
	return row
}

func saveCost(t *testing.T, file string, rows []costRow) {
	t.Helper()
	tmp, err := rig.RepoTmp()
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Join(tmp, "perf"), 0o755)
	b, _ := json.MarshalIndent(map[string]any{"os": runtime.GOOS, "when": time.Now().Format(time.RFC3339), "rows": rows}, "", "  ")
	os.WriteFile(filepath.Join(tmp, "perf", file+"-"+runtime.GOOS+".json"), b, 0o644)
}

// Thresholds that keep a budget of 2,000 MB with nothing in it calm (1 Hz),
// or under pressure without anything to act on (4 Hz).
const (
	calmLines = "[thresholds]\nyellow_free_mb = 3\norange_free_mb = 2\nred_free_mb = 1\n"
	busyLines = "[thresholds]\nyellow_free_mb = 2100\norange_free_mb = 2\nred_free_mb = 1\n"
)

// overBudget fails the test when the governor costs more than limit percent
// of one core. The judge is the system's exact count of its CPU time over the
// whole window. The governor's own reading (cpu_pct in the state file) comes
// from the usual count, which moves in whole clock ticks of 15.6 ms on
// Windows: over 20 seconds the same build has read 0.6% and 1.3% for the same
// work, so it is logged and not judged. Where there is no exact count, the
// governor's stopwatch over its loop is the judge.
func overBudget(t *testing.T, row costRow, limit float64) {
	t.Helper()
	if row.Busy <= 0 {
		t.Errorf("%s: the governor's stopwatch reads %.2f%%; it must have done something", row.Name, row.Busy)
	}
	if row.Exact {
		if row.CPUExact > limit {
			t.Errorf("%s: %.2f%% of one core, counted exactly; the budget is %.0f%%", row.Name, row.CPUExact, limit)
		}
		return
	}
	if row.Busy > limit {
		t.Errorf("%s: its loop worked %.2f%% of the time by its own stopwatch; the budget is %.0f%% of one core", row.Name, row.Busy, limit)
	}
}

func checkCost(t *testing.T, row costRow, hz int) {
	t.Helper()
	if row.Hz != hz {
		t.Errorf("%s: the governor ran at %d Hz, the test meant to measure %d Hz", row.Name, row.Hz, hz)
	}
	// The budget is given for 1 Hz. Four passes a second may cost four times
	// that; more would mean a pass has become expensive.
	overBudget(t, row, float64(hz))
	if row.RSSMB > 40 {
		t.Errorf("%s: %.1f MB of memory; the budget is 40 MB", row.Name, row.RSSMB)
	}
}

// First half: the real process table of this machine, nothing of ours in it.
// No cage and no memory load, so it runs in a light session.
func TestGovernorCostOnTheRealProcessTable(t *testing.T) {
	s := startLight(t, "perf1")
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })
	var rows []costRow
	for _, c := range []struct {
		name, lines string
		hz          int
	}{
		{"real process table, calm", calmLines, 1},
		{"real process table, under pressure", busyLines, 4},
	} {
		runGov(t, env, s.GovExe, "", "down")
		if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(c.lines), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
			t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
		}
		row := watchCost(t, s, c.name, 4*time.Second, 20*time.Second)
		checkCost(t, row, c.hz)
		rows = append(rows, row)
	}
	saveCost(t, "governor-cost", rows)
}

// What it costs in real use, where the reading is the machine's own memory
// and not a budget: with nothing to act on the governor reads memory at the
// level's rate and the whole process table less often (every other second in
// GREEN, once a second in YELLOW). The governor here only watches, and only
// what this test starts, which is nothing.
func TestGovernorCostOnRealMemoryReadings(t *testing.T) {
	s := startLight(t, "perf1c")
	env := append(s.Env(), brand.Env("SCOPE_ROOT")+"="+itoa(os.Getpid()))
	t.Cleanup(func() { stopGovernor(t, s, env) })
	var rows []costRow
	// The lines are set so that the level does not depend on how full the
	// machine happens to be: free memory is always above 3 MB, and always
	// below all the memory the machine has. (A fixed 14,000 MB was not above
	// the 15,061 MB free on GitHub's 16 GB Linux machine.)
	host, err := sample.New().Sample()
	if err != nil {
		t.Fatal(err)
	}
	allOfIt := fmt.Sprintf("[thresholds]\nyellow_free_mb = %d\norange_free_mb = 2\nred_free_mb = 1\n", host.Mem.Total>>20)
	for _, c := range []struct {
		name, lines    string
		hz             int
		walks, glances float64 // a second
	}{
		{"real readings, GREEN, nobody watching", "[thresholds]\nyellow_free_mb = 3\norange_free_mb = 2\nred_free_mb = 1\n", 1, 0.5, 0.5},
		{"real readings, YELLOW", allOfIt, 4, 1, 3},
	} {
		runGov(t, env, s.GovExe, "", "down")
		if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte("mode = \"observe\"\n"+c.lines), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
			t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
		}
		// `up` asked for the state; the governor forgets that after 3 s.
		row := watchCost(t, s, c.name, 6*time.Second, 40*time.Second)
		if row.Hz != c.hz {
			t.Errorf("%s: %d looks a second, want %d", c.name, row.Hz, c.hz)
		}
		if row.Walks < c.walks*0.8 || row.Walks > c.walks*1.25 {
			t.Errorf("%s: the process table was read %.2f times a second, want about %.1f", c.name, row.Walks, c.walks)
		}
		if row.Glances < c.glances*0.8 || row.Glances > c.glances*1.25 {
			t.Errorf("%s: memory alone was read %.2f times a second, want about %.1f", c.name, row.Glances, c.glances)
		}
		// The budget is for one look a second in GREEN; YELLOW must now fit it too.
		overBudget(t, row, 1)
		if row.RSSMB > 40 {
			t.Errorf("%s: %.1f MB of memory; the budget is 40 MB", c.name, row.RSSMB)
		}
		rows = append(rows, row)
	}
	saveCost(t, "governor-cost-real-readings", rows)
}

// Second half: the same with 16 sim agents under the governor's eye. They
// hold a little memory each, so this one needs a cage.
func TestGovernorCostWithSixteenAgents(t *testing.T) {
	// A sim agent takes about 15 MB before it holds anything, whatever the
	// scale: sixteen of them and the swarm that starts them do not fit a cage
	// much below 340 MB (twelve got into 233 MB).
	s := startAtLeast(t, "perf1b", 420, 340)
	const n = 16
	err := s.StartCage(64, s.SimExe, "swarm", "--n", itoa(n), "--stagger", "100ms", "--idle-mb", "4", "--jobs", "0",
		"--gate", "none", "--run", s.Run, "--heartbeat", s.Heartbeat, "--linger", "75s", "--max-life", "3m")
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.CageInfo()
	if err != nil {
		t.Fatal(err)
	}
	// The governor runs outside the cage, scoped to it, on a budget far above
	// what the agents hold: calm or "under pressure" is set by the lines alone.
	env := append(s.Env(), brand.Env("SCOPE_ROOT")+"="+itoa(int(info.PID)), brand.Env("BUDGET_MB")+"=2000")
	t.Cleanup(func() { stopGovernor(t, s, env) })
	var rows []costRow
	for _, c := range []struct {
		name, lines string
		hz          int
	}{
		{"real process table + 16 agents, calm", calmLines, 1},
		{"real process table + 16 agents, under pressure", busyLines, 4},
	} {
		runGov(t, env, s.GovExe, "", "down")
		// Watch only: with 16 trees in view, "under pressure" must not start
		// freezing anything; this test measures the looking, not the acting.
		if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte("mode = \"observe\"\n"+c.lines), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
			t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
		}
		row := watchCost(t, s, c.name, 5*time.Second, 20*time.Second)
		if row.Agents != n {
			t.Errorf("%s: the governor saw %d agents, want %d", c.name, row.Agents, n)
		}
		checkCost(t, row, c.hz)
		rows = append(rows, row)
	}
	saveCost(t, "governor-cost-16-agents", rows)
}

// T-CHA-06 on real processes: an agent whose work starts 2,000 short-lived
// processes a minute. The governor's memory stays flat while it watches.
func TestGovernorMemoryStaysFlatUnderProcessChurn(t *testing.T) {
	s := start(t, "cha6", 300)
	report := filepath.Join(s.Dir, "churn.json")
	const perMinute, churnFor = 2000, 70 * time.Second
	err := s.StartCage(96, s.SimExe, "agent", "--name", "churn", "--idle-mb", itoa(s.MB(8)), "--jobs", "0", "--gate", "none",
		"--churn-rate", itoa(perMinute), "--churn-for", churnFor.String(), "--churn-report", report,
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--max-life", "3m")
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.CageInfo()
	if err != nil {
		t.Fatal(err)
	}
	env := append(s.Env(), brand.Env("SCOPE_ROOT")+"="+itoa(int(info.PID)), brand.Env("BUDGET_MB")+"=2000")
	t.Cleanup(func() { stopGovernor(t, s, env) })
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(calmLines), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	// The first ten seconds: the governor's memory once it has seen the churn.
	early := watchCost(t, s, "under churn, first 10 s", 3*time.Second, 10*time.Second)
	if early.Agents != 1 {
		t.Fatalf("the governor sees %d agents, want the one that churns", early.Agents)
	}
	// And most of a minute later.
	late := watchCost(t, s, "under churn, after 50 s more", 40*time.Second, 10*time.Second)

	if code, err := s.WaitCage(60 * time.Second); err != nil || code != 0 {
		t.Fatalf("the churning agent: exit %d, %v", code, err)
	}
	var rep struct {
		Started int `json:"started"`
		Failed  int `json:"failed"`
	}
	if err := rig.ReadJSON(report, &rep); err != nil {
		t.Fatalf("no churn report: %v", err)
	}
	t.Logf("%d short-lived processes started in %s (%d did not start); governor memory %.1f MB early, %.1f MB late",
		rep.Started, churnFor, rep.Failed, early.RSSMB, late.RSSMB)
	if want := perMinute * int(churnFor.Seconds()) / 60 * 9 / 10; rep.Started < want {
		t.Errorf("only %d processes were started, want at least %d: the test did not reach 2,000 a minute", rep.Started, want)
	}
	if grow := late.RSSMB - early.RSSMB; grow > 3 {
		t.Errorf("the governor's memory grew by %.1f MB (%.1f to %.1f MB) while %d processes came and went", grow, early.RSSMB, late.RSSMB, rep.Started)
	}
	if late.RSSMB > 40 {
		t.Errorf("the governor holds %.1f MB; the budget is 40 MB", late.RSSMB)
	}
	saveCost(t, "governor-cost-churn", []costRow{early, late})
}
