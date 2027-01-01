package detect

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

const sec = int64(time.Second)

func proc(pid, ppid uint32, createSec int64, path, cmd string) sample.Proc {
	name := filepath.Base(path)
	return sample.Proc{PID: pid, PPID: ppid, Create: createSec * sec, Name: name, Path: path, Cmdline: cmd, Mem: 10 << 20}
}

func update(t *Tracker, at int64, procs ...sample.Proc) {
	t.Update(&sample.Snapshot{At: time.Unix(at, 0), Procs: procs, Mem: sample.SysMem{Total: 16 << 30, Avail: 8 << 30}})
}

const claudePath = "/home/u/.local/bin/claude"

// T-TREE-01: a recycled pid with a later create time is not adopted into the
// old tree, and a parent link to a younger process is not trusted.
func TestPIDReuse(t *testing.T) {
	tr := NewTracker(Options{})
	root := proc(100, 1, 10, claudePath, "claude")
	child := proc(200, 100, 20, "/bin/bash", "bash -c 'npm test'")
	update(tr, 30, root, child)
	if m := tr.MemberByPID(200); m == nil || m.Cat != CatWork {
		t.Fatalf("child should be a work member, got %+v", m)
	}

	// The child exits. An unrelated process reuses pid 200.
	stranger := proc(200, 1, 40, "/usr/bin/vim", "vim notes.txt")
	update(tr, 41, root, stranger)
	if m := tr.MemberByPID(200); m != nil {
		t.Fatalf("recycled pid 200 was adopted into the old tree: %+v", m)
	}

	// The agent root exits and its pid is reused by something new. A process
	// that still names pid 100 as its parent, but is older than the new pid
	// 100, must not be linked to it.
	orphan := proc(300, 100, 35, "/usr/bin/node", "node server.js")
	newRoot := proc(100, 1, 50, claudePath, "claude")
	update(tr, 51, newRoot, orphan, stranger)
	if m := tr.MemberByPID(300); m != nil {
		t.Fatalf("process older than its claimed parent was adopted: %+v", m)
	}
	if m := tr.MemberByPID(100); m == nil || m.Cat != CatRoot || m.ID.Create != 50*sec {
		t.Fatalf("new claude root not tracked under its own identity: %+v", m)
	}
}

// Regression: the fake agent and its fake job are the same binary. The job
// must still be work, not a helper of the agent (found by the first L3 run).
func TestSimAgentJobIsWork(t *testing.T) {
	tr := NewTracker(Options{})
	const simPath = "/repo/bin/swarmtamer-sim"
	agent := proc(100, 1, 10, simPath, "/repo/bin/swarmtamer-sim agent --name a01")
	hog := proc(200, 100, 20, simPath, "/repo/bin/swarmtamer-sim hog --mb 100 --tag a01-j1")
	update(tr, 30, agent, hog)
	if m := tr.MemberByPID(100); m == nil || m.Cat != CatRoot || m.Agent.Kind != KindSim {
		t.Fatalf("sim agent not detected as a sim root: %+v", m)
	}
	if m := tr.MemberByPID(200); m == nil || m.Cat != CatWork {
		t.Fatalf("sim hog should be a work member of the agent, got %+v", m)
	}
	// Through the main binary's hidden subcommand (used by demo) as well.
	tr = NewTracker(Options{})
	const mainPath = "/repo/bin/swarmtamer"
	update(tr, 30,
		proc(100, 1, 10, mainPath, "/repo/bin/swarmtamer __sim agent --name d01"),
		proc(200, 100, 20, mainPath, "/repo/bin/swarmtamer __sim hog --mb 100"))
	if m := tr.MemberByPID(200); m == nil || m.Cat != CatWork {
		t.Fatalf("demo hog should be a work member, got %+v", m)
	}
}

// A command that is a heavy job is shown by the job's name: the command that
// made it heavy, which is what the queue and the log call it. Without a name
// for the job, and when whole command lines are asked for, it is shown as the
// process says.
func TestAJobIsShownByItsName(t *testing.T) {
	tr := NewTracker(Options{})
	root := proc(100, 1, 10, claudePath, "claude")
	shell := proc(200, 100, 20, "/bin/bash", `bash -c "cat TASK.md; git ls-files . ; go test ./..."`)
	update(tr, 30, root, shell)
	tr.MarkJob(tr.MemberByPID(200), 7, true)
	job := func(o ViewOptions) (label, now string) {
		agents, _, _, _ := tr.View(o)
		if len(agents) != 1 {
			t.Fatalf("%d agents", len(agents))
		}
		for _, it := range agents[0].Items {
			if it.JobID == 7 {
				label = it.Label
			}
		}
		return label, agents[0].Now
	}
	if label, now := job(ViewOptions{JobNames: map[int]string{7: "go test"}}); label != "go test" || now != "go test" {
		t.Errorf("a job with a name: row %q, NOW %q, want go test for both", label, now)
	}
	if label, _ := job(ViewOptions{}); label != "git ls-files" {
		t.Errorf("a job without a name: row %q, want what the process says (git ls-files)", label)
	}
	if label, _ := job(ViewOptions{JobNames: map[int]string{7: "go test"}, ShowArgs: true}); !strings.Contains(label, "git ls-files . ; go test ./...") {
		t.Errorf("with whole command lines: row %q", label)
	}
}

// T-TREE-02: membership is sticky. It survives the death of the intermediate
// parent, and later children of the survivor are members too.
func TestStickyMembership(t *testing.T) {
	tr := NewTracker(Options{})
	root := proc(100, 1, 10, claudePath, "claude")
	shell := proc(200, 100, 20, "/bin/bash", "bash -c 'npm run dev'")
	worker := proc(300, 200, 21, "/usr/bin/node", "node dev-server.js")
	update(tr, 22, root, shell, worker)
	if tr.MemberByPID(300) == nil {
		t.Fatal("worker not tracked")
	}

	// The shell exits; the worker is re-parented (its PPID now points nowhere).
	worker.PPID = 1
	update(tr, 25, root, worker)
	m := tr.MemberByPID(300)
	if m == nil || m.Agent.Root.PID != 100 {
		t.Fatalf("worker lost membership after its parent died: %+v", m)
	}

	// The survivor starts a child, and a stranger reuses the dead shell's pid.
	grandchild := proc(400, 300, 30, "/usr/bin/esbuild", "esbuild --service")
	stranger := proc(200, 1, 31, "/usr/bin/top", "top")
	update(tr, 32, root, worker, grandchild, stranger)
	if g := tr.MemberByPID(400); g == nil || g.Agent.Root.PID != 100 {
		t.Fatalf("child of a sticky member is not a member: %+v", g)
	}
	if s := tr.MemberByPID(200); s != nil {
		t.Fatalf("stranger with the dead shell's pid became a member: %+v", s)
	}
}

func TestLeftoversAfterRootDies(t *testing.T) {
	tr := NewTracker(Options{})
	root := proc(100, 1, 10, claudePath, "claude")
	server := proc(200, 100, 20, "/usr/bin/node", "node dev-server.js")
	update(tr, 21, root, server)
	if n := len(tr.Leftovers()); n != 0 {
		t.Fatalf("leftovers while the agent is alive: %d", n)
	}
	server.PPID = 1
	update(tr, 30, server)
	if n := len(tr.Leftovers()); n != 0 {
		t.Fatalf("leftover reported inside the grace period: %d", n)
	}
	update(tr, 40, server)
	lo := tr.Leftovers()
	if len(lo) != 1 || lo[0].ID.PID != 200 {
		t.Fatalf("want pid 200 as the only leftover, got %+v", lo)
	}
	if len(tr.Agents()) != 0 {
		t.Fatalf("dead agent still listed")
	}
	update(tr, 50)
	if len(tr.Leftovers()) != 0 || tr.MemberCount() != 0 {
		t.Fatalf("state not cleaned after everything exited")
	}
}

func TestNestedAgentAndHelper(t *testing.T) {
	tr := NewTracker(Options{})
	outer := proc(100, 1, 10, claudePath, "claude")
	helper := proc(110, 100, 11, claudePath, "rg --ant-search-server") // same binary, direct child
	shell := proc(200, 100, 20, "/bin/bash", "bash -c 'claude -p hi'")
	inner := proc(300, 200, 21, claudePath, "claude -p hi") // started through a shell: its own agent
	update(tr, 22, outer, helper, shell, inner)
	if m := tr.MemberByPID(110); m == nil || m.Cat != CatHarness || m.Agent.Root.PID != 100 {
		t.Fatalf("helper should be harness of the outer agent: %+v", m)
	}
	m := tr.MemberByPID(300)
	if m == nil || m.Cat != CatRoot || m.Agent.Parent == nil || m.Agent.Parent.Root.PID != 100 {
		t.Fatalf("nested claude should be its own agent inside the outer one: %+v", m)
	}
	if len(tr.Agents()) != 2 {
		t.Fatalf("want 2 agents, got %d", len(tr.Agents()))
	}
}

func TestCategories(t *testing.T) {
	tr := NewTracker(Options{})
	root := proc(100, 1, 10, claudePath, "claude")
	mcp := proc(200, 100, 11, "/usr/bin/node", "node /x/node_modules/@modelcontextprotocol/server-filesystem/dist/index.js /repo")
	mcpChild := proc(210, 200, 12, "/usr/bin/node", "node worker.js")
	lsp := proc(300, 100, 13, "/usr/bin/node", "node /x/typescript/lib/tsserver.js --stdio")
	shell := proc(400, 100, 14, "/bin/zsh", "/bin/zsh -c 'npx playwright test'")
	browser := proc(410, 400, 15, "/opt/ms-playwright/chromium-1140/chrome-linux/chrome", "chrome --headless --remote-debugging-pipe")
	term := proc(500, 100, 16, "/bin/bash", "bash")
	update(tr, 20, root, mcp, mcpChild, lsp, shell, browser, term)
	want := map[uint32]Category{200: CatMCP, 210: CatMCP, 300: CatLSP, 400: CatWork, 410: CatBrowser, 500: CatWork}
	for pid, cat := range want {
		m := tr.MemberByPID(pid)
		if m == nil || m.Cat != cat {
			t.Errorf("pid %d: want %s, got %+v", pid, cat, m)
		}
	}
	if !tr.MemberByPID(500).Interactive {
		t.Error("a bare shell should be marked interactive")
	}
	if tr.MemberByPID(400).Interactive {
		t.Error("a shell running one command is not interactive")
	}
}

func TestScopeRoot(t *testing.T) {
	tr := NewTracker(Options{ScopeRoot: 50})
	cage := proc(50, 1, 5, "/usr/bin/cage", "cage")
	inside := proc(100, 50, 10, claudePath, "claude")
	outside := proc(900, 1, 10, claudePath, "claude")
	child := proc(910, 900, 11, "/bin/bash", "bash -c x")
	update(tr, 20, cage, inside, outside, child)
	if tr.MemberByPID(100) == nil {
		t.Fatal("agent inside the scope was not tracked")
	}
	if tr.MemberByPID(900) != nil || tr.MemberByPID(910) != nil {
		t.Fatal("agent outside the scope was tracked")
	}
}

func TestCPUPercent(t *testing.T) {
	tr := NewTracker(Options{})
	root := proc(100, 1, 10, claudePath, "claude")
	update(tr, 20, root)
	root.CPU = 1500 * time.Millisecond
	update(tr, 21, root)
	if got := tr.MemberByPID(100).CPUPct; got < 149 || got > 151 {
		t.Fatalf("want about 150%% CPU, got %.1f", got)
	}
}

func TestAdopt(t *testing.T) {
	tr := NewTracker(Options{})
	tool := proc(100, 1, 10, "/usr/bin/myagent", "myagent run")
	child := proc(200, 100, 11, "/bin/sh", "sh -c make")
	update(tr, 20, tool, child)
	if tr.MemberCount() != 0 {
		t.Fatal("unknown tool tracked before adopt")
	}
	if _, ok := tr.Adopt(100, "my-agent"); !ok {
		t.Fatal("adopt failed")
	}
	update(tr, 21, tool, child)
	if m := tr.MemberByPID(200); m == nil || m.Agent.Label != "my-agent" {
		t.Fatalf("existing child not picked up after adopt: %+v", m)
	}
}

const (
	cmdExe   = "C:/Windows/System32/cmd.exe"
	nodeExe  = "C:/Program Files/nodejs/node.exe"
	claudeJS = `"C:/Program Files/nodejs/node.exe" C:/Users/u/AppData/Roaming/npm/node_modules/@anthropic-ai/claude-code/cli.js`
)

func catOf(t *testing.T, tr *Tracker, pid uint32) Category {
	t.Helper()
	m := tr.MemberByPID(pid)
	if m == nil {
		t.Fatalf("pid %d is not tracked", pid)
	}
	return m.Cat
}

// A tool nobody has a signature for, started through a script: the adopted
// process is only the wrapper, the tool is its child. The tool itself must
// never count as work (work can be frozen); what the tool starts does.
func TestAdoptedWrapperIsNotWork(t *testing.T) {
	cases := []struct {
		name  string
		chain []sample.Proc // root first; every one of them is the tool or its wrapper
	}{
		{"cmd shim on Windows", []sample.Proc{
			proc(100, 1, 10, cmdExe, `"C:/Windows/System32/cmd.exe" /d /s /c "C:/tools/mytool.cmd" --fast`),
			proc(110, 100, 11, nodeExe, `"C:/Program Files/nodejs/node.exe" C:/tools/mytool.js --fast`),
		}},
		{"sh -c", []sample.Proc{
			proc(100, 1, 10, "/bin/sh", `sh -c "mytool --fast"`),
			proc(110, 100, 11, "/opt/mytool/mytool", "mytool --fast"),
		}},
		{"npx on Windows", []sample.Proc{
			proc(100, 1, 10, cmdExe, `"C:/Windows/System32/cmd.exe" /d /s /c "C:/Program Files/nodejs/npx.cmd" mytool`),
			proc(110, 100, 11, nodeExe, `"C:/Program Files/nodejs/node.exe" "C:/Program Files/nodejs/node_modules/npm/bin/npx-cli.js" mytool`),
			proc(120, 110, 12, cmdExe, `C:/Windows/System32/cmd.exe /d /s /c mytool`),
			proc(130, 120, 13, nodeExe, `"C:/Program Files/nodejs/node.exe" C:/Users/u/AppData/Local/npm-cache/_npx/1/node_modules/mytool/bin.js`),
		}},
		{"npx on Linux", []sample.Proc{
			proc(100, 1, 10, "/usr/bin/node", "node /usr/bin/npx mytool"),
			proc(110, 100, 11, "/bin/sh", "sh -c mytool"),
			proc(120, 110, 12, "/usr/bin/node", "node /home/u/.npm/_npx/1/node_modules/.bin/mytool"),
		}},
		{"uvx", []sample.Proc{
			proc(100, 1, 10, "/home/u/.local/bin/uvx", "uvx mytool"),
			proc(110, 100, 11, "/home/u/.cache/uv/tools/mytool/bin/python", "python -m mytool"),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := NewTracker(Options{})
			update(tr, 20, c.chain[0])
			if _, ok := tr.Adopt(100, "mytool"); !ok {
				t.Fatal("adopt failed")
			}
			last := c.chain[len(c.chain)-1]
			job := proc(200, last.PID, 30, "/bin/bash", "bash -c 'npm test'")
			worker := proc(210, 200, 31, "/usr/bin/node", "node jest-worker.js")
			all := append(append([]sample.Proc{}, c.chain...), job, worker)
			update(tr, 40, all...)
			if got := catOf(t, tr, 100); got != CatRoot {
				t.Errorf("adopted process: %s, want root", got)
			}
			for _, p := range c.chain[1:] {
				if got := catOf(t, tr, p.PID); got != CatHarness {
					t.Errorf("pid %d (%s): %s, want harness: it is the tool or its wrapper", p.PID, p.Cmdline, got)
				}
			}
			for _, pid := range []uint32{200, 210} {
				if got := catOf(t, tr, pid); got != CatWork {
					t.Errorf("pid %d: %s, want work: the tool started it", pid, got)
				}
			}
		})
	}
}

// Adopting a shell someone types in, or a script that runs commands one after
// another, makes what it starts work: there is no wrapper to see through.
func TestAdoptedShellAndScriptChildrenAreWork(t *testing.T) {
	for name, root := range map[string]sample.Proc{
		"interactive shell": proc(100, 1, 10, "C:/Program Files/PowerShell/7/pwsh.exe", `"C:/Program Files/PowerShell/7/pwsh.exe"`),
		"script file":       proc(100, 1, 10, "/bin/bash", "bash ./agent-loop.sh"),
		"the tool itself":   proc(100, 1, 10, "/opt/mytool/mytool", "mytool"),
	} {
		t.Run(name, func(t *testing.T) {
			tr := NewTracker(Options{})
			child := proc(200, 100, 20, "/usr/bin/node", "node build.js")
			update(tr, 30, root, child)
			if _, ok := tr.Adopt(100, "mine"); !ok {
				t.Fatal("adopt failed")
			}
			update(tr, 31, root, child)
			if got := catOf(t, tr, 200); got != CatWork {
				t.Errorf("child of an adopted %s: %s, want work", name, got)
			}
		})
	}
}

// The adopted process turns out to wrap a tool the table knows (an npm
// install of Claude Code starts through claude.cmd): the name belongs to the
// tool, and the wrapper is not an agent of its own. Both orders.
func TestAdoptWrapperOfAKnownToolNamesTheTool(t *testing.T) {
	wrapper := proc(100, 1, 10, cmdExe, `"C:/Windows/System32/cmd.exe" /d /s /c "C:/Users/u/AppData/Roaming/npm/claude.cmd"`)
	tool := proc(110, 100, 11, nodeExe, claudeJS)
	job := proc(200, 110, 20, cmdExe, `cmd.exe /d /s /c "npm test"`)
	check := func(t *testing.T, tr *Tracker, n int) {
		t.Helper()
		as := tr.Agents()
		if len(as) != 1 {
			t.Fatalf("%d agents, want the tool alone", len(as))
		}
		a := as[0]
		if a.Name != "claude-code" || a.Label != "api" || a.Root.PID != 110 || a.N != n || a.Parent != nil {
			t.Errorf("agent: name %q label %q root %d number %d parent %v; want claude-code, api, 110, %d, none", a.Name, a.Label, a.Root.PID, a.N, a.Parent, n)
		}
		if tr.MemberByPID(100) != nil {
			t.Error("the wrapper is still tracked")
		}
		if got := catOf(t, tr, 200); got != CatWork {
			t.Errorf("the tool's command: %s, want work", got)
		}
	}
	t.Run("the tool starts after the adoption", func(t *testing.T) {
		tr := NewTracker(Options{})
		update(tr, 20, wrapper)
		a, ok := tr.Adopt(100, "api")
		if !ok {
			t.Fatal("adopt failed")
		}
		n := a.N
		update(tr, 21, wrapper, tool)
		update(tr, 22, wrapper, tool, job)
		check(t, tr, n)
		// Asking again (a launcher does after the governor restarts) changes nothing.
		if again, ok := tr.Adopt(100, "api"); !ok || again.Root.PID != 110 {
			t.Fatalf("second adopt: %+v, %v", again, ok)
		}
		update(tr, 23, wrapper, tool, job)
		check(t, tr, n)
	})
	t.Run("the tool was already tracked", func(t *testing.T) {
		tr := NewTracker(Options{})
		update(tr, 20, wrapper, tool, job)
		n := tr.Agents()[0].N
		a, ok := tr.Adopt(100, "api")
		if !ok || a.Root.PID != 110 {
			t.Fatalf("adopt: %+v, %v; want the tool's own agent", a, ok)
		}
		update(tr, 21, wrapper, tool, job)
		check(t, tr, n)
	})
	t.Run("a tool of its own that later starts a known one keeps both", func(t *testing.T) {
		tr := NewTracker(Options{})
		mine := proc(100, 1, 10, "/opt/mytool/mytool", "mytool")
		work := proc(105, 100, 11, "/bin/bash", "bash -c make")
		update(tr, 20, mine, work)
		tr.Adopt(100, "mine")
		inner := proc(110, 100, 21, "/home/u/.local/bin/claude", "claude -p hello")
		update(tr, 22, mine, work, inner)
		if as := tr.Agents(); len(as) != 2 {
			t.Fatalf("%d agents, want the adopted tool and the agent it started", len(as))
		}
		if m := tr.MemberByPID(110); m == nil || m.Agent.Parent == nil || m.Agent.Parent.Label != "mine" || m.Agent.Label != "" {
			t.Errorf("the inner agent must be a child of the adopted one and keep its own name: %+v", m)
		}
	})
}

func TestNamed(t *testing.T) {
	tr := NewTracker(Options{})
	update(tr, 30,
		proc(100, 1, 10, "C:/tools/MyTool.exe", "MyTool.exe"),
		proc(110, 100, 11, "C:/tools/MyTool.exe", "MyTool.exe --type=renderer"),
		proc(120, 110, 12, "C:/tools/MyTool.exe", "MyTool.exe --type=gpu"),
		proc(200, 1, 20, "C:/tools/mytool.exe", "mytool.exe --second-window"),
		proc(300, 1, 25, "C:/other/mytool-helper.exe", "mytool-helper.exe"),
	)
	var got []uint32
	for _, p := range tr.Named("MyTool.EXE") {
		got = append(got, p.PID)
	}
	if len(got) != 2 || got[0] != 100 || got[1] != 200 {
		t.Errorf("Named: %v, want the two top processes 100 and 200, oldest first", got)
	}
	if ps := tr.Named("nothing-like-it"); len(ps) != 0 {
		t.Errorf("Named found %d processes for a name nobody has", len(ps))
	}
}

type fixtureRow struct {
	PID         uint32 `json:"pid"`
	PPID        uint32 `json:"ppid"`
	T           int64  `json:"t"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Cmd         string `json:"cmd"`
	Agent       string `json:"agent"`
	Kind        string `json:"kind"`
	Cat         string `json:"cat"`
	Interactive bool   `json:"interactive"`
}

// Real process signatures captured with `debug ps` on the build machine.
func TestRealSignatureFixtures(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "test", "fixtures", "signatures", "*.jsonl"))
	if len(files) == 0 {
		t.Fatal("no signature fixtures found")
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var rows []fixtureRow
			var procs []sample.Proc
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
				if len(sc.Bytes()) == 0 {
					continue
				}
				var r fixtureRow
				if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
					t.Fatalf("bad fixture line: %v", err)
				}
				rows = append(rows, r)
				procs = append(procs, sample.Proc{PID: r.PID, PPID: r.PPID, Create: r.T * sec, Name: r.Name, Path: r.Path, Cmdline: r.Cmd})
			}
			tr := NewTracker(Options{})
			update(tr, 1000, procs...)
			for _, r := range rows {
				m := tr.MemberByPID(r.PID)
				if r.Agent == "" {
					if m != nil {
						t.Errorf("pid %d (%s) should not be tracked, got %s/%s", r.PID, r.Name, m.Agent.Name, m.Cat)
					}
					continue
				}
				if m == nil {
					t.Errorf("pid %d (%s) not tracked, want %s/%s", r.PID, r.Name, r.Agent, r.Cat)
					continue
				}
				if m.Agent.Name != r.Agent || string(m.Agent.Kind) != r.Kind || string(m.Cat) != r.Cat {
					t.Errorf("pid %d (%s): got %s/%s/%s, want %s/%s/%s", r.PID, r.Name, m.Agent.Name, m.Agent.Kind, m.Cat, r.Agent, r.Kind, r.Cat)
				}
				if m.Interactive != r.Interactive {
					t.Errorf("pid %d (%s): interactive = %v, want %v", r.PID, r.Name, m.Interactive, r.Interactive)
				}
			}
		})
	}
}

// Regression (DECISIONS.md D-021): a start stamp is on the sampler's process
// clock, which on Linux counts from boot. An agent's start time is worked out
// from the sample, not by reading the stamp as a date.
func TestAgentStartTimeComesFromTheProcessClock(t *testing.T) {
	tr := NewTracker(Options{})
	at := time.Unix(1_800_000_000, 0)
	const uptime = 3 * 3600 * sec // the machine has been up three hours
	root := sample.Proc{PID: 100, PPID: 1, Create: uptime - 90*sec, Name: "claude", Path: claudePath, Cmdline: "claude", Mem: 10 << 20}
	tr.Update(&sample.Snapshot{At: at, Clock: uptime, Procs: []sample.Proc{root}})
	as := tr.Agents()
	if len(as) != 1 {
		t.Fatalf("agents: %d, want 1", len(as))
	}
	if want := at.Add(-90 * time.Second); !as[0].Started.Equal(want) {
		t.Errorf("agent started %s, want %s (90 s before the sample)", as[0].Started.UTC(), want.UTC())
	}
	// With no separate process clock the stamp is unix time, as on Windows.
	tr = NewTracker(Options{})
	root.Create = at.Add(-5 * time.Second).UnixNano()
	tr.Update(&sample.Snapshot{At: at, Procs: []sample.Proc{root}})
	if as := tr.Agents(); len(as) != 1 || !as[0].Started.Equal(at.Add(-5*time.Second)) {
		t.Errorf("wall-clock stamp: %+v", as)
	}
}

// A shell a person types into must never become an agent: what they type
// there is their own work. A shell that runs one command or a script is fine.
func TestTypedInto(t *testing.T) {
	for _, c := range []struct {
		name, cmd string
		want      bool
	}{
		{"cmd.exe", `cmd.exe`, true},
		{"cmd.exe", `"C:\Windows\system32\cmd.exe" `, true},
		{"cmd.exe", `cmd.exe /k "C:\tools\vcvars64.bat"`, true},
		{"cmd.exe", `cmd.exe /q /e:on`, true},
		{"cmd.exe", `cmd.exe /c tool.cmd`, false},
		{"cmd.exe", `C:\Windows\system32\cmd.exe /d /s /c "tool.cmd --serve"`, false},
		{"powershell.exe", `powershell.exe`, true},
		{"powershell.exe", `powershell.exe -ExecutionPolicy Bypass`, true},
		{"powershell.exe", `powershell.exe -NoExit -Command "Set-Location C:\code"`, true},
		{"powershell.exe", `powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\x\agent.ps1`, false},
		{"powershell.exe", `powershell.exe -NoProfile -Command "npm test"`, false},
		{"pwsh.exe", `pwsh.exe -NoLogo -wd C:\code`, true},
		{"pwsh.exe", `pwsh.exe C:\x\agent.ps1`, false},
		{"bash", `bash`, true},
		{"bash", `bash --login -i`, true},
		{"bash", `bash --rcfile /tmp/rc`, true},
		{"bash", `bash /home/u/agent-loop.sh --forever`, false},
		{"bash", `bash -c "npm test"`, false},
		{"bash", ``, true}, // unreadable: assume the worst
		{"sh", `sh -c make`, false},
		{"zsh", `-zsh`, true},
		{"node.exe", `node.exe`, false}, // not a shell at all
		{"mytool", `mytool -i`, false},
	} {
		if got := TypedInto(&sample.Proc{PID: 9, Name: c.name, Cmdline: c.cmd}); got != c.want {
			t.Errorf("%s | %s: typed into = %v, want %v", c.name, c.cmd, got, c.want)
		}
	}
	for name, want := range map[string]bool{"bash": true, "CMD.EXE": true, "pwsh": true, `C:\Windows\System32\cmd.exe`: true, "node": false, "mytool": false, "": false} {
		if got := IsShell(name); got != want {
			t.Errorf("IsShell(%q) = %v, want %v", name, got, want)
		}
	}
}

// With a look at the graphics cards, the agent, each of its items and each of
// its processes says what it uses of them. A group is as busy as its busiest
// engine, so the agent's share is not simply the sum of its items'.
func TestViewSaysWhoUsesTheGraphicsCards(t *testing.T) {
	tr := NewTracker(Options{})
	update(tr, 100,
		proc(100, 1, 1, claudePath, "claude"),
		proc(110, 100, 2, "/usr/bin/python3", "python train.py"),
		proc(111, 110, 3, "/usr/bin/python3", "python worker.py"),
		proc(120, 100, 2, "/usr/bin/node", "node server.js"),
		proc(900, 1, 1, "/opt/llama/llama-server", "llama-server -m model.gguf"))
	g := gpu.Made([]gpu.Adapter{{Name: "card", Total: 8 << 30}}, map[uint32]gpu.Use{
		100: {Mem: 40 << 20},            // the harness draws its window
		110: {Busy: 50, Mem: 2 << 30},   // the training run
		111: {Busy: 20, Mem: 512 << 20}, // and its worker
		900: {Mem: 3 << 30},             // a local model server, only watched
	})
	agents, observed, _, _ := tr.View(ViewOptions{Members: true, GPU: g})
	if len(agents) != 1 || len(observed) != 1 {
		t.Fatalf("agents %d, observed %d", len(agents), len(observed))
	}
	a := agents[0]
	if a.GPU != 70 || a.GPUMem != 2<<30+512<<20+40<<20 {
		t.Errorf("the agent: gpu %.0f%%, %d MB", a.GPU, a.GPUMem>>20)
	}
	byLabel := map[string]state.Item{}
	for _, it := range a.Items {
		byLabel[it.Label] = it
	}
	if h := byLabel["harness"]; h.GPU != 0 || h.GPUMem != 40<<20 {
		t.Errorf("the harness: %+v", h)
	}
	if w := byLabel["train"]; w.GPU != 70 || w.GPUMem != 2<<30+512<<20 || w.Procs != 2 {
		t.Errorf("the training run with its worker: %+v (items %+v)", w, a.Items)
	}
	if n := byLabel["server"]; n.GPU != 0 || n.GPUMem != 0 {
		t.Errorf("an item that uses no card: %+v", n)
	}
	for _, m := range a.Members {
		want := g.Use(m.PID)
		if m.GPU != want.Busy || m.GPUMem != want.Mem {
			t.Errorf("process %d: gpu %.0f%%, %d MB", m.PID, m.GPU, m.GPUMem>>20)
		}
	}
	// A local model server is recognised, shown and never governed.
	if o := observed[0]; o.Name != "llama.cpp" || o.Kind != string(KindObserve) || o.GPUMem != 3<<30 {
		t.Errorf("the model server: %+v", o)
	}

	// No look at the cards: nothing about them, and nothing breaks.
	agents, _, _, _ = tr.View(ViewOptions{Members: true})
	if a := agents[0]; a.GPU != 0 || a.GPUMem != 0 || a.Items[0].GPUMem != 0 {
		t.Errorf("no reading, yet: %+v", a)
	}
}
