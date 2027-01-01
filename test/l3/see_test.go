//go:build l3

package l3

import (
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Gate G1: `top --once --plain` and `doctor` are correct against sim agents.
func TestSeeSimAgents(t *testing.T) {
	s := start(t, "see", 420)
	idle, job := s.MB(40), s.MB(100)
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "2", "--idle-mb", itoa(idle), "--jobs", "1", "--job-mb", itoa(job),
		"--job-work", "12s", "--job-cpu", "1", "--think-min", "1s", "--think-max", "1s", "--gate", "none",
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--linger", "2s")
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.CageInfo()
	if err != nil {
		t.Fatal(err)
	}
	scope := itoa(int(info.PID))
	t.Logf("cage kind %s, pid %d", info.Kind, info.PID)

	// Wait until both agents are running their job at full size.
	var snap *state.Snapshot
	want := uint64(idle+job) << 20
	eventually(t, 20*time.Second, "two sim agents, each with a job at full size", func() bool {
		snap = snapshot(t, s, "top", "--json", "--local", "--scope-root", scope)
		if len(snap.Agents) != 2 {
			return false
		}
		for _, a := range snap.Agents {
			// A job fills its memory first and burns its core after that: a
			// look in between would rightly call the agent idle.
			if a.Mem < want*9/10 || a.Procs < 2 || a.State != state.StateWorking {
				return false
			}
		}
		return true
	})
	for _, a := range snap.Agents {
		if a.Name != "sim-agent" || a.Kind != "sim" {
			t.Errorf("agent %d: name %q kind %q, want sim-agent/sim", a.N, a.Name, a.Kind)
		}
		// The footprint is the idle hold plus the job plus two small runtimes.
		if over := int64(a.Mem) - int64(want); over > 80<<20 {
			t.Errorf("agent %d: memory %d MB is more than 80 MB above the %d MB it holds", a.N, a.Mem>>20, want>>20)
		}
		if a.State != state.StateWorking {
			t.Errorf("agent %d: state %q while its job burns a core, want working", a.N, a.State)
		}
		if !strings.Contains(a.Now, "hog") {
			t.Errorf("agent %d: NOW is %q, want the hog command", a.N, a.Now)
		}
		if strings.Contains(a.Now, s.Run) {
			t.Errorf("agent %d: NOW %q shows arguments; only the command and first subcommand may appear", a.N, a.Now)
		}
		var work *state.Item
		for i := range a.Items {
			if a.Items[i].Kind == "work" {
				work = &a.Items[i]
			}
		}
		if work == nil {
			t.Errorf("agent %d: no work item for the hog: %+v", a.N, a.Items)
		} else if work.Mem < uint64(job)<<20*9/10 {
			t.Errorf("agent %d: hog item shows %d MB, want about %d MB", a.N, work.Mem>>20, job)
		}
		if a.IdleMem < uint64(idle)<<20*9/10 || a.IdleMem > uint64(idle+60)<<20 {
			t.Errorf("agent %d: idle footprint %d MB, want about %d MB", a.N, a.IdleMem>>20, idle)
		}
	}
	if len(snap.Leftovers) != 0 {
		t.Errorf("leftovers while both agents are alive: %+v", snap.Leftovers)
	}

	// The plain table: one row per agent, no escape codes, no arguments.
	out, errOut, code := gov(t, s, "top", "--once", "--plain", "--local", "--scope-root", scope)
	t.Logf("top --once --plain:\n%s", out)
	if code != 0 {
		t.Fatalf("top exited %d: %s", code, errOut)
	}
	if n := strings.Count(out, "sim-agent"); n != 2 {
		t.Errorf("plain table has %d sim-agent rows, want 2", n)
	}
	if strings.Contains(out, "\x1b") {
		t.Error("plain output contains escape codes")
	}
	if strings.Contains(out, s.Run) || strings.Contains(out, "--mb") {
		t.Error("plain output shows command arguments")
	}
	for _, col := range []string{"AGENT", "WHERE", "STATE", "PROCS", "RAM", "CPU", "NOW"} {
		if !strings.Contains(out, col) {
			t.Errorf("plain table is missing the %s column", col)
		}
	}

	tree, _, code := gov(t, s, "top", "--once", "--plain", "--tree", "--local", "--scope-root", scope)
	t.Logf("top --tree:\n%s", tree)
	if code != 0 || !strings.Contains(tree, "harness") || !strings.Contains(tree, "hog") {
		t.Errorf("tree view (exit %d) should show the harness and the hog", code)
	}

	// doctor: a plain report ending in the three numbers.
	doc, errOut, code := gov(t, s, "doctor", "--plain", "--local", "--scope-root", scope)
	t.Logf("doctor:\n%s", doc)
	if code != 0 {
		t.Fatalf("doctor exited %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(doc), "\n")
	if len(lines) < 3 {
		t.Fatalf("doctor printed %d lines", len(lines))
	}
	tail := strings.Join(lines[len(lines)-3:], "\n")
	for _, w := range []string{"agents", "room", "savings"} {
		if !strings.Contains(strings.ToLower(tail), w) {
			t.Errorf("the last three lines of doctor should give %s:\n%s", w, tail)
		}
	}
	if !strings.Contains(tail, "2") {
		t.Errorf("doctor should count 2 agents:\n%s", tail)
	}

	// When the swarm ends, the agents disappear and nothing is left over.
	if code, err := s.WaitCage(60 * time.Second); err != nil || code != 0 {
		t.Fatalf("swarm: exit %d, %v", code, err)
	}
	after := snapshot(t, s, "top", "--json", "--local", "--scope-root", scope)
	if len(after.Agents) != 0 || len(after.Leftovers) != 0 {
		t.Errorf("after the swarm ended: %d agents, %d leftovers", len(after.Agents), len(after.Leftovers))
	}
}
