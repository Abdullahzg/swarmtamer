// Package govern holds the pure decision logic: pressure levels, admission,
// the queue, the freeze ladder and estimates. It makes no OS calls and reads
// no real clock, so it can be tested to exhaustion.
package govern

import (
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Level of memory pressure, ordered.
type Level int

const (
	Green Level = iota
	Yellow
	Orange
	Red
)

func (l Level) String() string {
	switch l {
	case Green:
		return state.Green
	case Yellow:
		return state.Yellow
	case Orange:
		return state.Orange
	default:
		return state.Red
	}
}

const (
	mb = uint64(1) << 20
	gb = uint64(1) << 30
)

// Thresholds are the lines between levels, in bytes of available memory.
type Thresholds struct {
	GreenFree  uint64 // below this: YELLOW
	OrangeFree uint64 // below this: ORANGE
	RedFree    uint64 // below this: RED
	Margin     uint64 // extra room needed to step back down
	// Commit charge and PSI triggers. Zero disables.
	OrangeCommitPct float64
	RedCommitPct    float64
	OrangePSISome   float64
	RedPSIFull      float64
	// AdmitFloor: a heavy job is admitted only if available memory after its
	// estimate stays above this (unless nothing heavy is running).
	AdmitFloor uint64
}

// DefaultThresholds scales the lines with total memory T (spec 5.5).
func DefaultThresholds(total uint64) Thresholds {
	pct := func(p uint64) uint64 { return total / 100 * p }
	th := Thresholds{
		GreenFree:       max(pct(20), 3*gb),
		OrangeFree:      max(pct(10), 3*gb/2),
		RedFree:         max(pct(5), 4*gb/5),
		Margin:          max(500*mb, pct(3)),
		OrangeCommitPct: 88,
		RedCommitPct:    94,
		OrangePSISome:   10,
		RedPSIFull:      5,
	}
	// On small machines (or small budgets) the fixed floors would overlap the
	// whole range; fall back to pure percentages.
	if th.GreenFree > total/2 {
		th.GreenFree, th.OrangeFree, th.RedFree = pct(20), pct(10), pct(5)
		th.Margin = pct(3)
	}
	th.AdmitFloor = (th.OrangeFree + th.GreenFree) / 2
	return th
}

// Signals are the readings the ladder looks at.
type Signals struct {
	Avail     uint64
	CommitPct float64
	PSISome   float64
	PSIFull   float64
	HasPSI    bool
}

// Instant classifies one reading with no memory of the past. extra is added to
// every free-memory line (used for the step-down margin).
func (th Thresholds) Instant(s Signals, extra uint64) Level {
	switch {
	case s.Avail < th.RedFree+extra,
		th.RedCommitPct > 0 && s.CommitPct >= th.RedCommitPct,
		s.HasPSI && th.RedPSIFull > 0 && s.PSIFull >= th.RedPSIFull:
		return Red
	case s.Avail < th.OrangeFree+extra,
		th.OrangeCommitPct > 0 && s.CommitPct >= th.OrangeCommitPct,
		s.HasPSI && th.OrangePSISome > 0 && s.PSISome >= th.OrangePSISome:
		return Orange
	case s.Avail < th.GreenFree+extra:
		return Yellow
	}
	return Green
}

// StepDownAfter is how long a calmer reading must hold before the level drops.
const StepDownAfter = 5 * time.Second

// Ladder tracks the level with hysteresis: it rises immediately and falls only
// after the reading has stayed below the line plus a margin for StepDownAfter.
type Ladder struct {
	Th Thresholds
	// Hold replaces StepDownAfter when set (tests).
	Hold      time.Duration
	level     Level
	calmSince time.Time
	calm      bool
	changedAt time.Time
}

// Level returns the current level.
func (l *Ladder) Level() Level { return l.level }

// ChangedAt returns when the level last changed.
func (l *Ladder) ChangedAt() time.Time { return l.changedAt }

// Step feeds one reading and returns the level.
func (l *Ladder) Step(now time.Time, s Signals) Level {
	raw := l.Th.Instant(s, 0)
	if raw > l.level {
		l.level = raw
		l.calm = false
		l.changedAt = now
		return l.level
	}
	// Candidate lower level: where we would be with the margin applied.
	cand := l.Th.Instant(s, l.Th.Margin)
	if cand >= l.level {
		l.calm = false
		return l.level
	}
	if !l.calm {
		l.calm = true
		l.calmSince = now
		return l.level
	}
	hold := l.Hold
	if hold <= 0 {
		hold = StepDownAfter
	}
	if now.Sub(l.calmSince) >= hold {
		l.level = cand
		l.calm = false
		l.changedAt = now
	}
	return l.level
}

// SampleInterval is 1 Hz in GREEN and 4 Hz otherwise.
func SampleInterval(l Level) time.Duration {
	if l == Green {
		return time.Second
	}
	return 250 * time.Millisecond
}

// DefaultSlots is max(1, floor(T_GB / 5)): 3 on a 16 GB machine.
func DefaultSlots(total uint64) int {
	// Machines sold as "16 GB" report a little less; round to the nearest GB.
	g := int((total + gb/2) / gb)
	return max(1, g/5)
}
