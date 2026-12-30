package daemon_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

// sessionWithSubagents registers one agent, its session and three subagents
// that start one after another as c, a, b.
func sessionWithSubagents(t *testing.T, r *daemontest.Rig) {
	t.Helper()
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	post := func(path string, req any) {
		t.Helper()
		var ok ipc.OK
		if err := r.Client.Post(path, req, &ok, time.Second); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: "sess-1", PID: 100}, Event: "start"})
	for _, id := range []string{"sub-c", "sub-a", "sub-b"} {
		post("/v1/subagent", ipc.SubagentReq{Caller: ipc.Caller{Session: "sess-1"}, Event: "start", ID: id, Type: "general-purpose"})
		gap()
	}
}

func subagentJob(sub, toolUse, cmd string) ipc.AcquireReq {
	req := heavy("sess-1", toolUse)
	req.Subagent, req.Cmd, req.Sig = sub, cmd, cmd
	return req
}

// T-REAL-03 at the contract level. A real session on 2026-12-29 had its two
// subagents listed and their commands attributed in the jobs, but the
// subagents themselves were published as "thinking" with no command, so the
// tree view showed neither command.
func TestSubagentsCarryTheirCommands(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	sessionWithSubagents(t, r)
	_, first := r.Acquire(subagentJob("sub-c", "t1", "npm test"))
	_, second := r.Acquire(subagentJob("sub-a", "t2", "tsc -b"))
	if first.State != ipc.Admitted || second.State != ipc.Queued {
		t.Fatalf("with one slot: first %+v, second %+v", first, second)
	}
	s := r.State()
	subs := s.Agents[0].Subagents
	if len(subs) != 3 {
		t.Fatalf("subagents %+v, want 3", subs)
	}
	// In the order they started, not in an order that changes between looks.
	for look := 0; look < 5; look++ {
		got := r.State().Agents[0].Subagents
		if len(got) != 3 || got[0].ID != "sub-c" || got[1].ID != "sub-a" || got[2].ID != "sub-b" {
			t.Fatalf("look %d: order %+v, want sub-c, sub-a, sub-b", look, got)
		}
	}
	if c := subs[0]; c.State != "running" || c.Now != "npm test" || c.JobID != first.Ticket {
		t.Errorf("the subagent whose command holds the slot: %+v, want running npm test as job %d", c, first.Ticket)
	}
	if a := subs[1]; a.State != "queued" || a.Now != "tsc -b" || a.Pos != 1 {
		t.Errorf("the subagent whose command waits: %+v, want queued tsc -b first in line", a)
	}
	if b := subs[2]; b.State != "thinking" || b.Now != "" {
		t.Errorf("the subagent with no heavy command: %+v, want thinking", b)
	}

	tree := ui.Tree(s, 0, ui.Options{})
	t.Logf("\n%s", tree)
	for _, want := range []string{"> npm test", "~ queued: tsc -b", ". thinking"} {
		if !strings.Contains(tree, want) {
			t.Errorf("the tree view does not show %q", want)
		}
	}

	// When the first command ends, its subagent thinks again and the next
	// one's command runs.
	release(t, r, ipc.ReleaseReq{Session: "sess-1", ToolUseID: "t1"})
	r.Eventually(3*time.Second, "the waiting subagent's command to get the slot", func(s *state.Snapshot) bool {
		if len(s.Agents) != 1 || len(s.Agents[0].Subagents) != 3 {
			return false
		}
		got := s.Agents[0].Subagents
		return got[0].State == "thinking" && got[1].State == "running" && got[1].Now == "tsc -b" && got[1].JobID == second.Ticket
	})
}

// The fleet table's NOW column names the subagent when the command it shows
// is one a subagent started.
func TestNowNamesTheSubagent(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), nil)
	sessionWithSubagents(t, r)
	r.Table.Add(110, 100, "swarmtamer", "swarmtamer hook pre-tool-use", 8)
	req := subagentJob("sub-a", "t1", "npm test")
	req.PID, req.Ancestors = 110, []uint32{100}
	if _, l := r.Acquire(req); l.State != ipc.Admitted {
		t.Fatalf("acquire: %+v", l)
	}
	gap()
	r.Table.Add(120, 100, "bash", "bash -c npm test", 4)
	r.Table.Add(122, 120, "node", "node /usr/lib/node_modules/npm/bin/npm-cli.js test", 400)
	s := r.Eventually(2*time.Second, "the job to bind to the npm tree", func(s *state.Snapshot) bool {
		return len(s.Jobs) == 1 && s.Jobs[0].State == "running" && s.Jobs[0].Procs == 2
	})
	a := s.Agents[0]
	if !strings.HasSuffix(a.Now, "  (subagent general-purpose)") {
		t.Errorf("NOW = %q, want the command followed by (subagent general-purpose)", a.Now)
	}
	if strings.Count(a.Now, "(subagent") != 1 {
		t.Errorf("NOW names the subagent more than once: %q", a.Now)
	}
	tree := ui.Tree(s, 0, ui.Options{})
	t.Logf("\n%s", tree)
	row := ""
	for _, l := range strings.Split(tree, "\n") {
		if strings.Contains(l, "> npm test") {
			row = l
		}
	}
	if !strings.Contains(row, "subagent general-purpose") || !strings.Contains(row, "2 procs") || !strings.Contains(row, "0.39 GB") {
		t.Errorf("the subagent's row should carry its command's processes and memory: %q\n%s", row, tree)
	}
}
