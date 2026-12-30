package daemon_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// adopt asks until the governor has had a look at the process: a process
// started a moment ago is not in its latest sample yet.
func adopt(t *testing.T, r *daemontest.Rig, req ipc.AdoptReq) ipc.AdoptResp {
	t.Helper()
	var resp ipc.AdoptResp
	for deadline := time.Now().Add(3 * time.Second); ; {
		resp = ipc.AdoptResp{}
		if err := r.Client.Post("/v1/adopt", req, &resp, 2*time.Second); err != nil {
			t.Fatalf("adopt: %v", err)
		}
		if !resp.Unknown || time.Now().After(deadline) {
			return resp
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A tool the table has no signature for becomes an agent by pid: it is
// shown under the given name and what it started is its work.
func TestAdoptTracksAnUnknownToolByPID(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	r.Table.Add(500, 1, "mytool", "mytool --serve", 60)
	r.Table.Add(510, 500, "bash", "bash -c make", 5)
	time.Sleep(300 * time.Millisecond)
	if s := r.State(); len(s.Agents) != 0 {
		t.Fatalf("an unknown tool is tracked before anyone asked: %+v", s.Agents)
	}

	resp := adopt(t, r, ipc.AdoptReq{PID: 500, Label: "nightly"})
	if len(resp.Agents) != 1 || len(resp.Refused) != 0 || resp.Unknown {
		t.Fatalf("adopt: %+v", resp)
	}
	got := resp.Agents[0]
	if got.PID != 500 || got.Name != "nightly" || got.N == 0 || got.Renamed {
		t.Errorf("adopted: %+v, want pid 500 as a new agent named nightly", got)
	}
	s := r.Eventually(2*time.Second, "the adopted tree to be shown", func(s *state.Snapshot) bool {
		return len(s.Agents) == 1 && len(s.Agents[0].Members) == 2
	})
	a := s.Agents[0]
	if a.Kind != "adopted" || a.Label != "nightly" || a.RootPID != 500 || a.N != got.N {
		t.Errorf("agent in the state: kind %q label %q root %d number %d", a.Kind, a.Label, a.RootPID, a.N)
	}
	evs := events(t, r, "adopt")
	if len(evs) != 1 || evs[0].Agent != got.N || evs[0].Note != "nightly" {
		t.Errorf("adopt entries in the log: %+v", evs)
	}

	// Asking again only confirms it.
	again := adopt(t, r, ipc.AdoptReq{PID: 500, Label: "nightly"})
	if len(again.Agents) != 1 || !again.Agents[0].Renamed || again.Agents[0].N != got.N {
		t.Errorf("second adopt: %+v", again)
	}
	if s := r.State(); len(s.Agents) != 1 {
		t.Errorf("%d agents after asking twice", len(s.Agents))
	}
}

// By name: every running program with that name, each top process once; the
// name itself is the label when none is given.
func TestAdoptByName(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	r.Table.Add(500, 1, "MyTool.exe", "MyTool.exe", 60)
	r.Table.Add(505, 500, "MyTool.exe", "MyTool.exe --type=renderer", 90)
	r.Table.Add(600, 1, "mytool.exe", "mytool.exe --second", 60)
	resp := adopt(t, r, ipc.AdoptReq{Exe: "mytool"})
	if len(resp.Agents) != 2 || resp.Agents[0].PID != 500 || resp.Agents[1].PID != 600 || resp.Agents[0].Name != "mytool" {
		t.Fatalf("adopt by name: %+v", resp)
	}
	r.Eventually(2*time.Second, "both to be shown", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })

	if resp := adopt(t, r, ipc.AdoptReq{Exe: "nobody-has-this-name"}); !resp.Unknown || len(resp.Agents) != 0 {
		t.Errorf("a name nobody has: %+v", resp)
	}
	for pid := uint32(700); pid < 709; pid++ {
		r.Table.Add(pid, 1, "worker", "worker", 10)
	}
	time.Sleep(300 * time.Millisecond)
	many := adopt(t, r, ipc.AdoptReq{Exe: "worker"})
	if len(many.Agents) != 0 || len(many.Refused) != 1 || !strings.Contains(many.Refused[0], "pid") {
		t.Errorf("nine programs with one name must be refused with a hint to use the pid: %+v", many)
	}
}

// A detected agent keeps being what it is; adopting it gives it a name.
func TestAdoptNamesADetectedAgent(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	resp := adopt(t, r, ipc.AdoptReq{PID: 100, Label: "frontend"})
	if len(resp.Agents) != 1 || !resp.Agents[0].Renamed || resp.Agents[0].Name != "frontend" {
		t.Fatalf("adopt of a tracked agent: %+v", resp)
	}
	s := r.Eventually(2*time.Second, "the name to be shown", func(s *state.Snapshot) bool {
		return len(s.Agents) == 1 && s.Agents[0].Label == "frontend"
	})
	if s.Agents[0].Kind != "sim" {
		t.Errorf("kind %q: the agent must stay what it was detected as", s.Agents[0].Kind)
	}
}

// What must never become an agent, and why the person is told.
func TestAdoptRefusals(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	addAgent(r, 100, "a1")
	r.Table.Add(120, 100, "bash", "bash -c npm test", 5)
	r.Table.Add(300, 1, "explorer.exe", "explorer.exe", 80)
	r.Table.Add(310, 1, "WindowsTerminal.exe", "WindowsTerminal.exe", 80)
	r.Table.Add(uint32(os.Getpid()), 1, "governor", "governor daemon", 8)
	r.Eventually(2*time.Second, "the agent's command to be tracked", func(s *state.Snapshot) bool {
		return len(s.Agents) == 1 && len(s.Agents[0].Members) == 2
	})
	for name, c := range map[string]struct {
		req  ipc.AdoptReq
		want string
	}{
		"the desktop shell":          {ipc.AdoptReq{PID: 300}, "system process"},
		"a terminal":                 {ipc.AdoptReq{Exe: "windowsterminal"}, "terminal"},
		"the governor":               {ipc.AdoptReq{PID: uint32(os.Getpid())}, "governor itself"},
		"a command of another agent": {ipc.AdoptReq{PID: 120, Label: "mine"}, "already tracked as part of agent #1"},
		"nothing":                    {ipc.AdoptReq{}, "no pid and no name"},
	} {
		resp := adopt(t, r, c.req)
		if len(resp.Agents) != 0 || len(resp.Refused) != 1 || !strings.Contains(resp.Refused[0], c.want) {
			t.Errorf("%s: %+v, want a refusal that says %q", name, resp, c.want)
		}
	}
	if resp := adopt(t, r, ipc.AdoptReq{PID: 999999}); !resp.Unknown || len(resp.Agents) != 0 || len(resp.Refused) != 0 {
		t.Errorf("a pid nobody has: %+v", resp)
	}
	if s := r.State(); len(s.Agents) != 1 || len(s.Agents[0].Members) != 2 {
		t.Errorf("refusals changed the trees: %+v", s.Agents)
	}
	if n := len(events(t, r, "adopt")); n != 0 {
		t.Errorf("%d adopt entries in the log after refusals only", n)
	}
}

// A label is shown on screens and in logs: it is cut to a sane length and
// control characters are dropped.
func TestAdoptLabelIsCleaned(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	r.Table.Add(500, 1, "mytool", "mytool", 60)
	resp := adopt(t, r, ipc.AdoptReq{PID: 500, Label: "  night\x1b[31mly\n" + strings.Repeat("x", 80)})
	if len(resp.Agents) != 1 {
		t.Fatalf("adopt: %+v", resp)
	}
	name := resp.Agents[0].Name
	if !strings.HasPrefix(name, "night[31mly") || strings.ContainsAny(name, "\x1b\n") || len([]rune(name)) != 32 {
		t.Errorf("label %q (%d characters)", name, len([]rune(name)))
	}
}

// catsOf maps each member's pid to its category.
func catsOf(a state.Agent) map[uint32]string {
	m := map[uint32]string{}
	for _, p := range a.Members {
		m[p.PID] = p.Cat
	}
	return m
}

// An npm-installed tool on Windows is a .cmd file, so starting it gives a
// cmd.exe that runs one command, and the tool under it. Such a shell is a
// wrapper, not a terminal: `launch -- tool.cmd` must be tracked. A shell that
// runs a script file is the tool itself. Only a shell a person types in is
// refused.
func TestAdoptShellsThatRunATool(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	r.Table.Add(500, 1, "cmd.exe", `C:\Windows\system32\cmd.exe /d /s /c "C:\Users\u\AppData\Roaming\npm\mytool.cmd --serve"`, 4)
	r.Table.Add(510, 500, "node.exe", `"C:\Program Files\nodejs\node.exe" "C:\Users\u\AppData\Roaming\npm\node_modules\mytool\cli.js" --serve`, 80)
	r.Table.Add(520, 510, "node.exe", `node C:\code\app\node_modules\jest\bin\jest.js`, 300)
	r.Table.Add(700, 1, "bash", "bash /home/u/agent-loop.sh --forever", 6)
	r.Table.Add(710, 700, "make", "make test", 50)

	resp := adopt(t, r, ipc.AdoptReq{PID: 500, Label: "mytool"})
	if len(resp.Agents) != 1 || len(resp.Refused) != 0 {
		t.Fatalf("a shell that runs one command (what `launch -- tool.cmd` starts): %+v", resp)
	}
	resp = adopt(t, r, ipc.AdoptReq{PID: 700, Label: "loop"})
	if len(resp.Agents) != 1 || len(resp.Refused) != 0 {
		t.Fatalf("a shell that runs a script file: %+v", resp)
	}
	s := r.Eventually(2*time.Second, "both trees to be shown in full", func(s *state.Snapshot) bool {
		return len(s.Agents) == 2 && len(s.Agents[0].Members)+len(s.Agents[1].Members) == 5
	})
	for _, a := range s.Agents {
		cats := catsOf(a)
		switch a.Label {
		case "mytool":
			// The shell only wraps the tool: the tool is the agent's own
			// program and must never be paused; what the tool starts is work.
			if cats[500] != "root" || cats[510] != "harness" || (cats[520] != "work" && cats[520] != "job") {
				t.Errorf("mytool: %v, want the shell as root, the tool as harness, its test run as work", cats)
			}
		case "loop":
			if cats[700] != "root" || cats[710] != "work" {
				t.Errorf("loop: %v, want the script's shell as root and what it runs as work", cats)
			}
		default:
			t.Errorf("unexpected agent %q", a.Label)
		}
	}
}

func TestAdoptRefusesShellsAPersonTypesIn(t *testing.T) {
	r := daemontest.Start(t, govCfg(), nil)
	typed := map[uint32][2]string{
		600: {"cmd.exe", `"C:\Windows\system32\cmd.exe" `},
		610: {"powershell.exe", `powershell.exe -NoExit -Command "Set-Location C:\code"`},
		620: {"bash", "bash --login -i"},
		630: {"pwsh.exe", "pwsh.exe -NoLogo"},
		640: {"zsh", "-zsh"},
		650: {"cmd.exe", `cmd.exe /k "C:\tools\vcvars64.bat"`},
		660: {"bash", ""}, // its command line could not be read
	}
	for pid, c := range typed {
		r.Table.Add(pid, 1, c[0], c[1], 6)
	}
	r.Table.Add(700, 1, "bash", "bash /home/u/agent-loop.sh", 6)
	time.Sleep(300 * time.Millisecond)
	for pid, c := range typed {
		resp := adopt(t, r, ipc.AdoptReq{PID: pid})
		if len(resp.Agents) != 0 || len(resp.Refused) != 1 || !strings.Contains(resp.Refused[0], "terminal") {
			t.Errorf("pid %d (%s): %+v, want a refusal: a person types into it", pid, c[1], resp)
		}
	}
	// By name a shell is never adopted, even though one of them runs a
	// script: "bash" names too many things at once.
	resp := adopt(t, r, ipc.AdoptReq{Exe: "bash"})
	if len(resp.Agents) != 0 || len(resp.Refused) != 1 || !strings.Contains(resp.Refused[0], "pid") {
		t.Errorf("adopt by the name of a shell: %+v, want a refusal that asks for the pid", resp)
	}
	if s := r.State(); len(s.Agents) != 0 {
		t.Errorf("refusals made %d agents", len(s.Agents))
	}
}
