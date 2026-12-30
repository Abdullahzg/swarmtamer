//go:build l3

// Package l3 holds the integration tests: the real binaries against simulated
// agents inside a small memory cage, with the watchdog running. Run them with
// `go run ./tools/dev l3`.
package l3

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

type tlog struct{ t *testing.T }

func (w tlog) Write(p []byte) (int, error) {
	if s := strings.TrimRight(string(p), "\r\n"); s != "" {
		w.t.Log(s)
	}
	return len(p), nil
}

// start opens a guarded session. A refused preflight fails the test: a gate
// is never green on a test that did not run.
//
// The cage is as large as the machine has safe room for, up to wantMB, and
// the sims scale what they hold with it. What does not scale is what a
// process costs before it holds anything (about 15 MB each). So a cage under
// half the wanted size is refused here, in plain words, rather than left to
// fail inside the test as processes that cannot start: eight agents and their
// jobs ran out of memory in a 216 MB cage where 640 MB was wanted.
func start(t *testing.T, prefix string, wantMB int) *rig.Session {
	t.Helper()
	return startAtLeast(t, prefix, wantMB, wantMB/2)
}

// startAtLeast is start for a test that knows its own floor.
func startAtLeast(t *testing.T, prefix string, wantMB, minMB int) *rig.Session {
	t.Helper()
	s, err := rig.NewSession(rig.SessionOptions{Prefix: prefix, WantMB: wantMB, MaxLife: 4 * time.Minute, Log: tlog{t}})
	if err != nil {
		t.Fatalf("cannot start a guarded session: %v", err)
	}
	if s.CageMB < minMB {
		if _, err := s.Close(); err != nil {
			t.Errorf("session close: %v", err)
		}
		t.Fatalf("the machine has safe room for a %d MB cage only; this test needs %d MB (it wants %d). Not run. Close some apps and try again.", s.CageMB, minMB, wantMB)
	}
	t.Logf("run %s: cage %d MB (scale %.2f)", s.Run, s.CageMB, s.Scale)
	t.Cleanup(func() {
		st, err := s.Close()
		if err != nil {
			t.Errorf("session close: %v", err)
		}
		t.Logf("watchdog: %d ticks, lowest available %d MB, worst tick gap %d ms, tripped=%v",
			st.Ticks, st.LowestAvailMB, st.WorstTickGapMs, st.Tripped)
	})
	return s
}

// startLight opens a guarded session for a test that starts only small,
// short processes: no cage and no memory load. The watchdog and the
// "nothing left behind" check are the same as everywhere else.
func startLight(t *testing.T, prefix string) *rig.Session {
	t.Helper()
	s, err := rig.NewSession(rig.SessionOptions{Prefix: prefix, Light: true, MaxLife: 4 * time.Minute, Log: tlog{t}})
	if err != nil {
		t.Fatalf("cannot start a guarded session: %v", err)
	}
	t.Logf("run %s: light session (no cage)", s.Run)
	t.Cleanup(func() {
		st, err := s.Close()
		if err != nil {
			t.Errorf("session close: %v", err)
		}
		t.Logf("watchdog: %d ticks, lowest available %d MB, worst tick gap %d ms, tripped=%v",
			st.Ticks, st.LowestAvailMB, st.WorstTickGapMs, st.Tripped)
	})
	return s
}

// gov runs the governor binary and returns stdout, stderr and the exit code.
func gov(t *testing.T, s *rig.Session, args ...string) (string, string, int) {
	t.Helper()
	c := exec.Command(s.GovExe, args...)
	c.Env = s.Env()
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("%s %v: %v", s.GovExe, args, err)
		}
	}
	return out.String(), errb.String(), code
}

// snapshot runs a view with --json and decodes it.
func snapshot(t *testing.T, s *rig.Session, args ...string) *state.Snapshot {
	t.Helper()
	out, errOut, code := gov(t, s, args...)
	if code != 0 {
		t.Fatalf("%v exited %d: %s", args, code, errOut)
	}
	var snap state.Snapshot
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("%v printed invalid JSON: %v\n%s", args, err, out)
	}
	return &snap
}

func itoa(n int) string { return strconv.Itoa(n) }

// eventually polls until ok returns true.
func eventually(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for: %s", d, what)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
