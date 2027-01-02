package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
)

// Arms that put another program in front of every heavy job. Each of them
// reads the machine's free memory from /proc/meminfo, which knows nothing of
// a cage, so they run behind `boxview`: what they read there is the cage.
// The plain arms run with the settings the program ships with. The "-set"
// arms are set by hand for this box by someone who knows how large a job is.
const (
	ArmHeavyq       = "heavyq"
	ArmHeavyqSet    = "heavyq-set"
	ArmLoadguard    = "loadguard"
	ArmLoadguardSet = "loadguard-set"
)

func isRival(arm string) bool {
	return arm == ArmHeavyq || arm == ArmHeavyqSet || arm == ArmLoadguard || arm == ArmLoadguardSet
}

func gateOf(arm string) string {
	if isRival(arm) {
		return "wrap"
	}
	return arm
}

// rivalArgs wraps the swarm's command line for one of these arms. Everything
// the other program writes goes to the run's own folder.
func rivalArgs(s *rig.Session, arm string, row Row, swarm []string) ([]string, error) {
	dir := os.Getenv(brand.Env("RIVALS"))
	home := filepath.Join(s.Dir, "other")
	conf := filepath.Join(home, "config", "heavyq")
	if err := os.MkdirAll(conf, 0o755); err != nil {
		return nil, err
	}
	env := []string{"env", "HOME=" + home, "TMPDIR=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "HEAVYQ_DIR=" + filepath.Join(home, "queue")}
	var wrap, exe string
	switch arm {
	case ArmHeavyq, ArmHeavyqSet:
		// What its own Claude Code hook turns a heavy command into.
		exe = filepath.Join(dir, "heavyq")
		wrap = exe + " 4 --max-wait 300s --"
		if arm == ArmHeavyqSet {
			text := fmt.Sprintf("[queue]\npoll = \"500ms\"\nhold_for = \"2s\"\n\n[local]\nheavy_slots = 4\njob_mb = %d\nreserve_mb = %d\n", row.JobMB, row.CageMB*15/100)
			if err := os.WriteFile(filepath.Join(conf, "config.toml"), []byte(text), 0o644); err != nil {
				return nil, err
			}
		}
	default:
		// What its own Claude Code hook tells the agent to run instead.
		exe = filepath.Join(dir, "loadguard")
		wrap = exe + " run --"
		if arm == ArmLoadguardSet {
			env = append(env, "LOADGUARD_SLOTS=4", fmt.Sprintf("LOADGUARD_MIN_FREE_PCT=%d", row.JobMB*100/row.CageMB+15))
		}
	}
	if _, err := os.Stat(exe); err != nil || strings.Contains(exe, " ") {
		return nil, fmt.Errorf("%s is not there (%s must name the folder with the other programs)", exe, brand.Env("RIVALS"))
	}
	out := append([]string{s.SimExe, "boxview", "--file", filepath.Join(home, "meminfo"), "--run", s.Run, "--"}, env...)
	return append(append(out, swarm...), "--wrap", wrap), nil
}
