package rig

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// The 05:39 incident: inside WSL a 386 MB test cage was allowed with the
// Windows host only 686 MB above its watchdog line, and the host then moved
// under the line during the test. Inside WSL the VM itself also takes memory
// from the host while a test runs, so the margin there must be wider.
func TestSmallCageKeepsAWiderMarginInsideWSL(t *testing.T) {
	host := &HostReading{AvailMB: 2257, TotalMB: 15710}
	room := host.AvailMB - host.LineMB() // 686, as on the night
	if room != 686 {
		t.Fatalf("test setup: room is %d", room)
	}

	// The exact reading of the incident: no cage at all.
	mb, why := SmallCageMB(Headroom{AvailMB: host.AvailMB, RoomMB: room, Note: "the Windows host", Host: host}, 640)
	if mb != 0 || !strings.Contains(why, "the Windows host") {
		t.Errorf("inside WSL with %d MB of room: cage %d MB (%q), want a refusal that names the host", room, mb, why)
	}

	// With real room the wanted size is granted, and never more than the
	// room minus the margin.
	if mb, _ := SmallCageMB(Headroom{AvailMB: 3400, RoomMB: 1829, Note: "the Windows host", Host: host}, 640); mb != 640 {
		t.Errorf("inside WSL with 1829 MB of room: cage %d MB, want 640", mb)
	}
	if mb, _ := SmallCageMB(Headroom{AvailMB: 2700, RoomMB: 1129, Note: "the Windows host", Host: host}, 640); mb != min(640, 1129-wslCageMarginMB) {
		t.Errorf("inside WSL with 1129 MB of room: cage %d MB, want %d", mb, min(640, 1129-wslCageMarginMB))
	}

	// On a machine that is its own host the margin stays as it was.
	if mb, _ := SmallCageMB(Headroom{AvailMB: 2257, RoomMB: 686, Note: "this machine"}, 640); mb != 686-cageMarginMB {
		t.Errorf("outside WSL with 686 MB of room: cage %d MB, want %d", mb, 686-cageMarginMB)
	}
	// And too little room is refused everywhere.
	if mb, why := SmallCageMB(Headroom{AvailMB: 1900, RoomMB: 329, Note: "this machine"}, 640); mb != 0 || why == "" {
		t.Errorf("329 MB of room: cage %d MB (%q), want a refusal", mb, why)
	}
}

// A functional cage is never sized past the room that is left, whatever is
// asked for.
func TestSmallCageNeverExceedsTheRoom(t *testing.T) {
	for room := 0; room <= 4000; room += 37 {
		for _, host := range []*HostReading{nil, {AvailMB: room + 1571, TotalMB: 15710}} {
			h := Headroom{AvailMB: room + 1571, RoomMB: room, Host: host}
			mb, why := SmallCageMB(h, 1024)
			margin := cageMarginMB
			if host != nil {
				margin = wslCageMarginMB
			}
			switch {
			case mb == 0 && why == "":
				t.Fatalf("room %d: refused without a reason", room)
			case mb != 0 && (mb > room-margin || mb < 192 || mb > 1024):
				t.Fatalf("room %d (WSL %v): cage %d MB breaks the margin of %d MB", room, host != nil, mb, margin)
			}
		}
	}
}

// Safety rules S1 and S2 for stress runs and for the one capacity test: no
// start under 6 GB available, the stress cage leaves 3.5 GB and stops at
// 5 GB, the capacity cage leaves 2.5 GB, and no cage is ever above 6 GB.
func TestStressAndCapacityCageRules(t *testing.T) {
	for _, c := range []struct {
		avail, want, stress, capacity int
	}{
		{6143, 5000, 0, 0}, // one MB short: both refuse
		{2200, 300, 0, 0},  // this laptop on a busy day
		{6144, 5000, 2644, 3644},
		{6144, 1000, 1000, 3644}, // a smaller stress cage is fine
		{8000, 0, 4500, 5500},
		{9000, 9999, 5120, 6144}, // the stress bound and the hard maximum
		{14000, 0, 5120, 6144},
	} {
		h := Headroom{AvailMB: c.avail, RoomMB: c.avail - 1571, Note: "this machine"}
		got, why := StressCageMB(h, c.want)
		if got != c.stress || (got == 0) != (why != "") {
			t.Errorf("stress cage with %d MB available, %d wanted: %d MB (%q), want %d", c.avail, c.want, got, why, c.stress)
		}
		got, why = CapacityCageMB(h)
		if got != c.capacity || (got == 0) != (why != "") {
			t.Errorf("capacity cage with %d MB available: %d MB (%q), want %d", c.avail, got, why, c.capacity)
		}
		if got > CageHardMaxMB || (got > 0 && c.avail-got < CapacityHostKeepMB) {
			t.Errorf("capacity cage of %d MB with %d MB available breaks rule S1", got, c.avail)
		}
	}
}

// Safety rule S8 on 2026-12-29: a `top --tree` started by a test that then
// timed out ran on for 35 minutes, and six "nothing left behind" checks
// passed while it did. On Windows its run label is only in its environment,
// which the check cannot read, so nothing counted it as ours.
func TestSurvivorsIncludeACommandItsTestLeftBehind(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bin")
	exe := filepath.Join(bin, brand.Name+".exe")
	other := filepath.Join(t.TempDir(), "installed", brand.Name+".exe")
	proc := func(pid, ppid uint32, create int64, path, cmdline string) sample.Proc {
		return sample.Proc{PID: pid, PPID: ppid, Create: create, Name: filepath.Base(path), Path: path, Cmdline: cmdline}
	}
	// Pids no real process of this test run can have.
	const base = 5000001
	snap := &sample.Snapshot{Procs: []sample.Proc{
		proc(base, 1, 100, "shell", "shell"),
		proc(base+1, base+901, 200, exe, exe+" top --tree"),                                                        // the stray of that day: its parent is gone
		proc(base+2, base, 200, exe, exe+" top"),                                                                   // someone trying the build in a terminal
		proc(base+3, base+902, 200, exe, exe+" daemon"),                                                            // a governor with no run label: maybe the owner's
		proc(base+4, base+903, 200, other, other+" top --tree"),                                                    // an installed copy, not this repository's
		proc(base+5, base, 50, exe, exe+" run -- make"),                                                            // its parent's pid now belongs to a younger process
		{PID: base + 6, PPID: base + 904, Create: 200, Name: brand.Name + ".exe", Cmdline: `"` + exe + `" status`}, // no path known
		proc(base+7, base+905, 200, exe, exe+" daemon --run que1-120000-1"),                                        // a test's governor: ours by its label
		proc(base+8, base+906, 200, filepath.Join(bin, "notours.exe"), "top"),                                      // another program in the same folder
	}}
	got := map[uint32]bool{}
	for _, p := range survivors(snap, bin) {
		got[p.PID] = true
	}
	want := map[uint32]bool{base + 1: true, base + 5: true, base + 6: true, base + 7: true}
	for i := uint32(base); i <= base+8; i++ {
		if got[i] != want[i] {
			t.Errorf("process %d (%s): counted as left behind = %v, want %v", i-base, snap.Procs[i-base].Cmdline, got[i], want[i])
		}
	}
	// Without a known bin folder (the program runs outside the repository)
	// only labelled processes count, as before.
	for _, p := range survivors(snap, "") {
		if p.PID != base+7 {
			t.Errorf("with no bin folder, process %d (%s) was counted as left behind", p.PID-base, p.Cmdline)
		}
	}
	// A process the caller says may stay is never counted.
	for _, p := range survivors(snap, bin, base+1) {
		if p.PID == base+1 {
			t.Error("a kept process was counted as left behind")
		}
	}
}
