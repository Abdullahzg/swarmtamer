//go:build l3

package l3

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// outsideEnv is the environment for a governor that runs outside a cage in a
// test: it only looks at this test's own processes and works on a made-up
// memory budget, so nothing it does can touch the rest of the machine.
func outsideEnv(s *rig.Session) []string {
	return append(s.Env(), brand.Env("SCOPE_ROOT")+"="+itoa(os.Getpid()), brand.Env("BUDGET_MB")+"=2000")
}

type runResult struct {
	stdout, stderr string
	code           int
	took           time.Duration
}

func runGov(t *testing.T, env []string, exe, stdin string, args ...string) runResult {
	t.Helper()
	c := exec.Command(exe, args...)
	c.Env = env
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	t0 := time.Now()
	err := c.Run()
	r := runResult{out.String(), errb.String(), 0, time.Since(t0)}
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%v: %v", args, err)
		}
		r.code = ee.ExitCode()
	}
	return r
}

// stopGovernor ends the governor of this session and fails the test if it
// does not go.
func stopGovernor(t *testing.T, s *rig.Session, env []string) {
	t.Helper()
	r := runGov(t, env, s.GovExe, "", "down")
	if r.code != 0 {
		t.Errorf("down: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(s.Home, ipc.EndpointFile)); !os.IsNotExist(err) {
		t.Errorf("endpoint.json is still there after down (%v); down said: %s%s", err, r.stdout, r.stderr)
		if b, err := os.ReadFile(filepath.Join(s.Home, "daemon.log")); err == nil {
			if len(b) > 3000 {
				b = b[len(b)-3000:]
			}
			t.Logf("end of daemon.log:\n%s", b)
		}
	}
}

// T-RUN-01: `run` passes through exit codes, stdout, stderr, stdin and
// Ctrl+C, including .cmd targets on Windows.
func TestRunPassesEverythingThrough(t *testing.T) {
	s := startLight(t, "run1")
	writeConfig(t, s, "slots = 1", 16)
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })
	hog := func(work string, extra ...string) []string {
		return append([]string{s.SimExe, "hog", "--mb", "1", "--work", work, "--max-life", "90s", "--run", s.Run, "--heartbeat", s.Heartbeat}, extra...)
	}

	t.Run("stdout and exit code 0", func(t *testing.T) {
		r := runGov(t, env, s.GovExe, "", "run", "--class", "test", "--", s.GovExe, "version")
		if r.code != 0 || r.stdout != brand.Name+" "+brand.Version+"\n" || r.stderr != "" {
			t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
	})
	t.Run("stderr and a non-zero exit code", func(t *testing.T) {
		r := runGov(t, env, s.GovExe, "", "run", "--class", "test", "--", s.GovExe, "no-such-command")
		if r.code != 2 || !strings.Contains(r.stderr, "unknown command") || strings.Contains(r.stdout, "unknown command") {
			t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
	})
	t.Run("an unusual exit code", func(t *testing.T) {
		// A sim hog that outlives its allowed lifetime exits with code 78.
		r := runGov(t, env, s.GovExe, "", append([]string{"run", "--class", "test", "--"}, s.SimExe, "hog", "--mb", "1",
			"--work", "30s", "--max-life", "1s", "--run", s.Run, "--heartbeat", s.Heartbeat)...)
		if r.code != 78 {
			t.Errorf("exit code %d, want 78: %s", r.code, r.stderr)
		}
	})
	t.Run("stdin", func(t *testing.T) {
		r := runGov(t, env, s.GovExe, "pear\napple\nmango\n", "run", "--class", "test", "--", "sort")
		got := strings.Fields(r.stdout)
		if r.code != 0 || len(got) != 3 || got[0] != "apple" || got[1] != "mango" || got[2] != "pear" {
			t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
	})
	t.Run("command not found", func(t *testing.T) {
		r := runGov(t, env, s.GovExe, "", "run", "--class", "test", "--", "surely-no-such-program-here")
		if r.code != 127 || !strings.Contains(r.stderr, "command not found") {
			t.Errorf("exit %d, stderr %q", r.code, r.stderr)
		}
	})
	t.Run("a light command is not queued", func(t *testing.T) {
		// The governor writes the end of a job into its log a moment after
		// the command has returned. The commands before this one are let
		// finish writing first, or their last entry is counted as this one's
		// (seen once on a hosted Linux machine).
		quiet := func() int {
			n, since := len(events(t, s)), time.Now()
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && time.Since(since) < time.Second; {
				time.Sleep(200 * time.Millisecond)
				if m := len(events(t, s)); m != n {
					n, since = m, time.Now()
				}
			}
			return n
		}
		before := quiet()
		r := runGov(t, env, s.GovExe, "", "run", "--", s.GovExe, "version")
		if r.code != 0 || !strings.HasPrefix(r.stdout, brand.Name) {
			t.Errorf("exit %d, stdout %q", r.code, r.stdout)
		}
		if after := quiet(); after != before {
			t.Errorf("a light command made %d log entries", after-before)
		}
	})
	t.Run("script target with spaces in arguments", func(t *testing.T) {
		dir := t.TempDir()
		var script, body string
		if runtime.GOOS == "windows" {
			// A .cmd file, found through PATH without its extension, the way
			// npm, pnpm and yarn are installed on Windows.
			// (The script quotes what it prints, or cmd would act on the "&".)
			script, body = "echoargs.cmd", "@echo off\r\necho ARGS:\"[%~1][%~2][%~3]\"\r\nexit /b 5\r\n"
		} else {
			script, body = "echoargs", "#!/bin/sh\necho \"ARGS:\\\"[$1][$2][$3]\\\"\"\nexit 5\n"
		}
		if err := os.WriteFile(filepath.Join(dir, script), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		penv := append([]string{}, env...)
		for i, kv := range penv {
			if strings.HasPrefix(strings.ToUpper(kv), "PATH=") {
				penv[i] = kv[:5] + dir + string(os.PathListSeparator) + kv[5:]
			}
		}
		r := runGov(t, penv, s.GovExe, "", "run", "--class", "test", "--", "echoargs", "hello world", "a&b", "plain")
		if r.code != 5 || strings.TrimSpace(r.stdout) != `ARGS:"[hello world][a&b][plain]"` {
			t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
		full := runGov(t, env, s.GovExe, "", "run", "--class", "test", "--", filepath.Join(dir, script), "one two", "", "x")
		if full.code != 5 || strings.TrimSpace(full.stdout) != `ARGS:"[one two][][x]"` {
			t.Errorf("by full path: exit %d, stdout %q, stderr %q", full.code, full.stdout, full.stderr)
		}
	})
	t.Run("the second run waits for the first", func(t *testing.T) {
		first := exec.Command(s.GovExe, append([]string{"run", "--class", "build", "--"}, hog("4s")...)...)
		first.Env = env
		if err := first.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- first.Wait() }()
		eventually(t, 10*time.Second, "the first run to hold the slot", func() bool {
			snap := trySnapshot(s)
			return snap != nil && snap.Running == 1 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "running"
		})
		snap := snapshot(t, s, "top", "--json")
		if len(snap.Agents) != 1 || snap.Agents[0].Kind != "adopted" {
			t.Errorf("a run outside any agent should show as its own entry: %+v", snap.Agents)
		}
		r := runGov(t, env, s.GovExe, "", append([]string{"run", "--class", "build", "--"}, hog("200ms")...)...)
		if r.code != 0 {
			t.Errorf("second run: exit %d: %s", r.code, r.stderr)
		}
		if r.took < 2*time.Second {
			t.Errorf("the second run finished in %s: it did not wait for the slot", r.took)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("first run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the first run did not end")
		}
		eventually(t, 5*time.Second, "both jobs to be finished", func() bool {
			snap := trySnapshot(s)
			return snap != nil && snap.Running == 0 && len(snap.Jobs) == 0 && len(snap.Agents) == 0
		})
	})
	// Ctrl+C goes to the command, the wrapper stays alive to report what the
	// command did with it and to hand the slot back. Two commands: one that
	// catches the key and exits with its own code (only a living wrapper can
	// pass 42 on), and one that dies the default way.
	ctrlC := func(t *testing.T, want func(code int) bool, extra ...string) {
		c := exec.Command(s.GovExe, append([]string{"run", "--class", "build", "--"}, hog("60s", append([]string{"--tag", "ctrlc"}, extra...)...)...)...)
		c.Env = env
		var errb bytes.Buffer
		c.Stderr = &errb
		rig.OwnConsole(c)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		eventually(t, 10*time.Second, "the job to be running", func() bool {
			snap := trySnapshot(s)
			return snap != nil && snap.Running == 1 && len(snap.Jobs) == 1 && snap.Jobs[0].State == "running"
		})
		// Press it, from a helper that sits in the same console (see
		// rig.InterruptGroup for why it is a separate process).
		if out, err := exec.Command(s.SimExe, "interrupt", itoa(c.Process.Pid)).CombinedOutput(); err != nil {
			t.Fatalf("could not send the interrupt: %v: %s", err, out)
		}
		t0 := time.Now()
		select {
		case err := <-done:
			ee, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("after Ctrl+C the wrapper reported %v, want the command's failure code", err)
			}
			t.Logf("exit code after Ctrl+C: %d, %d ms after the key press", ee.ExitCode(), time.Since(t0).Milliseconds())
			if !want(ee.ExitCode()) {
				t.Errorf("exit code %d (%#x) is not what the command reported: %s", ee.ExitCode(), uint32(ee.ExitCode()), errb.String())
			}
		case <-time.After(8 * time.Second):
			c.Process.Kill()
			t.Fatalf("the wrapper was still running 8 s after Ctrl+C: %s", errb.String())
		}
		// The command itself is gone, and so is its slot.
		smp := sample.New()
		eventually(t, 5*time.Second, "the interrupted command to be gone", func() bool {
			snap, err := smp.Sample()
			if err != nil {
				return false
			}
			for _, p := range rig.Marked(snap, s.Run) {
				if strings.Contains(p.Cmdline, "ctrlc") {
					return false
				}
			}
			return true
		})
		eventually(t, 5*time.Second, "the slot to be free again", func() bool {
			snap := trySnapshot(s)
			return snap != nil && snap.Running == 0 && len(snap.Jobs) == 0
		})
	}
	t.Run("Ctrl+C, command exits with its own code", func(t *testing.T) {
		ctrlC(t, func(code int) bool { return code == 42 }, "--int-exit", "42")
	})
	t.Run("Ctrl+C, command dies the default way", func(t *testing.T) {
		ctrlC(t, func(code int) bool {
			if runtime.GOOS == "windows" {
				return uint32(code) == 0xC000013A // STATUS_CONTROL_C_EXIT
			}
			return code == 130 // 128 + SIGINT
		})
	})
}

// T-HOOK-02: the kill switch makes every entry point a no-op.
func TestKillSwitchEverywhere(t *testing.T) {
	s := startLight(t, "kill")
	env := append(outsideEnv(s), brand.Env("DISABLE")+"=1")
	noDaemon := func(after string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(s.Home, ipc.EndpointFile)); !os.IsNotExist(err) {
			t.Fatalf("after %s a governor is running although it is turned off", after)
		}
	}
	// hook: exit 0, silent, no daemon, instantly.
	for _, ev := range []string{"pre-tool-use", "post-tool-use", "session-start", "session-end", "subagent-start"} {
		r := runGov(t, env, s.GovExe, string(hookInput("s1", "t1", "cargo build --release")), "hook", ev)
		if r.code != 0 || r.stdout != "" || r.stderr != "" {
			t.Errorf("hook %s: exit %d, stdout %q, stderr %q", ev, r.code, r.stdout, r.stderr)
		}
		noDaemon("hook " + ev)
	}
	// run: just runs the command.
	r := runGov(t, env, s.GovExe, "", "run", "--class", "build", "--", s.GovExe, "version")
	if r.code != 0 || r.stdout != brand.Name+" "+brand.Version+"\n" {
		t.Errorf("run: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	noDaemon("run")
	// up and the daemon itself refuse politely.
	r = runGov(t, env, s.GovExe, "", "up")
	if r.code != 0 || !strings.Contains(r.stdout, "turned off") {
		t.Errorf("up: exit %d, %q", r.code, r.stdout)
	}
	noDaemon("up")
	r = runGov(t, env, s.GovExe, "", "daemon")
	if r.code != 0 || r.took > 3*time.Second {
		t.Errorf("daemon: exit %d after %s", r.code, r.took)
	}
	noDaemon("daemon")
	// Looking is still allowed: the views read the machine and change nothing.
	r = runGov(t, env, s.GovExe, "", "status")
	if r.code != 0 || !strings.Contains(r.stdout, "governor not running") {
		t.Errorf("status: exit %d, %q", r.code, r.stdout)
	}
	// Without the switch the same hook does start the governor.
	on := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, on) })
	r = runGov(t, on, s.GovExe, string(hookInput("s1", "t1", "cargo build --release")), "hook", "pre-tool-use")
	if r.code != 0 || r.stdout != "" {
		t.Errorf("hook with the switch off: exit %d, stdout %q", r.code, r.stdout)
	}
	if _, err := os.Stat(filepath.Join(s.Home, ipc.EndpointFile)); err != nil {
		t.Errorf("with the switch off the hook should have started the governor: %v", err)
	}
}
