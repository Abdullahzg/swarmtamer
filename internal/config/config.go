// Package config loads config.toml and locates the config and state
// directories. A missing file means defaults; a broken file means defaults
// plus a problem the caller reports. Nothing here can stop the tool working.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/classify"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/govern"
)

// Modes.
const (
	ModeBalanced   = "balanced"
	ModeBackground = "background"
	ModeObserve    = "observe"
)

// Thresholds override the scaled defaults when set (MB of available memory).
type Thresholds struct {
	YellowFreeMB int `toml:"yellow_free_mb"`
	OrangeFreeMB int `toml:"orange_free_mb"`
	RedFreeMB    int `toml:"red_free_mb"`
}

// AgentSig is a user-added agent signature.
type AgentSig struct {
	Name string   `toml:"name"`
	Kind string   `toml:"kind"`
	Exe  []string `toml:"exe"`
	Cmd  string   `toml:"cmd"`
}

// ClassDef extends or overrides the heavy-command table.
type ClassDef struct {
	Name       string   `toml:"name"`
	Match      []string `toml:"match"`
	EstimateMB int      `toml:"estimate_mb"`
	Exclusive  bool     `toml:"exclusive"`
	Server     bool     `toml:"server"`
}

// Config is config.toml.
type Config struct {
	Mode            string `toml:"mode"`
	Slots           any    `toml:"slots"` // "auto" or a number
	KillOnRed       bool   `toml:"kill_on_red"`
	MaxFreezeSecs   int    `toml:"max_freeze_secs"`
	MaxWaitSecs     int    `toml:"max_wait_secs"`
	BlockSpawnAtRed bool   `toml:"block_spawn_at_red"`
	ShowArgs        bool   `toml:"show_args"`

	GateMode         string  `toml:"gate_mode"` // "A" waits in the hook; "B" asks the agent to retry
	AdmissionFloorMB int     `toml:"admission_floor_mb"`
	SoftGraceSecs    int     `toml:"soft_grace_secs"`
	ServerWarmSecs   int     `toml:"server_warm_secs"`
	SpawnWaitSecs    int     `toml:"spawn_wait_secs"`
	IdleExitSecs     int     `toml:"idle_exit_secs"`
	HeavyDetectMB    int     `toml:"heavy_detect_mb"`
	HeavyDetectCPU   float64 `toml:"heavy_detect_cpu"`
	LowerPriority    bool    `toml:"lower_priority"`
	TrimFrozen       bool    `toml:"trim_frozen"` // Windows: release the memory of frozen processes
	// GPU: read the graphics cards for the views (how busy, how much of their
	// memory, and which agent and process uses them). Only read, and only
	// while someone looks at a view.
	GPU bool `toml:"gpu"`

	Thresholds Thresholds `toml:"thresholds"`
	Agents     []AgentSig `toml:"agents"`
	Classes    []ClassDef `toml:"classes"`
}

// Default returns the shipped configuration.
func Default() Config {
	return Config{
		Mode: ModeBalanced, Slots: "auto", MaxFreezeSecs: 180, MaxWaitSecs: 480, BlockSpawnAtRed: true,
		GateMode: "A", SoftGraceSecs: 20, ServerWarmSecs: 20, SpawnWaitSecs: 120, IdleExitSecs: 900,
		HeavyDetectMB: 1024, HeavyDetectCPU: 150, LowerPriority: true, TrimFrozen: true, GPU: true,
	}
}

// Parse decodes TOML over the defaults. Problems are plain sentences.
func Parse(data []byte) (Config, []string) {
	c := Default()
	var problems []string
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return Default(), []string{fmt.Sprintf("config.toml could not be read (%v); using the defaults", err)}
	}
	for _, k := range md.Undecoded() {
		problems = append(problems, fmt.Sprintf("config.toml: unknown setting %q is ignored", k.String()))
	}
	switch c.Mode {
	case ModeBalanced, ModeBackground, ModeObserve:
	default:
		problems = append(problems, fmt.Sprintf("config.toml: mode %q is not balanced, background or observe; using balanced", c.Mode))
		c.Mode = ModeBalanced
	}
	if g := strings.ToUpper(c.GateMode); g == "A" || g == "B" {
		c.GateMode = g
	} else {
		problems = append(problems, fmt.Sprintf("config.toml: gate_mode %q is not A or B; using A", c.GateMode))
		c.GateMode = "A"
	}
	if _, ok := c.slots(); !ok {
		problems = append(problems, fmt.Sprintf("config.toml: slots %v is not \"auto\" or a positive number; using auto", c.Slots))
		c.Slots = "auto"
	}
	d := Default()
	fix := func(name string, v *int, def int) {
		if *v <= 0 {
			if *v < 0 {
				problems = append(problems, fmt.Sprintf("config.toml: %s cannot be negative; using %d", name, def))
			}
			*v = def
		}
	}
	fix("max_freeze_secs", &c.MaxFreezeSecs, d.MaxFreezeSecs)
	fix("max_wait_secs", &c.MaxWaitSecs, d.MaxWaitSecs)
	fix("soft_grace_secs", &c.SoftGraceSecs, d.SoftGraceSecs)
	fix("server_warm_secs", &c.ServerWarmSecs, d.ServerWarmSecs)
	fix("spawn_wait_secs", &c.SpawnWaitSecs, d.SpawnWaitSecs)
	fix("idle_exit_secs", &c.IdleExitSecs, d.IdleExitSecs)
	fix("heavy_detect_mb", &c.HeavyDetectMB, d.HeavyDetectMB)
	if c.HeavyDetectCPU <= 0 {
		c.HeavyDetectCPU = d.HeavyDetectCPU
	}
	for _, a := range c.Agents {
		if a.Name == "" || (len(a.Exe) == 0 && a.Cmd == "") {
			problems = append(problems, "config.toml: an [[agents]] entry needs a name and an exe list or a cmd pattern")
		}
		if a.Cmd != "" {
			if _, err := regexp.Compile(a.Cmd); err != nil {
				problems = append(problems, fmt.Sprintf("config.toml: agent %q has an invalid cmd pattern", a.Name))
			}
		}
	}
	if _, bad := classify.New(c.CustomClasses()); len(bad) > 0 {
		problems = append(problems, fmt.Sprintf("config.toml: invalid [[classes]] pattern(s) ignored: %s", strings.Join(bad, ", ")))
	}
	return c, problems
}

// Load reads the file. A missing file is not a problem.
func Load(path string) (Config, []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return Default(), []string{fmt.Sprintf("config.toml could not be opened (%v); using the defaults", err)}
	}
	return Parse(data)
}

func (c Config) slots() (int, bool) {
	switch v := c.Slots.(type) {
	case nil:
		return 0, true
	case string:
		return 0, strings.EqualFold(v, "auto") || v == ""
	case int64:
		return int(v), v > 0
	case int:
		return v, v > 0
	case float64:
		return int(v), v >= 1
	}
	return 0, false
}

// SlotCount returns how many heavy jobs may run at once: one in background
// mode whatever the settings say (that is what the mode promises), else the
// configured slots, else the default for total memory.
func (c Config) SlotCount(total uint64) int {
	if c.Mode == ModeBackground {
		return 1
	}
	if n, ok := c.slots(); ok && n > 0 {
		return n
	}
	return govern.DefaultSlots(total)
}

// PackLimit returns how many heavy jobs of a measured size may run at once.
// With slots = "auto" that is one per processor thread, a ceiling only: below
// it the memory rule decides, so a swarm's commands run side by side whenever
// their measured sizes fit. It is zero, meaning the slot count holds for
// every job, when the settings give a number (a number is a promise) and in
// background mode (one at a time is what that mode is for).
func (c Config) PackLimit(threads int) int {
	if c.Mode == ModeBackground {
		return 0
	}
	if n, ok := c.slots(); ok && n > 0 {
		return 0
	}
	return max(1, threads)
}

// Levels returns the pressure thresholds for total memory with overrides and
// the mode applied. `background` moves every line up by a quarter so the
// governor reacts earlier and leaves more room for the person's own work.
func (c Config) Levels(total uint64) govern.Thresholds {
	th := govern.DefaultThresholds(total)
	const mb = uint64(1) << 20
	if c.Thresholds.YellowFreeMB > 0 {
		th.GreenFree = uint64(c.Thresholds.YellowFreeMB) * mb
	}
	if c.Thresholds.OrangeFreeMB > 0 {
		th.OrangeFree = uint64(c.Thresholds.OrangeFreeMB) * mb
	}
	if c.Thresholds.RedFreeMB > 0 {
		th.RedFree = uint64(c.Thresholds.RedFreeMB) * mb
	}
	if c.Mode == ModeBackground {
		th.GreenFree += th.GreenFree / 4
		th.OrangeFree += th.OrangeFree / 4
		th.RedFree += th.RedFree / 4
	}
	// Keep the lines ordered whatever the overrides say.
	th.OrangeFree = min(th.OrangeFree, th.GreenFree)
	th.RedFree = min(th.RedFree, th.OrangeFree)
	th.AdmitFloor = (th.OrangeFree + th.GreenFree) / 2
	if c.AdmissionFloorMB > 0 {
		th.AdmitFloor = uint64(c.AdmissionFloorMB) * mb
	}
	return th
}

// CustomClasses converts [[classes]] for the classifier.
func (c Config) CustomClasses() []classify.Custom {
	out := make([]classify.Custom, 0, len(c.Classes))
	for _, d := range c.Classes {
		out = append(out, classify.Custom{Name: d.Name, Match: d.Match, EstimateMB: d.EstimateMB, Exclusive: d.Exclusive, Server: d.Server})
	}
	return out
}

// Signatures converts [[agents]] for the tracker.
func (c Config) Signatures() []detect.Signature {
	var out []detect.Signature
	for _, a := range c.Agents {
		if a.Name == "" || (len(a.Exe) == 0 && a.Cmd == "") {
			continue
		}
		s := detect.Signature{Name: a.Name, Kind: detect.Kind(a.Kind)}
		switch s.Kind {
		case detect.KindCLI, detect.KindDesktop, detect.KindIDE, detect.KindObserve:
		default:
			s.Kind = detect.KindCLI
		}
		for _, e := range a.Exe {
			e = strings.ToLower(e)
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				e = strings.TrimSuffix(e, ext)
			}
			s.Exe = append(s.Exe, e)
		}
		if a.Cmd != "" {
			re, err := regexp.Compile("(?i)" + a.Cmd)
			if err != nil {
				continue
			}
			s.Cmd = re
		}
		out = append(out, s)
	}
	return out
}

// Paths are where things live.
type Paths struct {
	Config string // config.toml
	State  string // state directory
}

// Locate returns the config file and state directory. <NAME>_HOME moves
// everything into one directory (tests use it).
func Locate() Paths {
	if h := os.Getenv(brand.Env("HOME")); h != "" {
		return Paths{Config: filepath.Join(h, "config.toml"), State: h}
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		now, old := windowsPaths(home, os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA"))
		return pickWindows(now, old, inUse, exists)
	case "darwin":
		d := filepath.Join(home, "Library", "Application Support", brand.Name)
		return Paths{Config: filepath.Join(d, "config.toml"), State: d}
	}
	cfg, st := os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_STATE_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	if st == "" {
		st = filepath.Join(home, ".local", "state")
	}
	return Paths{Config: filepath.Join(cfg, brand.Name, "config.toml"), State: filepath.Join(st, brand.Name)}
}

// windowsPaths are the folders on Windows: the one in use since 0.1.2 and the
// two that versions before it used.
//
// Everything is in one folder in the user's home directory and not under
// AppData. Windows gives a packaged app (one installed from the Microsoft
// Store or as an MSIX package; the Claude desktop app is one) a private copy
// of any AppData folder that the app is the first to create, and shows that
// copy to the programs the app starts and to nothing else. A governor started
// by an agent inside such an app and a command typed into a terminal would
// then each have their own settings, their own queue and their own governor.
// The home directory is the same folder for every program.
func windowsPaths(home, app, local string) (now, old Paths) {
	if app == "" {
		app = filepath.Join(home, "AppData", "Roaming")
	}
	if local == "" {
		local = filepath.Join(home, "AppData", "Local")
	}
	dir := filepath.Join(home, "."+brand.Name)
	now = Paths{Config: filepath.Join(dir, "config.toml"), State: dir}
	old = Paths{Config: filepath.Join(app, brand.Name, "config.toml"), State: filepath.Join(local, brand.Name)}
	return now, old
}

// pickWindows keeps an install from before 0.1.2 working where it is until
// `setup` has moved its files (see Legacy): the old folders are used as long
// as something of theirs is there and the new folder holds nothing yet.
func pickWindows(now, old Paths, inUse, exists func(string) bool) Paths {
	if !inUse(now.State) && (exists(old.State) || exists(old.Config)) {
		return old
	}
	return now
}

// ProgramDir is the folder inside the state folder where the installer puts
// the program on Windows.
const ProgramDir = "bin"

// inUse reports whether a folder holds anything besides the program. The
// installer puts the program there before setup has run, and that alone must
// not hide the settings and history of an older install.
func inUse(dir string) bool {
	es, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range es {
		if !(e.IsDir() && strings.EqualFold(e.Name(), ProgramDir)) {
			return true
		}
	}
	return false
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Legacy reports whether the folders in use are the ones from before 0.1.2
// (Windows only), and where their files belong now.
func Legacy() (old, now Paths, ok bool) {
	if runtime.GOOS != "windows" || os.Getenv(brand.Env("HOME")) != "" {
		return Paths{}, Paths{}, false
	}
	home, _ := os.UserHomeDir()
	now, old = windowsPaths(home, os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA"))
	if pickWindows(now, old, inUse, exists) != old {
		return Paths{}, Paths{}, false
	}
	return old, now, true
}

// EnsureState creates the state directory, readable by this user only.
func (p Paths) EnsureState() error { return os.MkdirAll(p.State, 0o700) }

// File returns a path inside the state directory.
func (p Paths) File(name string) string { return filepath.Join(p.State, name) }

// Disabled reports the kill switch: <NAME>_DISABLE=1 makes every entry
// point a no-op (safety rule S14).
func Disabled() bool {
	v := strings.ToLower(os.Getenv(brand.Env("DISABLE")))
	return v != "" && v != "0" && v != "false" && v != "no" && v != "off"
}

// Sample is the commented config file written by `setup` and shown in docs.
const Sample = `# ` + brand.Name + ` configuration. Every line is optional.

mode = "balanced"            # balanced | background | observe
slots = "auto"               # auto: as many heavy jobs at once as their measured sizes fit in memory;
                             # commands not measured yet go one per 5 GB of memory. A number: never more than that.
kill_on_red = false          # never kill by default
max_freeze_secs = 180
max_wait_secs = 480
block_spawn_at_red = true
show_args = false            # full command lines in views (secrets are always redacted)
gpu = true                   # show the graphics cards in the views (read only while a view is open; never governed)

[thresholds]                 # omit to use defaults scaled to this machine's memory
# yellow_free_mb = 3200
# orange_free_mb = 1600
# red_free_mb    = 800

# [[agents]]                 # teach it a new agent tool
# name = "my-agent"
# kind = "cli"               # cli | desktop | ide | observe
# exe = ["myagent", "myagent.exe"]

# [[classes]]                # extend or override the heavy-command table
# name = "build"
# match = ["^turbo run build"]
# estimate_mb = 2500
`
