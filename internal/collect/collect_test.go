package collect

import (
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

func mb(n uint64) uint64 { return n << 20 }

func procs() []sample.Proc {
	return []sample.Proc{
		{PID: 0, Name: "System Idle Process", Mem: mb(1)},
		{PID: 4, Name: "System", Mem: mb(3)},
		{PID: 100, PPID: 1, Create: 1, Name: "NVIDIA Share.exe", Mem: mb(1200)},
		{PID: 101, PPID: 1, Create: 1, Name: "msedge.exe", Mem: mb(250)},
		{PID: 102, PPID: 101, Create: 2, Name: "MSEDGE.EXE", Mem: mb(180)},
		{PID: 103, PPID: 101, Create: 2, Name: "msedge.exe", Mem: mb(90)},
		{PID: 104, PPID: 1, Create: 1, Name: "python", Mem: mb(300)},
		{PID: 105, PPID: 1, Create: 1, Name: "tiny.exe", Mem: mb(5)},
		{PID: 106, PPID: 1, Create: 1, Name: "ghost.exe", Mem: 0},
		{PID: 107, PPID: 1, Create: 1, Name: "", Mem: mb(70)},
		{PID: 200, PPID: 1, Create: 1, Name: "agent.exe", Mem: mb(900)},
		{PID: 201, PPID: 200, Create: 2, Name: "node.exe", Mem: mb(400)},
	}
}

// What is not an agent is summed by program name: no command lines, ".exe"
// dropped, the largest first, small ones left off the list but counted in
// the total.
func TestOthers(t *testing.T) {
	snap := &sample.Snapshot{At: time.Now(), Procs: procs()}
	tracked := func(id sample.ProcID) bool { return id.PID == 200 || id.PID == 201 }
	list, mem, n := Others(snap, tracked, 3)
	want := []state.Other{
		{Name: "NVIDIA Share", Procs: 1, Mem: mb(1200)},
		{Name: "msedge", Procs: 2, Mem: mb(340)},
		{Name: "python", Procs: 1, Mem: mb(300)},
	}
	if len(list) != len(want) {
		t.Fatalf("got %+v\nwant %+v", list, want)
	}
	for i := range want {
		if list[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, list[i], want[i])
		}
	}
	// Everything that is not an agent and holds memory: 3 + 1200 + 250 + 180 +
	// 90 + 300 + 5 + 70 MB in 8 processes. The idle placeholder (pid 0) and a
	// process that holds nothing are not counted; the agent's two are not.
	if mem != mb(2098) || n != 8 {
		t.Errorf("total %d MB in %d processes, want 2098 MB in 8", mem>>20, n)
	}
	// Names differing only in the case of ".exe" are one program; a different
	// spelling of the name itself is not merged.
	all, _, _ := Others(snap, tracked, 10)
	names := map[string]state.Other{}
	for _, o := range all {
		names[o.Name] = o
	}
	if names["msedge"].Procs != 2 || names["MSEDGE"].Procs != 1 || names["(no name)"].Mem != mb(70) {
		t.Errorf("grouping: %+v", all)
	}
	if _, ok := names["tiny"]; ok {
		t.Errorf("a 5 MB program is listed: %+v", all)
	}
}

// The list is made only when a view asks for it, and never by a tracker that
// looks at one process tree (a test or a cage must not report on the rest of
// the machine).
func TestBuildListsOthersOnlyWhenAskedAndNeverWhenScoped(t *testing.T) {
	snap := &sample.Snapshot{At: time.Now(), Procs: procs(), Mem: sample.SysMem{Total: 16 << 30, Avail: 2 << 30, Kernel: 4 << 30, KernelFixed: 2 << 30}}
	whole := detect.NewTracker(detect.Options{})
	whole.Update(snap)
	if s := Build(whole, snap, detect.ViewOptions{}); len(s.Others) != 0 || s.OtherMem != 0 {
		t.Errorf("not asked, but listed: %+v", s.Others)
	}
	s := Build(whole, snap, detect.ViewOptions{Others: true})
	if len(s.Others) == 0 || s.Others[0].Name != "NVIDIA Share" || s.OtherProcs == 0 {
		t.Errorf("asked: %+v (%d processes)", s.Others, s.OtherProcs)
	}
	if s.Mem.Kernel != 4<<30 || s.Mem.KernelFixed != 2<<30 {
		t.Errorf("the system's own memory is not carried over: %+v", s.Mem)
	}
	scoped := detect.NewTracker(detect.Options{ScopeRoot: 200})
	scoped.Update(snap)
	if s := Build(scoped, snap, detect.ViewOptions{Others: true}); len(s.Others) != 0 || s.OtherMem != 0 || s.OtherProcs != 0 {
		t.Errorf("a scoped tracker reported on the rest of the machine: %+v", s.Others)
	}
}

// Who uses the graphics cards: every agent as one line, every other program
// by its name with all its copies together, the one holding the most first.
func TestGPUUsers(t *testing.T) {
	ps := append(procs(),
		sample.Proc{PID: 300, PPID: 1, Create: 1, Name: "swarmtamer-sim", Cmdline: "swarmtamer-sim agent --name a1", Mem: mb(20)},
		sample.Proc{PID: 301, PPID: 300, Create: 2, Name: "python.exe", Cmdline: "python train.py", Mem: mb(900)},
		sample.Proc{PID: 302, PPID: 300, Create: 2, Name: "node.exe", Mem: mb(50)})
	snap := &sample.Snapshot{At: time.Now(), Procs: ps, Mem: sample.SysMem{Total: 16 << 30, Avail: 8 << 30}}
	g := gpu.Made([]gpu.Adapter{{Name: "card", Total: 4 << 30, Used: 3 << 30, Busy: 80}}, map[uint32]gpu.Use{
		301: {Busy: 60, Mem: 2 << 30},   // the agent's work
		302: {Busy: 5, Mem: 16 << 20},   // the agent's helper
		101: {Busy: 10, Mem: 100 << 20}, // msedge: two of its copies are on the card
		103: {Mem: 60 << 20},
		100: {Mem: 300 << 20}, // NVIDIA Share
		105: {Mem: 1 << 20},   // too little for a line
	})
	whole := detect.NewTracker(detect.Options{})
	whole.Update(snap)
	s := Build(whole, snap, detect.ViewOptions{Others: true, GPU: g})
	if len(s.GPUs) != 1 || s.GPUs[0] != (state.GPU{Name: "card", Total: 4 << 30, Used: 3 << 30, Busy: 80}) {
		t.Errorf("the cards: %+v", s.GPUs)
	}
	if len(s.Agents) != 1 {
		t.Fatalf("agents: %+v", s.Agents)
	}
	n := s.Agents[0].N
	want := []state.GPUUser{
		{Name: "sim-agent", Agent: n, Procs: 2, Mem: 2<<30 + 16<<20, Busy: 65},
		{Name: "NVIDIA Share", Procs: 1, Mem: 300 << 20},
		{Name: "msedge", Procs: 2, Mem: 160 << 20, Busy: 10},
	}
	if len(s.GPUUsers) != len(want) {
		t.Fatalf("got %+v\nwant %+v", s.GPUUsers, want)
	}
	for i := range want {
		if s.GPUUsers[i] != want[i] {
			t.Errorf("line %d: got %+v, want %+v", i, s.GPUUsers[i], want[i])
		}
	}
	// The agent's own row says the same.
	if a := s.Agents[0]; a.GPU != 65 || a.GPUMem != 2<<30+16<<20 {
		t.Errorf("the agent: gpu %.0f%%, %d MB", a.GPU, a.GPUMem>>20)
	}

	// Not asked for the rest of the machine: the cards, and no list.
	if s := Build(whole, snap, detect.ViewOptions{GPU: g}); len(s.GPUs) != 1 || s.GPUUsers != nil {
		t.Errorf("not asked: %+v", s.GPUUsers)
	}
	// A tracker that looks at one tree only lists its agents, not the rest.
	scoped := detect.NewTracker(detect.Options{ScopeRoot: 300})
	scoped.Update(snap)
	if s := Build(scoped, snap, detect.ViewOptions{Others: true, GPU: g}); len(s.GPUUsers) != 1 || s.GPUUsers[0].Name != "sim-agent" {
		t.Errorf("scoped: %+v", s.GPUUsers)
	}
	// No look at the cards, or a system that does not say who uses them.
	if s := Build(whole, snap, detect.ViewOptions{Others: true}); s.GPUs != nil || s.GPUUsers != nil {
		t.Errorf("no reading: %+v %+v", s.GPUs, s.GPUUsers)
	}
	cardsOnly := gpu.Made([]gpu.Adapter{{Name: "card"}}, nil)
	cardsOnly.PerProcess = false
	if s := Build(whole, snap, detect.ViewOptions{Others: true, GPU: cardsOnly}); len(s.GPUs) != 1 || s.GPUUsers != nil {
		t.Errorf("cards only: %+v %+v", s.GPUs, s.GPUUsers)
	}
}
