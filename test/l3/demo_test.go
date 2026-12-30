//go:build l3

package l3

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/demo"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
)

// T-DEMO-01 (gate G5: "`demo` runs clean"): the demo runs both rounds inside
// its 1.5 GB box, every job finishes under the governor, and nothing is left
// behind. The demo runs inside this test's own cage, so a watchdog trip ends
// all of it.
func TestDemoRunsClean(t *testing.T) {
	var out bytes.Buffer
	s, err := rig.NewSession(rig.SessionOptions{Prefix: "demo", WantMB: demo.FullBoxMB, MaxLife: 5 * time.Minute, Log: io.MultiWriter(tlog{t}, &out)})
	if err != nil {
		t.Fatalf("cannot start a guarded session: %v", err)
	}
	t.Cleanup(func() {
		st, err := s.Close()
		if err != nil {
			t.Errorf("session close: %v", err)
		}
		t.Logf("watchdog: %d ticks, lowest available %d MB, tripped=%v", st.Ticks, st.LowestAvailMB, st.Tripped)
	})
	if s.CageMB < demo.MinBoxMB {
		t.Fatalf("the machine has room for a %d MB box only; the demo needs %d MB. Not run.", s.CageMB, demo.MinBoxMB)
	}
	// The demo sizes its own box from what the machine has, by the same rule
	// as this cage. This cage is the outer guard: it holds the demo command
	// and, on Windows, the demo's box as well.
	if err := s.StartCage(160, s.GovExe, "demo", "--json"); err != nil {
		t.Fatal(err)
	}
	code, err := s.WaitCage(4 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	text := out.String()
	from, to := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if from < 0 || to < from {
		t.Fatalf("the demo exited %d and printed no result:\n%s", code, text)
	}
	var res demo.Result
	if err := json.Unmarshal([]byte(text[from:to+1]), &res); err != nil {
		t.Fatalf("the demo's result does not parse: %v\n%s", err, text)
	}
	t.Logf("box %d MB, %d agents, jobs of %d MB", res.BoxMB, res.Agents, res.JobMB)
	if res.Without != nil {
		t.Logf("without the governor: %+v", *res.Without)
	}
	t.Logf("with the governor:    %+v", res.With)

	if code != 0 || !res.OK {
		t.Errorf("the demo exited %d, ok=%v", code, res.OK)
	}
	if res.BoxMB > demo.FullBoxMB || res.BoxMB < demo.MinBoxMB {
		t.Errorf("the box was %d MB; it must be between %d and %d", res.BoxMB, demo.MinBoxMB, demo.FullBoxMB)
	}
	jobs := res.Agents * 2
	w := res.With
	if w.Jobs != jobs || w.Finished != jobs || w.Crashed != 0 {
		t.Errorf("with the governor: %d of %d jobs finished, %d crashed; want all finished", w.Finished, jobs, w.Crashed)
	}
	if w.MaxAtOnce < 1 || w.MaxAtOnce > 3 {
		t.Errorf("with the governor up to %d jobs ran at once; the demo allows at most 3", w.MaxAtOnce)
	}
	if w.PeakMB > res.BoxMB {
		t.Errorf("the box peaked at %d MB, above its %d MB limit", w.PeakMB, res.BoxMB)
	}
	if res.Without == nil {
		t.Fatalf("the round without the governor is missing")
	}
	// The comparison is the demo's point: on its own the swarm must run out
	// of memory, or the demo shows nothing.
	if res.Without.Crashed == 0 {
		t.Errorf("without the governor nothing crashed (%d at once, peak %d MB of %d): the demo's sizes do not make its point",
			res.Without.MaxAtOnce, res.Without.PeakMB, res.BoxMB)
	}
	if res.Leftovers != 0 {
		t.Errorf("%d demo processes had to be ended by force", res.Leftovers)
	}
}
