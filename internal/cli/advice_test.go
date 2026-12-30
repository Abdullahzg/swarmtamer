package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/collect"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

type fixedSource struct{ s *state.Snapshot }

func (f fixedSource) Snapshot() (*state.Snapshot, error) { return f.s, nil }

// withSnapshot makes every view in this test read the given snapshot.
func withSnapshot(t *testing.T, s *state.Snapshot) {
	t.Helper()
	old := sourceHook
	sourceHook = func(collect.Options) snapshotSource { return fixedSource{s} }
	t.Cleanup(func() { sourceHook = old })
}

func snap(level string, room int, reason string) *state.Snapshot {
	return &state.Snapshot{Schema: 1, Level: level, Mode: "balanced", Slots: 3, Running: 1, Queued: 2,
		Mem:      state.Mem{Total: 16 << 30, Avail: 6 << 30, UsedPct: 62.4},
		Agents:   []state.Agent{{N: 1, Name: "claude-code"}, {N: 2, Name: "codex"}},
		Capacity: state.Capacity{Room: room, PerAgentMB: 850, HeadroomMB: 1900, Reason: reason},
		Daemon:   &state.Daemon{PID: 4242}}
}

func TestCapacityAnswersInWordsAndInJSON(t *testing.T) {
	s := newSandbox(t)
	withSnapshot(t, snap(state.Green, 2, "1900 MB headroom / 850 MB per agent (median of running agents)"))
	code, out, errOut := s.run("", "capacity")
	if code != 0 || errOut != "" || out != "Room for about 2 more agents (1900 MB headroom / 850 MB per agent (median of running agents)).\n" {
		t.Errorf("capacity: exit %d, stderr %q, stdout %q", code, errOut, out)
	}
	code, out, _ = s.run("", "capacity", "--json")
	var got capacityOut
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("capacity --json: exit %d, %v\n%s", code, err, out)
	}
	want := capacityOut{Room: 2, Level: "GREEN", Advice: "Start at most 2 more now, then check again before the next wave.",
		Reason: "1900 MB headroom / 850 MB per agent (median of running agents)", PerAgentMB: 850, HeadroomMB: 1900,
		Agents: 2, Slots: 3, Running: 1, Queued: 2, Governor: true}
	if got != want {
		t.Errorf("capacity --json:\n got %+v\nwant %+v", got, want)
	}
	for _, key := range []string{`"room"`, `"level"`, `"advice"`, `"governor"`} {
		if !strings.Contains(out, key) {
			t.Errorf("the JSON has no %s field:\n%s", key, out)
		}
	}

	withSnapshot(t, snap(state.Yellow, 0, "memory pressure is YELLOW"))
	_, out, _ = s.run("", "capacity")
	if out != "No room for more agents right now (memory pressure is YELLOW).\n" {
		t.Errorf("capacity under pressure: %q", out)
	}
	_, out, _ = s.run("", "capacity", "--json")
	json.Unmarshal([]byte(out), &got)
	if got.Room != 0 || !strings.HasPrefix(got.Advice, "Do not start more") {
		t.Errorf("capacity --json under pressure: %+v", got)
	}
	withSnapshot(t, snap(state.Green, -3, "x"))
	_, out, _ = s.run("", "capacity", "--json")
	json.Unmarshal([]byte(out), &got)
	if got.Room != 0 {
		t.Errorf("room must never be negative: %d", got.Room)
	}
}

// The real thing, with no governor: the machine is sampled (read only).
func TestCapacityWorksWithoutAGovernor(t *testing.T) {
	s := newSandbox(t)
	code, out, errOut := s.run("", "capacity", "--json")
	var got capacityOut
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || errOut != "" {
		t.Fatalf("exit %d, %v, stderr %q\n%s", code, err, errOut, out)
	}
	if got.Governor || got.Level == "" || got.Room < 0 || got.Advice == "" || got.Reason == "" {
		t.Errorf("unexpected answer without a governor: %+v", got)
	}
}

func TestStatuslineReadsThePublishedState(t *testing.T) {
	s := newSandbox(t)
	os.MkdirAll(s.state, 0o700)
	path := filepath.Join(s.state, "state.json")
	pub := snap(state.Green, 2, "")
	pub.Frozen = 1
	data, _ := json.Marshal(pub)
	os.WriteFile(path, data, 0o600)

	code, out, errOut := s.run(`{"session_id":"abc","model":{"display_name":"Opus"}}`, "statusline")
	if code != 0 || errOut != "" || out != "Swarmtamer: 2 agents | RAM 62% | 1 running | 2 queued | GREEN | 1 frozen\n" {
		t.Errorf("statusline: exit %d, stderr %q, stdout %q", code, errOut, out)
	}

	// Old or damaged state is not shown as if it were current: the machine is
	// read instead, and the line says the governor is off.
	old := time.Now().Add(-time.Minute)
	os.Chtimes(path, old, old)
	for _, damage := range []string{"", "{not json", "{}"} {
		if damage != "" {
			os.WriteFile(path, []byte(damage), 0o600)
		}
		code, out, errOut = s.run("", "statusline")
		if code != 0 || errOut != "" || !strings.HasPrefix(out, "Swarmtamer: ") || !strings.HasSuffix(out, " | governor off\n") || strings.Count(out, "\n") != 1 {
			t.Errorf("statusline with stale or damaged state (%q): exit %d, stderr %q, stdout %q", damage, code, errOut, out)
		}
		if strings.Contains(out, "2 queued") {
			t.Errorf("stale state was shown as current: %q", out)
		}
	}

	t.Setenv(brand.Env("DISABLE"), "1")
	if code, out, errOut = s.run("", "statusline"); code != 0 || out != "" || errOut != "" {
		t.Errorf("statusline with the kill switch: exit %d, %q, %q", code, out, errOut)
	}
}

func TestModeShowsAndSwitches(t *testing.T) {
	s := newSandbox(t)
	cfgPath := filepath.Join(s.state, "config.toml")

	code, out, _ := s.run("", "mode")
	if code != 0 || !strings.HasPrefix(out, "Mode: balanced\n") || !strings.Contains(out, "background") || !strings.Contains(out, "observe") {
		t.Errorf("mode: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Errorf("showing the mode wrote a config file")
	}

	code, out, errOut := s.run("", "mode", "background")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "Mode: background\n") || !strings.Contains(out, "applies when it next starts") {
		t.Errorf("mode background: exit %d, stderr %q\n%s", code, errOut, out)
	}
	if cfg, problems := config.Load(cfgPath); cfg.Mode != "background" || len(problems) != 0 {
		t.Errorf("the saved config has mode %q, problems %v", cfg.Mode, problems)
	}
	if _, out, _ = s.run("", "mode"); !strings.HasPrefix(out, "Mode: background\n") {
		t.Errorf("mode after the switch:\n%s", out)
	}

	// The user's own file keeps everything else.
	mine := "# my settings\nslots = 2\nmode = \"background\"  # for streaming\n\n[thresholds]\nyellow_free_mb = 5000\n"
	os.WriteFile(cfgPath, []byte(mine), 0o600)
	s.run("", "mode", "observe")
	if got, want := s.read(cfgPath), strings.Replace(mine, `"background"`, `"observe"`, 1); got != want {
		t.Errorf("config after mode observe:\n--- want\n%s--- got\n%s", want, got)
	}

	for _, bad := range [][]string{{"mode", "turbo"}, {"mode", "balanced", "extra"}} {
		before := s.read(cfgPath)
		if code, _, errOut := s.run("", bad...); code != 2 || !strings.Contains(errOut, "balanced, background and observe") {
			t.Errorf("%v: exit %d, stderr %q", bad, code, errOut)
		}
		if s.read(cfgPath) != before {
			t.Errorf("%v changed the config", bad)
		}
	}
}

// `doctor` passes on the advice about the system's own memory, and only
// when there is something to say.
func TestDoctorProblemsIncludeTheSystemsOwnMemory(t *testing.T) {
	s := &state.Snapshot{Daemon: &state.Daemon{}, Host: state.Host{OS: "windows"}, Mem: state.Mem{Total: 16 << 30, Kernel: 5 << 30, KernelFixed: 3 << 30}}
	has := func() bool {
		for _, p := range doctorProblems(s) {
			if strings.Contains(p, "Restarting the computer gives it back") {
				return true
			}
		}
		return false
	}
	if !has() {
		t.Errorf("3 GB of fixed system memory on a 16 GB machine is not mentioned: %q", doctorProblems(s))
	}
	s.Mem.KernelFixed = 400 << 20
	if has() {
		t.Errorf("a normal machine is told to restart: %q", doctorProblems(s))
	}
}
