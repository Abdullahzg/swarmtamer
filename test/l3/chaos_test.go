//go:build l3

package l3

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// These tests start only the governor and hook processes: no cage and no
// memory load. They run in a light session.

// daemons lists this run's governor processes.
func daemons(t *testing.T, s *rig.Session) []sample.Proc {
	t.Helper()
	snap, err := sample.New().Sample()
	if err != nil {
		t.Fatal(err)
	}
	var out []sample.Proc
	for _, p := range rig.Marked(snap, s.Run) {
		if strings.Contains(p.Cmdline, " daemon") {
			out = append(out, p)
		}
	}
	return out
}

func endpoint(t *testing.T, s *rig.Session) ipc.Endpoint {
	t.Helper()
	var ep ipc.Endpoint
	b, err := os.ReadFile(filepath.Join(s.Home, ipc.EndpointFile))
	if err != nil {
		t.Fatalf("no endpoint file: %v", err)
	}
	if err := json.Unmarshal(b, &ep); err != nil {
		t.Fatalf("endpoint file: %v", err)
	}
	return ep
}

func daemonLog(s *rig.Session) string {
	b, _ := os.ReadFile(filepath.Join(s.Home, "daemon.log"))
	return string(b)
}

// T-CHA-02: the governor is killed while commands wait in its queue. Every
// waiting hook lets its command go within 2 s, without a word, and the next
// heavy command gets a fresh governor.
func TestKilledGovernorReleasesWaitingHooks(t *testing.T) {
	s := startLight(t, "cha2")
	writeConfig(t, s, "slots = 1", 16)
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })

	// One command holds the only slot.
	if r := runGov(t, env, s.GovExe, string(hookInput("holder", "t0", "cargo build --release")), "hook", "pre-tool-use"); r.code != 0 || r.stdout != "" {
		t.Fatalf("first hook: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	// Three more arrive and have to wait.
	const n = 3
	type res struct {
		code int
		out  string
		err  error
		at   time.Time
	}
	done := make(chan res, n)
	for i := 0; i < n; i++ {
		c := exec.Command(s.GovExe, "hook", "pre-tool-use")
		c.Env = env
		c.Stdin = bytes.NewReader(hookInput(fmt.Sprintf("w%d", i), fmt.Sprintf("tw%d", i), "cargo build --release"))
		var out bytes.Buffer
		c.Stdout = &out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		go func() {
			err := c.Wait()
			r := res{out: out.String(), at: time.Now()}
			if ee, ok := err.(*exec.ExitError); ok {
				r.code = ee.ExitCode()
			} else {
				r.err = err
			}
			done <- r
		}()
	}
	eventually(t, 10*time.Second, "the three commands to queue", func() bool {
		r := runGov(t, env, s.GovExe, "", "status", "--json")
		var snap state.Snapshot
		return r.code == 0 && json.Unmarshal([]byte(r.stdout), &snap) == nil && snap.Queued == n
	})
	select {
	case r := <-done:
		t.Fatalf("a hook returned (exit %d, %v) while the slot was taken", r.code, r.err)
	default:
	}

	ds := daemons(t, s)
	if len(ds) != 1 {
		t.Fatalf("%d governors are running, want 1", len(ds))
	}
	old := ds[0].PID
	t0 := time.Now()
	if err := rig.KillProc(ds[0].ID()); err != nil {
		t.Fatalf("cannot kill the governor: %v", err)
	}
	slowest := time.Duration(0)
	for i := 0; i < n; i++ {
		select {
		case r := <-done:
			if r.code != 0 || r.err != nil || r.out != "" {
				t.Errorf("a waiting hook ended with exit %d, %v, stdout %q; it must let the command run", r.code, r.err, r.out)
			}
			slowest = max(slowest, r.at.Sub(t0))
		case <-time.After(15 * time.Second):
			t.Fatalf("a hook is still waiting 15 s after the governor was killed")
		}
	}
	t.Logf("the last waiting hook let its command go %d ms after the governor was killed", slowest.Milliseconds())
	if slowest > 2*time.Second {
		t.Errorf("a waiting hook needed %s after the governor was killed; the limit is 2 s", slowest.Round(time.Millisecond))
	}

	// The next heavy command gets a fresh governor.
	if r := runGov(t, env, s.GovExe, string(hookInput("late", "t9", "cargo build --release")), "hook", "pre-tool-use"); r.code != 0 || r.stdout != "" {
		t.Errorf("hook after the kill: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	eventually(t, 10*time.Second, "one fresh governor", func() bool {
		ds := daemons(t, s)
		return len(ds) == 1 && ds[0].PID != old
	})
	if r := runGov(t, env, s.GovExe, "", "status", "--json"); r.code != 0 {
		t.Errorf("status after the kill: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
}

// T-CHA-03: 20 hooks at the same instant with no governor running: exactly
// one governor starts, and every hook is answered by it.
func TestTwentyHooksAtOnceStartOneGovernor(t *testing.T) {
	s := startLight(t, "cha3")
	writeConfig(t, s, "slots = 20", 16)
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })

	const n = 20
	type res struct {
		code     int
		out, err string
		took     time.Duration
		failed   error
	}
	results := make([]res, n)
	var wg sync.WaitGroup
	gun := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := exec.Command(s.GovExe, "hook", "pre-tool-use")
			c.Env = env
			c.Stdin = bytes.NewReader(hookInput(fmt.Sprintf("s%02d", i), fmt.Sprintf("t%02d", i), "cargo build --release"))
			var out, errb bytes.Buffer
			c.Stdout, c.Stderr = &out, &errb
			<-gun
			t0 := time.Now()
			err := c.Run()
			r := res{out: out.String(), err: errb.String(), took: time.Since(t0)}
			if ee, ok := err.(*exec.ExitError); ok {
				r.code = ee.ExitCode()
			} else if err != nil {
				r.failed = err
			}
			results[i] = r
		}(i)
	}
	close(gun)
	wg.Wait()

	slowest := time.Duration(0)
	for i, r := range results {
		if r.failed != nil || r.code != 0 || r.out != "" {
			t.Errorf("hook %d: exit %d, stdout %q, stderr %q, %v", i, r.code, r.out, r.err, r.failed)
		}
		slowest = max(slowest, r.took)
	}
	t.Logf("slowest of the %d hooks: %s", n, slowest.Round(time.Millisecond))
	if slowest > 10*time.Second {
		t.Errorf("a hook took %s", slowest)
	}

	// Each hook that found no governor started one. All but the first find
	// the lock taken and leave at once, but on a slow machine some are still
	// on their way out when the last hook returns (12 of them on GitHub's
	// Windows machine). One must be left, and the log below must show that
	// only one ever became the governor.
	var ds []sample.Proc
	eventually(t, 10*time.Second, "exactly one governor to be left running", func() bool {
		ds = daemons(t, s)
		return len(ds) == 1
	})
	if ep := endpoint(t, s); ep.PID != int(ds[0].PID) {
		t.Errorf("the endpoint file names pid %d, the governor is pid %d", ep.PID, ds[0].PID)
	}
	if got := strings.Count(daemonLog(s), "started: pid"); got != 1 {
		t.Errorf("the log shows %d governor starts, want 1:\n%s", got, daemonLog(s))
	}
	// Nobody gave up and went ahead unseen: the one governor let all 20 in.
	admitted := map[string]bool{}
	for _, e := range events(t, s) {
		if e.Kind == "admit" {
			admitted[e.Session] = true
		}
	}
	if len(admitted) != n {
		t.Errorf("the governor admitted %d of the %d hooks; the others went ahead without it", len(admitted), n)
	}
}

// T-CHA-04: every state file damaged, one at a time and all together: the
// governor starts, works, and says in its log what it ignored.
func TestDamagedStateFilesDoNotStopTheGovernor(t *testing.T) {
	s := startLight(t, "cha4")
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })
	junk := []byte("\x00\xff\xfe{ not json, not toml \x1b[31m\r\n\r\n[[[[ = = \"\n{\"id\": 1, \"pid\":")

	// mustLog: the files the governor reads when it starts. A damaged one
	// must be named in the log.
	files := []struct {
		name    string
		mustLog string
	}{
		{"config.toml", "config"},
		{"estimates.json", "estimates.json"},
		{"freeze-journal.json", "freeze-journal.json"},
		{"endpoint.json", ""},
		{"state.json", ""},
		{"events.jsonl", ""},
		{"setup.json", ""},
		{"daemon.lock", ""},
		{"daemon.log", ""},
	}
	check := func(t *testing.T, damaged []string, mustLog []string) {
		// A clean folder, then the damage.
		entries, _ := os.ReadDir(s.Home)
		for _, e := range entries {
			os.RemoveAll(filepath.Join(s.Home, e.Name()))
		}
		for _, name := range damaged {
			if err := os.WriteFile(filepath.Join(s.Home, name), junk, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := runGov(t, env, s.GovExe, "", "up")
		if r.code != 0 {
			t.Fatalf("up: exit %d: %s%s\nlog:\n%s", r.code, r.stdout, r.stderr, daemonLog(s))
		}
		// It answers, with a full snapshot.
		r = runGov(t, env, s.GovExe, "", "status", "--json")
		var snap state.Snapshot
		if r.code != 0 || json.Unmarshal([]byte(r.stdout), &snap) != nil || snap.Daemon == nil {
			t.Fatalf("status --json: exit %d: %.300s %s", r.code, r.stdout, r.stderr)
		}
		// It governs: a heavy command is let in and logged.
		r = runGov(t, env, s.GovExe, string(hookInput("s1", "t1", "cargo build --release")), "hook", "pre-tool-use")
		if r.code != 0 || r.stdout != "" {
			t.Errorf("hook: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
		admitted := false
		for _, e := range events(t, s) {
			admitted = admitted || e.Kind == "admit"
		}
		if !admitted {
			t.Errorf("the heavy command was not admitted by the governor (it went ahead without it)")
		}
		log := daemonLog(s)
		for _, want := range mustLog {
			if want != "" && !strings.Contains(strings.ToLower(log), strings.ToLower(want)) {
				t.Errorf("the log does not mention the damaged %s:\n%s", want, log)
			}
		}
		if strings.Contains(log, "panic") || strings.Contains(log, "goroutine ") {
			t.Errorf("the governor panicked:\n%s", log)
		}
		if r := runGov(t, env, s.GovExe, "", "down"); r.code != 0 {
			t.Errorf("down: exit %d: %s%s", r.code, r.stdout, r.stderr)
		}
		// Nothing of the damage is left where the governor writes its own files.
		for _, name := range []string{"estimates.json", "freeze-journal.json"} {
			if b, err := os.ReadFile(filepath.Join(s.Home, name)); err == nil && bytes.Equal(b, junk) {
				t.Errorf("%s still holds the damage after a full start and stop", name)
			}
		}
	}
	var all, allLog []string
	for _, f := range files {
		all, allLog = append(all, f.name), append(allLog, f.mustLog)
		t.Run(f.name, func(t *testing.T) { check(t, []string{f.name}, []string{f.mustLog}) })
	}
	t.Run("all of them", func(t *testing.T) { check(t, all, allLog) })
}

// T-CHA-05: a governor from an older version is replaced when a command of
// a newer version comes along, and an older command leaves a newer governor
// alone.
func TestNewerCommandReplacesAnOlderGovernor(t *testing.T) {
	s := startLight(t, "cha5")
	writeConfig(t, s, "slots = 2", 16)
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })
	older := append(append([]string{}, env...), brand.Env("FAKE_VERSION")+"=0.0.1")

	if r := runGov(t, older, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up (old version): exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	old := endpoint(t, s)
	if old.Version != "0.0.1" {
		t.Fatalf("the old governor reports version %q", old.Version)
	}

	// A hook of this build: it must be served, by a governor of this build.
	r := runGov(t, env, s.GovExe, string(hookInput("s1", "t1", "cargo build --release")), "hook", "pre-tool-use")
	if r.code != 0 || r.stdout != "" {
		t.Errorf("hook: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	t.Logf("the hook that triggered the replacement took %s", r.took.Round(time.Millisecond))
	eventually(t, 8*time.Second, "one governor of the current version", func() bool {
		ds := daemons(t, s)
		b, err := os.ReadFile(filepath.Join(s.Home, ipc.EndpointFile))
		var ep ipc.Endpoint
		return err == nil && json.Unmarshal(b, &ep) == nil && ep.Version == brand.Version && ep.PID != old.PID &&
			len(ds) == 1 && int(ds[0].PID) == ep.PID
	})
	admitted := false
	for _, e := range events(t, s) {
		admitted = admitted || (e.Kind == "admit" && e.Session == "s1")
	}
	if !admitted {
		t.Errorf("the hook that met the old governor was not admitted by the new one (it went ahead without it)")
	}

	// The other way round: an older command does not push out a newer governor.
	now := endpoint(t, s)
	r = runGov(t, older, s.GovExe, string(hookInput("s2", "t2", "cargo build --release")), "hook", "pre-tool-use")
	if r.code != 0 {
		t.Errorf("old hook: exit %d, stderr %q", r.code, r.stderr)
	}
	time.Sleep(500 * time.Millisecond)
	if after := endpoint(t, s); after.PID != now.PID || after.Version != brand.Version {
		t.Errorf("an older command replaced the governor: %+v became %+v", now, after)
	}
	if ds := daemons(t, s); len(ds) != 1 {
		t.Errorf("%d governors are running, want 1", len(ds))
	}
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted))*p+0.999) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

// T-PERF-02: how long the hook holds up a tool call, as the agent sees it:
// from starting the hook program to its exit, 200 runs with the governor
// already up. Budget (spec 8.6): 40 ms at the 95th percentile for a command
// that needs no slot.
func TestHookLatency(t *testing.T) {
	s := startLight(t, "perf2")
	writeConfig(t, s, "slots = 4", 16)
	env := outsideEnv(s)
	t.Cleanup(func() { stopGovernor(t, s, env) })
	if r := runGov(t, env, s.GovExe, "", "up"); r.code != 0 {
		t.Fatalf("up: exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	hook := func(event string, input []byte) time.Duration {
		c := exec.Command(s.GovExe, "hook", event)
		c.Env = env
		c.Stdin = bytes.NewReader(input)
		var out bytes.Buffer
		c.Stdout = &out
		t0 := time.Now()
		err := c.Run()
		d := time.Since(t0)
		if err != nil || out.Len() != 0 {
			t.Fatalf("hook %s: %v, stdout %q", event, err, out.String())
		}
		return d
	}
	post := func(i int) []byte {
		b, _ := json.Marshal(map[string]any{
			"session_id": "perf", "cwd": ".", "hook_event_name": "PostToolUse", "tool_name": "Bash",
			"tool_use_id": fmt.Sprintf("h%d", i), "tool_input": map[string]any{"command": "cargo build --release"}, "duration_ms": 5,
		})
		return b
	}
	type series struct {
		Name          string  `json:"name"`
		Runs          int     `json:"runs"`
		P50, P95, Max float64 // milliseconds
	}
	const warm, runs = 20, 200
	var out []series
	measure := func(name string, one func(i int) time.Duration) series {
		for i := 0; i < warm; i++ {
			one(-1 - i)
		}
		ds := make([]time.Duration, runs)
		for i := range ds {
			ds[i] = one(i)
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		sr := series{Name: name, Runs: runs, P50: ms(percentile(ds, 0.50)), P95: ms(percentile(ds, 0.95)), Max: ms(ds[len(ds)-1])}
		t.Logf("%-46s p50 %5.1f ms   p95 %5.1f ms   max %5.1f ms", name, sr.P50, sr.P95, sr.Max)
		out = append(out, sr)
		return sr
	}
	// What the same machine needs just to start the program and let it exit:
	// the floor no hook can go below.
	floor := measure("program start alone (`version`)", func(int) time.Duration {
		c := exec.Command(s.GovExe, "version")
		c.Env = env
		t0 := time.Now()
		c.Run()
		return time.Since(t0)
	})
	light := measure("pre-tool-use, command that needs no slot", func(i int) time.Duration {
		return hook("pre-tool-use", hookInput("perf", fmt.Sprintf("l%d", i), "git status"))
	})
	var posts []time.Duration
	heavy := measure("pre-tool-use, heavy command, slot free", func(i int) time.Duration {
		d := hook("pre-tool-use", hookInput("perf", fmt.Sprintf("h%d", i), "cargo build --release"))
		// The tool call ends: its slot is free again for the next round.
		t0 := time.Now()
		c := exec.Command(s.GovExe, "hook", "post-tool-use")
		c.Env = env
		c.Stdin = bytes.NewReader(post(i))
		c.Run()
		if i >= 0 {
			posts = append(posts, time.Since(t0))
		}
		return d
	})
	sort.Slice(posts, func(i, j int) bool { return posts[i] < posts[j] })
	t.Logf("%-46s p50 %5.1f ms   p95 %5.1f ms", "post-tool-use (runs in the background in real use)",
		float64(percentile(posts, 0.50).Microseconds())/1000, float64(percentile(posts, 0.95).Microseconds())/1000)

	if tmp, err := rig.RepoTmp(); err == nil {
		os.MkdirAll(filepath.Join(tmp, "perf"), 0o755)
		b, _ := json.MarshalIndent(map[string]any{"os": runtime.GOOS, "when": time.Now().Format(time.RFC3339), "series": out}, "", "  ")
		os.WriteFile(filepath.Join(tmp, "perf", "hook-latency-"+runtime.GOOS+".json"), b, 0o644)
	}

	// The budget is for a developer's PC, where starting a program and letting
	// it exit takes 10 to 20 ms. A machine that needs most of the budget for
	// that alone (a hosted CI machine: 40 to 46 ms, measured there) cannot
	// show whether the hook is fast or slow by the clock. There the hook is
	// held to what it adds on top of the bare start.
	const budget, slowStart, mayAdd = 40.0, 30.0, 10.0
	if floor.P95 <= slowStart {
		if light.P95 > budget {
			t.Errorf("a command that needs no slot is held up %.1f ms at the 95th percentile; the budget is %.0f ms (starting the program alone takes %.1f ms here)",
				light.P95, budget, floor.P95)
		}
	} else {
		added := light.P95 - floor.P95
		t.Logf("starting the program alone takes %.1f ms here, more than %.0f ms: the hook is judged by what it adds, %.1f ms (limit %.0f ms)",
			floor.P95, slowStart, added, mayAdd)
		if added > mayAdd {
			t.Errorf("a command that needs no slot is held up %.1f ms at the 95th percentile, %.1f ms more than starting the program alone (%.1f ms); the hook may add %.0f ms",
				light.P95, added, floor.P95, mayAdd)
		}
	}
	// No budget is specified for a heavy command; it must stay in the same
	// range, and well below anything a person would notice.
	if heavy.P95 > 150 {
		t.Errorf("a heavy command with a free slot is held up %.1f ms at the 95th percentile", heavy.P95)
	}
}
