package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/collect"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

func init() {
	register(command{name: "capacity", short: "room for about how many more agents right now (--json)", run: cmdCapacity})
	register(command{name: "statusline", short: "one line for an agent tool's status bar", run: cmdStatusline})
	register(command{name: "mode", short: "show or switch the preset: balanced, background, observe", run: cmdMode})
}

// capacityOut is what `capacity --json` prints. Agents read it before they
// start subagents: start at most `room`, then ask again.
type capacityOut struct {
	Room       int    `json:"room"`
	Level      string `json:"level"`
	Advice     string `json:"advice"`
	Reason     string `json:"reason"`
	PerAgentMB int    `json:"per_agent_mb"`
	HeadroomMB int    `json:"headroom_mb"`
	Agents     int    `json:"agents"`
	Slots      int    `json:"slots"`
	Running    int    `json:"running"`
	Queued     int    `json:"queued"`
	Governor   bool   `json:"governor"`
}

func capacityOf(s *state.Snapshot) capacityOut {
	c := capacityOut{Room: max(0, s.Capacity.Room), Level: s.Level, Reason: s.Capacity.Reason,
		PerAgentMB: s.Capacity.PerAgentMB, HeadroomMB: s.Capacity.HeadroomMB, Agents: len(s.Agents),
		Slots: s.Slots, Running: s.Running, Queued: s.Queued, Governor: s.Daemon != nil}
	switch c.Room {
	case 0:
		c.Advice = "Do not start more agents or subagents now. Check again in a minute."
	case 1:
		c.Advice = "Start at most 1 more now, then check again before the next."
	default:
		c.Advice = fmt.Sprintf("Start at most %d more now, then check again before the next wave.", c.Room)
	}
	return c
}

func cmdCapacity(e *Env, args []string) int {
	fs := newFlags(e, "capacity")
	asJSON := fs.Bool("json", false, "print the answer as JSON")
	if fs.Parse(args) != nil {
		return 2
	}
	// No CPU figures are needed, so there is no need to wait between samples.
	s, err := newSource(collect.Options{Settle: time.Millisecond}).Snapshot()
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	c := capacityOf(s)
	if *asJSON {
		return writeJSON(e, c)
	}
	line := ui.CapacityLine(s)
	fmt.Fprintf(e.Stdout, "%s%s (%s).\n", strings.ToUpper(line[:1]), line[1:], c.Reason)
	return 0
}

// stateFresh is how old state.json may be and still be shown: the governor
// rewrites it every second, or every other second when nothing is going on.
const stateFresh = 5 * time.Second

// readState returns the governor's last published snapshot when it is recent.
func readState(paths config.Paths) *state.Snapshot {
	path := paths.File("state.json")
	fi, err := os.Stat(path)
	if err != nil || time.Since(fi.ModTime()) > stateFresh {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s state.Snapshot
	if json.Unmarshal(data, &s) != nil || s.Schema == 0 {
		return nil
	}
	return &s
}

// cmdStatusline prints one line and never an error: whatever it prints is
// shown in the agent tool's status bar. The governor's published state is
// read from disk, which costs no connection; without a governor the machine
// is sampled once.
func cmdStatusline(e *Env, args []string) int {
	if config.Disabled() {
		return 0
	}
	s := readState(config.Locate())
	if s == nil {
		var err error
		s, err = collect.NewSession(collect.Options{Settle: time.Millisecond}).Snapshot()
		if err != nil {
			return 0
		}
		s.Daemon = nil
	}
	line := ui.StatusLine(s) // says by itself when jobs are frozen
	if s.Daemon == nil {
		line += " | governor off"
	}
	fmt.Fprintln(e.Stdout, line)
	return 0
}

var modeHelp = []struct{ name, what string }{
	{config.ModeBalanced, "heavy jobs run side by side as far as memory allows and take turns beyond that; work runs below normal priority (the default)"},
	{config.ModeBackground, "one heavy job at a time, lowest priority, earlier memory limits: for gaming or streaming while agents work"},
	{config.ModeObserve, "watch only: nothing is queued, slowed, frozen or ended"},
}

func cmdMode(e *Env, args []string) int {
	fs := newFlags(e, "mode")
	if fs.Parse(args) != nil {
		return 2
	}
	paths := config.Locate()
	cfg, _ := config.Load(paths.Config)
	if fs.NArg() == 0 {
		fmt.Fprintf(e.Stdout, "Mode: %s\n\n", cfg.Mode)
		for _, m := range modeHelp {
			fmt.Fprintf(e.Stdout, "  %-11s %s\n", m.name, m.what)
		}
		fmt.Fprintf(e.Stdout, "\nSwitch with: %s mode <name>\n", brand.Name)
		return 0
	}
	want, what := fs.Arg(0), ""
	for _, m := range modeHelp {
		if m.name == want {
			what = m.what
		}
	}
	if what == "" || fs.NArg() > 1 {
		fmt.Fprintf(e.Stderr, "%s: the modes are balanced, background and observe\n", brand.Name)
		return 2
	}
	// The setting is saved first, so it holds for the next governor too.
	old, _ := os.ReadFile(paths.Config)
	text := config.SetMode(string(old), want)
	if text != string(old) {
		err := os.MkdirAll(filepath.Dir(paths.Config), 0o700)
		if err == nil {
			tmp := paths.Config + ".tmp"
			if err = os.WriteFile(tmp, []byte(text), 0o600); err == nil {
				if err = ipc.RenameFS(tmp, paths.Config); err != nil {
					os.Remove(tmp)
				}
			}
		}
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s: the mode could not be saved: %v\n", brand.Name, err)
			return 1
		}
	}
	fmt.Fprintf(e.Stdout, "Mode: %s\n  %s\n", want, what)
	c, err := ipc.Dial(paths)
	if err != nil {
		fmt.Fprintln(e.Stdout, "The governor is not running; the mode applies when it next starts.")
		return 0
	}
	var ok ipc.OK
	if err := c.Post("/v1/mode", ipc.ModeReq{Mode: want}, &ok, 3*time.Second); err != nil {
		fmt.Fprintf(e.Stderr, "%s: the mode is saved, but the running governor did not take it (%v). Restart it with: %s down\n", brand.Name, err, brand.Name)
		return 1
	}
	fmt.Fprintln(e.Stdout, "The running governor has switched; nothing was restarted.")
	return 0
}
