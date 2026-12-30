//go:build l3 && real

package l3

// Real smoke (spec 8.4, L6): a real Claude Code session in a throwaway folder,
// wired by this program's own `setup --project`, against a governor that only
// looks at this test's own processes. Each test here is ONE real `claude -p`
// run with a tiny prompt and a spending limit.
//
// They are never part of the normal suite. They need the build tag `real` and
// the path of the Claude Code program in <NAME>_REAL_CLAUDE, and the owner
// allowed six such runs in total: count before starting one.
//
// How to run one (PowerShell, from the repo root, with room for a light
// session or a small cage; nothing else of ours running):
//
//	go test -tags "l3,real" -c -o .tmp\l3bin\real.test.exe ./test/l3
//	$env:SWARMTAMER_REAL_CLAUDE = "<path of claude.exe>"
//	Set-Location test\l3
//	& ..\..\.tmp\l3bin\real.test.exe "-test.run" '^TestRealSubagentsAreShownWithTheirCommands$' "-test.v" "-test.count=1" "-test.timeout=5m"
//
// The session's raw output is kept under .tmp/real/.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// realConfig is the governor's settings for a real run: the level stays GREEN
// (these tests are about seeing and queueing, not about pressure), and one
// harmless command is made heavy so that a real session can be asked to run
// something that is queued without building anything.
func realConfig(top string, buildMB int) string {
	return top + "\nadmission_floor_mb = 1\n" +
		fmt.Sprintf("[[classes]]\nname = \"build\"\nestimate_mb = %d\n", buildMB) +
		"[[classes]]\nname = \"smoke\"\nmatch = [\"^echo swarm-heavy\"]\nestimate_mb = 20\n" +
		"[thresholds]\nyellow_free_mb = 3\norange_free_mb = 2\nred_free_mb = 1\n"
}

// realSetup makes the throwaway project, writes the governor's settings and
// wires the project with this program's own `setup --project`. Every
// user-level folder is pointed at an empty one for that call, so nothing
// outside the run's own folder can be written. It returns the project folder
// and the environment for a governor that looks only at this test's processes.
func realSetup(t *testing.T, s *rig.Session, config string) (dir string, env []string) {
	t.Helper()
	if os.Getenv(brand.Env("REAL_CLAUDE")) == "" {
		t.Fatalf("%s is not set: it must hold the path of the Claude Code program. A real run costs money and counts against the six the owner allowed.", brand.Env("REAL_CLAUDE"))
	}
	dir = filepath.Join(s.Dir, "project")
	nohome := filepath.Join(s.Dir, "nohome")
	for _, d := range []string{dir, nohome} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("A throwaway folder for an automated tool test.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	env = outsideEnv(s)
	sandbox := append(append([]string{}, env...), "HOME="+nohome, "USERPROFILE="+nohome, "APPDATA="+nohome,
		"LOCALAPPDATA="+nohome, "CLAUDE_CONFIG_DIR="+filepath.Join(nohome, ".claude"))
	r := runGov(t, sandbox, s.GovExe, "", "setup", "--project", dir, "--yes", "--exe", s.GovExe)
	settings := filepath.Join(dir, ".claude", "settings.local.json")
	b, err := os.ReadFile(settings)
	if r.code != 0 || err != nil || !strings.Contains(string(b), `"pre-tool-use"`) {
		t.Fatalf("setup --project: exit %d, settings file error %v\n%s%s", r.code, err, r.stdout, r.stderr)
	}
	if entries, _ := os.ReadDir(nohome); len(entries) != 0 {
		t.Errorf("setup --project wrote into the user's own folders: %d entries in the stand-in home", len(entries))
	}
	return dir, env
}

// realRun is one real Claude Code session.
type realRun struct {
	cmd  *exec.Cmd
	out  bytes.Buffer // its stream of JSON lines; read only after done
	done chan struct{}
	err  error
	t0   time.Time
}

func (r *realRun) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// startClaude starts a real session in dir with the prompt. Only the listed
// tools are allowed, user-level settings and MCP servers are left out, nothing
// is saved, and spending is limited. The session inherits the run's
// environment, so the hooks it starts talk to the governor under test; it does
// not inherit the variables of the session this test itself may run inside.
func startClaude(t *testing.T, s *rig.Session, dir, prompt string, allowed ...string) *realRun {
	t.Helper()
	args := []string{"-p", prompt, "--model", "sonnet", "--output-format", "stream-json", "--verbose", "--include-hook-events",
		"--setting-sources", "project,local", "--strict-mcp-config", "--no-session-persistence", "--max-budget-usd", "0.60",
		"--allowedTools"}
	args = append(args, allowed...)
	c := exec.Command(os.Getenv(brand.Env("REAL_CLAUDE")), args...)
	c.Dir = dir
	for _, kv := range s.Env() {
		name, _, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		if strings.HasPrefix(up, "CLAUDE") || strings.HasPrefix(up, "ANTHROPIC") || strings.HasPrefix(up, "MCP_") {
			continue
		}
		c.Env = append(c.Env, kv)
	}
	c.Stdin = strings.NewReader("")
	r := &realRun{cmd: c, done: make(chan struct{}), t0: time.Now()}
	c.Stdout, c.Stderr = &r.out, &r.out
	if err := c.Start(); err != nil {
		t.Fatalf("the real session did not start: %v", err)
	}
	go func() {
		r.err = c.Wait()
		close(r.done)
	}()
	t.Cleanup(func() {
		if r.finished() {
			return
		}
		// Still there at the end of the test: end it and what it started.
		if runtime.GOOS == "windows" {
			exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
		} else {
			c.Process.Kill()
		}
		<-r.done
		t.Errorf("the real session was still running at the end of the test and was ended")
	})
	return r
}

// keep saves the session's output next to the other real-run records, for the
// report. The folder is not in git.
func (r *realRun) keep(t *testing.T, s *rig.Session, name string) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(filepath.Dir(s.GovExe)), ".tmp", "real")
	if err := os.MkdirAll(dir, 0o755); err == nil {
		os.WriteFile(filepath.Join(dir, name), r.out.Bytes(), 0o644)
	}
}

// claudeAgent is the real session in a snapshot, or nil.
func claudeAgent(snap *state.Snapshot) *state.Agent {
	var best *state.Agent
	for i := range snap.Agents {
		a := &snap.Agents[i]
		if a.Name == "claude-code" && (best == nil || a.Mem > best.Mem) {
			best = a
		}
	}
	return best
}

// T-REAL-01 and T-REAL-02: a real session is detected and shown with a
// plausible footprint; the hook fires on its shell call, and a command
// classified heavy waits behind a simulated job and then runs.
func TestRealSessionIsSeenAndItsHeavyCommandWaits(t *testing.T) {
	s := start(t, "real1", 420)
	job := s.MB(40)
	dir, env := realSetup(t, s, realConfig("slots = 1", job))
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	t.Cleanup(func() { stopGovernor(t, s, env) })

	// A simulated agent's job takes the only slot and keeps it for a while.
	err := s.StartCage(32, s.SimExe, "swarm", "--n", "1", "--idle-mb", itoa(s.MB(10)), "--jobs", "1",
		"--job-mb", itoa(job), "--job-work", "50s", "--job-cpu", "0", "--think-min", "200ms", "--think-max", "200ms",
		"--gate", "hook", "--class", "build", "--run", s.Run, "--heartbeat", s.Heartbeat, "--governor", s.GovExe)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, 30*time.Second, "the simulated job to hold the only slot", func() bool {
		snap := trySnapshot(s)
		return snap != nil && snap.Running == 1 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "running"
	})

	prompt := "This is an automated tool test in a throwaway folder. Do exactly these steps and nothing else.\n" +
		"Step 1: Use the Bash tool once to run exactly this command: echo swarm-heavy-job && sleep 3\n" +
		"Step 2: Reply with the single word done."
	run := startClaude(t, s, dir, prompt, "Bash(echo:*)", "Bash(echo *)", "Bash(sleep:*)", "Bash(sleep *)")

	var seen state.Agent     // the session at its largest
	var waited *state.Ticket // its command in the queue
	var ran *state.Job       // its command holding the slot
	behindSim := false       // its command was queued while the simulated job ran
	deadline := time.Now().Add(170 * time.Second)
	for !run.finished() && time.Now().Before(deadline) {
		if snap := trySnapshot(s); snap != nil {
			if a := claudeAgent(snap); a != nil && a.Mem > seen.Mem {
				seen = *a
			}
			for i := range snap.Queue {
				if strings.Contains(snap.Queue[i].Cmd, "swarm-heavy") {
					tk := snap.Queue[i]
					waited = &tk
					for _, j := range snap.Jobs {
						if j.Class == "build" && j.State == "running" {
							behindSim = true
						}
					}
				}
			}
			for i := range snap.Jobs {
				if strings.Contains(snap.Jobs[i].Cmd, "swarm-heavy") {
					j := snap.Jobs[i]
					ran = &j
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	took := time.Since(run.t0)
	if !run.finished() {
		t.Fatalf("the real session did not finish in %s", took.Round(time.Second))
	}
	run.keep(t, s, "smoke-queue.jsonl")
	out := run.out.String()
	t.Logf("real session: exit error %v, %s, %d bytes of output", run.err, took.Round(100*time.Millisecond), len(out))

	// T-REAL-01: detected, with a plausible footprint.
	if seen.Name == "" {
		t.Fatalf("T-REAL-01: the real session was never shown as an agent")
	}
	t.Logf("T-REAL-01: shown as %s (%s) #%d in %s: %d processes, %d MB, session %q", seen.Name, seen.Kind, seen.N, seen.Where, seen.Procs, seen.Mem>>20, seen.Session)
	if mb := seen.Mem >> 20; mb < 30 || mb > 4096 || seen.Procs < 1 {
		t.Errorf("T-REAL-01: footprint not plausible: %d MB in %d processes", mb, seen.Procs)
	}
	if !strings.Contains(strings.ToLower(filepath.ToSlash(seen.Where)), "project") {
		t.Errorf("T-REAL-01: the session's folder is shown as %q, want the throwaway project", seen.Where)
	}

	// T-REAL-02: the hook fired, the command waited behind the simulated job,
	// then ran.
	if run.err != nil {
		t.Errorf("T-REAL-02: the real session ended with %v", run.err)
	}
	if waited == nil {
		t.Errorf("T-REAL-02: the session's command was never seen in the queue")
	} else {
		t.Logf("T-REAL-02: queued as ticket %d (%s, %q) for agent #%d, session %q, reason %q", waited.ID, waited.Class, waited.Cmd, waited.Agent, waited.Session, waited.Reason)
		if !behindSim {
			t.Errorf("T-REAL-02: the command was queued, but not while the simulated job held the slot")
		}
		if waited.Class != "smoke" || waited.Session == "" {
			t.Errorf("T-REAL-02: ticket class %q, session %q; want class smoke and the session's id", waited.Class, waited.Session)
		}
		if waited.Agent != seen.N {
			t.Errorf("T-REAL-02: the ticket belongs to agent #%d, the session is agent #%d", waited.Agent, seen.N)
		}
	}
	if ran != nil {
		t.Logf("T-REAL-02: then ran as job %d (%s), %d processes", ran.ID, ran.State, ran.Procs)
	}
	var queuedAt, admittedAt time.Time
	waitMs := int64(-1)
	for _, e := range events(t, s) {
		if !strings.Contains(e.Cmd, "swarm-heavy") {
			continue
		}
		switch e.Kind {
		case "queue":
			queuedAt = e.T
		case "admit":
			admittedAt, waitMs = e.T, e.WaitMs
		}
	}
	if queuedAt.IsZero() || admittedAt.IsZero() {
		t.Errorf("T-REAL-02: the log does not show the command queued and then admitted (queued %v, admitted %v)", !queuedAt.IsZero(), !admittedAt.IsZero())
	} else {
		t.Logf("T-REAL-02: the log shows it queued, then admitted after %d ms", waitMs)
		if waitMs < 1000 {
			t.Errorf("T-REAL-02: the command waited only %d ms; it should have waited for the simulated job", waitMs)
		}
	}
	if !strings.Contains(out, "swarm-heavy-job") {
		t.Errorf("T-REAL-02: the session's output does not show the command's own output")
	}
	if code, err := s.WaitCage(90 * time.Second); err != nil || code != 0 {
		t.Errorf("the simulated agent: exit %d, %v", code, err)
	}
}

// T-REAL-03: a real session that starts two subagents shows them in the tree
// view, each with the command it runs.
func TestRealSubagentsAreShownWithTheirCommands(t *testing.T) {
	s := startLight(t, "real2")
	dir, env := realSetup(t, s, realConfig("slots = 2", 40))
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	t.Cleanup(func() { stopGovernor(t, s, env) })

	prompt := "This is an automated tool test in a throwaway folder. Do exactly these steps and nothing else.\n" +
		"Step 1: In ONE single message, start two subagents at the same time with the Agent tool (two Agent tool calls in the same message).\n" +
		"The whole task of the first subagent is: Use the Bash tool once to run exactly this command: echo swarm-heavy-A && sleep 14  Then reply with the single word ok.\n" +
		"The whole task of the second subagent is: Use the Bash tool once to run exactly this command: echo swarm-heavy-B && sleep 14  Then reply with the single word ok.\n" +
		"Step 2: After both subagents have returned, reply with the single word done."
	run := startClaude(t, s, dir, prompt, "Bash(echo:*)", "Bash(echo *)", "Bash(sleep:*)", "Bash(sleep *)", "Agent", "Task")

	subs := map[string]string{}  // subagent id -> type, every one ever listed under the session
	owner := map[string]string{} // "A"/"B" -> the subagent its command was attributed to
	mostAtOnce, tree := 0, ""
	var seen state.Agent
	deadline := time.Now().Add(170 * time.Second)
	for !run.finished() && time.Now().Before(deadline) {
		if snap := trySnapshot(s); snap != nil {
			if a := claudeAgent(snap); a != nil {
				if a.Mem > seen.Mem {
					seen = *a
				}
				for _, sa := range a.Subagents {
					subs[sa.ID] = sa.Type
				}
				mostAtOnce = max(mostAtOnce, len(a.Subagents))
			}
			note := func(cmd, sub string) {
				for _, k := range []string{"A", "B"} {
					if strings.Contains(cmd, "swarm-heavy-"+k) && sub != "" {
						owner[k] = sub
					}
				}
			}
			both := 0
			for _, j := range snap.Jobs {
				note(j.Cmd, j.Subagent)
				if strings.Contains(j.Cmd, "swarm-heavy") {
					both++
				}
			}
			for _, tk := range snap.Queue {
				note(tk.Cmd, tk.Subagent)
			}
			if both == 2 && tree == "" {
				tree, _, _ = gov(t, s, "top", "--once", "--tree")
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	took := time.Since(run.t0)
	if !run.finished() {
		t.Fatalf("the real session did not finish in %s", took.Round(time.Second))
	}
	run.keep(t, s, "smoke-subagents.jsonl")
	t.Logf("real session: exit error %v, %s, %d bytes of output", run.err, took.Round(100*time.Millisecond), run.out.Len())
	if run.err != nil {
		t.Errorf("the real session ended with %v", run.err)
	}
	if seen.Name == "" {
		t.Fatalf("the real session was never shown as an agent")
	}
	t.Logf("T-REAL-03: session #%d, %d MB; subagents listed under it: %v (most at once %d); commands attributed: %v", seen.N, seen.Mem>>20, subs, mostAtOnce, owner)
	if len(subs) < 2 || mostAtOnce < 2 {
		t.Errorf("T-REAL-03: %d subagents were listed under the session, at most %d at once; want 2", len(subs), mostAtOnce)
	}
	if owner["A"] == "" || owner["B"] == "" || owner["A"] == owner["B"] {
		t.Errorf("T-REAL-03: the two commands were not attributed to two different subagents: %v", owner)
	}
	for k, id := range owner {
		if _, ok := subs[id]; !ok {
			t.Errorf("T-REAL-03: command %s is attributed to %q, which was never listed as a subagent of the session", k, id)
		}
	}
	if tree == "" {
		t.Errorf("T-REAL-03: the two commands were never seen running at the same time, so no tree view was taken")
	} else {
		t.Logf("tree view while both subagents worked:\n%s", tree)
		if !strings.Contains(tree, "swarm-heavy-A") || !strings.Contains(tree, "swarm-heavy-B") {
			t.Errorf("T-REAL-03: the tree view does not show both commands")
		}
		for _, l := range strings.Split(tree, "\n") {
			if strings.Contains(l, "swarm-heavy-") && !strings.Contains(l, "subagent") {
				t.Errorf("T-REAL-03: a command is in the tree view but not on its subagent's row: %q", l)
			}
		}
	}
}
