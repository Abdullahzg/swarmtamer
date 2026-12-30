package ui

import (
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/state"
)

func fullMachine() *state.Snapshot {
	s := &state.Snapshot{Level: state.Yellow}
	s.Host = state.Host{OS: "windows", NumCPU: 12, UptimeSecs: 34*86400 + 500}
	s.Mem = state.Mem{Total: 16 << 30, Avail: 2 << 30, UsedPct: 87.5, Kernel: 4608 << 20, KernelFixed: 2304 << 20}
	s.Agents = []state.Agent{{N: 1, Name: "vscode", Kind: "ide", Mem: 1 << 30}, {N: 2, Name: "claude-code", Kind: "cli", Mem: 512 << 20}}
	s.Others = []state.Other{{Name: "NVIDIA Share", Procs: 1, Mem: 1229 << 20}, {Name: "msedge", Procs: 14, Mem: 922 << 20}}
	s.OtherMem, s.OtherProcs = 5632<<20, 203
	return s
}

// On a full machine the agents are often the smaller part. The audit says
// where the rest is: other programs by name, and the system's own memory,
// which no list of processes shows.
func TestDoctorSaysWhereTheMemoryIs(t *testing.T) {
	doc := Doctor(fullMachine(), DoctorInfo{}, Options{})
	for _, want := range []string{
		"up 34 days\n",
		"Where the memory is\n",
		"  agents (2)                             1.50 GB\n",
		"  other programs (203 processes)         5.50 GB\n",
		"      NVIDIA Share                       1.20 GB\n",
		"      msedge (14)                        0.90 GB\n",
		"  Windows itself                         4.50 GB   (2.25 GB of it can never be moved out of memory)\n",
		"  available                              2.00 GB\n",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("doctor does not say %q:\n%s", want, doc)
		}
	}
	if i, j := strings.Index(doc, "Where the memory is"), strings.Index(doc, "Agents (2)"); i < 0 || j < i {
		t.Errorf("the memory picture must come before the list of agents:\n%s", doc)
	}

	// A governor that looks at one process tree only (a test, a cage) knows
	// none of this, and the audit then says nothing rather than zeros.
	scoped := &state.Snapshot{Level: state.Green, Mem: state.Mem{Total: 2 << 30, Avail: 1 << 30, Budget: true}}
	if doc := Doctor(scoped, DoctorInfo{}, Options{}); strings.Contains(doc, "Where the memory is") || strings.Contains(doc, ", up ") {
		t.Errorf("a snapshot with no machine-wide figures:\n%s", doc)
	}

	// Linux names its kernel; a system whose own memory is not known leaves
	// the line out.
	lin := fullMachine()
	lin.Host.OS, lin.Mem.KernelFixed = "linux", 0
	if doc := Doctor(lin, DoctorInfo{}, Options{}); !strings.Contains(doc, "  the Linux kernel                       4.50 GB\n") {
		t.Errorf("linux:\n%s", doc)
	}
	mac := fullMachine()
	mac.Host.OS, mac.Mem.Kernel, mac.Mem.KernelFixed = "darwin", 0, 0
	if doc := Doctor(mac, DoctorInfo{}, Options{}); strings.Contains(doc, "itself") || !strings.Contains(doc, "other programs (203 processes)") {
		t.Errorf("no kernel figure:\n%s", doc)
	}
}

func TestUpText(t *testing.T) {
	for secs, want := range map[int64]string{0: "", 3599: "", 3600: "1 hour", 7199: "1 hour", 7 * 3600: "7 hours", 47 * 3600: "47 hours", 2 * 86400: "2 days", 34*86400 + 500: "34 days"} {
		if got := upText(secs); got != want {
			t.Errorf("%d s: %q, want %q", secs, got, want)
		}
	}
}

// The advice about the system's own memory appears only when that memory is
// far above normal, and says the one thing that helps.
func TestKernelProblem(t *testing.T) {
	got := KernelProblem(fullMachine())
	for _, want := range []string{"Windows itself holds 4.5 GB", "2.2 GB of that can never be moved out", "driver has been leaking", "(it has been running for 34 days)", "Restarting the computer gives it back; closing programs does not."} {
		if !strings.Contains(got, want) {
			t.Errorf("the advice does not say %q: %s", want, got)
		}
	}
	// A normal machine: about half a gigabyte fixed on 16 GB.
	normal := fullMachine()
	normal.Mem.Kernel, normal.Mem.KernelFixed = 1300<<20, 500<<20
	if got := KernelProblem(normal); got != "" {
		t.Errorf("a normal machine gets advice: %s", got)
	}
	// Large in bytes but a normal share of a very large machine.
	big := fullMachine()
	big.Mem.Total, big.Mem.KernelFixed = 128<<30, 3<<30
	if got := KernelProblem(big); got != "" {
		t.Errorf("3 GB fixed on a 128 GB machine gets advice: %s", got)
	}
	// A large share of a tiny machine, but under 1 GB: not worth a restart.
	tiny := fullMachine()
	tiny.Mem.Total, tiny.Mem.KernelFixed = 4<<30, 900<<20
	if got := KernelProblem(tiny); got != "" {
		t.Errorf("900 MB fixed gets advice: %s", got)
	}
	// A memory budget is not a machine.
	budget := fullMachine()
	budget.Mem.Budget = true
	if got := KernelProblem(budget); got != "" {
		t.Errorf("a budget gets advice: %s", got)
	}
	// Uptime unknown: no guess about it.
	noUp := fullMachine()
	noUp.Host.UptimeSecs, noUp.Host.OS = 0, "linux"
	if got := KernelProblem(noUp); strings.Contains(got, "running for") || !strings.HasPrefix(got, "The Linux kernel holds") {
		t.Errorf("uptime unknown: %s", got)
	}
}
