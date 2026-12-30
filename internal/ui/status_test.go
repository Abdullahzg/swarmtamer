package ui

import (
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// `status` and `doctor` say when jobs are paused and how much memory those
// jobs will want back: free memory that is already spoken for is the first
// thing a person looking at a slow machine needs to know.
func TestStatusAndDoctorSayWhatIsPaused(t *testing.T) {
	s := &state.Snapshot{Level: state.Orange, Frozen: 2, Running: 1}
	s.Mem = state.Mem{Total: 16 << 30, Avail: 1500 << 20, UsedPct: 90, Held: 900 << 20}
	line := StatusLine(s)
	if !strings.Contains(line, "2 frozen") || !strings.Contains(line, "0.88 GB held") {
		t.Errorf("status with two paused jobs holding 900 MB: %q", line)
	}
	doc := Doctor(s, DoctorInfo{}, Options{})
	if !strings.Contains(doc, "Frozen (paused) right now: 2 jobs.") || !strings.Contains(doc, "0.88 GB") || !strings.Contains(doc, "thaw --all") {
		t.Errorf("doctor with two paused jobs:\n%s", doc)
	}

	one := &state.Snapshot{Level: state.Orange, Frozen: 1}
	if line := StatusLine(one); !strings.Contains(line, "1 frozen") || strings.Contains(line, "held") {
		t.Errorf("status with one paused job that holds nothing: %q", line)
	}
	if doc := Doctor(one, DoctorInfo{}, Options{}); !strings.Contains(doc, "Frozen (paused) right now: 1 job.") {
		t.Errorf("doctor with one paused job:\n%s", doc)
	}

	calm := &state.Snapshot{Level: state.Green}
	if line := StatusLine(calm); strings.Contains(line, "frozen") || strings.Contains(line, "held") {
		t.Errorf("status with nothing paused: %q", line)
	}
	if doc := Doctor(calm, DoctorInfo{}, Options{}); strings.Contains(doc, "Frozen") {
		t.Errorf("doctor with nothing paused:\n%s", doc)
	}
}
