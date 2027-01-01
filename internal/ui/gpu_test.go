package ui

import (
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

func twoCards() []state.GPU {
	return []state.GPU{
		{Name: "NVIDIA GeForce RTX 3050 Laptop GPU", Total: 4 << 30, Used: 3 << 30, Shared: 100 << 20, Busy: 41.6},
		{Name: "AMD Radeon(TM) Graphics", Total: 512 << 20, Used: 128 << 20, Busy: 3},
	}
}

// A machine whose graphics cards can be read gets one line per card under
// the memory line, laid out like it. A machine without gets the header it
// always had: one line.
func TestHeaderShowsTheGraphicsCards(t *testing.T) {
	s := &state.Snapshot{Level: state.Green, Mem: state.Mem{Total: 16 << 30, Avail: 4 << 30, UsedPct: 75}, Daemon: &state.Daemon{}}
	if got := Header(s, Options{}); strings.Contains(got, "\n") || strings.Contains(got, "GPU") {
		t.Errorf("no card, yet: %q", got)
	}
	s.GPUs = twoCards()
	lines := strings.Split(Header(s, Options{}), "\n")
	if len(lines) != 3 {
		t.Fatalf("want the memory line and one line per card:\n%s", strings.Join(lines, "\n"))
	}
	want := []string{
		"             GPU ############---- 75%   free 1.0 GB   busy 42%   GeForce RTX 3050 Laptop GPU",
		"             GPU ####------------ 25%   free 0.4 GB   busy  3%   Radeon Graphics",
	}
	for i, w := range want {
		if lines[i+1] != w {
			t.Errorf("card %d:\n got %q\nwant %q", i+1, lines[i+1], w)
		}
	}
	// The bars of memory and of the cards stand under each other.
	if strings.Index(lines[0], "RAM ") != strings.Index(lines[1], "GPU ") {
		t.Errorf("not in step:\n%s\n%s", lines[0], lines[1])
	}

	// More cards than lines: the last line says so.
	s.GPUs = append(s.GPUs, state.GPU{Name: "Tesla T4", Total: 16 << 30}, state.GPU{Name: "Tesla T4", Total: 16 << 30})
	lines = strings.Split(Header(s, Options{}), "\n")
	if len(lines) != 3 || !strings.HasSuffix(lines[2], "(+2 more: swarmtamer gpu)") {
		t.Errorf("four cards:\n%s", strings.Join(lines, "\n"))
	}
	// In a window a line ends at the right edge.
	for _, l := range strings.Split(Header(s, Options{Width: 60}), "\n")[1:] {
		if len(l) > 60 {
			t.Errorf("%d columns in a window of 60: %q", len(l), l)
		}
	}
	// A card whose size is not known has no bar to draw.
	s.GPUs = []state.GPU{{Name: "card", Used: 300 << 20, Busy: 7}}
	if got := strings.Split(Header(s, Options{}), "\n")[1]; got != "             GPU busy  7%   memory in use 0.3 GB   card" {
		t.Errorf("size not known: %q", got)
	}
}

func gpuFleet() *state.Snapshot {
	return &state.Snapshot{Level: state.Green, Daemon: &state.Daemon{}, Host: state.Host{NumCPU: 12},
		Agents: []state.Agent{
			{N: 1, Name: "claude-code", Where: "~/code/shop", State: state.StateWorking, Procs: 6, Mem: 64 << 20, CPU: 12, Now: "go test"},
			{N: 2, Name: "claude-code", Where: "~/code/model", State: state.StateWorking, Procs: 3, Mem: 2 << 30, CPU: 600, Now: "python train.py",
				GPU: 87.4, GPUMem: 3 << 30,
				Items: []state.Item{
					{Kind: "harness", Label: "claude", Procs: 1, Mem: 100 << 20},
					{Kind: "work", Label: "python train.py", Procs: 2, Mem: 1900 << 20, CPU: 600, GPU: 87.4, GPUMem: 3 << 30},
				}},
		},
		Observed: []state.Agent{{N: 3, Name: "ollama", Kind: "observe", Where: "-", State: state.StateIdle, Procs: 2, Mem: 300 << 20, GPUMem: 900 << 20, Now: "-"}},
	}
}

// The table gets its two columns about the graphics cards when an agent
// uses one, and stays as it was when none does.
func TestTableShowsTheCardsWhenAnAgentUsesOne(t *testing.T) {
	s := gpuFleet()
	out := FleetTable(s, Options{})
	head := lineWith(t, out, "AGENT")
	if !strings.Contains(head, "CPU  GPU MEM    GPU  NOW") {
		t.Errorf("head: %q", head)
	}
	for what, want := range map[string]string{
		"~/code/shop":  "0.06 GB      1%  0.00 GB     0%  go test",
		"~/code/model": "2.00 GB     50%  3.00 GB    87%  python train.py",
		"ollama":       "0.29 GB      0%  0.88 GB     0%  -",
	} {
		if row := lineWith(t, out, what); !strings.HasSuffix(row, want) {
			t.Errorf("row of %s:\n got %q\nwant it to end in %q", what, row, want)
		}
	}
	// Every number stands under its column's name.
	row := lineWith(t, out, "~/code/model")
	if strings.Index(head, "GPU MEM") != strings.Index(row, "3.00 GB") || strings.Index(head, "NOW") != strings.Index(row, "python train.py") {
		t.Errorf("not in step:\n%s\n%s", head, row)
	}

	for i := range s.Agents {
		s.Agents[i].GPU, s.Agents[i].GPUMem = 0, 0
	}
	s.Observed[0].GPUMem = 2 << 20 // a few megabytes are not worth two columns
	out = FleetTable(s, Options{})
	if strings.Contains(out, "GPU") {
		t.Errorf("no agent uses a card, yet:\n%s", out)
	}
	if row := lineWith(t, out, "~/code/model"); !strings.HasSuffix(row, "2.00 GB     50%  python train.py") {
		t.Errorf("the row as it always was: %q", row)
	}
}

// The tree says on each row what it uses of the cards, and on the agent's
// own line what all of it uses.
func TestTreeShowsWhoUsesTheCards(t *testing.T) {
	out := Tree(gpuFleet(), 0, Options{})
	if l := lineWith(t, out, "v 2 claude-code"); !strings.HasSuffix(l, "working   gpu 3.00 GB 87%") {
		t.Errorf("the agent's line: %q", l)
	}
	if l := lineWith(t, out, "work  python train.py"); !strings.HasSuffix(l, "2 procs  gpu 3.00 GB 87%") {
		t.Errorf("the row of the work: %q", l)
	}
	if l := lineWith(t, out, "v 1 claude-code"); strings.Contains(l, "gpu") {
		t.Errorf("an agent that uses no card: %q", l)
	}
	if l := lineWith(t, out, "v 3 ollama"); !strings.Contains(l, "gpu 0.88 GB 0%") {
		t.Errorf("a program that is only watched: %q", l)
	}
}

// A subagent's row shows the numbers of the command it runs, its use of the
// cards among them.
func TestTreeShowsTheCardsOnASubagentsRow(t *testing.T) {
	s := realSubagents()
	s.Agents[0].Items[1].GPU, s.Agents[0].Items[1].GPUMem = 55, 1<<30
	out := Tree(s, 0, Options{})
	if l := lineWith(t, out, "> echo swarm-heavy-A"); !strings.HasSuffix(l, "3 procs  gpu 1.00 GB 55%") {
		t.Errorf("%q", l)
	}
}

func TestGPUReport(t *testing.T) {
	s := &state.Snapshot{}
	if GPUReport(s) != "" {
		t.Error("a machine with no card has nothing to report")
	}
	s.GPUs = twoCards()
	s.GPUUsers = []state.GPUUser{
		{Name: "claude-code", Agent: 2, Procs: 2, Mem: 3 << 30, Busy: 87.4},
		{Name: "msedge", Procs: 4, Mem: 200 << 20, Busy: 2},
		{Name: "dwm", Procs: 1, Mem: 100 << 20},
	}
	got := GPUReport(s)
	for _, want := range []string{
		"Graphics cards\n",
		"  GeForce RTX 3050 Laptop GPU        3.00 GB of 4.00 GB in use (75%)   busy 42%   and 0.10 GB of main memory\n",
		"  Radeon Graphics                    0.12 GB of 0.50 GB in use (25%)   busy 3%\n",
		"      claude-code #2                     3.00 GB   87%\n",
		"      msedge (4)                         0.20 GB    2%\n",
		"      dwm                                0.10 GB    0%\n",
		"Shown, not governed: swarmtamer holds nothing back because of a graphics card.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if d := Doctor(s, DoctorInfo{}, Options{}); !strings.Contains(d, got) {
		t.Errorf("the doctor's report does not have it:\n%s", d)
	}
	// A system that does not say what each process uses: the cards alone.
	s.GPUUsers = nil
	if strings.Contains(GPUReport(s), "Who uses them") {
		t.Error("nobody is known to use them")
	}
}

// A card of real size whose own memory is nearly all in use is worth a
// warning. The small share a built-in card is given is not.
func TestGPUProblem(t *testing.T) {
	s := &state.Snapshot{GPUs: twoCards()}
	if p := GPUProblem(s); p != "" {
		t.Errorf("75%% in use: %q", p)
	}
	s.GPUs[1].Used = 510 << 20 // the built-in card's 512 MB are full
	if p := GPUProblem(s); p != "" {
		t.Errorf("a built-in card: %q", p)
	}
	s.GPUs[0].Used = 3921 << 20
	s.GPUUsers = []state.GPUUser{{Name: "llama.cpp", Agent: 4, Procs: 1, Mem: 3900 << 20}}
	p := GPUProblem(s)
	if !strings.Contains(p, "GeForce RTX 3050 Laptop GPU is 96% in use (llama.cpp holds 3.81 GB)") || !strings.Contains(p, "does not govern graphics memory") {
		t.Errorf("%q", p)
	}
	s.GPUUsers[0].Mem = 100 << 20 // nobody holds most of it
	if p := GPUProblem(s); strings.Contains(p, "holds") {
		t.Errorf("%q", p)
	}
}
