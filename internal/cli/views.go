package cli

import (
	"encoding/json"
	"fmt"
	"golang.org/x/term"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/collect"
	"github.com/Abdullahzg/swarmtamer/internal/govern"
	"github.com/Abdullahzg/swarmtamer/internal/redact"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

func init() {
	register(command{name: "top", short: "live view of every agent (--once, --plain, --json, --tree)", run: cmdTop})
	register(command{name: "doctor", short: "one-shot audit: where the memory is, agents, duplicated MCP servers, leftovers, capacity", run: cmdDoctor})
	register(command{name: "gpu", short: "the graphics cards: how full, how busy, and which agents and programs use them (--json)", run: cmdGPU})
	register(command{name: "debug", short: "debug helpers (debug ps)", hidden: true, run: cmdDebug})
}

// snapshotSource yields snapshots: from the daemon when it is up, otherwise by
// sampling directly.
type snapshotSource interface {
	Snapshot() (*state.Snapshot, error)
}

// sourceHook lets later phases plug the daemon in ahead of standalone sampling.
var sourceHook func(o collect.Options) snapshotSource

func newSource(o collect.Options) snapshotSource {
	if sourceHook != nil {
		if s := sourceHook(o); s != nil {
			return s
		}
	}
	return collect.NewSession(o)
}

func useColor(e *Env, plain bool) bool {
	if plain || os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := e.Stdout.(*os.File)
	return ok && ui.EnableANSI(f)
}

func writeJSON(e *Env, v any) int {
	enc := json.NewEncoder(e.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 1
	}
	return 0
}

func cmdTop(e *Env, args []string) int {
	fs := newFlags(e, "top")
	once := fs.Bool("once", false, "print one frame and exit")
	plain := fs.Bool("plain", false, "no colours, no screen control")
	asJSON := fs.Bool("json", false, "print the full snapshot as JSON")
	tree := fs.Bool("tree", false, "show the tree of every agent")
	showArgs := fs.Bool("show-args", false, "show full command lines (secrets are still redacted)")
	scope := fs.Uint("scope-root", 0, "only look under this pid (tests)")
	local := fs.Bool("local", false, "sample directly even if the governor is running")
	interval := fs.Duration("interval", time.Second, "refresh interval")
	if fs.Parse(args) != nil {
		return 2
	}
	o := collect.Options{ScopeRoot: uint32(*scope), ShowArgs: *showArgs, Members: *asJSON, GPU: true}
	var src snapshotSource
	if *local {
		src = collect.NewSession(o)
	} else {
		src = newSource(o)
	}
	opt := ui.Options{Color: useColor(e, *plain)}
	render := func(s *state.Snapshot) string {
		if *tree {
			return ui.Tree(s, 0, opt)
		}
		return ui.FleetTable(s, opt)
	}
	// The live view is for a person at a terminal. A pipe gets one frame, so a
	// script or an agent that runs `top` gets an answer instead of waiting
	// until something ends it. --plain keeps printing frames, as it says.
	if f, ok := e.Stdout.(*os.File); !*plain && (!ok || !term.IsTerminal(int(f.Fd()))) {
		*once = true
	}
	if *asJSON || *once || *plain {
		s, err := src.Snapshot()
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
			return 1
		}
		if *asJSON {
			return writeJSON(e, s)
		}
		if *once {
			fmt.Fprint(e.Stdout, render(s))
			return 0
		}
	}
	return liveTop(e, src, opt, *tree, *interval, *plain)
}

// liveTop redraws until interrupted. With --plain it prints frames one after
// another, which also works when piped to a file.
func liveTop(e *Env, src snapshotSource, opt ui.Options, tree bool, every time.Duration, plain bool) int {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	keys := startKeys(e)
	defer keys.stop()
	if !plain {
		fmt.Fprint(e.Stdout, "\x1b[?1049h\x1b[?25l")
		defer fmt.Fprint(e.Stdout, "\x1b[?25h\x1b[?1049l")
	}
	sel := 0
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		s, err := src.Snapshot()
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
			return 1
		}
		// The views fit the window they are drawn in: its width for the rows,
		// its height for the frame.
		width, height := 0, 0
		if f, ok := e.Stdout.(*os.File); ok && !plain {
			if w, h, err := term.GetSize(int(f.Fd())); err == nil {
				width, height = w, h
				opt.Width = w
			}
		}
		var frame string
		switch {
		case tree && sel > 0:
			frame = ui.Tree(s, sel, opt)
		case tree:
			frame = ui.Tree(s, 0, opt)
		default:
			frame = ui.FleetTable(s, opt)
		}
		if plain {
			fmt.Fprint(e.Stdout, frame, "\n")
		} else {
			help := "  q quit   t tree/table   1-9 pick agent   0 all"
			frame = fitFrame(frame, width, height)
			fmt.Fprint(e.Stdout, "\x1b[H", strings.ReplaceAll(frame, "\n", "\x1b[K\n"), "\x1b[K\n", help, "\x1b[K\x1b[J")
		}
	wait:
		for {
			select {
			case <-sig:
				return 0
			case k, ok := <-keys.ch:
				if !ok {
					keys.ch = nil
					continue
				}
				switch {
				case k == 'q' || k == 3 || k == 27:
					return 0
				case k == 't' || k == '\r' || k == '\n':
					tree = !tree
					break wait
				case k >= '0' && k <= '9':
					sel = int(k - '0')
					tree = sel > 0 || tree
					break wait
				}
			case <-tick.C:
				break wait
			}
		}
	}
}

// fitFrame cuts a live frame that is taller than the window. A frame that
// scrolls loses its header, and the next redraw starts in the wrong place. So
// the top stays, one line says how many lines were left out, and the frame's
// last line (the count of the swarm) stays. Two rows of the window belong to
// the blank line and the help line under the frame. A line wider than the
// window is counted as the rows it takes.
func fitFrame(frame string, width, height int) string {
	room := height - 2
	if room < 4 {
		return frame
	}
	lines := strings.Split(strings.TrimRight(frame, "\n"), "\n")
	rows := func(l string) int {
		if width <= 0 {
			return 1
		}
		return max(1, (visibleLen(l)+width-1)/width)
	}
	total := 0
	for _, l := range lines {
		total += rows(l)
	}
	if total <= room {
		return frame
	}
	last := lines[len(lines)-1]
	budget := room - rows(last) - 1 // one row for the note
	keep, used := 0, 0
	for keep < len(lines)-1 && used+rows(lines[keep]) <= budget {
		used += rows(lines[keep])
		keep++
	}
	note := fmt.Sprintf("  ... %d more lines: press 1-9 for one agent, or make the window taller", len(lines)-1-keep)
	return strings.Join(lines[:keep], "\n") + "\n" + note + "\n" + last + "\n"
}

// visibleLen is how many columns a line takes: its characters without the
// colour codes.
func visibleLen(l string) int {
	n, esc := 0, false
	for _, r := range l {
		switch {
		case esc:
			if r != '[' && r >= '@' && r <= '~' {
				esc = false
			}
		case r == '\x1b':
			esc = true
		default:
			n++
		}
	}
	return n
}

func cmdDoctor(e *Env, args []string) int {
	fs := newFlags(e, "doctor")
	asJSON := fs.Bool("json", false, "print the snapshot as JSON")
	plain := fs.Bool("plain", false, "no colours")
	showArgs := fs.Bool("show-args", false, "show full command lines (secrets are still redacted)")
	scope := fs.Uint("scope-root", 0, "only look under this pid (tests)")
	local := fs.Bool("local", false, "sample directly even if the governor is running")
	if fs.Parse(args) != nil {
		return 2
	}
	o := collect.Options{ScopeRoot: uint32(*scope), ShowArgs: *showArgs, Members: *asJSON, Settle: time.Second, GPU: true}
	var src snapshotSource
	if *local {
		src = collect.NewSession(o)
	} else {
		src = newSource(o)
	}
	s, err := src.Snapshot()
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	if *asJSON {
		return writeJSON(e, s)
	}
	th := govern.DefaultThresholds(s.Mem.Total)
	info := ui.DoctorInfo{GreenMB: int(th.GreenFree >> 20), Problems: doctorProblems(s)}
	fmt.Fprint(e.Stdout, ui.Doctor(s, info, ui.Options{Color: useColor(e, *plain)}))
	return 0
}

// doctorProblemHooks are checks added by later phases (hooks installed, daemon
// version skew, double installs).
var doctorProblemHooks []func(s *state.Snapshot) []string

func doctorProblems(s *state.Snapshot) []string {
	var out []string
	if s.Daemon == nil {
		out = append(out, fmt.Sprintf("The governor is not running, so nothing is being queued or protected. Start it with: %s up", brand.Name))
	}
	for _, a := range s.Agents {
		if !a.Verified {
			out = append(out, fmt.Sprintf("%s was matched by an unverified signature; if it looks wrong, add an [[agents]] entry to the config.", a.Name))
			break
		}
	}
	if p := ui.KernelProblem(s); p != "" {
		out = append(out, p)
	}
	if p := ui.GPUProblem(s); p != "" {
		out = append(out, p)
	}
	for _, f := range doctorProblemHooks {
		out = append(out, f(s)...)
	}
	return out
}

func cmdDebug(e *Env, args []string) int {
	if len(args) == 0 || args[0] != "ps" {
		fmt.Fprintf(e.Stderr, "usage: %s debug ps [--all]\n", brand.Name)
		return 2
	}
	fs := newFlags(e, "debug ps")
	all := fs.Bool("all", false, "list every process, not only agent trees")
	if fs.Parse(args[1:]) != nil {
		return 2
	}
	c := collect.NewSession(collect.Options{Members: true})
	if _, err := c.Snapshot(); err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 1
	}
	home := collect.Home()
	type row struct {
		Agent string `json:"agent,omitempty"`
		Kind  string `json:"kind,omitempty"`
		Cat   string `json:"cat,omitempty"`
		PID   uint32 `json:"pid"`
		PPID  uint32 `json:"ppid"`
		Name  string `json:"name"`
		Path  string `json:"path"`
		Cmd   string `json:"cmd"`
		MemMB uint64 `json:"mem_mb"`
	}
	scrubPath := func(p string) string {
		if home != "" && len(p) >= len(home) && strings.EqualFold(p[:len(home)], home) {
			p = "~" + p[len(home):]
		}
		return redact.Scrub(p)
	}
	var rows []row
	for _, a := range c.Tracker.Agents() {
		for _, m := range a.Members {
			rows = append(rows, row{Agent: a.Name, Kind: string(a.Kind), Cat: string(m.Cat), PID: m.ID.PID, PPID: m.Proc.PPID,
				Name: m.Proc.Name, Path: scrubPath(m.Proc.Path), Cmd: scrubPath(m.Proc.Cmdline), MemMB: m.Proc.Mem >> 20})
		}
	}
	if *all {
		snap, err := c.Sampler.Sample()
		if err != nil {
			fmt.Fprintln(e.Stderr, err)
			return 1
		}
		for i := range snap.Procs {
			p := &snap.Procs[i]
			if c.Tracker.Member(p.ID()) != nil {
				continue
			}
			rows = append(rows, row{PID: p.PID, PPID: p.PPID, Name: p.Name, Path: scrubPath(p.Path), Cmd: scrubPath(p.Cmdline), MemMB: p.Mem >> 20})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Agent != rows[j].Agent {
			return rows[i].Agent < rows[j].Agent
		}
		return rows[i].PID < rows[j].PID
	})
	enc := json.NewEncoder(e.Stdout)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return 1
		}
	}
	return 0
}

// cmdGPU shows the machine's graphics cards and who uses them. It is for
// looking: nothing is governed by a graphics card.
func cmdGPU(e *Env, args []string) int {
	fs := newFlags(e, "gpu")
	asJSON := fs.Bool("json", false, "print the cards and their users as JSON")
	local := fs.Bool("local", false, "sample directly even if the governor is running")
	if fs.Parse(args) != nil {
		return 2
	}
	o := collect.Options{GPU: true}
	var s *state.Snapshot
	var err error
	if !*local {
		s, err = newSource(o).Snapshot()
	}
	// A governor of an older version, or one that has the setting `gpu`
	// off, says nothing about the cards: then they are read here.
	if *local || err != nil || len(s.GPUs) == 0 {
		s, err = collect.NewSession(o).Snapshot()
	}
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	if *asJSON {
		gpus, users := s.GPUs, s.GPUUsers
		if gpus == nil {
			gpus = []state.GPU{}
		}
		if users == nil {
			users = []state.GPUUser{}
		}
		return writeJSON(e, struct {
			GPUs  []state.GPU     `json:"gpus"`
			Users []state.GPUUser `json:"gpu_users"`
		}{gpus, users})
	}
	if len(s.GPUs) == 0 {
		fmt.Fprintln(e.Stdout, noGPUText())
		return 0
	}
	fmt.Fprint(e.Stdout, strings.TrimRight(ui.GPUReport(s), "\n")+"\n")
	return 0
}

// noGPUText says why there is nothing to show about graphics cards here.
func noGPUText() string {
	switch collect.HostInfo().OS {
	case "windows":
		return "No graphics card that Windows reports on was found on this machine."
	case "linux":
		return "No graphics card could be read. On Linux " + brand.Name + " reads NVIDIA cards through nvidia-smi, and that program was not found."
	}
	return "Graphics cards are not read on this system yet."
}
