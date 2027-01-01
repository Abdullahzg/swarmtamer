package hook_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/hook"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// fixture loads a recorded hook input from test/fixtures/hooks.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "hooks", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// with replaces fields of a fixture.
func with(t *testing.T, raw []byte, set map[string]any) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for k, v := range set {
		if k == "command" {
			m["tool_input"].(map[string]any)["command"] = v
			continue
		}
		m[k] = v
	}
	out, _ := json.Marshal(m)
	return out
}

type result struct {
	code   int
	stdout string
	stderr string
	took   time.Duration
}

// run executes one hook event in-process the way the command does.
func run(t *testing.T, paths config.Paths, event string, stdin io.Reader) result {
	t.Helper()
	var outb, errb bytes.Buffer
	t0 := time.Now()
	code := hook.Main(event, hook.Env{Stdin: stdin, Stdout: &outb, Stderr: &errb, Paths: paths,
		Exit: func(int) { t.Error("the hook hit its hard deadline") }})
	return result{code, outb.String(), errb.String(), time.Since(t0)}
}

// noDaemon points the hook at an empty state directory and makes sure it
// cannot start anything.
func noDaemon(t *testing.T) config.Paths {
	t.Helper()
	t.Setenv(brand.Env("HOME"), t.TempDir())
	t.Setenv(brand.Env("DISABLE"), "")
	old := ipc.Spawn
	ipc.Spawn = func(config.Paths, []string) error { return os.ErrNotExist }
	t.Cleanup(func() { ipc.Spawn = old })
	return config.Locate()
}

// T-HOOK-01: whatever is wrong, the hook says "go ahead" inside 2 seconds and
// writes nothing to stdout.
func TestFailOpen(t *testing.T) {
	heavy := fixture(t, "pre-bash-heavy.json")
	cases := []struct {
		name  string
		event string
		stdin io.Reader
		setup func(t *testing.T, p config.Paths)
	}{
		{name: "empty stdin", event: "pre-tool-use", stdin: strings.NewReader("")},
		{name: "no stdin at all", event: "pre-tool-use", stdin: nil},
		{name: "invalid JSON", event: "pre-tool-use", stdin: strings.NewReader(`{"tool_name": "Bash", "tool_input": {`)},
		{name: "JSON of the wrong shape", event: "pre-tool-use", stdin: strings.NewReader(`[1, 2, {"tool_name": 7}]`)},
		{name: "wrong field types", event: "pre-tool-use", stdin: strings.NewReader(`{"tool_name": 7, "tool_input": "npm test"}`)},
		{name: "binary rubbish", event: "pre-tool-use", stdin: bytes.NewReader([]byte{0, 1, 2, 0xff, 0xfe, '{'})},
		{name: "unknown event", event: "something-new", stdin: bytes.NewReader(heavy)},
		{name: "empty event", event: "", stdin: bytes.NewReader(heavy)},
		{name: "unknown tool", event: "pre-tool-use", stdin: strings.NewReader(`{"tool_name":"Teleport","tool_input":{"command":"npm test"}}`)},
		{name: "no command", event: "pre-tool-use", stdin: strings.NewReader(`{"tool_name":"Bash","tool_input":{}}`)},
		{name: "huge command", event: "pre-tool-use", stdin: strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"npm test ` + strings.Repeat("x", 200000) + `"}}`)},
		{name: "daemon absent and cannot start", event: "pre-tool-use", stdin: bytes.NewReader(heavy)},
		{name: "daemon absent, post event", event: "post-tool-use", stdin: bytes.NewReader(heavy)},
		{name: "daemon absent, session start", event: "session-start", stdin: strings.NewReader(`{"session_id":"s","source":"startup"}`)},
		{name: "daemon absent, subagent", event: "pre-tool-use", stdin: strings.NewReader(`{"tool_name":"Agent","tool_input":{"subagent_type":"general-purpose"}}`)},
		{name: "daemon hung", event: "pre-tool-use", stdin: bytes.NewReader(heavy), setup: func(t *testing.T, p config.Paths) {
			// Something accepts connections and never says a word.
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { l.Close() })
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					t.Cleanup(func() { c.Close() })
				}
			}()
			p.EnsureState()
			ipc.WriteEndpoint(p, ipc.Endpoint{Network: "tcp", Addr: l.Addr().String(), Token: "x", PID: os.Getpid(), Version: brand.Version})
		}},
		{name: "socket cannot be opened", event: "pre-tool-use", stdin: bytes.NewReader(heavy), setup: func(t *testing.T, p config.Paths) {
			// The endpoint names a socket this user cannot connect to.
			p.EnsureState()
			blocked := p.File("daemon.sock")
			os.WriteFile(blocked, []byte("not a socket"), 0o000)
			ipc.WriteEndpoint(p, ipc.Endpoint{Network: "unix", Addr: blocked, PID: 1, Version: brand.Version})
		}},
		{name: "endpoint file is rubbish", event: "pre-tool-use", stdin: bytes.NewReader(heavy), setup: func(t *testing.T, p config.Paths) {
			p.EnsureState()
			os.WriteFile(p.File(ipc.EndpointFile), []byte("{{{{"), 0o600)
		}},
		{name: "config file is rubbish", event: "pre-tool-use", stdin: bytes.NewReader(heavy), setup: func(t *testing.T, p config.Paths) {
			p.EnsureState()
			os.WriteFile(p.Config, []byte("mode = [[[ nonsense"), 0o600)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := noDaemon(t)
			if c.setup != nil {
				c.setup(t, p)
			}
			r := run(t, p, c.event, c.stdin)
			if r.code != hook.Allow {
				t.Errorf("exit code %d, want 0", r.code)
			}
			if r.took > 2*time.Second {
				t.Errorf("took %s, want under 2 s", r.took)
			}
			if r.stdout != "" {
				t.Errorf("wrote to stdout: %q", r.stdout)
			}
		})
	}
}

// A stdin that never ends must not hold the agent up.
func TestStdinThatNeverCloses(t *testing.T) {
	p := noDaemon(t)
	pr, pw := io.Pipe()
	defer pw.Close()
	r := run(t, p, "pre-tool-use", pr)
	if r.code != hook.Allow || r.took > 3*time.Second {
		t.Errorf("exit %d after %s, want 0 inside 3 s", r.code, r.took)
	}
}

// T-HOOK-02 for the hook entry point: the kill switch makes it a no-op that
// does not even look for a daemon.
func TestKillSwitch(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	t.Setenv(brand.Env("DISABLE"), "1")
	for i := 0; i < 3; i++ {
		res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(fixture(t, "pre-bash-heavy.json")))
		if res.code != hook.Allow || res.took > 200*time.Millisecond {
			t.Fatalf("with the kill switch: exit %d after %s", res.code, res.took)
		}
	}
	t.Setenv(brand.Env("DISABLE"), "")
	if s := r.State(); s.Running != 0 || s.Queued != 0 || len(s.Jobs) != 0 {
		t.Errorf("the kill switch must not reach the daemon: %d running, %d queued", s.Running, s.Queued)
	}
}

func slots(n int) config.Config {
	c := config.Default()
	c.Slots = int64(n)
	return c
}

// The fast path: a command that is not heavy never touches the daemon.
func TestLightCommandsSkipTheDaemon(t *testing.T) {
	p := noDaemon(t)
	spawned := 0
	ipc.Spawn = func(config.Paths, []string) error { spawned++; return os.ErrNotExist }
	raw := fixture(t, "pre-bash-heavy.json")
	for _, cmd := range []string{"git status", "ls -la", "npm --version", `echo "npm test"`, "cargo --help", "cat package.json | grep test"} {
		r := run(t, p, "pre-tool-use", bytes.NewReader(with(t, raw, map[string]any{"command": cmd})))
		if r.code != hook.Allow || r.took > 100*time.Millisecond {
			t.Errorf("%q: exit %d after %s", cmd, r.code, r.took)
		}
	}
	if spawned != 0 {
		t.Errorf("light commands tried to start the daemon %d times", spawned)
	}
}

// The whole life of a gated tool call, driven by recorded hook inputs.
func TestHeavyCommandIsQueuedAndReleased(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	pre := fixture(t, "pre-bash-heavy.json")
	post := fixture(t, "post-bash-heavy.json")

	if res := run(t, r.Paths, "session-start", bytes.NewReader(fixture(t, "session-start.json"))); res.code != hook.Allow {
		t.Fatalf("session-start: %d", res.code)
	}
	// First call: nothing is running, so it goes straight through.
	res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(pre))
	if res.code != hook.Allow || res.took > time.Second {
		t.Fatalf("first heavy call: exit %d after %s", res.code, res.took)
	}
	s := r.State()
	if s.Running != 1 || len(s.Jobs) != 1 || s.Jobs[0].Class != "test" || s.Jobs[0].Cmd != "npm test" {
		t.Fatalf("after the first call: running %d, jobs %+v", s.Running, s.Jobs)
	}
	// Second call (another session) has to wait for the first to finish.
	second := with(t, pre, map[string]any{"session_id": "other-session", "tool_use_id": "toolu_second"})
	done := make(chan result, 1)
	go func() { done <- run(t, r.Paths, "pre-tool-use", bytes.NewReader(second)) }()
	r.Eventually(3*time.Second, "the second call to queue", func(s *state.Snapshot) bool { return s.Queued == 1 })
	select {
	case res := <-done:
		t.Fatalf("the second call returned (exit %d) while the slot was taken", res.code)
	case <-time.After(300 * time.Millisecond):
	}
	// The first tool call ends.
	if res := run(t, r.Paths, "post-tool-use", bytes.NewReader(post)); res.code != hook.Allow {
		t.Fatalf("post-tool-use: %d", res.code)
	}
	select {
	case res := <-done:
		if res.code != hook.Allow {
			t.Fatalf("second call: exit %d", res.code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the second call was not let through after the first ended")
	}
	if s := r.State(); s.Running != 1 || s.Queued != 0 || s.Jobs[0].Session != "other-session" {
		t.Errorf("after hand-over: running %d queued %d jobs %+v", s.Running, s.Queued, s.Jobs)
	}
	// A failed tool call releases too.
	fail := with(t, fixture(t, "post-bash-failure.json"), map[string]any{"session_id": "other-session", "tool_use_id": "toolu_second"})
	run(t, r.Paths, "post-tool-use-failure", bytes.NewReader(fail))
	if s := r.State(); s.Running != 0 || len(s.Jobs) != 0 {
		t.Errorf("after the failure report: running %d jobs %+v", s.Running, s.Jobs)
	}
	run(t, r.Paths, "session-end", bytes.NewReader(fixture(t, "session-end.json")))
}

// A heavy job is named by the command that makes it heavy, not by whatever
// stands first in the agent's command line, and never by a line of a file
// the same command writes. These are commands real Claude Code sessions ran
// (shortened).
func TestAHeavyJobIsNamedByTheCommandThatMakesItHeavy(t *testing.T) {
	r := daemontest.Start(t, slots(8), nil)
	pre := fixture(t, "pre-bash-heavy.json")
	cases := []struct{ cmd, name string }{
		{"cat TASK.md; git ls-files . ; go test ./...", "go test"},
		{"cat > store/store.go <<'EOF'\n// Package store is a todo store.\npackage store\n\nimport (\n\t\"errors\"\n)\nEOF\ngo test ./store/", "go test"},
		{"cat > report/report.go.new <<'EOF'\nEOF\nrm report/report.go.new\npython - <<'EOF'\nimport io\np='report/report.go'\nEOF\ngofmt -l report; go test ./...", "go test"},
		{"cd /c/code/todo-api && cat > new.py <<'EOF'\nimport io\nEOF\npython -I new.py; rm new.py; go test ./api/; gofmt -l api", "go test"},
	}
	for i, c := range cases {
		in := with(t, pre, map[string]any{"command": c.cmd, "session_id": "s" + string(rune('a'+i)), "tool_use_id": "toolu_" + string(rune('a'+i))})
		if res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(in)); res.code != hook.Allow {
			t.Fatalf("%q: exit %d", c.cmd, res.code)
		}
		s := r.State()
		if len(s.Jobs) != i+1 {
			t.Fatalf("%q: %d jobs, want %d: %+v", c.cmd, len(s.Jobs), i+1, s.Jobs)
		}
		found := false
		for _, j := range s.Jobs {
			if j.Session == "s"+string(rune('a'+i)) {
				found = true
				if j.Cmd != c.name || j.Class != "test" {
					t.Errorf("%q is shown as %q (class %s), want %q", c.cmd, j.Cmd, j.Class, c.name)
				}
			}
		}
		if !found {
			t.Errorf("%q: no job for its session: %+v", c.cmd, s.Jobs)
		}
	}
	// A file of prose that talks about a heavy command does not run one.
	prose := with(t, pre, map[string]any{"command": "cat > README.md <<'EOF'\nRun the tests with:\n\n    go test ./...\nEOF", "session_id": "prose", "tool_use_id": "toolu_prose"})
	if res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(prose)); res.code != hook.Allow {
		t.Fatalf("writing a README: exit %d", res.code)
	}
	if s := r.State(); len(s.Jobs) != len(cases) {
		t.Errorf("writing a README that mentions a test command took a slot: %+v", s.Jobs)
	}
}

// The PowerShell tool is gated the same way as Bash.
func TestPowerShellToolIsGated(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(fixture(t, "pre-powershell-heavy.json")))
	if res.code != hook.Allow {
		t.Fatalf("exit %d", res.code)
	}
	if s := r.State(); len(s.Jobs) != 1 || s.Jobs[0].Class != "build" {
		t.Errorf("jobs %+v, want one build job", s.Jobs)
	}
}

// The one deliberate "no": a new subagent while memory is critically low.
func TestSubagentSpawnIsBlockedAtRed(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	spawn := fixture(t, "pre-agent.json")
	if res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(spawn)); res.code != hook.Allow || res.took > time.Second {
		t.Fatalf("GREEN: exit %d after %s", res.code, res.took)
	}
	r.Table.SetAvail(500)
	r.D.Tick()
	res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(spawn))
	if res.code != hook.Block {
		t.Fatalf("RED: exit %d, want 2", res.code)
	}
	if !strings.Contains(res.stderr, "critically low") || !strings.Contains(res.stderr, "block_spawn_at_red") {
		t.Errorf("the reason should say what happened and how to turn it off: %q", res.stderr)
	}
	// The older tool name is gated too.
	if res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(with(t, spawn, map[string]any{"tool_name": "Task"}))); res.code != hook.Block {
		t.Errorf("Task tool at RED: exit %d, want 2", res.code)
	}
}

func TestSubagentSpawnWaitsAtOrange(t *testing.T) {
	c := slots(1)
	c.SpawnWaitSecs = 30
	r := daemontest.Start(t, c, nil)
	os.MkdirAll(filepath.Dir(r.Paths.Config), 0o700)
	os.WriteFile(r.Paths.Config, []byte("spawn_wait_secs = 30\n"), 0o600)
	r.Table.SetAvail(1200)
	r.D.Tick()
	done := make(chan result, 1)
	go func() { done <- run(t, r.Paths, "pre-tool-use", bytes.NewReader(fixture(t, "pre-agent.json"))) }()
	select {
	case res := <-done:
		t.Fatalf("at ORANGE the spawn should be held, but the hook returned %d", res.code)
	case <-time.After(700 * time.Millisecond):
	}
	// Pressure eases: the level steps down after the calm period and the
	// subagent is let through.
	r.Table.SetAvail(8000)
	deadline := time.After(15 * time.Second)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case res := <-done:
			if res.code != hook.Allow {
				t.Fatalf("after pressure eased: exit %d", res.code)
			}
			return
		case <-tick.C:
			r.D.Tick()
		case <-deadline:
			t.Fatal("the held subagent was not released within 15 s of the pressure easing")
		}
	}
}

// Gate mode B: the hook gives up waiting quickly, says so, and the retry
// finds its place again.
func TestGateModeB(t *testing.T) {
	c := slots(1)
	c.GateMode = "B"
	r := daemontest.Start(t, c, nil)
	os.MkdirAll(filepath.Dir(r.Paths.Config), 0o700)
	os.WriteFile(r.Paths.Config, []byte("gate_mode = \"B\"\nslots = 1\n"), 0o600)
	old := hook.ModeBWait
	hook.ModeBWait = 600 * time.Millisecond
	defer func() { hook.ModeBWait = old }()

	pre := fixture(t, "pre-bash-heavy.json")
	if res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(pre)); res.code != hook.Allow {
		t.Fatalf("first call: %d", res.code)
	}
	second := with(t, pre, map[string]any{"session_id": "other-session", "tool_use_id": "toolu_b1"})
	res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(second))
	if res.code != hook.Block {
		t.Fatalf("busy in mode B: exit %d, want 2", res.code)
	}
	if !strings.Contains(res.stderr, brand.Name+" wait") || !strings.Contains(res.stderr, "same command again") {
		t.Errorf("the message must tell the agent what to do next: %q", res.stderr)
	}
	if s := r.State(); s.Queued != 1 {
		t.Fatalf("the ticket should keep its place: queued %d", s.Queued)
	}
	// The first job ends; the retry goes through on the kept ticket.
	run(t, r.Paths, "post-tool-use", bytes.NewReader(fixture(t, "post-bash-heavy.json")))
	retry := with(t, pre, map[string]any{"session_id": "other-session", "tool_use_id": "toolu_b2"})
	if res := run(t, r.Paths, "pre-tool-use", bytes.NewReader(retry)); res.code != hook.Allow || res.took > time.Second {
		t.Fatalf("retry: exit %d after %s", res.code, res.took)
	}
	if s := r.State(); s.Running != 1 || s.Queued != 0 {
		t.Errorf("after the retry: running %d queued %d", s.Running, s.Queued)
	}
}

// If the daemon dies while a hook waits, the command runs (T-CHA-02 logic).
func TestDaemonDyingReleasesWaiters(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	pre := fixture(t, "pre-bash-heavy.json")
	run(t, r.Paths, "pre-tool-use", bytes.NewReader(pre))
	done := make(chan result, 1)
	go func() {
		done <- run(t, r.Paths, "pre-tool-use", bytes.NewReader(with(t, pre, map[string]any{"session_id": "s2", "tool_use_id": "t2"})))
	}()
	r.Eventually(3*time.Second, "the second call to queue", func(s *state.Snapshot) bool { return s.Queued == 1 })
	t0 := time.Now()
	r.D.Stop("killed by the test")
	select {
	case res := <-done:
		if res.code != hook.Allow {
			t.Errorf("exit %d, want 0", res.code)
		}
		if d := time.Since(t0); d > 2*time.Second {
			t.Errorf("the waiter took %s to notice the daemon was gone, want under 2 s", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting hook did not return after the daemon stopped")
	}
}

func TestSubagentEventsAreRecorded(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	// Only the daemon can map a session to an agent; give it a caller it can find.
	var ok ipc.OK
	r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: "sess-1", PID: 100}, Event: "start"}, &ok, time.Second)
	r.Client.Post("/v1/subagent", ipc.SubagentReq{Caller: ipc.Caller{Session: "sess-1"}, Event: "start", ID: "agent-1", Type: "Explore"}, &ok, time.Second)
	s := r.State()
	if len(s.Agents[0].Subagents) != 1 || s.Agents[0].Subagents[0].Type != "Explore" {
		t.Fatalf("subagents %+v, want one Explore subagent", s.Agents[0].Subagents)
	}
	r.Client.Post("/v1/subagent", ipc.SubagentReq{Caller: ipc.Caller{Session: "sess-1"}, Event: "stop", ID: "agent-1"}, &ok, time.Second)
	if s := r.State(); len(s.Agents[0].Subagents) != 0 {
		t.Errorf("after stop: %+v", s.Agents[0].Subagents)
	}
}

// The same life again, driven by what a real Claude Code 2.1.358 session sent
// to its hooks (T-REAL-04, captured 2026-12-29, paths and ids redacted). This
// is the proof that the fields the hook reads are the fields the tool writes.
func TestRealHookInputs(t *testing.T) {
	const sess = "00000000-0000-4000-8000-000000000001"
	for name, want := range map[string]hook.Input{
		"real-session-start.json":  {SessionID: sess, Cwd: `C:\work\demo`, Event: "SessionStart", Source: "startup"},
		"real-pre-bash.json":       {SessionID: sess, Cwd: `C:\work\demo`, Event: "PreToolUse", ToolName: "Bash", ToolUseID: "toolu_01REDACTEDat7y"},
		"real-post-bash.json":      {SessionID: sess, Cwd: `C:\work\demo`, Event: "PostToolUse", ToolName: "Bash", ToolUseID: "toolu_01REDACTEDat7y"},
		"real-pre-agent.json":      {SessionID: sess, Cwd: `C:\work\demo`, Event: "PreToolUse", ToolName: "Agent", ToolUseID: "toolu_01REDACTEDCF5r"},
		"real-post-agent.json":     {SessionID: sess, Cwd: `C:\work\demo`, Event: "PostToolUse", ToolName: "Agent", ToolUseID: "toolu_01REDACTEDCF5r"},
		"real-subagent-start.json": {SessionID: sess, Cwd: `C:\work\demo`, Event: "SubagentStart", AgentID: "a000000000000001", AgentType: "general-purpose"},
		"real-subagent-stop.json":  {SessionID: sess, Cwd: `C:\work\demo`, Event: "SubagentStop", AgentID: "a000000000000001", AgentType: "general-purpose"},
		"real-session-end.json":    {SessionID: sess, Cwd: `C:\work\demo`, Event: "SessionEnd"},
	} {
		var got hook.Input
		if err := json.Unmarshal(fixture(t, name), &got); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.HasSuffix(name, "-bash.json") {
			if got.ToolInput.Command != "echo probe-A" {
				t.Errorf("%s: command %q", name, got.ToolInput.Command)
			}
			got.ToolInput.Command = ""
		}
		if got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}

	r := daemontest.Start(t, slots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	// In a real session the hook is a child of the agent. Here it runs inside
	// the test, so tell the daemon which agent the session belongs to.
	var ok ipc.OK
	r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: sess, PID: 100}, Event: "start"}, &ok, time.Second)

	step := func(event, name string, set map[string]any) {
		t.Helper()
		raw := fixture(t, name)
		if set != nil {
			raw = with(t, raw, set)
		}
		if res := run(t, r.Paths, event, bytes.NewReader(raw)); res.code != hook.Allow || res.took > time.Second {
			t.Fatalf("%s (%s): exit %d after %s: %s", event, name, res.code, res.took, res.stderr)
		}
	}
	step("session-start", "real-session-start.json", nil)
	// The command the real session ran is not heavy: nothing is queued.
	step("pre-tool-use", "real-pre-bash.json", nil)
	if s := r.State(); len(s.Jobs) != 0 {
		t.Fatalf("`echo` was treated as a heavy job: %+v", s.Jobs)
	}
	// The same input carrying a heavy command takes the slot...
	step("pre-tool-use", "real-pre-bash.json", map[string]any{"command": "npm test"})
	s := r.State()
	if s.Running != 1 || len(s.Jobs) != 1 || s.Jobs[0].Class != "test" || s.Jobs[0].Session != sess {
		t.Fatalf("after a real-shaped heavy call: running %d, jobs %+v", s.Running, s.Jobs)
	}
	// ...and the real PostToolUse shape gives it back.
	step("post-tool-use", "real-post-bash.json", map[string]any{"command": "npm test"})
	if s := r.State(); s.Running != 0 || len(s.Jobs) != 0 {
		t.Fatalf("after the real-shaped post call: running %d, jobs %+v", s.Running, s.Jobs)
	}
	// A subagent: let through, shown while it lives, gone when it stops.
	step("pre-tool-use", "real-pre-agent.json", nil)
	step("subagent-start", "real-subagent-start.json", nil)
	if s := r.State(); len(s.Agents[0].Subagents) != 1 || s.Agents[0].Subagents[0].Type != "general-purpose" {
		t.Fatalf("subagents after the real start event: %+v", s.Agents[0].Subagents)
	}
	step("subagent-stop", "real-subagent-stop.json", nil)
	if s := r.State(); len(s.Agents[0].Subagents) != 0 {
		t.Fatalf("subagents after the real stop event: %+v", s.Agents[0].Subagents)
	}
	step("post-tool-use", "real-post-agent.json", nil)
	step("session-end", "real-session-end.json", nil)
}

// The prompt and the end of the answer open and close a turn, so that an
// agent which waits for the model reads "working" and one which waits for its
// user reads "idle". The hook answers nothing (whatever a prompt hook prints
// is added to what the model reads), and nothing of what the user wrote or
// the agent answered is kept anywhere: only that it happened.
func TestTurnHooksOpenAndCloseATurn(t *testing.T) {
	r := daemontest.Start(t, slots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	// In a real session the hook is a child of the agent. Here it runs inside
	// the test, so tell the daemon which agent the session belongs to.
	var ok ipc.OK
	r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: "sess-0001", PID: 100}, Event: "start"}, &ok, time.Second)
	if a := r.State().Agents[0]; a.State != state.StateIdle {
		t.Fatalf("before any prompt the agent reads %q, want idle", a.State)
	}

	quiet := func(event, name string) {
		t.Helper()
		res := run(t, r.Paths, event, bytes.NewReader(fixture(t, name)))
		if res.code != hook.Allow || res.stdout != "" || res.stderr != "" || res.took > time.Second {
			t.Fatalf("%s: exit %d after %s, stdout %q, stderr %q; want a silent yes", event, res.code, res.took, res.stdout, res.stderr)
		}
	}
	quiet("user-prompt-submit", "user-prompt-submit.json")
	if a := r.State().Agents[0]; a.State != state.StateWorking || a.Now != state.NowThinking {
		t.Errorf("after the prompt: state %q, now %q; want %q, %q", a.State, a.Now, state.StateWorking, state.NowThinking)
	}
	quiet("stop", "stop.json")
	if a := r.State().Agents[0]; a.State != state.StateIdle || a.Now != "-" {
		t.Errorf("after the answer: state %q, now %q; want idle and -", a.State, a.Now)
	}

	// The words themselves went nowhere.
	r.Stop()
	home := os.Getenv(brand.Env("HOME"))
	files := 0
	filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		files++
		if bytes.Contains(b, []byte("MUST-NOT-LEAVE-THE-HOOK")) {
			t.Errorf("%s holds the text of the prompt or of the answer", path)
		}
		return nil
	})
	if files == 0 {
		t.Errorf("no file under %s was looked at: the check proves nothing", home)
	}
}

// A turn hook with no governor running starts none and holds nothing up.
func TestTurnHooksWithoutAGovernor(t *testing.T) {
	for event, name := range map[string]string{"user-prompt-submit": "user-prompt-submit.json", "stop": "stop.json"} {
		started := false
		p := noDaemon(t)
		old := ipc.Spawn
		ipc.Spawn = func(config.Paths, []string) error { started = true; return os.ErrNotExist }
		res := run(t, p, event, bytes.NewReader(fixture(t, name)))
		ipc.Spawn = old
		if res.code != hook.Allow || res.stdout != "" || res.took > time.Second {
			t.Errorf("%s: exit %d after %s, stdout %q", event, res.code, res.took, res.stdout)
		}
		if started {
			t.Errorf("%s tried to start a governor: a prompt is nothing to govern", event)
		}
	}
}

// The every-chat hook (setup --every-chat) is what tells a chat that this
// program is here: the agent tool adds what it prints to what the agent
// reads. It needs no governor and no input, and says nothing when the kill
// switch is on.
func TestEveryChatTellsTheChatAndNeedsNothing(t *testing.T) {
	paths := noDaemon(t)
	for name, stdin := range map[string]io.Reader{
		"what Claude Code sends": strings.NewReader(`{"session_id":"s","hook_event_name":"SessionStart","source":"startup"}`),
		"nothing at all":         nil,
		"rubbish":                strings.NewReader("{{{"),
	} {
		res := run(t, paths, "every-chat", stdin)
		if res.code != hook.Allow || res.stderr != "" {
			t.Errorf("%s: exit %d, stderr %q", name, res.code, res.stderr)
		}
		var doc struct {
			Out struct {
				Event   string `json:"hookEventName"`
				Context string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(res.stdout), &doc); err != nil {
			t.Fatalf("%s: what it printed is not JSON: %v\n%s", name, err, res.stdout)
		}
		if doc.Out.Event != "SessionStart" || doc.Out.Context != setup.EveryChat() {
			t.Errorf("%s: printed %+v", name, doc.Out)
		}
		if res.took > time.Second {
			t.Errorf("%s: took %s", name, res.took)
		}
	}
	for _, want := range []string{"Use " + brand.Name + " for this?", brand.Name + " capacity", brand.Name + " chat off", brand.Name + " chat on"} {
		if !strings.Contains(setup.EveryChat(), want) {
			t.Errorf("the note does not say %q:\n%s", want, setup.EveryChat())
		}
	}
	if _, err := os.Stat(paths.File(ipc.EndpointFile)); err == nil {
		t.Error("the note started a governor")
	}

	t.Setenv(brand.Env("DISABLE"), "1")
	if res := run(t, paths, "every-chat", strings.NewReader("{}")); res.code != hook.Allow || res.stdout != "" {
		t.Errorf("with the kill switch on: exit %d, printed %q", res.code, res.stdout)
	}
}
