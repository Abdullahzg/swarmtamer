package ui

import (
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// realSubagents is the shape a real Claude Code session gave on 2026-12-29
// (T-REAL-03): two general-purpose subagents under one session. The command of
// one runs as job 1; the command of the other was admitted a moment ago as
// job 2 and has no process of its own yet, so its shell still shows as plain
// work. The tree view of that moment showed both subagents as "thinking" and
// neither command.
func realSubagents() *state.Snapshot {
	jobs := []state.Job{
		{ID: 1, Class: "smoke", Cmd: "echo swarm-heavy-A", Agent: 1, Subagent: "aa398b8278e8e7fa3", State: "running", Mem: 3 << 20, CPU: 26, Procs: 3},
		{ID: 2, Class: "smoke", Cmd: "echo swarm-heavy-B", Agent: 1, Subagent: "a15d07e8f1f3761eb", State: "soft"},
	}
	sub := func(id string) state.Subagent {
		return state.Subagent{ID: id, Type: "general-purpose", State: "thinking"}.WithWork(jobs, nil)
	}
	return &state.Snapshot{Level: state.Green, Slots: 2, Running: 2, Daemon: &state.Daemon{}, Jobs: jobs,
		Agents: []state.Agent{{N: 1, Name: "claude-code", Where: ".../project", State: state.StateWorking, Mem: 64 << 20, CPU: 69,
			Items: []state.Item{
				{Kind: "harness", Label: "claude", Procs: 1, Mem: 50 << 20, CPU: 9},
				{Kind: "job", Label: "echo", Procs: 3, Mem: 3 << 20, CPU: 26, JobID: 1},
				{Kind: "work", Label: "bash", Procs: 3, Mem: 2 << 20, CPU: 34},
			},
			Subagents: []state.Subagent{sub("a15d07e8f1f3761eb"), sub("aa398b8278e8e7fa3")},
		}}}
}

func lineWith(t *testing.T, out, what string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, what) {
			return l
		}
	}
	t.Fatalf("no line with %q in:\n%s", what, out)
	return ""
}

func TestTreeShowsEachSubagentsCommand(t *testing.T) {
	out := Tree(realSubagents(), 0, Options{})
	t.Logf("\n%s", out)
	a := lineWith(t, out, "swarm-heavy-A")
	b := lineWith(t, out, "swarm-heavy-B")
	for name, l := range map[string]string{"A": a, "B": b} {
		if !strings.HasPrefix(strings.TrimLeft(l, " |`-"), "subagent general-purpose") {
			t.Errorf("command %s is not on a subagent's row: %q", name, l)
		}
		if !strings.Contains(l, "> echo swarm-heavy-"+name) {
			t.Errorf("command %s is cut or not marked as running: %q", name, l)
		}
	}
	if !strings.Contains(a, "job 1  smoke") || !strings.Contains(a, "3 procs") {
		t.Errorf("the running subagent's row should name its job and its processes: %q", a)
	}
	if !strings.Contains(b, "job 2  smoke") {
		t.Errorf("the admitted subagent's row should name its job: %q", b)
	}
	if strings.Contains(out, "thinking") {
		t.Errorf("a subagent with a heavy command is shown as thinking:\n%s", out)
	}
	// The job's processes are counted once: on the subagent's row.
	if strings.Contains(out, "job   echo") {
		t.Errorf("the job is listed a second time under the agent:\n%s", out)
	}
	if !strings.Contains(out, "work  bash") {
		t.Errorf("work no subagent accounts for must stay in the tree:\n%s", out)
	}
}

// Every row keeps its memory column in the same place, however long the
// longest label is.
func TestTreeColumnsStayAligned(t *testing.T) {
	s := realSubagents()
	s.Agents = append(s.Agents, state.Agent{N: 2, Name: "codex", Where: "~/api", State: state.StateIdle, Mem: 60 << 20,
		Items: []state.Item{{Kind: "harness", Label: "codex", Procs: 1, Mem: 60 << 20}}})
	out := Tree(s, 0, Options{})
	col := -1
	for _, l := range strings.Split(out, "\n")[1:] {
		i := strings.Index(l, " GB ")
		if i < 0 {
			continue
		}
		if col < 0 {
			col = i
		}
		if i != col {
			t.Fatalf("memory column at %d in %q, at %d in the rows above:\n%s", i, l, col, out)
		}
	}
	if col < 0 {
		t.Fatalf("no memory column found:\n%s", out)
	}
}

// With short labels the layout is the one in the spec: a 41-column label.
func TestTreeKeepsTheSpecLayoutForShortLabels(t *testing.T) {
	s := &state.Snapshot{Level: state.Green, Slots: 3, Daemon: &state.Daemon{},
		Jobs: []state.Job{{ID: 41, Class: "test", Cmd: "npm test", Agent: 1, Subagent: "s1", State: "running", Mem: 1239 << 20, CPU: 198, RunSecs: 37}},
		Queue: []state.Ticket{
			{ID: 42, Class: "build", Cmd: "tsc -b", Agent: 1, Subagent: "s3", Pos: 2},
			{ID: 43, Class: "build", Cmd: "next build", Agent: 1, Pos: 3, WaitSecs: 42},
			{ID: 44, Class: "test", Cmd: "pytest -q", Agent: 1, Subagent: "never-reported", Pos: 4},
		}}
	a := state.Agent{N: 1, Name: "claude-code", Where: "~/web", State: state.StateWorking, Mem: 2365 << 20, CPU: 212,
		Items: []state.Item{{Kind: "harness", Label: "claude", Mem: 532 << 20, CPU: 6}, {Kind: "mcp", Label: "playwright", Mem: 389 << 20, CPU: 3}}}
	for _, sa := range []state.Subagent{{ID: "s1", Type: "test-writer"}, {ID: "s2", Type: "explorer"}, {ID: "s3", Type: "api-fixer"}} {
		sa.State = "thinking"
		a.Subagents = append(a.Subagents, sa.WithWork(s.Jobs, s.Queue))
	}
	s.Agents = []state.Agent{a}
	out := Tree(s, 0, Options{})
	t.Logf("\n%s", out)
	// The words of each row, in order, with the spacing squeezed out.
	squeezed := strings.Join(strings.Fields(out), " ")
	for _, want := range []string{
		"|- subagent test-writer > npm test 1.21 GB 198% job 41 test 0:37",
		"|- subagent explorer . thinking - -",
		"|- subagent api-fixer ~ queued: tsc -b - - #2 in line",
		"|- mcp playwright 0.38 GB 3%",
		// The agent's own command in line, and one of a subagent whose start
		// was never reported: neither may drop out of the view.
		"|- queued: next build - - #3 in line 0:42",
		"`- queued: pytest -q - - #4 in line 0:00",
	} {
		if !strings.Contains(squeezed, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "tsc -b"); n != 1 {
		t.Errorf("the subagent's place in line is shown %d times, want once:\n%s", n, out)
	}
	// A 41-column label after the 6 columns of the branch puts "GB" at 55.
	for _, what := range []string{"claude-code", "harness", "npm test", "playwright"} {
		if l := lineWith(t, out, what); strings.Index(l, "GB") != 55 {
			t.Errorf("the memory column moved to %d, want 55: %q", strings.Index(l, "GB"), l)
		}
	}
}

// When the column cannot grow, the subagent's name gives way, not its command.
func TestTreeRowCutsTheNameBeforeTheCommand(t *testing.T) {
	r := treeRow{name: "subagent general-purpose", label: "> echo swarm-heavy-A"}
	if got := r.want(); got != 45 {
		t.Errorf("want() = %d, want 45", got)
	}
	got := r.text(41)
	if len(got) > 41 || !strings.HasSuffix(got, "> echo swarm-heavy-A") || !strings.HasPrefix(got, "subagent general") {
		t.Errorf("text(41) = %q (%d columns)", got, len(got))
	}
	if got := r.text(45); got != "subagent general-purpose > echo swarm-heavy-A" {
		t.Errorf("text(45) = %q", got)
	}
	long := treeRow{name: "subagent general-purpose", label: "> " + strings.Repeat("x", 80)}
	if got := long.text(41); len(got) != 41 || !strings.HasPrefix(got, "subagent gen") {
		t.Errorf("a very long command: %q (%d columns)", got, len(got))
	}
	if w := treeLabelWidth(300, Options{}); w != treeLabelMax {
		t.Errorf("label width for a very long label = %d, want the limit %d", w, treeLabelMax)
	}
	if w := treeLabelWidth(60, Options{Width: 80}); w != treeLabelMin {
		t.Errorf("label width on an 80-column screen = %d, want %d", w, treeLabelMin)
	}
	if w := treeLabelWidth(10, Options{}); w != treeLabelMin {
		t.Errorf("label width for short labels = %d, want %d", w, treeLabelMin)
	}
}

// With the default settings there is no fixed number of slots to be "out
// of" (DECISIONS.md D-062), so the header says how many heavy jobs run. With
// a number in the settings it keeps the "running/slots" form.
func TestHeaderSaysHowHeavyJobsAreLimited(t *testing.T) {
	s := &state.Snapshot{Level: state.Green, Slots: 3, Pack: 12, Running: 5, Queued: 2, Daemon: &state.Daemon{}}
	if got := Header(s, Options{}); !strings.Contains(got, "heavy 5 running   queued 2") || strings.Contains(got, "slots") {
		t.Errorf("by memory fit: %q", got)
	}
	s.Pack = 0
	if got := Header(s, Options{}); !strings.Contains(got, "slots 5/3   queued 2") {
		t.Errorf("a fixed count: %q", got)
	}
}
