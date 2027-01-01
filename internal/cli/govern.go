package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/classify"
	"github.com/Abdullahzg/swarmtamer/internal/collect"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/hook"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/redact"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

func init() {
	register(command{name: "up", short: "start the governor in the background", run: cmdUp})
	register(command{name: "down", short: "stop the governor", run: cmdDown})
	register(command{name: "status", short: "one-line summary", run: cmdStatus})
	register(command{name: "log", short: "what the governor did recently (-n 50, --json)", run: cmdLog})
	register(command{name: "run", short: "run a command through the queue: run [--class C] [--now] -- <command>", run: cmdRun})
	register(command{name: "wait", short: "wait for a queued command's turn: wait <ticket>", run: cmdWait})
	register(command{name: "hook", short: "handle an agent tool's hook event (reads JSON on stdin)", hidden: true, run: cmdHook})
	register(command{name: "daemon", short: "run the governor in the foreground", hidden: true, run: cmdDaemon})
	sourceHook = daemonSource
}

// envInt reads a non-negative number from <NAME>_<key>.
func envInt(key string) int {
	n, err := strconv.Atoi(os.Getenv(brand.Env(key)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func cmdDaemon(e *Env, args []string) int {
	fs := newFlags(e, "daemon")
	budget := fs.Int("budget-mb", envInt("BUDGET_MB"), "govern a fixed memory budget instead of the machine (tests, benchmark)")
	scope := fs.Uint("scope-root", uint(envInt("SCOPE_ROOT")), "only look under this pid (tests)")
	stay := fs.Bool("stay", false, "do not exit when there is nothing to govern")
	fs.String("run", "", "test run label")
	if fs.Parse(args) != nil {
		return 2
	}
	if config.Disabled() {
		fmt.Fprintf(e.Stderr, "%s is turned off by %s\n", brand.Name, brand.Env("DISABLE"))
		return 0
	}
	defer startProfile()()
	paths := config.Locate()
	cfg, problems := config.Load(paths.Config)
	if n := envInt("IDLE_EXIT_SECS"); n > 0 {
		cfg.IdleExitSecs = n
	}
	err := daemon.Run(daemon.Options{Paths: paths, Cfg: cfg, Problems: problems, BudgetMB: *budget,
		ScopeRoot: uint32(*scope), Stay: *stay, Log: e.Stderr, Heartbeat: os.Getenv(brand.Env("HEARTBEAT")),
		Moved: func() bool { return config.Locate().State != paths.State }})
	if errors.Is(err, daemon.ErrAlreadyRunning) {
		return 0 // someone else won the race to start; that is fine
	}
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	return 0
}

func cmdUp(e *Env, args []string) int {
	fs := newFlags(e, "up")
	if fs.Parse(args) != nil {
		return 2
	}
	if config.Disabled() {
		fmt.Fprintf(e.Stdout, "%s is turned off by %s; nothing started.\n", brand.Name, brand.Env("DISABLE"))
		return 0
	}
	paths := config.Locate()
	if c, err := ipc.Dial(paths); err == nil && !ipc.Newer(ipc.Version(), c.Endpoint.Version) {
		fmt.Fprintf(e.Stdout, "The governor is already running (pid %d).\n", c.Endpoint.PID)
		return 0
	}
	c, err := ipc.Ensure(paths, 6*time.Second, "--stay")
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: the governor did not start. See %s\n", brand.Name, paths.File("daemon.log"))
		return 1
	}
	fmt.Fprint(e.Stdout, banner(e))
	fmt.Fprintf(e.Stdout, "The governor is running (pid %d). Watch it with: %s top\n", c.Endpoint.PID, brand.Name)
	return 0
}

func cmdDown(e *Env, args []string) int {
	fs := newFlags(e, "down")
	if fs.Parse(args) != nil {
		return 2
	}
	paths := config.Locate()
	c, err := ipc.Dial(paths)
	if err != nil {
		fmt.Fprintln(e.Stdout, "The governor is not running.")
		return 0
	}
	pid := c.Endpoint.PID
	if err := c.Post("/v1/shutdown", ipc.ShutdownReq{Reason: "stopped by `down`"}, nil, 2*time.Second); err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := ipc.Dial(paths); err != nil {
			fmt.Fprintf(e.Stdout, "The governor has stopped (pid %d).\n", pid)
			return 0
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Fprintf(e.Stderr, "%s: the governor (pid %d) did not stop within 5 seconds.\n", brand.Name, pid)
	return 1
}

// daemonState reads the snapshot from the running daemon.
type daemonState struct {
	c       *ipc.Client
	o       collect.Options
	fallbck snapshotSource
}

func (d *daemonState) Snapshot() (*state.Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var s state.Snapshot
	if err := d.c.Call(ctx, "/v1/state", ipc.StateReq{Members: d.o.Members, Args: d.o.ShowArgs, GPU: d.o.GPU}, &s); err != nil {
		// The daemon went away mid-view: carry on by sampling directly.
		if d.fallbck == nil {
			d.fallbck = collect.NewSession(d.o)
		}
		return d.fallbck.Snapshot()
	}
	return &s, nil
}

func daemonSource(o collect.Options) snapshotSource {
	if config.Disabled() {
		return nil
	}
	c, err := ipc.Dial(config.Locate())
	if err != nil {
		return nil
	}
	return &daemonState{c: c, o: o}
}

func cmdStatus(e *Env, args []string) int {
	fs := newFlags(e, "status")
	asJSON := fs.Bool("json", false, "print the snapshot as JSON")
	if fs.Parse(args) != nil {
		return 2
	}
	s, err := newSource(collect.Options{}).Snapshot()
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	if *asJSON {
		return writeJSON(e, s)
	}
	line := ui.StatusLine(s)
	if s.Daemon == nil {
		line += " | governor not running"
	}
	fmt.Fprintln(e.Stdout, line)
	return 0
}

func describe(ev ipc.Event) string {
	var b strings.Builder
	b.WriteString(ev.T.Local().Format("15:04:05 "))
	b.WriteString(fmt.Sprintf("%-13s", ev.Kind))
	if ev.Job != 0 {
		fmt.Fprintf(&b, " job %d", ev.Job)
	}
	if ev.Class != "" {
		b.WriteString(" " + ev.Class)
	}
	if ev.Cmd != "" {
		b.WriteString(" `" + ev.Cmd + "`")
	}
	if ev.Agent != 0 {
		fmt.Fprintf(&b, " agent %d", ev.Agent)
	}
	switch ev.Kind {
	case "admit":
		fmt.Fprintf(&b, " after %.1fs", float64(ev.WaitMs)/1000)
	case "finish":
		fmt.Fprintf(&b, " ran %.1fs, peak %d MB", float64(ev.RunMs)/1000, ev.MB)
	case "level":
		fmt.Fprintf(&b, " %s (%d MB free)", ev.Level, ev.MB)
	case "freeze", "kill", "detect":
		if ev.PID != 0 {
			fmt.Fprintf(&b, " pid %d", ev.PID)
		}
		fmt.Fprintf(&b, " %d MB", ev.MB)
	case "thaw":
		if ev.PID != 0 {
			fmt.Fprintf(&b, " pid %d", ev.PID)
		}
		fmt.Fprintf(&b, " after %.1fs frozen", float64(ev.WaitMs)/1000)
	}
	if ev.Note != "" {
		b.WriteString(" (" + ev.Note + ")")
	}
	return b.String()
}

func cmdLog(e *Env, args []string) int {
	fs := newFlags(e, "log")
	n := fs.Int("n", 50, "how many lines")
	asJSON := fs.Bool("json", false, "print raw JSON lines")
	if fs.Parse(args) != nil {
		return 2
	}
	paths := config.Locate()
	// The file holds what every governor wrote, each event as it happened; a
	// running governor remembers only its own. So the file comes first, and
	// the governor is asked only when the file is short (new, or just rotated).
	events, found := readEvents(paths.File("events.jsonl"), *n)
	if len(events) < *n {
		if c, err := ipc.Dial(paths); err == nil {
			var live []ipc.Event
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			c.Call(ctx, "/v1/events", ipc.EventsReq{N: *n}, &live)
			cancel()
			if len(live) > len(events) {
				events, found = live, true
			}
		}
	}
	if !found {
		fmt.Fprintln(e.Stdout, "Nothing has been logged yet.")
		return 0
	}
	enc := json.NewEncoder(e.Stdout)
	for _, ev := range events {
		if *asJSON {
			enc.Encode(ev)
		} else {
			fmt.Fprintln(e.Stdout, describe(ev))
		}
	}
	return 0
}

// readEvents returns the last n events of an event file, oldest first, and
// whether the file could be read at all. Lines that are not events are skipped.
func readEvents(path string, n int) ([]ipc.Event, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var events []ipc.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var ev ipc.Event
		if json.Unmarshal(sc.Bytes(), &ev) == nil {
			events = append(events, ev)
		}
	}
	if n >= 0 && len(events) > n {
		events = events[len(events)-n:]
	}
	return events, true
}

func cmdHook(e *Env, args []string) int {
	if len(args) == 0 {
		return hook.Allow // fail-open, even on a bad command line
	}
	return hook.Main(args[0], hook.Env{Stdin: e.Stdin, Stdout: e.Stdout, Stderr: e.Stderr, Paths: config.Locate()})
}

func cmdWait(e *Env, args []string) int {
	fs := newFlags(e, "wait")
	limit := fs.Duration("timeout", 100*time.Second, "give up after this long")
	if fs.Parse(args) != nil {
		return 2
	}
	id := 0
	if fs.NArg() > 0 {
		id, _ = strconv.Atoi(fs.Arg(0))
	}
	c, err := ipc.Dial(config.Locate())
	if err != nil || id == 0 {
		fmt.Fprintln(e.Stdout, "Nothing is queued. Run the command now.")
		return 0
	}
	deadline := time.Now().Add(*limit)
	for {
		var l ipc.AcquireLine
		if err := c.Post("/v1/ticket", ipc.ReleaseReq{Ticket: id}, &l, 2*time.Second); err != nil || l.State != ipc.Queued {
			fmt.Fprintln(e.Stdout, "It is your turn. Run the same command again now.")
			return 0
		}
		if time.Now().After(deadline) {
			fmt.Fprintf(e.Stdout, "Still queued (number %d in line; %s). Run `%s wait %d` again.\n", l.Pos, l.Reason, brand.Name, id)
			return 0
		}
		time.Sleep(time.Second)
	}
}

func quoteWord(a string) string {
	if a == "" || strings.ContainsAny(a, " \t\"'") {
		return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
	}
	return a
}

// acquire waits for a slot. It returns the client and ticket to release, or
// (nil, 0) when the command should simply run (fail-open).
func acquire(e *Env, paths config.Paths, cfg config.Config, res classify.Result, words []string, cmd string, now bool) (*ipc.Client, int) {
	c, err := ipc.Ensure(paths, 5*time.Second)
	if err != nil {
		return nil, 0
	}
	cwd, _ := os.Getwd()
	req := ipc.AcquireReq{
		Caller: ipc.Caller{PID: uint32(os.Getpid()), Ancestors: ipc.Ancestors(8), Cwd: cwd, Session: os.Getenv(brand.Env("SESSION"))},
		Source: "run", Class: res.Class, Cmd: cmd, Sig: res.Sig, EstMB: res.EstMB, Exclusive: res.Exclusive,
		Server: res.Server, Now: now, Tokens: classify.Tokens(words),
	}
	limit := time.Duration(cfg.MaxWaitSecs)*time.Second + 20*time.Second
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	ticket, waited := 0, false
	noted := time.Time{}
	c.Stream(ctx, "/v1/acquire", req, 1500*time.Millisecond, 6*time.Second, func(b []byte) bool {
		var l ipc.AcquireLine
		if json.Unmarshal(b, &l) != nil {
			return true
		}
		if l.State == ipc.Queued {
			if time.Since(noted) >= 20*time.Second {
				noted = time.Now()
				waited = true
				fmt.Fprintf(e.Stderr, "%s: queued, number %d in line (%s)\n", brand.Name, l.Pos, l.Reason)
			}
			return true
		}
		if l.State == ipc.Admitted && !l.Observe {
			ticket = l.Ticket
			if waited {
				fmt.Fprintf(e.Stderr, "%s: running now (waited %.0f s)\n", brand.Name, float64(l.WaitMs)/1000)
			}
		}
		return false
	})
	if ticket == 0 {
		return nil, 0
	}
	return c, ticket
}

func cmdRun(e *Env, args []string) int {
	fs := newFlags(e, "run")
	class := fs.String("class", "", "treat the command as this class: test, build, check, install, browser, container, engine, server")
	now := fs.Bool("now", false, "jump the queue (for a person in a hurry)")
	if fs.Parse(args) != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintf(e.Stderr, "usage: %s run [--class C] [--now] -- <command> [arguments]\n", brand.Name)
		return 2
	}
	var c *ipc.Client
	ticket := 0
	if !config.Disabled() {
		paths := config.Locate()
		cfg, _ := config.Load(paths.Config)
		cls, _ := classify.New(cfg.CustomClasses())
		quoted := make([]string, len(rest))
		for i, a := range rest {
			quoted[i] = quoteWord(a)
		}
		line := strings.Join(quoted, " ")
		res, words := cls.Heaviest(line)
		if *class != "" {
			sig := res.Sig
			if sig == "" {
				sig = redact.Short(line)
			}
			res, words = cls.Forced(*class, sig), rest
		}
		if res.Heavy() && cfg.Mode != config.ModeObserve {
			// Named by the command that makes it heavy.
			label := redact.ShortWords(words)
			if label == "" {
				label = redact.Short(line)
			}
			if label == "" {
				label = res.Sig
			}
			c, ticket = acquire(e, paths, cfg, res, words, label, *now)
		}
	}

	cmd, err := childCommand(rest)
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		if c != nil {
			c.Post("/v1/release", ipc.ReleaseReq{Ticket: ticket, Failed: true}, nil, time.Second)
		}
		return 127
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = e.Stdin, e.Stdout, e.Stderr
	// Ctrl+C goes to the command (it shares our console or process group);
	// we stay alive to pass its exit code on and give the slot back.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		if c != nil {
			c.Post("/v1/release", ipc.ReleaseReq{Ticket: ticket, Failed: true}, nil, time.Second)
		}
		return 126
	}
	if c != nil {
		c.Post("/v1/bind", ipc.BindReq{Ticket: ticket, PID: uint32(cmd.Process.Pid), Runner: uint32(os.Getpid())}, nil, time.Second)
	}
	code := waitCode(cmd.Wait())
	if c != nil {
		c.Post("/v1/release", ipc.ReleaseReq{Ticket: ticket, Failed: code != 0}, nil, 1500*time.Millisecond)
	}
	return code
}

func waitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		return 128 + signalOf(ee)
	}
	return 1
}
