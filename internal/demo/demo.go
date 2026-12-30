// Package demo is the `demo` command: a small simulated swarm inside a hard
// memory limit, run once without the governor and once with it, so anyone
// can watch what the governor does without real agents.
//
// This file is the part with no processes in it: sizing, counting and the
// words. run.go starts things.
package demo

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
)

// The box the demo runs in. It is never larger than FullBoxMB, whatever the
// machine has, and the demo does not run at all in less than MinBoxMB: under
// that, what the processes cost before they hold anything leaves no room for
// a pretend job.
//
// The machines this tool is for are the full ones, so the demo has to work
// in little room. Under RoomyBoxMB the swarm is at most SmallBoxAgents
// agents, and the governor lets one job run at a time instead of two or
// three: the same story in a smaller box.
const (
	FullBoxMB      = 1536
	MinBoxMB       = 384
	RoomyBoxMB     = 640
	SmallBoxAgents = 6
)

// Plan is what one demo run will start.
type Plan struct {
	BoxMB    int
	Agents   int
	IdleMB   int // what each pretend agent holds while it does nothing
	JobMB    int // what each pretend heavy job holds
	JobsEach int
	JobWork  time.Duration
	ThinkMin time.Duration
	ThinkMax time.Duration
	Seed     uint64
}

// Jobs is how many heavy jobs the whole swarm starts.
func (p Plan) Jobs() int { return p.Agents * p.JobsEach }

// AllAtOnceMB is what the swarm would hold if every agent ran a job at the
// same moment: the number the box is too small for.
func (p Plan) AllAtOnceMB() int { return p.Agents * (p.IdleMB + p.JobMB) }

// NewPlan sizes the swarm for a box of boxMB. Sizes scale with the box so
// that the same thing happens in a smaller one: all jobs together do not
// fit, two or three at a time do (one at a time in a small box).
func NewPlan(boxMB, agents int) Plan {
	boxMB = min(boxMB, FullBoxMB)
	if boxMB < RoomyBoxMB {
		agents = min(agents, SmallBoxAgents)
	}
	return Plan{
		BoxMB:    boxMB,
		Agents:   agents,
		IdleMB:   max(8, 24*boxMB/FullBoxMB),
		JobMB:    300 * boxMB / FullBoxMB,
		JobsEach: 2,
		JobWork:  5 * time.Second,
		ThinkMin: 500 * time.Millisecond,
		ThinkMax: 2 * time.Second,
		Seed:     7,
	}
}

// Refusal is the sentence shown when the machine has no safe room for the
// demo. roomMB is how large a box could safely be right now (0 or less: none)
// and availMB what the machine has free.
func Refusal(roomMB, availMB int) string {
	short := MinBoxMB - max(roomMB, 0)
	return fmt.Sprintf("The demo fills a box of %s of memory to show what happens when it runs out, and it only does that when the machine can spare it. "+
		"Right now this machine has %s free, about %s too little. Close something large (a browser, an editor) and try again. Nothing was started.",
		mbText(MinBoxMB), mbText(availMB), mbText(short))
}

// Round is the outcome of one pass of the swarm.
type Round struct {
	Governed      bool  `json:"governed"`
	Jobs          int   `json:"jobs"`     // started by the plan
	Finished      int   `json:"finished"` // ran to the end
	Crashed       int   `json:"crashed"`  // ran out of memory, or never reported
	MaxAtOnce     int   `json:"max_at_once"`
	LongestWaitMs int64 `json:"longest_wait_ms"`
	WallMs        int64 `json:"wall_ms"`
	PeakMB        int   `json:"peak_mb"`
}

// Summarize counts one round from the result lines the pretend agents wrote.
// A job with no line (its agent died first) counts as crashed.
func Summarize(rs []sim.JobResult, jobs int, wall time.Duration, peakMB int, governed bool) Round {
	r := Round{Governed: governed, Jobs: jobs, WallMs: wall.Milliseconds(), PeakMB: peakMB}
	type edge struct {
		at    int64
		delta int
	}
	var es []edge
	for _, j := range rs {
		if j.OK {
			r.Finished++
		}
		r.LongestWaitMs = max(r.LongestWaitMs, j.WaitMs)
		if j.HogStartMs > 0 && j.HogEndMs >= j.HogStartMs {
			es = append(es, edge{j.HogStartMs, 1}, edge{j.HogEndMs, -1})
		}
	}
	r.Crashed = max(jobs, len(rs)) - r.Finished
	sort.Slice(es, func(i, k int) bool {
		if es[i].at != es[k].at {
			return es[i].at < es[k].at
		}
		return es[i].delta < es[k].delta // an end before a start at the same instant
	})
	cur := 0
	for _, e := range es {
		cur += e.delta
		r.MaxAtOnce = max(r.MaxAtOnce, cur)
	}
	return r
}

// Progress is one look at a round that is still going.
type Progress struct {
	Elapsed  time.Duration
	Jobs     int
	Finished int
	Crashed  int
	// From the governor, in the governed round. Known is false until it has
	// published a first snapshot.
	Known   bool
	Running int
	Queued  int
	Level   string
}

// Line is the one-line status shown while a round runs.
func (p Progress) Line() string {
	s := fmt.Sprintf("  %3ds   %d of %d jobs finished", int(p.Elapsed.Seconds()), p.Finished, p.Jobs)
	if p.Crashed > 0 {
		s += fmt.Sprintf(", %d crashed", p.Crashed)
	}
	if p.Known {
		s += fmt.Sprintf("   |   %d running, %d waiting their turn   |   memory %s", p.Running, p.Queued, p.Level)
	}
	return s
}

func mbText(mb int) string {
	if mb >= 1000 {
		return fmt.Sprintf("%d,%03d MB", mb/1000, mb%1000)
	}
	return fmt.Sprintf("%d MB", mb)
}

func secs(ms int64) string {
	if ms < 10_000 {
		return fmt.Sprintf("%.1f s", float64(ms)/1000)
	}
	return fmt.Sprintf("%d s", (ms+500)/1000)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Intro is printed before anything starts.
func Intro(p Plan, compare bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s demo: %d pretend agents in a box of %s. Nothing here touches your real agents or files.\n\n", brand.Name, p.Agents, mbText(p.BoxMB))
	fmt.Fprintf(&b, "Each pretend agent holds %s and runs %d heavy jobs of %s for %s (think of builds or test runs).\n",
		mbText(p.IdleMB), p.JobsEach, mbText(p.JobMB), p.JobWork)
	fmt.Fprintf(&b, "If they all run at the same moment they need about %s, more than the box holds.\n", mbText(p.AllAtOnceMB()))
	if compare {
		b.WriteString("Two rounds: first with no governor, then the same swarm with it.\n")
	}
	return b.String()
}

// Report is the closing summary. without is nil when the comparison round
// was skipped. leftovers is how many demo processes had to be ended by force
// at the end (0 is the only good answer).
func Report(p Plan, without *Round, with Round, leftovers int) string {
	var b strings.Builder
	row := func(name string, r Round) {
		crashed := "none crashed"
		if r.Crashed > 0 {
			crashed = fmt.Sprintf("%d crashed", r.Crashed)
		}
		fmt.Fprintf(&b, "  %-22s %2d of %d jobs finished, %-12s  took %-6s  up to %d at once\n",
			name, r.Finished, r.Jobs, crashed, secs(r.WallMs), r.MaxAtOnce)
	}
	b.WriteString("What happened\n\n")
	if without != nil {
		row("Without the governor", *without)
	}
	row("With the governor", with)
	b.WriteString("\n")

	switch {
	case with.Crashed > 0:
		fmt.Fprintf(&b, "  %s crashed even with the governor. That should not happen: please report it, with the output of `%s doctor`.\n",
			plural(with.Crashed, "job", "jobs"), brand.Name)
	case without != nil && without.Crashed > 0:
		fmt.Fprintf(&b, "  On their own, %s ran out of memory. With the governor every job finished: it let at most %d run at once\n"+
			"  and made the others wait their turn (longest wait %s).\n",
			plural(without.Crashed, "job", "jobs"), with.MaxAtOnce, secs(with.LongestWaitMs))
	case without != nil:
		fmt.Fprintf(&b, "  This time nothing crashed without the governor either: the jobs happened not to overlap enough.\n"+
			"  The governor still kept it to %d at once (longest wait %s). Run the demo again to see the other outcome.\n",
			with.MaxAtOnce, secs(with.LongestWaitMs))
	default:
		fmt.Fprintf(&b, "  Every job finished. The governor let at most %d run at once and made the others wait their turn (longest wait %s).\n",
			with.MaxAtOnce, secs(with.LongestWaitMs))
	}
	if without != nil && with.Crashed == 0 {
		switch d := with.WallMs - without.WallMs; {
		case d > 1000:
			fmt.Fprintf(&b, "  The price: the governed round took %s longer. Waiting instead of crashing is the trade.\n", secs(d))
		case d < -1000:
			fmt.Fprintf(&b, "  The governed round was also %s faster.\n", secs(-d))
		}
	}
	fmt.Fprintf(&b, "\n  This was a simulation in a %s box, not a measurement of your machine or your agents.\n", mbText(p.BoxMB))
	switch leftovers {
	case 0:
		b.WriteString("  Nothing is left running.\n")
	case 1:
		b.WriteString("  1 process of the demo did not stop by itself and was ended. Nothing is running now.\n")
	default:
		fmt.Fprintf(&b, "  %d processes of the demo did not stop by themselves and were ended. Nothing is running now.\n", leftovers)
	}
	fmt.Fprintf(&b, "\nNext: `%s top` shows your real agents. `%s setup` connects Claude Code.\n", brand.Name, brand.Name)
	return b.String()
}
