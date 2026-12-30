package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// The governor lowers the priority of work. A governor that is started from
// inside such work (a build script that calls `run`, say) inherits the lowered
// priority from its parent, and would then be the first thing to starve when
// the machine is busy. It must put itself back to normal.
func TestGovernorDoesNotKeepAnInheritedLowPriority(t *testing.T) {
	const env = "SWARMTAMER_PRIO_CHILD"
	if mode := os.Getenv(env); mode != "" {
		if mode == "fix" {
			normalPriority()
		}
		c, _ := windows.GetPriorityClass(windows.CurrentProcess())
		fmt.Printf("prio=0x%x\n", c)
		return
	}
	child := func(mode string) string {
		t.Helper()
		c := exec.Command(os.Args[0], "-test.run=^TestGovernorDoesNotKeepAnInheritedLowPriority$")
		c.Env = append(os.Environ(), env+"="+mode)
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.BELOW_NORMAL_PRIORITY_CLASS}
		out, err := c.Output()
		if err != nil {
			t.Fatalf("child: %v\n%s", err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "prio=") {
				return strings.TrimSpace(line)
			}
		}
		t.Fatalf("child printed no priority:\n%s", out)
		return ""
	}
	if got := child("as-is"); got != fmt.Sprintf("prio=0x%x", windows.BELOW_NORMAL_PRIORITY_CLASS) {
		t.Fatalf("control: a child started below normal reports %s; the test cannot see inherited priority", got)
	}
	if got := child("fix"); got != fmt.Sprintf("prio=0x%x", windows.NORMAL_PRIORITY_CLASS) {
		t.Fatalf("after normalPriority the process reports %s, want normal (0x%x)", got, windows.NORMAL_PRIORITY_CLASS)
	}
}
