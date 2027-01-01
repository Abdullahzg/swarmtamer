//go:build windows

package gpu

import (
	"errors"
	"testing"
	"time"
)

// TestComputeWorkIsSeenOnThisMachine reads the real cards where the machine
// has a card of NVIDIA's that is in use and the driver's nvidia-smi, and
// checks that the reading is never below what nvidia-smi said at that
// moment: for the card and for every process it names. Other machines skip.
func TestComputeWorkIsSeenOnThisMachine(t *testing.T) {
	r, err := Open()
	if err != nil {
		t.Skipf("nothing to read here: %v", err)
	}
	defer r.Close()
	w := r.(*winReader)
	if w.smiPath == "" {
		t.Skip("no nvidia-smi on this machine")
	}
	time.Sleep(time.Second)
	t0 := time.Now()
	rd, err := r.Read()
	took := time.Since(t0)
	if errors.Is(err, ErrNone) {
		t.Skip("no graphics card on this machine")
	}
	if err != nil {
		t.Fatal(err)
	}
	look := w.smiLast
	if look == nil {
		t.Skip("no card of NVIDIA's is in use (or nvidia-smi gave no answer), so it was not asked")
	}
	t.Logf("the read, nvidia-smi included, took %.0f ms", float64(took.Microseconds())/1000)
	for _, c := range look.cards {
		found := false
		for _, a := range rd.Adapters {
			if Short(a.Name) == Short(c.Name) {
				found = true
				t.Logf("%s: nvidia-smi says busy %.0f%%, memory %d MB; the reading says busy %.1f%%, memory %d MB", c.Name, c.Busy, c.Used>>20, a.Busy, a.Used>>20)
				if a.Busy < c.Busy {
					t.Errorf("%s: shown as %.1f%% busy, nvidia-smi says %.0f%%", c.Name, a.Busy, c.Busy)
				}
			}
		}
		if !found {
			t.Errorf("nvidia-smi names the card %q, the reading does not have it: %+v", c.Name, rd.Adapters)
		}
	}
	for _, p := range look.procs {
		u := rd.Use(p.pid)
		t.Logf("  pid %d: nvidia-smi says busy %.0f%%; the reading says busy %.1f%%, memory %d MB", p.pid, p.busy, u.Busy, u.Mem>>20)
		if p.busy > 0 && u.Busy < p.busy {
			t.Errorf("pid %d: shown as %.1f%% busy, nvidia-smi says %.0f%%", p.pid, u.Busy, p.busy)
		}
	}
	// A second read a moment later uses the same answer: the tool is not
	// run for every look.
	if _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	if w.smiLast != look {
		t.Error("nvidia-smi was asked again within its own pace")
	}
}
