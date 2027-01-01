package gpu

import (
	"errors"
	"testing"
	"time"
)

// TestReadsThisMachine reads the real cards of the machine the test runs on,
// where it has any, and checks that the numbers hang together. A machine
// with no card (most build servers) skips it.
func TestReadsThisMachine(t *testing.T) {
	r, err := Open()
	if err != nil {
		t.Skipf("nothing to read here: %v", err)
	}
	defer r.Close()
	var rd *Reading
	var took time.Duration
	for i := 0; i < 3; i++ {
		if i > 0 {
			time.Sleep(time.Second)
		}
		t0 := time.Now()
		rd, err = r.Read()
		took = time.Since(t0)
		if errors.Is(err, ErrNone) {
			// A machine that keeps the counters but has no card (a server).
			t.Skip("no graphics card on this machine")
		}
		if err != nil {
			t.Fatalf("read %d: %v", i+1, err)
		}
	}
	t.Logf("the last read took %.1f ms", float64(took.Microseconds())/1000)
	if len(rd.Adapters) == 0 {
		t.Fatal("a reading with no card")
	}
	var usedByCards uint64
	for _, a := range rd.Adapters {
		t.Logf("card %q (%s): busy %.1f%%, memory %d of %d MB, shared %d MB", a.Name, Short(a.Name), a.Busy, a.Used>>20, a.Total>>20, a.Shared>>20)
		if a.Name == "" {
			t.Error("a card with no name")
		}
		if a.Busy < 0 || a.Busy > 100 {
			t.Errorf("%s: busy %.1f%% is not a share", a.Name, a.Busy)
		}
		if a.Total > 0 && a.Used > a.Total+a.Total/4 {
			t.Errorf("%s: %d MB in use of %d MB", a.Name, a.Used>>20, a.Total>>20)
		}
		usedByCards += a.Used
	}
	pids := rd.PIDs()
	for i, pid := range pids {
		u := rd.Use(pid)
		if i < 8 {
			t.Logf("  pid %-6d busy %5.1f%%  memory %4d MB  shared %4d MB", pid, u.Busy, u.Mem>>20, u.Shared>>20)
		}
	}
	all := rd.Use(pids...)
	t.Logf("%d processes use a card; together busy %.1f%%, memory %d MB (the cards say %d MB)", len(pids), all.Busy, all.Mem>>20, usedByCards>>20)
	if !rd.PerProcess {
		return
	}
	var busiest float64
	for _, a := range rd.Adapters {
		busiest = max(busiest, a.Busy)
	}
	if all.Busy > busiest+0.01 {
		t.Errorf("the processes together are busier (%.1f%%) than the busiest card (%.1f%%)", all.Busy, busiest)
	}
	// Memory is not held to such a rule: Windows counts a surface that two
	// processes share (a window and the desktop compositor) for both, so the
	// processes can add up to more than the card says is in use.
}
