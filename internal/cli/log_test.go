package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `log` reads the event file, which holds what earlier governors wrote too
// (found by the integration test for `mode`: after a restart the log showed
// only the new governor's events), and shows its last lines.
func TestLogShowsTheEventFile(t *testing.T) {
	s := newSandbox(t)
	if code, out, _ := s.run("", "log"); code != 0 || !strings.Contains(out, "Nothing has been logged yet") {
		t.Errorf("log with no file: exit %d\n%s", code, out)
	}
	var b strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, `{"t":"2026-12-29T10:00:%02dZ","ev":"mode","note":"m%d"}`+"\n", i, i)
	}
	b.WriteString("not an event\n")
	if err := os.MkdirAll(s.state, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.state, "events.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := s.run("", "log", "--json", "-n", "3")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 3 || !strings.Contains(lines[0], `"note":"m57"`) || !strings.Contains(lines[2], `"note":"m59"`) {
		t.Errorf("log --json -n 3: exit %d\n%s", code, out)
	}

	got, found := readEvents(path, 100)
	if !found || len(got) != 60 || got[0].Note != "m0" || got[59].Kind != "mode" {
		t.Errorf("readEvents: found %v, %d events", found, len(got))
	}
	if got, found = readEvents(filepath.Join(s.state, "missing.jsonl"), 5); found || got != nil {
		t.Errorf("readEvents on a missing file: found %v, %d events", found, len(got))
	}
}
