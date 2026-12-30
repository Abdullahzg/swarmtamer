package actuate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

type members map[sample.ProcID]Info

func (m members) Lookup(id sample.ProcID) (Info, bool) {
	in, ok := m[id]
	return in, ok
}

func (m members) add(pid uint32, name string, cat detect.Category) sample.ProcID {
	id := sample.ProcID{PID: pid, Create: int64(pid) * 1000}
	m[id] = Info{ID: id, Name: name, Cat: cat}
	return id
}

const (
	selfPID   = 9000
	parentPID = 9001
	grandPID  = 9002
)

func rig(t *testing.T, o Options) (*Actuator, *Fake, members) {
	t.Helper()
	f := &Fake{OtherUser: map[uint32]bool{}, Gone: map[uint32]bool{}, Fail: map[Action]error{}}
	m := members{}
	o.Members, o.Backend = m, f
	o.Self, o.Ancestors = selfPID, []uint32{parentPID, grandPID}
	if o.Journal == "" {
		o.Journal = filepath.Join(t.TempDir(), JournalFile)
	}
	return New(o), f, m
}

// T-ACT-01: the choke point refuses a non-member pid, another user's process,
// a root, the harness, denylisted names and itself. A refusal means the
// operating system is never asked to do anything.
func TestChokePointRefuses(t *testing.T) {
	a, f, m := rig(t, Options{})

	work := m.add(100, "node.exe", detect.CatWork)
	job := m.add(101, "cargo", detect.CatJob)
	browser := m.add(102, "chrome.exe", detect.CatBrowser)
	root := m.add(110, "claude.exe", detect.CatRoot)
	harness := m.add(111, "node.exe", detect.CatHarness)
	mcp := m.add(112, "node.exe", detect.CatMCP)
	lsp := m.add(113, "gopls", detect.CatLSP)
	unknown := m.add(114, "thing", detect.Category(""))
	shell := m.add(120, "bash", detect.CatWork)
	in := m[shell]
	in.Interactive = true
	m[shell] = in
	observed := m.add(121, "ollama", detect.CatWork)
	in = m[observed]
	in.Observe = true
	m[observed] = in
	foreign := m.add(130, "python", detect.CatWork)
	f.OtherUser[130] = true
	self := m.add(selfPID, "worker", detect.CatWork)
	parent := m.add(parentPID, "worker", detect.CatWork)
	grand := m.add(grandPID, "worker", detect.CatWork)
	reused := sample.ProcID{PID: 100, Create: 1} // pid of a member, another process
	stranger := sample.ProcID{PID: 555, Create: 555000}

	cases := []struct {
		name string
		id   sample.ProcID
		want error
	}{
		{"work process", work, nil},
		{"gated job", job, nil},
		{"browser", browser, nil},
		{"pid that is not in any agent tree", stranger, ErrNotMember},
		{"member pid reused by another process", reused, ErrNotMember},
		{"pid zero", sample.ProcID{}, ErrSelf},
		{"another user's process", foreign, ErrOtherUser},
		{"agent root", root, ErrCategory},
		{"agent harness", harness, ErrCategory},
		{"mcp server", mcp, ErrCategory},
		{"language server", lsp, ErrCategory},
		{"process of unknown category", unknown, ErrCategory},
		{"interactive shell", shell, ErrInteractive},
		{"observe-only program", observed, ErrObserveOnly},
		{"the governor itself", self, ErrSelf},
		{"the governor's parent", parent, ErrSelf},
		{"the governor's grandparent", grand, ErrSelf},
	}
	for _, name := range []string{
		"csrss.exe", "lsass.exe", "svchost.exe", "explorer.exe", "dwm.exe", "System", "winlogon.exe",
		"WindowsTerminal.exe", "conhost.exe", "OpenConsole.exe", "wezterm-gui", "tmux", "sshd", "systemd", "init",
		"launchd", "gnome-terminal-server", `C:\Windows\System32\services.exe`, "/usr/lib/systemd/systemd",
		"swarmtamer.exe", "swarmtamer", "swt", "vmmemWSL", "Taskmgr.exe",
	} {
		pid := uint32(200 + len(cases))
		cases = append(cases, struct {
			name string
			id   sample.ProcID
			want error
		}{"denylisted name " + name, m.add(pid, name, detect.CatWork), ErrDenied})
	}

	for _, c := range cases {
		for _, act := range []Action{Lower, Freeze, Trim, Kill} {
			t.Run(c.name+"/"+act.String(), func(t *testing.T) {
				f.Reset()
				var err error
				switch act {
				case Lower:
					err = a.act(Lower, c.id, 0)
				case Freeze:
					err = a.FreezeTree([]sample.ProcID{c.id})[0].Err
				case Trim:
					err = a.act(Trim, c.id, 0)
				case Kill:
					err = a.Kill(c.id, KillReap)
				}
				if !errors.Is(err, c.want) {
					t.Fatalf("%s: got %v, want %v", act, err, c.want)
				}
				if c.want != nil {
					if calls := f.Calls(); len(calls) != 0 {
						t.Fatalf("refused, yet the operating system was asked: %+v", calls)
					}
					if a.Frozen(c.id) {
						t.Fatalf("refused, yet the journal lists it")
					}
					return
				}
				if calls := f.Calls(); len(calls) != 1 || calls[0].Action != act || calls[0].ID != c.id {
					t.Fatalf("want exactly one %s on %v, got %+v", act, c.id, calls)
				}
				if act == Freeze {
					a.ThawTree([]sample.ProcID{c.id})
				}
			})
		}
	}
	if left := f.AnySuspended(); len(left) != 0 {
		t.Fatalf("processes left frozen: %v", left)
	}
}

func TestOptInCategories(t *testing.T) {
	a, f, m := rig(t, Options{Also: []detect.Category{detect.CatMCP, detect.CatRoot, detect.CatHarness}})
	mcp := m.add(112, "node.exe", detect.CatMCP)
	lsp := m.add(113, "gopls", detect.CatLSP)
	root := m.add(110, "claude.exe", detect.CatRoot)
	harness := m.add(111, "node.exe", detect.CatHarness)
	if err := a.act(Lower, mcp, 0); err != nil {
		t.Fatalf("mcp was opted in: %v", err)
	}
	for name, id := range map[string]sample.ProcID{"lsp": lsp, "root": root, "harness": harness} {
		if err := a.act(Lower, id, 0); !errors.Is(err, ErrCategory) {
			t.Errorf("%s: got %v, want a refusal (root and harness can never be opted in)", name, err)
		}
	}
	if n := len(f.Calls()); n != 1 {
		t.Fatalf("want 1 action, got %d", n)
	}
}

// Safety rule S11: nothing is ended without the owner's opt-in or a person's
// confirmed reap.
func TestKillNeedsAReason(t *testing.T) {
	a, f, m := rig(t, Options{})
	job := m.add(100, "cargo", detect.CatJob)
	for _, why := range []KillReason{0, KillOnRed, 99} {
		if err := a.Kill(job, why); !errors.Is(err, ErrKill) {
			t.Fatalf("reason %d without kill_on_red: got %v, want a refusal", why, err)
		}
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("a refused kill reached the operating system: %+v", f.Calls())
	}
	if err := a.Kill(job, KillReap); err != nil || !f.Killed(job) {
		t.Fatalf("confirmed reap: err %v, killed %v", err, f.Killed(job))
	}

	b, g, n := rig(t, Options{KillOnRed: true})
	job = n.add(100, "cargo", detect.CatJob)
	root := n.add(110, "claude.exe", detect.CatRoot)
	if err := b.Kill(job, KillOnRed); err != nil || !g.Killed(job) {
		t.Fatalf("kill_on_red opted in: err %v, killed %v", err, g.Killed(job))
	}
	if err := b.Kill(root, KillOnRed); !errors.Is(err, ErrCategory) || g.Killed(root) {
		t.Fatalf("an agent root must never be ended: err %v", err)
	}
}

// Safety rule S12: the journal on disk names a process before it is frozen.
func TestFreezeIsJournaledFirst(t *testing.T) {
	a, f, m := rig(t, Options{})
	child := m.add(101, "rustc", detect.CatJob)
	parent := m.add(100, "cargo", detect.CatJob)
	root := m.add(110, "claude.exe", detect.CatRoot)

	seen := 0
	f.Before = func(c Call) {
		if c.Action != Freeze {
			return
		}
		seen++
		// A second reader, as a later command would be.
		for _, id := range []sample.ProcID{child, parent} {
			if !New(Options{Journal: a.o.Journal, Backend: &Fake{}, Self: selfPID}).Frozen(id) {
				t.Errorf("freezing %d: the journal on disk does not list %d yet", c.ID.PID, id.PID)
			}
		}
	}
	res := a.FreezeTree([]sample.ProcID{child, parent, root})
	if seen != 2 {
		t.Fatalf("want 2 freezes, got %d", seen)
	}
	if res[0].Err != nil || res[1].Err != nil || !errors.Is(res[2].Err, ErrCategory) {
		t.Fatalf("results: %+v", res)
	}
	if got := f.Did(Freeze); len(got) != 2 || got[0] != child || got[1] != parent {
		t.Fatalf("freeze order: %v, want child then parent", got)
	}
	if a.Frozen(root) {
		t.Fatal("the refused root is in the journal")
	}

	// Freezing again does not suspend a second time.
	a.FreezeTree([]sample.ProcID{child, parent})
	if f.SuspendCount(child) != 1 || f.SuspendCount(parent) != 1 {
		t.Fatalf("suspended twice: child %d, parent %d", f.SuspendCount(child), f.SuspendCount(parent))
	}

	a.ThawTree([]sample.ProcID{parent, child})
	if f.Suspended(child) || f.Suspended(parent) {
		t.Fatal("still frozen after thaw")
	}
	if _, err := os.Stat(a.o.Journal); !os.IsNotExist(err) {
		t.Fatalf("an empty journal must have no file (stat: %v)", err)
	}
}

func TestFreezeNeedsAJournal(t *testing.T) {
	dir := t.TempDir()
	a, f, m := rig(t, Options{Journal: filepath.Join(dir, "missing", JournalFile)})
	job := m.add(100, "cargo", detect.CatJob)
	res := a.FreezeTree([]sample.ProcID{job})
	if res[0].Err == nil || len(f.Calls()) != 0 || a.Frozen(job) {
		t.Fatalf("the journal could not be written, yet: err %v, calls %+v, frozen %v", res[0].Err, f.Calls(), a.Frozen(job))
	}
}

func TestFailedFreezeLeavesNoEntry(t *testing.T) {
	a, f, m := rig(t, Options{})
	job := m.add(100, "cargo", detect.CatJob)
	gone := m.add(101, "rustc", detect.CatJob)
	f.Gone[101] = true
	res := a.FreezeTree([]sample.ProcID{gone, job})
	if !errors.Is(res[0].Err, ErrGone) || res[1].Err != nil {
		t.Fatalf("results: %+v", res)
	}
	if a.Frozen(gone) || !a.Frozen(job) {
		t.Fatalf("journal: gone %v, job %v", a.Frozen(gone), a.Frozen(job))
	}
}

// Only what the governor froze is ever resumed.
func TestThawOnlyWhatWasFrozen(t *testing.T) {
	a, f, m := rig(t, Options{})
	job := m.add(100, "cargo", detect.CatJob)
	if err := a.act(Thaw, job, 0); !errors.Is(err, ErrNotFrozen) {
		t.Fatalf("got %v, want ErrNotFrozen", err)
	}
	if res := a.ThawTree([]sample.ProcID{job}); res[0].Err != nil {
		t.Fatalf("thawing a running process is a no-op, got %v", res[0].Err)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("a process that was never frozen was resumed: %+v", f.Calls())
	}
	if err := a.Trim(job); !errors.Is(err, ErrNotFrozen) {
		t.Fatalf("trim of a running process: got %v, want ErrNotFrozen", err)
	}
}

// A process that left the tracker (its agent was closed) while frozen can
// still be thawed, and a later governor thaws what an earlier one froze.
func TestThawAllAcrossGovernors(t *testing.T) {
	a, f, m := rig(t, Options{})
	parent := m.add(100, "cargo", detect.CatJob)
	child := m.add(101, "rustc", detect.CatJob)
	other := m.add(300, "pytest", detect.CatJob)
	a.FreezeTree([]sample.ProcID{child, parent, other})
	delete(m, parent)
	delete(m, child)
	delete(m, other)
	f.Gone[300] = true
	f.Reset()

	// The first governor is gone; a new one opens the same journal.
	b := New(Options{Journal: a.o.Journal, Backend: f, Self: selfPID})
	if got := len(b.FrozenIDs()); got != 3 {
		t.Fatalf("journal read back: %d entries, want 3", got)
	}
	n, errs := b.ThawAll()
	if n != 3 || len(errs) != 0 {
		t.Fatalf("thawed %d, errors %v", n, errs)
	}
	if got := f.Did(Thaw); len(got) != 2 || got[0] != parent || got[1] != child {
		t.Fatalf("thaw order %v, want parent (older) before child", got)
	}
	if f.Suspended(parent) || f.Suspended(child) || len(b.FrozenIDs()) != 0 {
		t.Fatalf("left frozen: %v, journal %v", f.AnySuspended(), b.FrozenIDs())
	}
	if _, err := os.Stat(a.o.Journal); !os.IsNotExist(err) {
		t.Fatalf("the journal file should be gone (stat: %v)", err)
	}
}

// T-CHA-04 for the journal: a damaged file still gives up its processes.
func TestDamagedJournalStillThaws(t *testing.T) {
	path := filepath.Join(t.TempDir(), JournalFile)
	whole := `{"v":1,"frozen":[{"pid":100,"create":100000,"name":"cargo","at":5},{"pid":101,"create":101000,"name":"rustc","at":5}]}`
	for name, text := range map[string]string{
		"cut short":     whole[:len(whole)-30],
		"junk appended": whole + "\x00\x00garbage{{{",
		"not json":      "pid 100 was frozen",
		"empty":         "",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			f := &Fake{}
			a := New(Options{Journal: path, Backend: f, Self: selfPID})
			if _, errs := a.ThawAll(); len(errs) != 0 {
				t.Fatalf("thaw: %v", errs)
			}
			want := 0
			if strings.Contains(text, `"pid":100,"create":100000`) {
				want = 1
			}
			got := 0
			for _, id := range f.Did(Thaw) {
				if id == (sample.ProcID{PID: 100, Create: 100000}) {
					got++
				}
			}
			if got != want {
				t.Fatalf("pid 100 thawed %d times, want %d (calls %+v)", got, want, f.Calls())
			}
		})
	}
}

// T-CHA-01 at the unit level: a command that finds a journal and no governor
// thaws; one that finds a live governor leaves the journal alone.
func TestRecover(t *testing.T) {
	dir := t.TempDir()
	journal, lock := filepath.Join(dir, JournalFile), filepath.Join(dir, ipc.LockFile)

	if n, errs, _ := Recover(journal, lock); n != 0 || errs != nil {
		t.Fatalf("no journal: got %d, %v", n, errs)
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatal("with no journal the lock file must not even be touched")
	}

	// Entries for processes that cannot exist (the pids are above what either
	// system hands out): the real back end finds them gone, which counts as
	// thawed.
	text := `{"v":1,"frozen":[{"pid":2147483632,"create":1,"name":"a"},{"pid":2147483636,"create":2,"name":"b"}]}`
	if err := os.WriteFile(journal, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := ipc.Lock(lock)
	if err != nil {
		t.Fatal(err)
	}
	if n, _, _ := Recover(journal, lock); n != 0 {
		t.Fatalf("a governor holds the lock: recovered %d, want 0", n)
	}
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("the live governor's journal was removed: %v", err)
	}
	held.Close()

	n, errs, note := Recover(journal, lock)
	if n != 2 || len(errs) != 0 || note != "" {
		t.Fatalf("dead governor: recovered %d, errors %v", n, errs)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("journal still there after recovery (stat: %v)", err)
	}
}

func TestLowerIsDoneOnce(t *testing.T) {
	a, f, m := rig(t, Options{Idle: true})
	work := m.add(100, "node.exe", detect.CatWork)
	root := m.add(110, "claude.exe", detect.CatRoot)
	for i := 0; i < 3; i++ {
		if err := a.Lower(work); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Lower(root); !errors.Is(err, ErrCategory) {
		t.Fatalf("root: got %v", err)
	}
	if err := a.Lower(root); err != nil {
		t.Fatalf("asking again is silent, got %v", err)
	}
	calls := f.Calls()
	if len(calls) != 1 || !calls[0].Idle || f.Lowered(root) {
		t.Fatalf("calls: %+v", calls)
	}
	a.Forget(func(sample.ProcID) bool { return false })
	if err := a.Lower(work); err != nil || len(f.Calls()) != 2 {
		t.Fatalf("after Forget the process is lowered again: err %v, calls %d", err, len(f.Calls()))
	}
}
