package bench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/rig"
)

func sideRows() []Row {
	var all []Row
	all = append(all, rows(ArmNone, 4, []int{14, 14, 12}, 20)...)
	all = append(all, rows(ArmHook, 4, []int{0, 0, 0}, 65)...)
	all = append(all, rows(ArmLoadguard, 4, []int{0, 0, 0}, 119)...)
	all = append(all, rows(ArmHeavyq, 4, []int{0, 0, 0}, 131)...)
	all = append(all, rows(ArmHeavyqSet, 4, []int{0, 1, 1}, 60)...)
	all = append(all, rows(ArmLoadguardSet, 4, []int{3, 2, 5}, 40)...)
	return all
}

// The comparison tells what the rows say, the lost jobs and the line that
// beats us included, and leaves out the arm that does not count.
func TestSideBySide(t *testing.T) {
	if got := SideBySide(nil); got != "Not measured yet.\n" {
		t.Errorf("no rows: %q", got)
	}
	got := SideBySide(sideRows())
	for _, want := range []string{
		"(the middle one of 3 runs)",
		"| **swarmtamer** | **66 s** |",
		"0.1.0, as shipped | 120 s |",
		"v0.5.2, as shipped | 132 s |",
		"| heavyq v0.5.2, set by hand for this job size | 61 s, 2 of 48 jobs lost |",
		"| nothing in front of the jobs | 21 s, 40 of 48 jobs lost |",
		"all three finished every job.** swarmtamer needed the least time: 45% to 50% less at 4 agents.",
		"**heavyq set by hand was a little faster than swarmtamer at every size** (2 of 48 jobs lost at 4 agents).",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the text does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "41 s") {
		t.Errorf("the arm that does not count is shown:\n%s", got)
	}
}

// No sentence claims what the rows do not show.
func TestSideBySideClaimsOnlyWhatTheRowsShow(t *testing.T) {
	slower := sideRows()
	for i := range slower {
		if slower[i].Arm == ArmLoadguard {
			slower[i].WallS = 60
		}
	}
	if got := SideBySide(slower); strings.Contains(got, "least time") || !strings.Contains(got, "all three finished every job") {
		t.Errorf("a faster program in the rows:\n%s", got)
	}
	losing := sideRows()
	for i := range losing {
		if losing[i].Arm == ArmHook {
			losing[i].Completed--
			losing[i].Failed++
		}
	}
	if got := SideBySide(losing); strings.Contains(got, "all three finished") || !strings.Contains(got, "3 of 48 jobs lost") {
		t.Errorf("jobs lost behind swarmtamer:\n%s", got)
	}
	behind := sideRows()
	for i := range behind {
		if behind[i].Arm == ArmHeavyqSet {
			behind[i].WallS = 90
		}
	}
	if got := SideBySide(behind); strings.Contains(got, "a little faster") {
		t.Errorf("heavyq set by hand is slower in the rows:\n%s", got)
	}
}

func TestSideBySideTable(t *testing.T) {
	got := SideBySideTable(sideRows())
	if !strings.Contains(got, "| 4 | swarmtamer | 48 of 48 | 66 s |") || !strings.Contains(got, "| 4 | nothing | 8 of 48 | 21 s |") || strings.Contains(got, "agent-loadguard, set by hand") {
		t.Errorf("table:\n%s", got)
	}
	// The benchmark's own summary does not call another program "no governor".
	if got := Summary(sideRows()); strings.Count(got, "| no governor |") != 1 || !strings.Contains(got, "| heavyq, as shipped |") {
		t.Errorf("summary:\n%s", got)
	}
}

// Another program is put in front of the jobs the way its own hook does it,
// behind the view of the box, and never when it is not there.
func TestRivalArgs(t *testing.T) {
	dir := t.TempDir()
	if strings.Contains(dir, " ") {
		t.Skip("the temp folder's name has a space")
	}
	t.Setenv("SWARMTAMER_RIVALS", dir)
	s := &rig.Session{Dir: t.TempDir(), SimExe: "sim", Run: "r1"}
	row := Row{CageMB: 3328, JobMB: 780}
	if _, err := rivalArgs(s, ArmHeavyq, row, []string{"sim", "swarm"}); err == nil {
		t.Error("a program that is not there was accepted")
	}
	for _, exe := range []string{"heavyq", "loadguard"} {
		if err := os.WriteFile(filepath.Join(dir, exe), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for arm, want := range map[string]string{
		ArmHeavyq:       filepath.Join(dir, "heavyq") + " 4 --max-wait 300s --",
		ArmLoadguard:    filepath.Join(dir, "loadguard") + " run --",
		ArmLoadguardSet: filepath.Join(dir, "loadguard") + " run --",
		ArmHeavyqSet:    filepath.Join(dir, "heavyq") + " 4 --max-wait 300s --",
	} {
		conf := filepath.Join(s.Dir, "other", "config", "heavyq", "config.toml")
		os.Remove(conf)
		got, err := rivalArgs(s, arm, row, []string{"sim", "swarm"})
		if err != nil {
			t.Fatal(err)
		}
		if got[0] != "sim" || got[1] != "boxview" || got[len(got)-2] != "--wrap" || got[len(got)-1] != want || gateOf(arm) != "wrap" {
			t.Errorf("%s: %q", arm, got)
		}
		// Only the arm that is set by hand gets settings.
		if _, err := os.Stat(conf); (err == nil) != (arm == ArmHeavyqSet) {
			t.Errorf("%s: settings file: %v", arm, err)
		}
		if set := strings.Contains(strings.Join(got, " "), "LOADGUARD_"); set != (arm == ArmLoadguardSet) {
			t.Errorf("%s: settings in the environment: %v", arm, set)
		}
	}
	if gateOf(ArmHook) != ArmHook || gateOf(ArmNone) != ArmNone {
		t.Error("the benchmark's own arms changed")
	}
}
