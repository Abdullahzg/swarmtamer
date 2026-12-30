//go:build windows

package actuate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// memoryPriority asks the system for a process's memory priority: 5 is
// normal, 4 below normal, 2 low, 1 very low.
func memoryPriority(t *testing.T, pid uint32) uint32 {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		t.Fatalf("open %d: %v", pid, err)
	}
	defer windows.CloseHandle(h)
	v, err := getMemoryPriority(h)
	if err != nil {
		t.Fatalf("memory priority of %d: %v", pid, err)
	}
	return v
}

// Windows, spec 5.5 (P1): work processes get a lower memory priority along
// with the lower CPU priority, so under pressure the system takes their
// pages back before those of the programs the user is looking at. It is
// lowered once, never raised, and the process keeps running.
func TestRealMemoryPriority(t *testing.T) {
	lower := func(t *testing.T, tk *ticker, idle bool) {
		t.Helper()
		m := members{tk.id: Info{ID: tk.id, Name: filepath.Base(os.Args[0]), Cat: detect.CatWork}}
		a := New(Options{Members: m, Journal: filepath.Join(t.TempDir(), JournalFile), Idle: idle})
		if err := a.Lower(tk.id); err != nil {
			t.Fatalf("lower: %v", err)
		}
	}
	for _, c := range []struct {
		name  string
		idle  bool
		class string
		mem   uint32
	}{
		{"balanced: below normal", false, "below normal", 4},
		{"background mode: low", true, "idle", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			tk := startTicker(t)
			before := memoryPriority(t, tk.id.PID)
			if before != 5 {
				t.Logf("the test itself runs at memory priority %d, not 5", before)
			}
			lower(t, tk, c.idle)
			if p := priority(t, tk.id.PID); p != c.class {
				t.Errorf("CPU priority %s, want %s", p, c.class)
			}
			if got, want := memoryPriority(t, tk.id.PID), min(before, c.mem); got != want {
				t.Errorf("memory priority %d after lowering, want %d (it was %d)", got, want, before)
			}
			tk.waitTicking(t, "after lowering")
		})
	}
	// A process that someone already put at a low CPU priority still gets
	// the memory side.
	t.Run("already at low CPU priority", func(t *testing.T) {
		tk := startTicker(t)
		h, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION, false, tk.id.PID)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		if err := windows.SetPriorityClass(h, windows.IDLE_PRIORITY_CLASS); err != nil {
			t.Fatal(err)
		}
		before := memoryPriority(t, tk.id.PID)
		lower(t, tk, false)
		if p := priority(t, tk.id.PID); p != "idle" {
			t.Errorf("CPU priority %s: lowering must not raise it from idle", p)
		}
		if got, want := memoryPriority(t, tk.id.PID), min(before, 4); got != want {
			t.Errorf("memory priority %d, want %d", got, want)
		}
	})
	// One that is lower already is left where it is.
	t.Run("never raised", func(t *testing.T) {
		tk := startTicker(t)
		h, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, tk.id.PID)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		if err := setMemoryPriority(h, 1); err != nil {
			t.Fatal(err)
		}
		lower(t, tk, false)
		if got := memoryPriority(t, tk.id.PID); got != 1 {
			t.Errorf("memory priority %d: a process at very low (1) was raised", got)
		}
	})
}

func priority(t *testing.T, pid uint32) string {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		t.Fatalf("open %d: %v", pid, err)
	}
	defer windows.CloseHandle(h)
	c, err := windows.GetPriorityClass(h)
	if err != nil {
		t.Fatalf("priority of %d: %v", pid, err)
	}
	switch c {
	case windows.NORMAL_PRIORITY_CLASS:
		return "normal"
	case windows.BELOW_NORMAL_PRIORITY_CLASS:
		return "below normal"
	case windows.IDLE_PRIORITY_CLASS:
		return "idle"
	}
	return fmt.Sprintf("class 0x%x", c)
}

// otherUsersProcess picks a process that belongs to the system account.
func otherUsersProcess(snap *sample.Snapshot) (*sample.Proc, string) {
	for i := range snap.Procs {
		switch strings.ToLower(snap.Procs[i].Name) {
		case "winlogon.exe", "services.exe", "wininit.exe", "lsass.exe", "csrss.exe":
			return &snap.Procs[i], ""
		}
	}
	return nil, "no system process in the process list"
}
