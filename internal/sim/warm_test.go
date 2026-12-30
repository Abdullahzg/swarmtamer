package sim

import (
	"testing"
	"time"
)

// A governor that needs a few tries to come up is waited for; one that never
// comes up is given up on when the time has passed, and not before it has
// been asked more than once.
func TestWarmGovernor(t *testing.T) {
	calls := 0
	ok := WarmGovernor(func() bool { calls++; return calls == 3 }, 5*time.Second, time.Millisecond)
	if !ok || calls != 3 {
		t.Errorf("a governor that answers at the third try: ok=%v after %d tries, want true after 3", ok, calls)
	}

	calls = 0
	t0 := time.Now()
	ok = WarmGovernor(func() bool { calls++; return false }, 60*time.Millisecond, 5*time.Millisecond)
	if ok {
		t.Error("a governor that never answers was reported as running")
	}
	if took := time.Since(t0); took < 60*time.Millisecond || took > 2*time.Second {
		t.Errorf("gave up after %s, want just past the 60 ms limit", took)
	}
	if calls < 2 {
		t.Errorf("asked %d times before giving up, want more than once", calls)
	}

	// No time to wait still means one try.
	calls = 0
	if !WarmGovernor(func() bool { calls++; return true }, 0, time.Millisecond) || calls != 1 {
		t.Errorf("with no time to wait: %d tries, want one that succeeds", calls)
	}
}
