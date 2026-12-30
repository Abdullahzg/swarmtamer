package demo

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
)

// The whole point of the demo's sizes: every job at once does not fit in
// the box, two at a time fit with room to spare (one at a time in a box
// under 1 GB). That must hold for every box size the demo accepts, and the
// box is never above 1.5 GB (spec 5.1).
func TestPlanSizes(t *testing.T) {
	for _, box := range []int{MinBoxMB, 500, RoomyBoxMB, 1023, 1024, 1200, FullBoxMB, 4000} {
		for agents := 2; agents <= 8; agents++ {
			p := NewPlan(box, agents)
			if p.BoxMB > FullBoxMB {
				t.Fatalf("box %d, %d agents: the box is %d MB, above the %d MB cap", box, agents, p.BoxMB, FullBoxMB)
			}
			if p.Agents > agents || (box < RoomyBoxMB && p.Agents > SmallBoxAgents) || (box >= RoomyBoxMB && p.Agents != agents) {
				t.Errorf("box %d, %d agents asked: the plan has %d", box, agents, p.Agents)
			}
			// What the governor has to work with (the box minus the room it
			// keeps before the hard limit), and what processes cost before
			// they hold anything: about 12 MB each.
			budget := p.BoxMB * 85 / 100
			overhead := 12 * (2*p.Agents + 4)
			atOnce := 2
			if box < 1024 {
				atOnce = 1
			}
			if need := p.Agents*p.IdleMB + atOnce*p.JobMB + overhead; need > budget {
				t.Errorf("box %d, %d agents: %d jobs at once need %d MB of a %d MB budget", box, agents, atOnce, need, budget)
			}
			if p.Agents >= 6 && p.AllAtOnceMB() <= p.BoxMB {
				t.Errorf("box %d, %d agents: all jobs at once (%d MB) fit in the box, so nothing would crash without the governor", box, agents, p.AllAtOnceMB())
			}
			if p.Jobs() != p.Agents*p.JobsEach || p.JobWork <= 0 || p.ThinkMax < p.ThinkMin {
				t.Errorf("box %d, %d agents: odd plan %+v", box, agents, p)
			}
		}
	}
}

func job(agent string, n int, ok bool, waitMs, from, to int64) sim.JobResult {
	exit := 0
	if !ok {
		exit = sim.ExitAllocFail
	}
	return sim.JobResult{Agent: agent, Job: n, OK: ok, Exit: exit, AllocFail: !ok, WaitMs: waitMs, HogStartMs: from, HogEndMs: to}
}

func TestSummarize(t *testing.T) {
	rs := []sim.JobResult{
		job("a01", 1, true, 0, 1000, 6000),
		job("a02", 1, true, 100, 1500, 6500),
		job("a03", 1, false, 0, 2000, 2400),    // ran out of memory at once
		job("a01", 2, true, 4200, 6000, 11000), // starts the instant another ends: not an overlap
		job("a02", 2, true, 9000, 6500, 11500),
	}
	r := Summarize(rs, 6, 12*time.Second, 1490, true)
	want := Round{Governed: true, Jobs: 6, Finished: 4, Crashed: 2, MaxAtOnce: 3, LongestWaitMs: 9000, WallMs: 12000, PeakMB: 1490}
	if r != want {
		t.Errorf("got  %+v\nwant %+v (the job that never reported counts as crashed)", r, want)
	}
	if r := Summarize(nil, 12, time.Second, 0, false); r.Crashed != 12 || r.Finished != 0 || r.MaxAtOnce != 0 {
		t.Errorf("no result lines at all: %+v", r)
	}
}

func TestProgressLine(t *testing.T) {
	p := Progress{Elapsed: 12400 * time.Millisecond, Jobs: 12, Finished: 3}
	if got := p.Line(); got != "   12s   3 of 12 jobs finished" {
		t.Errorf("%q", got)
	}
	p.Crashed, p.Known, p.Running, p.Queued, p.Level = 2, true, 2, 3, "GREEN"
	if got := p.Line(); got != "   12s   3 of 12 jobs finished, 2 crashed   |   2 running, 3 waiting their turn   |   memory GREEN" {
		t.Errorf("%q", got)
	}
}

// The closing words must say what happened and nothing more: who crashed,
// what the wait cost, that it was a simulation, and whether anything is left.
func TestReport(t *testing.T) {
	p := NewPlan(FullBoxMB, 6)
	without := Round{Jobs: 12, Finished: 8, Crashed: 4, MaxAtOnce: 6, WallMs: 14200}
	with := Round{Governed: true, Jobs: 12, Finished: 12, MaxAtOnce: 2, LongestWaitMs: 17300, WallMs: 41000}

	out := Report(p, &without, with, 0)
	for _, want := range []string{
		"Without the governor    8 of 12 jobs finished, 4 crashed",
		"With the governor      12 of 12 jobs finished, none crashed",
		"up to 6 at once", "up to 2 at once",
		"4 jobs ran out of memory", "at most 2 run at once", "longest wait 17 s",
		"took 27 s longer", "Waiting instead of crashing is the trade",
		"simulation in a 1,536 MB box, not a measurement of your machine",
		"Nothing is left running.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}

	// Nothing crashed without the governor: say so, do not pretend.
	calm := Round{Jobs: 12, Finished: 12, MaxAtOnce: 4, WallMs: 14000}
	out = Report(p, &calm, with, 0)
	if !strings.Contains(out, "nothing crashed without the governor either") || strings.Contains(out, "ran out of memory") {
		t.Errorf("a round where nothing crashed is described wrongly:\n%s", out)
	}

	// A crash in the governed round is our failure and is said plainly.
	bad := with
	bad.Finished, bad.Crashed = 11, 1
	out = Report(p, &without, bad, 0)
	if !strings.Contains(out, "1 job crashed even with the governor") || strings.Contains(out, "every job finished") || strings.Contains(out, "is the trade") {
		t.Errorf("a crash under the governor is described wrongly:\n%s", out)
	}

	// Leftovers are admitted.
	out = Report(p, nil, with, 2)
	if !strings.Contains(out, "2 processes of the demo did not stop by themselves and were ended") {
		t.Errorf("leftovers are not mentioned:\n%s", out)
	}
	if strings.Contains(out, "Nothing is left running") || strings.Contains(out, "Without the governor") {
		t.Errorf("wrong closing for a quick run with leftovers:\n%s", out)
	}
}

// With too little free memory the demo says so in plain words, starts
// nothing and leaves nothing behind.
func TestRefusesWithoutRoom(t *testing.T) {
	old := headroom
	defer func() { headroom = old }()
	for _, avail := range []int{900, 1700, 2200} {
		// 16 GB machine: the line is 1,571 MB; room is what is above it.
		headroom = func() (rig.Headroom, error) {
			return rig.Headroom{AvailMB: avail, RoomMB: avail - 1571, Note: "this machine"}, nil
		}
		before, _ := filepath.Glob(filepath.Join(os.TempDir(), "swarmtamer-demo-*"))
		var out, errOut bytes.Buffer
		code := Run(Options{Agents: 6, Compare: true, Stdout: &out, Stderr: &errOut})
		after, _ := filepath.Glob(filepath.Join(os.TempDir(), "swarmtamer-demo-*"))
		if code != exitRefused || out.Len() != 0 {
			t.Errorf("%d MB available: exit %d, stdout %q; want a refusal (exit %d) and nothing started", avail, code, out.String(), exitRefused)
		}
		msg := errOut.String()
		if !strings.Contains(msg, "Close something large") || !strings.Contains(msg, "Nothing was started") || !strings.Contains(msg, mbText(avail)+" free") {
			t.Errorf("%d MB available: the refusal does not explain itself: %q", avail, msg)
		}
		if len(after) != len(before) {
			t.Errorf("%d MB available: a refused demo left a folder behind", avail)
		}
	}
}

func TestBadAgentCount(t *testing.T) {
	for _, n := range []int{0, 1, 9, 100} {
		var out, errOut bytes.Buffer
		if code := Run(Options{Agents: n, Stdout: &out, Stderr: &errOut}); code != exitUsage || !strings.Contains(errOut.String(), "between 2 and 8") {
			t.Errorf("--agents %d: exit %d, %q", n, code, errOut.String())
		}
	}
}
