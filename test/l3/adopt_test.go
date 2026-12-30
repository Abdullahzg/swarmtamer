//go:build l3

package l3

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// shim is what a tool installed by a package manager looks like: starting it
// starts a shell that runs one command, and that command is the tool. On
// Windows it is a .cmd file; elsewhere `sh -c`. It returns the command line
// that starts it.
func shim(t *testing.T, s *rig.Session, tool []string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		var line []string
		for _, a := range tool {
			if strings.ContainsAny(a, ` \&()^`) {
				a = `"` + a + `"`
			}
			line = append(line, a)
		}
		path := filepath.Join(s.Dir, "mytool.cmd")
		body := "@echo off\r\n" + strings.Join(line, " ") + "\r\nexit /b %ERRORLEVEL%\r\n"
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return []string{path}
	}
	var line []string
	for _, a := range tool {
		line = append(line, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
	}
	// Two commands, so the shell stays and does not turn into the tool.
	return []string{"sh", "-c", strings.Join(line, " ") + "; exit $?"}
}

// simProcs lists the sim processes of this run whose command line holds
// every one of the given words.
func simProcs(t *testing.T, s *rig.Session, words ...string) []sample.Proc {
	t.Helper()
	snap, err := sample.New().Sample()
	if err != nil {
		t.Fatalf("cannot read the process list: %v", err)
	}
	var out []sample.Proc
next:
	for _, p := range rig.Marked(snap, s.Run) {
		if !strings.HasPrefix(strings.ToLower(p.Name), brand.SimName) {
			continue
		}
		for _, w := range words {
			if !strings.Contains(p.Cmdline, w) {
				continue next
			}
		}
		out = append(out, p)
	}
	return out
}

func jsonOf(v any) string {
	b, _ := json.MarshalIndent(v, "", " ")
	return string(b)
}

// P1, `launch`, on real processes: a tool started through its shim is one
// agent under the given name. The shell in between is not the agent and not
// its work; the tool's own command is work.
func TestLaunchTracksAToolBehindItsShim(t *testing.T) {
	s := startAtLeast(t, "launch", 300, 180)
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(calmLines), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := []string{s.SimExe, "agent", "--name", "a1", "--idle-mb", itoa(s.MB(10)), "--jobs", "1", "--job-mb", itoa(s.MB(30)),
		"--job-work", "8s", "--job-cpu", "1", "--think-min", "1s", "--think-max", "1s", "--gate", "none",
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--linger", "2s", "--max-life", "2m"}
	argv := append([]string{s.GovExe, "launch", "--name", "frontend", "--"}, shim(t, s, tool)...)
	// The governor is started by `launch` inside the cage; the cage scopes it
	// to itself and gives it the cage as its memory budget.
	if err := s.StartCage(24, argv...); err != nil {
		t.Fatal(err)
	}

	var snap *state.Snapshot
	working := func() bool {
		snap = trySnapshot(s)
		if snap == nil || len(snap.Agents) != 1 {
			return false
		}
		a := snap.Agents[0]
		if a.Label != "frontend" {
			return false
		}
		for _, m := range a.Members {
			if m.Cat == "work" || m.Cat == "job" {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(25 * time.Second); !working(); time.Sleep(250 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no single agent named frontend with a command running within 25 s; the governor's view:\n%s", jsonOf(snap))
		}
	}
	a := snap.Agents[0]
	// The tool is one the governor knows, so it stays what it is and only
	// takes the name.
	if a.Kind != "sim" || a.Name != "sim-agent" {
		t.Errorf("agent: kind %q name %q, want the known tool (sim, sim-agent) under the label", a.Kind, a.Name)
	}
	agents := simProcs(t, s, " agent ", "--name a1")
	var tool1 *sample.Proc
	for i := range agents {
		if !strings.Contains(agents[i].Cmdline, " cage ") {
			tool1 = &agents[i]
		}
	}
	if tool1 == nil {
		t.Fatalf("the tool's own process was not found among %d marked processes", len(agents))
	}
	if a.RootPID != tool1.PID {
		t.Errorf("the agent's root is pid %d; the tool is pid %d (its parent, the shell, is pid %d)", a.RootPID, tool1.PID, tool1.PPID)
	}
	for _, m := range a.Members {
		if m.PID == tool1.PPID {
			t.Errorf("the shell between `launch` and the tool (pid %d) is shown as part of the agent: %+v", m.PID, m)
		}
		if m.PID == tool1.PID && m.Cat != "root" {
			t.Errorf("the tool is category %q, want root: it must never be paused", m.Cat)
		}
	}

	// `launch` passes the tool's exit code on, and the agent goes with it.
	code, err := s.WaitCage(60 * time.Second)
	if err != nil || code != 0 {
		t.Fatalf("launch: exit %d, %v", code, err)
	}
}

// P1, `adopt`, on real processes: a running program the governor has no
// signature for becomes an agent by its pid, and stops being one when it
// exits.
func TestAdoptARunningProgramByPid(t *testing.T) {
	s := startAtLeast(t, "adopt", 300, 150)
	mb := s.MB(40)
	err := s.StartCage(8, s.SimExe, "hog", "--mb", itoa(mb), "--work", "14s", "--tag", "render",
		"--run", s.Run, "--heartbeat", s.Heartbeat, "--max-life", "2m")
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.CageInfo()
	if err != nil {
		t.Fatal(err)
	}
	env := append(s.Env(), brand.Env("SCOPE_ROOT")+"="+itoa(int(info.PID)), brand.Env("BUDGET_MB")+"=2000")
	t.Cleanup(func() { stopGovernor(t, s, env) })
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(calmLines), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}

	var hog *sample.Proc
	eventually(t, 10*time.Second, "the program to be running", func() bool {
		for _, p := range simProcs(t, s, " hog ", "render") {
			if p.PPID == info.PID {
				hog = &p
				return true
			}
		}
		return false
	})
	// Nobody asked yet: a program without a signature is not an agent.
	time.Sleep(1500 * time.Millisecond)
	if snap := trySnapshot(s); snap == nil || len(snap.Agents) != 0 {
		t.Fatalf("before adopt the governor shows agents:\n%s", jsonOf(snap))
	}

	r := runGov(t, env, s.GovExe, "", "adopt", itoa(int(hog.PID)), "--name", "render", "--json")
	var resp ipc.AdoptResp
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &resp) != nil || len(resp.Agents) != 1 ||
		resp.Agents[0].PID != hog.PID || resp.Agents[0].Name != "render" || resp.Agents[0].Renamed {
		t.Fatalf("adopt %d --name render --json: exit %d\n%s%s", hog.PID, r.code, r.stdout, r.stderr)
	}
	var snap *state.Snapshot
	eventually(t, 5*time.Second, "the adopted program to be shown with its memory", func() bool {
		snap = trySnapshot(s)
		return snap != nil && len(snap.Agents) == 1 && snap.Agents[0].Mem >= uint64(mb)<<20*9/10
	})
	a := snap.Agents[0]
	if a.Kind != "adopted" || a.Label != "render" || a.RootPID != hog.PID || a.N != resp.Agents[0].N {
		t.Errorf("the agent: kind %q label %q root %d number %d, want adopted, render, %d, %d", a.Kind, a.Label, a.RootPID, a.N, hog.PID, resp.Agents[0].N)
	}

	// In words, a second time: it only confirms the name.
	again := runGov(t, env, s.GovExe, "", "adopt", itoa(int(hog.PID)), "--name", "render")
	if again.code != 0 || !strings.Contains(again.stdout, "is now shown as") {
		t.Errorf("second adopt: exit %d: %s%s", again.code, again.stdout, again.stderr)
	}
	// A pid nobody has: said plainly, exit 1, nothing tracked.
	none := runGov(t, env, s.GovExe, "", "adopt", "4999999")
	if none.code != 1 || !strings.Contains(none.stderr, "No running process has pid 4999999") {
		t.Errorf("adopt of a pid nobody has: exit %d: %s%s", none.code, none.stdout, none.stderr)
	}
	// Asking twice is still one adoption in the log.
	log := runGov(t, env, s.GovExe, "", "log", "--json")
	if n := strings.Count(strings.ReplaceAll(log.stdout, " ", ""), `"ev":"adopt"`); n != 1 {
		t.Errorf("%d adopt entries in the log, want 1:\n%s", n, log.stdout)
	}

	// When the program ends, the agent is gone and nothing is left over.
	if code, err := s.WaitCage(60 * time.Second); err != nil || code != 0 {
		t.Fatalf("the program: exit %d, %v", code, err)
	}
	eventually(t, 10*time.Second, "the agent to be gone", func() bool {
		snap = trySnapshot(s)
		return snap != nil && len(snap.Agents) == 0
	})
	if len(snap.Leftovers) != 0 {
		t.Errorf("leftovers after the adopted program ended: %+v", snap.Leftovers)
	}
}
