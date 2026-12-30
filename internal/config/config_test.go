package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/classify"
)

func TestDefaultsWhenThereIsNoFile(t *testing.T) {
	c, problems := Load(filepath.Join(t.TempDir(), "config.toml"))
	if len(problems) != 0 {
		t.Errorf("a missing file is not a problem: %v", problems)
	}
	if c.Mode != ModeBalanced || c.KillOnRed || c.MaxFreezeSecs != 180 || c.MaxWaitSecs != 480 || !c.BlockSpawnAtRed || c.ShowArgs {
		t.Errorf("defaults differ from the spec (Appendix D): %+v", c)
	}
	if c.SlotCount(16<<30) != 3 || c.SlotCount(8<<30) != 1 || c.SlotCount(32<<30) != 6 {
		t.Errorf("auto slots: 16 GB -> %d, 8 GB -> %d, 32 GB -> %d; want 3, 1, 6", c.SlotCount(16<<30), c.SlotCount(8<<30), c.SlotCount(32<<30))
	}
}

func TestSampleFileParsesCleanly(t *testing.T) {
	c, problems := Parse([]byte(Sample))
	if len(problems) != 0 {
		t.Errorf("the shipped sample config has problems: %v", problems)
	}
	if c.Mode != ModeBalanced || c.SlotCount(16<<30) != 3 {
		t.Errorf("sample config: %+v", c)
	}
}

func TestEverySetting(t *testing.T) {
	src := `
mode = "background"
slots = 2
kill_on_red = true
max_freeze_secs = 60
max_wait_secs = 120
block_spawn_at_red = false
show_args = true
gate_mode = "b"

[thresholds]
yellow_free_mb = 3000
orange_free_mb = 1500
red_free_mb = 700

[[agents]]
name = "my-agent"
kind = "cli"
exe = ["MyAgent.exe", "myagent"]

[[agents]]
name = "by-cmd"
cmd = "agent-runner\\s+--serve"

[[classes]]
name = "build"
match = ["^turbo run build"]
estimate_mb = 2500

[[classes]]
name = "test"
estimate_mb = 700
`
	c, problems := Parse([]byte(src))
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	// Background mode is one slot whatever `slots` says; the setting comes
	// back with any other mode.
	if c.SlotCount(16<<30) != 1 {
		t.Errorf("background mode with slots set in the file: %d slots, want 1", c.SlotCount(16<<30))
	}
	other := c
	other.Mode = ModeBalanced
	if c.Mode != ModeBackground || other.SlotCount(16<<30) != 2 || !c.KillOnRed || c.MaxFreezeSecs != 60 ||
		c.MaxWaitSecs != 120 || c.BlockSpawnAtRed || !c.ShowArgs || c.GateMode != "B" {
		t.Errorf("parsed: %+v", c)
	}
	sigs := c.Signatures()
	if len(sigs) != 2 || sigs[0].Name != "my-agent" || len(sigs[0].Exe) != 2 || sigs[0].Exe[0] != "myagent" || sigs[1].Cmd == nil {
		t.Errorf("signatures: %+v", sigs)
	}
	cls, bad := classify.New(c.CustomClasses())
	if len(bad) != 0 {
		t.Fatalf("bad class patterns: %v", bad)
	}
	if r := cls.Classify("turbo run build --filter=web"); r.Class != "build" || r.EstMB != 2500 {
		t.Errorf("custom class: %+v", r)
	}
	if r := cls.Classify("npm test"); r.Class != "test" || r.EstMB != 700 {
		t.Errorf("class default override: %+v", r)
	}
	// background mode moves every line up by a quarter.
	th := c.Levels(16 << 30)
	if th.GreenFree>>20 != 3750 || th.OrangeFree>>20 != 1875 || th.RedFree>>20 != 875 {
		t.Errorf("background thresholds: %d / %d / %d MB", th.GreenFree>>20, th.OrangeFree>>20, th.RedFree>>20)
	}
}

func TestBadValuesFallBackAndAreReported(t *testing.T) {
	cases := map[string]string{
		`mode = "turbo"`:                        "mode",
		`slots = "many"`:                        "slots",
		`slots = 0`:                             "slots",
		`slots = -3`:                            "slots",
		`gate_mode = "C"`:                       "gate_mode",
		`max_wait_secs = -5`:                    "max_wait_secs",
		`colour = "blue"`:                       "unknown setting",
		"[[agents]]\nkind = \"cli\"":            "[[agents]]",
		"[[agents]]\nname = \"x\"\ncmd = \"(\"": "cmd pattern",
		"[[classes]]\nname = \"build\"\nmatch = [\"(\"]": "[[classes]]",
	}
	for src, want := range cases {
		c, problems := Parse([]byte(src))
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), want) {
			t.Errorf("%q: problems %v, want one about %q", src, problems, want)
		}
		if c.Mode != ModeBalanced || c.MaxWaitSecs != 480 || c.GateMode != "A" || c.SlotCount(16<<30) != 3 {
			t.Errorf("%q: the bad value leaked into the config: %+v", src, c)
		}
	}
}

func TestBrokenFileGivesDefaults(t *testing.T) {
	for _, src := range []string{"mode = [[[", "\x00\x01\x02", "= = =", `mode = "balanced`} {
		c, problems := Parse([]byte(src))
		if len(problems) != 1 || !strings.Contains(problems[0], "using the defaults") {
			t.Errorf("%q: problems %v", src, problems)
		}
		if c.Mode != ModeBalanced || c.MaxFreezeSecs != 180 {
			t.Errorf("%q: not the defaults: %+v", src, c)
		}
	}
}

func TestThresholdsStayOrdered(t *testing.T) {
	c := Default()
	c.Thresholds = Thresholds{YellowFreeMB: 1000, OrangeFreeMB: 4000, RedFreeMB: 9000}
	th := c.Levels(16 << 30)
	if !(th.RedFree <= th.OrangeFree && th.OrangeFree <= th.GreenFree) {
		t.Errorf("lines out of order: green %d, orange %d, red %d", th.GreenFree, th.OrangeFree, th.RedFree)
	}
	if th.AdmitFloor < th.OrangeFree || th.AdmitFloor > th.GreenFree {
		t.Errorf("admission floor %d is outside [orange %d, green %d]", th.AdmitFloor, th.OrangeFree, th.GreenFree)
	}
	c = Default()
	c.AdmissionFloorMB = 123
	if got := c.Levels(16<<30).AdmitFloor >> 20; got != 123 {
		t.Errorf("admission_floor_mb override: %d", got)
	}
}

func TestHomeMovesEverything(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(brand.Env("HOME"), dir)
	p := Locate()
	if p.State != dir || p.Config != filepath.Join(dir, "config.toml") || p.File("x.json") != filepath.Join(dir, "x.json") {
		t.Errorf("paths with %s set: %+v", brand.Env("HOME"), p)
	}
	t.Setenv(brand.Env("HOME"), "")
	p = Locate()
	if p.State == "" || p.Config == "" || !strings.Contains(p.State, brand.Name) || !strings.Contains(p.Config, brand.Name) {
		t.Errorf("default paths: %+v", p)
	}
	if err := (Paths{State: filepath.Join(dir, "a", "b")}).EnsureState(); err != nil {
		t.Error(err)
	}
	if st, err := os.Stat(filepath.Join(dir, "a", "b")); err != nil || !st.IsDir() {
		t.Error("EnsureState did not create the directory")
	}
}

func TestKillSwitchValues(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "no": false, "off": false, "1": true, "true": true, "yes": true, "anything": true} {
		t.Setenv(brand.Env("DISABLE"), v)
		if Disabled() != want {
			t.Errorf("%s=%q: Disabled() = %v, want %v", brand.Env("DISABLE"), v, !want, want)
		}
	}
}

// DECISIONS.md D-062: with slots on "auto" a job of a measured size is limited
// by memory, up to one per processor thread. A number in the settings and
// background mode stay hard limits (no ceiling above the slot count).
func TestPackLimit(t *testing.T) {
	c := Default()
	if got := c.PackLimit(12); got != 12 {
		t.Errorf("auto slots on 12 threads: ceiling %d, want 12", got)
	}
	if got := c.PackLimit(0); got != 1 {
		t.Errorf("auto slots with an unknown thread count: ceiling %d, want 1", got)
	}
	c.Mode = ModeBackground
	if got := c.PackLimit(12); got != 0 {
		t.Errorf("background mode: ceiling %d, want none (one job at a time)", got)
	}
	for text, want := range map[string]int{"slots = 4\n": 0, "slots = \"auto\"\n": 12, "": 12, "mode = \"observe\"\n": 12} {
		cfg, problems := Parse([]byte(text))
		if len(problems) != 0 {
			t.Errorf("%q: %v", text, problems)
		}
		if got := cfg.PackLimit(12); got != want {
			t.Errorf("%q: ceiling %d, want %d", text, got, want)
		}
	}
}
