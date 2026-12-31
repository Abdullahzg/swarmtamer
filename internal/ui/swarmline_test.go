package ui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// The views say in one line how large the swarm is and what it is doing: how
// many agents, how many of them in each state, and how many subagents work
// for them. A person who looks at the view for two seconds, or at a picture
// of it, reads the swarm from that line without counting rows.
func TestTheViewsCountTheSwarm(t *testing.T) {
	sub := state.Subagent{ID: "s", Type: "general-purpose", State: "thinking"}
	s := &state.Snapshot{Level: state.Green, Slots: 3, Daemon: &state.Daemon{}, Capacity: state.Capacity{Room: 2},
		Agents: []state.Agent{
			{N: 1, Name: "claude-code", Where: "~/code/shop", State: state.StateWorking, Now: state.NowSubagents(2), Subagents: []state.Subagent{sub, sub}},
			{N: 2, Name: "claude-code", Where: "~/code/shop", State: state.StateWorking, Now: state.NowThinking},
			{N: 3, Name: "codex", Where: "~/code/api", State: state.StateWaiting, Now: "queued #1: cargo build"},
			{N: 4, Name: "claude-code", Where: "~/code/docs", State: state.StateIdle, Now: "-"},
			{N: 5, Name: "claude-code", Where: "~/code/web", State: state.StateWorking, Now: "npm test"},
		},
		// A program that is only watched is not one of the swarm's agents.
		Observed: []state.Agent{{N: 6, Name: "ollama", Kind: "observe", State: state.StateIdle}},
	}
	const want = " 5 agents: 3 working, 1 waiting slot, 1 idle   2 subagents"
	table := FleetTable(s, Options{})
	if got := lineWith(t, table, "agents:"); got != want+"   room for about 2 more agents" {
		t.Errorf("the table's last line:\n got %q\nwant %q", got, want+"   room for about 2 more agents")
	}
	tree := Tree(s, 0, Options{})
	if got := lineWith(t, tree, "agents:"); got != want {
		t.Errorf("the tree's last line:\n got %q\nwant %q", got, want)
	}
	// The tree of one picked agent is about that agent, not about the swarm.
	if one := Tree(s, 2, Options{}); strings.Contains(one, "agents:") {
		t.Errorf("the tree of one agent counts the swarm:\n%s", one)
	}

	// One agent, one subagent, a paused job: each in the singular or by name.
	s.Agents = []state.Agent{{N: 1, Name: "claude-code", State: state.StateFrozen, Subagents: []state.Subagent{sub}}}
	if got := lineWith(t, FleetTable(s, Options{}), "agent:"); got != " 1 agent: 1 frozen   1 subagent   room for about 2 more agents" {
		t.Errorf("one agent: %q", got)
	}

	// No agent at all: nothing to count, and the room line stands alone.
	s.Agents = nil
	table = FleetTable(s, Options{})
	if strings.Contains(table, "agents:") || !strings.Contains(table, "\n room for about 2 more agents\n") {
		t.Errorf("with no agents:\n%s", table)
	}
	if tree := Tree(s, 0, Options{}); strings.Contains(tree, "agents:") {
		t.Errorf("the tree with no agents counts a swarm:\n%s", tree)
	}
}

// In a window the table never runs past its right edge, in colour too: a row
// that wraps pushes every row under it down and breaks the live view.
func TestTheTableCutsALongNOWToTheWindow(t *testing.T) {
	s := &state.Snapshot{Level: state.Green, Slots: 3, Daemon: &state.Daemon{}, Agents: []state.Agent{
		{N: 1, Name: "claude-code", Where: "~/code/storefront", State: state.StateWorking, Procs: 13, Mem: 120 << 20,
			Now: "go test ./handlers/ ./templates/ ./a/very/long/list/of/packages/...  (subagent general-purpose)"},
		{N: 2, Name: "claude-code", Where: "~/code/blog", State: state.StateWorking, Procs: 1, Mem: 50 << 20, Now: "thinking"},
	}}
	strip := regexp.MustCompile("\x1b\\[[0-9;]*m")
	for _, color := range []bool{false, true} {
		out := FleetTable(s, Options{Color: color, Width: 100})
		rows := 0
		for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			plain := strip.ReplaceAllString(line, "")
			if strings.HasPrefix(plain, " 1  claude") || strings.HasPrefix(plain, " 2  claude") {
				rows++
				if len(plain) > 100 {
					t.Errorf("colour %v: a row is %d columns wide in a window of 100: %q", color, len(plain), plain)
				}
			}
			if strings.HasPrefix(plain, " 1  claude") && !strings.HasSuffix(plain, "..") {
				t.Errorf("colour %v: the cut row does not end with ..: %q", color, plain)
			}
			if strings.HasPrefix(plain, " 2  claude") && !strings.HasSuffix(plain, "thinking") {
				t.Errorf("colour %v: a row that fits was changed: %q", color, plain)
			}
		}
		if rows != 2 {
			t.Fatalf("colour %v: %d agent rows found, want 2:\n%s", color, rows, out)
		}
	}
	// Without a known width nothing is cut.
	if out := FleetTable(s, Options{Color: true}); !strings.Contains(out, "(subagent general-purpose)") {
		t.Errorf("without a window width the row was cut:\n%s", out)
	}
}
