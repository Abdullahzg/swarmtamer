//go:build l3

package l3

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// `mode` with the real program: a running governor switches without being
// restarted (the same process answers before and after), every view shows
// the new mode, the choice is saved for the next governor, and a name that
// is not a mode changes nothing. No memory load: a light session.
func TestModeSwitchesARunningGovernor(t *testing.T) {
	s := startLight(t, "mode1")
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })

	// Three slots by the owner's own setting, so that background mode's one
	// slot is a visible change, and so that the setting is seen to survive.
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte("slots = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	view := func() *state.Snapshot {
		t.Helper()
		r := runGov(t, env, s.GovExe, "", "top", "--json")
		if r.code != 0 {
			t.Fatalf("top --json: exit %d: %s", r.code, r.stderr)
		}
		var snap state.Snapshot
		if err := json.Unmarshal([]byte(r.stdout), &snap); err != nil {
			t.Fatalf("top --json printed invalid JSON: %v\n%s", err, r.stdout)
		}
		if snap.Daemon == nil {
			t.Fatalf("top --json did not come from the running governor:\n%s", r.stdout)
		}
		return &snap
	}
	shows := func(mode string) {
		t.Helper()
		eventually(t, 5*time.Second, "every view to show mode "+mode, func() bool { return view().Mode == mode })
		if r := runGov(t, env, s.GovExe, "", "mode"); r.code != 0 || !strings.HasPrefix(r.stdout, "Mode: "+mode+"\n") {
			t.Errorf("`mode` after switching to %s: exit %d: %s%s", mode, r.code, r.stdout, r.stderr)
		}
		b, err := os.ReadFile(filepath.Join(s.Home, "config.toml"))
		if err != nil || !strings.Contains(string(b), `mode = "`+mode+`"`) {
			t.Errorf("the saved settings do not hold mode %s (err %v):\n%s", mode, err, b)
		}
	}

	first := view()
	if first.Mode != "balanced" || first.Slots != 3 {
		t.Fatalf("a fresh governor is in mode %q with %d slots; want balanced with the 3 slots of its settings", first.Mode, first.Slots)
	}
	pid := first.Daemon.PID

	// Background: one heavy job at a time, and no restart.
	r := runGov(t, env, s.GovExe, "", "mode", "background")
	if r.code != 0 || r.stderr != "" || !strings.Contains(r.stdout, "Mode: background") || !strings.Contains(r.stdout, "nothing was restarted") {
		t.Fatalf("mode background: exit %d, stderr %q\n%s", r.code, r.stderr, r.stdout)
	}
	shows("background")
	if v := view(); v.Slots != 1 || v.Daemon.PID != pid {
		t.Errorf("background: %d slots (want 1), governor pid %d (was %d: it must be the same process)", v.Slots, v.Daemon.PID, pid)
	}

	// A name that is not a mode: refused, nothing changes.
	if r = runGov(t, env, s.GovExe, "", "mode", "turbo"); r.code != 2 || !strings.Contains(r.stderr, "balanced, background and observe") {
		t.Errorf("mode turbo: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	if v := view(); v.Mode != "background" {
		t.Errorf("a refused mode changed the governor to %q", v.Mode)
	}

	// Observe, then a new governor: it starts in the saved mode.
	if r = runGov(t, env, s.GovExe, "", "mode", "observe"); r.code != 0 {
		t.Fatalf("mode observe: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	shows("observe")
	if r = runGov(t, env, s.GovExe, "", "down"); r.code != 0 {
		t.Fatalf("down: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	if r = runGov(t, env, s.GovExe, "", "mode"); r.code != 0 || !strings.HasPrefix(r.stdout, "Mode: observe\n") {
		t.Errorf("`mode` with no governor running: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	if r = runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up again: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	if v := view(); v.Mode != "observe" || v.Daemon.PID == pid {
		t.Errorf("the next governor is in mode %q with pid %d (the old one was %d); want observe in a new process", v.Mode, v.Daemon.PID, pid)
	}

	// Both switches are in the log, in order; the refused one is not.
	r = runGov(t, env, s.GovExe, "", "log", "--json")
	var notes []string
	for _, line := range strings.Split(r.stdout, "\n") {
		var e struct {
			Ev   string `json:"ev"`
			Note string `json:"note"`
		}
		if json.Unmarshal([]byte(line), &e) == nil && e.Ev == "mode" {
			notes = append(notes, e.Note)
		}
	}
	if strings.Join(notes, ",") != "background,observe" {
		t.Errorf("mode changes in the log: %v, want background then observe", notes)
	}

	// Back to the default, so the saved settings end as they began.
	if r = runGov(t, env, s.GovExe, "", "mode", "balanced"); r.code != 0 {
		t.Fatalf("mode balanced: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	shows("balanced")
	if v := view(); v.Slots != first.Slots {
		t.Errorf("back in balanced: %d slots, want %d as at the start", v.Slots, first.Slots)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Home, "config.toml")); !strings.Contains(string(b), "slots = 3") {
		t.Errorf("switching modes lost the owner's other settings:\n%s", b)
	}
}
