package ui

import (
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// busySwarm keeps every one of 12 processors busy: 3.72 cores for the first
// agent, 8.28 for the second, counted per core as the collector counts them.
func busySwarm() *state.Snapshot {
	return &state.Snapshot{
		Host: state.Host{OS: "windows", NumCPU: 12}, Level: state.Green, Daemon: &state.Daemon{PID: 1},
		Mem: state.Mem{Total: 16 << 30, Avail: 8 << 30, UsedPct: 50},
		Agents: []state.Agent{
			{N: 1, Name: "claude-code", Kind: "cli", Where: "~/a", State: state.StateWorking, Procs: 3, Mem: 1 << 30, CPU: 372, Verified: true,
				Items: []state.Item{{Kind: "harness", Label: "claude", Mem: 1 << 20, CPU: 60}, {Kind: "work", Label: "node", Mem: 1 << 20, CPU: 312}}},
			{N: 2, Name: "codex", Kind: "cli", Where: "~/b", State: state.StateWorking, Procs: 2, Mem: 1 << 30, CPU: 828, Verified: true},
		},
		Leftovers: []state.Proc{{PID: 9, Cmd: "node", CPU: 120, Agent: "codex"}},
	}
}

func TestShare(t *testing.T) {
	s := busySwarm()
	for _, c := range []struct{ cpu, want float64 }{{0, 0}, {120, 10}, {372, 31}, {1200, 100}} {
		if got := Share(c.cpu, s); got != c.want {
			t.Errorf("Share(%v) on 12 processors = %v, want %v", c.cpu, got, c.want)
		}
	}
	// A snapshot that does not say how many processors there are is shown as it is.
	if got := Share(372, &state.Snapshot{}); got != 372 {
		t.Errorf("Share with no processor count = %v, want 372", got)
	}
	if got := Share(372, nil); got != 372 {
		t.Errorf("Share with no snapshot = %v, want 372", got)
	}
}

// Every view counts the whole machine as 100%, the way Task Manager does, so
// the agents together never stand above 100. No view prints the count per core.
func TestViewsShowCPUAsAShareOfTheWholeMachine(t *testing.T) {
	s := busySwarm()
	views := map[string]string{
		"table":  FleetTable(s, Options{}),
		"tree":   Tree(s, 0, Options{}),
		"agent":  AgentTree(s.Agents[0], s, Options{}),
		"doctor": Doctor(s, DoctorInfo{}, Options{}),
	}
	for name, out := range views {
		if !strings.Contains(out, " 31%") {
			t.Errorf("%s: the first agent is not shown at 31%% of the machine:\n%s", name, out)
		}
		for _, not := range []string{"372%", "828%", "312%", "120%"} {
			if strings.Contains(out, not) {
				t.Errorf("%s shows %s, a count per core:\n%s", name, not, out)
			}
		}
	}
	for _, name := range []string{"table", "tree", "doctor"} {
		if !strings.Contains(views[name], " 69%") {
			t.Errorf("%s: the second agent is not shown at 69%%:\n%s", name, views[name])
		}
	}
	// Under the agent: 60 and 312 per core are 5% and 26% of the machine; the
	// leftover's 120 is 10%.
	for _, want := range []string{"  5%", " 26%"} {
		if !strings.Contains(views["tree"], want) {
			t.Errorf("the tree does not show %q:\n%s", want, views["tree"])
		}
	}
	if !strings.Contains(views["tree"], " 10%   pid 9") {
		t.Errorf("the tree does not show the leftover at 10%%:\n%s", views["tree"])
	}
}
