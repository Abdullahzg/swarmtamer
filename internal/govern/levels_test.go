package govern

import (
	"testing"
	"time"
)

func TestDefaultThresholds16GB(t *testing.T) {
	th := DefaultThresholds(16 * gb)
	if th.GreenFree != 16*gb/100*20 {
		t.Errorf("green line = %d MB", th.GreenFree/mb)
	}
	// Spec example for 16 GB: about 3.2 GB, 1.6 GB and 0.8 GB.
	if th.GreenFree/mb != 3276 || th.OrangeFree/mb != 1638 || th.RedFree/mb != 819 {
		t.Errorf("green %d MB, orange %d MB, red %d MB", th.GreenFree/mb, th.OrangeFree/mb, th.RedFree/mb)
	}
	if th.AdmitFloor != (th.OrangeFree+th.GreenFree)/2 {
		t.Errorf("admit floor %d MB", th.AdmitFloor/mb)
	}
	if DefaultSlots(16*gb) != 3 || DefaultSlots(15710*mb) != 3 || DefaultSlots(8*gb) != 1 || DefaultSlots(32*gb) != 6 || DefaultSlots(2*gb) != 1 {
		t.Errorf("slots: 16GB=%d 15.3GB=%d 8GB=%d 32GB=%d", DefaultSlots(16*gb), DefaultSlots(15710*mb), DefaultSlots(8*gb), DefaultSlots(32*gb))
	}
}

func TestThresholdsSmallBudget(t *testing.T) {
	th := DefaultThresholds(4 * gb)
	if !(th.RedFree < th.OrangeFree && th.OrangeFree < th.GreenFree && th.GreenFree < 2*gb) {
		t.Fatalf("lines out of order on a small budget: %+v", th)
	}
}

func TestInstantLevels(t *testing.T) {
	th := DefaultThresholds(16 * gb)
	cases := []struct {
		s    Signals
		want Level
	}{
		{Signals{Avail: 8 * gb}, Green},
		{Signals{Avail: 3 * gb}, Yellow},
		{Signals{Avail: 1500 * mb}, Orange},
		{Signals{Avail: 700 * mb}, Red},
		{Signals{Avail: 8 * gb, CommitPct: 89}, Orange},
		{Signals{Avail: 8 * gb, CommitPct: 95}, Red},
		{Signals{Avail: 8 * gb, HasPSI: true, PSISome: 12}, Orange},
		{Signals{Avail: 8 * gb, HasPSI: true, PSIFull: 6}, Red},
		{Signals{Avail: 8 * gb, HasPSI: false, PSIFull: 6}, Green},
	}
	for _, c := range cases {
		if got := th.Instant(c.s, 0); got != c.want {
			t.Errorf("%+v: got %v, want %v", c.s, got, c.want)
		}
	}
}

// T-LAD-01: a signal that flickers around a line produces no flapping.
func TestLadderNoFlapping(t *testing.T) {
	th := DefaultThresholds(16 * gb)
	l := &Ladder{Th: th}
	now := time.Unix(0, 0)
	changes := 0
	last := l.Level()
	// Flicker 50 MB either side of the GREEN line, four times a second for a minute.
	for i := 0; i < 240; i++ {
		avail := th.GreenFree + 50*mb
		if i%2 == 0 {
			avail = th.GreenFree - 50*mb
		}
		lv := l.Step(now, Signals{Avail: avail})
		if lv != last {
			changes++
			last = lv
		}
		now = now.Add(250 * time.Millisecond)
	}
	if changes != 1 || last != Yellow {
		t.Fatalf("flickering signal changed level %d times, ended %v; want one rise to YELLOW", changes, last)
	}
}

func TestLadderRisesAtOnceFallsSlowly(t *testing.T) {
	th := DefaultThresholds(16 * gb)
	l := &Ladder{Th: th}
	now := time.Unix(0, 0)
	if got := l.Step(now, Signals{Avail: 500 * mb}); got != Red {
		t.Fatalf("should jump straight to RED, got %v", got)
	}
	// Plenty of memory again: stays RED until 5 calm seconds have passed.
	for i := 0; i < 19; i++ {
		now = now.Add(250 * time.Millisecond)
		if got := l.Step(now, Signals{Avail: 10 * gb}); got != Red {
			t.Fatalf("dropped after only %v", time.Duration(i+1)*250*time.Millisecond)
		}
	}
	now = now.Add(500 * time.Millisecond)
	if got := l.Step(now, Signals{Avail: 10 * gb}); got != Green {
		t.Fatalf("should have stepped down after 5 calm seconds, got %v", got)
	}
}

func TestLadderNeedsMarginToStepDown(t *testing.T) {
	th := DefaultThresholds(16 * gb)
	l := &Ladder{Th: th}
	now := time.Unix(0, 0)
	l.Step(now, Signals{Avail: th.GreenFree - 100*mb})
	// Just above the line but inside the margin: never steps down.
	for i := 0; i < 100; i++ {
		now = now.Add(time.Second)
		if got := l.Step(now, Signals{Avail: th.GreenFree + th.Margin - 10*mb}); got != Yellow {
			t.Fatalf("stepped down inside the margin at step %d", i)
		}
	}
	// A calm spell interrupted by one bad reading starts the clock again.
	for i := 0; i < 4; i++ {
		now = now.Add(time.Second)
		l.Step(now, Signals{Avail: th.GreenFree + th.Margin + 100*mb})
	}
	now = now.Add(time.Second)
	l.Step(now, Signals{Avail: th.GreenFree + 10*mb})
	for i := 0; i < 4; i++ {
		now = now.Add(time.Second)
		if got := l.Step(now, Signals{Avail: th.GreenFree + th.Margin + 100*mb}); got != Yellow {
			t.Fatalf("stepped down %d s after an interruption", i+1)
		}
	}
}

func TestSampleInterval(t *testing.T) {
	if SampleInterval(Green) != time.Second || SampleInterval(Yellow) != 250*time.Millisecond || SampleInterval(Red) != 250*time.Millisecond {
		t.Fatal("sampling should be 1 Hz in GREEN and 4 Hz otherwise")
	}
}
