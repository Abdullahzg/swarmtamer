// Package actuate is the only code in the product that changes another
// process: lowering its priority, freezing it, thawing it, trimming its
// working set or ending it. Everything goes through one function (act), which
// refuses unless every rule of safety rule S10 holds. Nothing else in the
// repository may call the operating system to do any of these things.
package actuate

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// Action is something the governor can do to a process.
type Action int

const (
	Lower  Action = iota + 1 // lower CPU and I/O priority
	Freeze                   // suspend
	Thaw                     // resume
	Trim                     // release the working set of a frozen process (Windows)
	Kill                     // end the process
)

func (a Action) String() string {
	switch a {
	case Lower:
		return "lower priority"
	case Freeze:
		return "freeze"
	case Thaw:
		return "thaw"
	case Trim:
		return "trim"
	case Kill:
		return "kill"
	}
	return "unknown action"
}

// KillReason says why a process is to be ended. There is no kill without one
// (safety rule S11).
type KillReason int

const (
	// KillOnRed: memory is critically low and the owner turned kill_on_red on.
	KillOnRed KillReason = iota + 1
	// KillReap: a person ran `reap` and confirmed the list.
	KillReap
)

// Reasons the choke point says no. Each is its own error so tests and the
// event log can tell them apart.
var (
	ErrSelf        = errors.New("refused: the governor never acts on itself or on the programs that started it")
	ErrNotMember   = errors.New("refused: not a process of a tracked agent")
	ErrCategory    = errors.New("refused: only work, job and browser processes are acted on")
	ErrInteractive = errors.New("refused: a shell a person is typing in")
	ErrObserveOnly = errors.New("refused: this program is shown but never governed")
	ErrDenied      = errors.New("refused: a system process, a terminal or the governor's own program")
	ErrOtherUser   = errors.New("refused: the process belongs to another user or runs with more rights")
	ErrStale       = errors.New("refused: the process id now belongs to a different process")
	ErrKill        = errors.New("refused: ending a process needs kill_on_red or a confirmed reap")
	ErrNotFrozen   = errors.New("refused: not frozen by the governor")
	ErrGone        = errors.New("the process has exited")
	ErrUnsupported = errors.New("not supported on this system")
)

// Info is what the choke point must know about a process before touching it.
type Info struct {
	ID          sample.ProcID
	Name        string // executable name
	Cat         detect.Category
	Interactive bool // a shell a person types in
	Observe     bool // its agent is observe-only (local model runners, the WSL VM)
}

// Members answers "is this process part of a tracked agent tree, and what is
// it?". The daemon passes its tracker.
type Members interface {
	Lookup(id sample.ProcID) (Info, bool)
}

// Backend is the operating system. Every call must check, on the handle it
// acts through, that the process still has the start stamp in id, and answer
// ErrStale or ErrGone when it does not. Only tests supply their own.
type Backend interface {
	SameUser(id sample.ProcID) (bool, error)
	Lower(id sample.ProcID, idle bool) error
	Freeze(id sample.ProcID) error
	Thaw(id sample.ProcID) error
	Trim(id sample.ProcID) error
	Kill(id sample.ProcID) error
}

// Options configures an Actuator.
type Options struct {
	Members Members
	// Journal is the freeze journal file. Empty keeps the journal in memory.
	Journal string
	// KillOnRed is the owner's opt-in (config kill_on_red).
	KillOnRed bool
	// Idle uses the lowest priority instead of "below normal" (mode background).
	Idle bool
	// Also lists categories beyond work, job and browser that may be acted on
	// (an explicit opt-in for mcp or lsp). Root and harness can never be added.
	Also []detect.Category

	// Backend replaces the operating system (tests only).
	Backend Backend
	// Self and Ancestors replace this process and its real ancestors (tests
	// only). Zero means the real ones.
	Self      uint32
	Ancestors []uint32
}

// Actuator is the choke point.
type Actuator struct {
	o       Options
	be      Backend
	protect map[uint32]bool
	journal *journal

	mu      sync.Mutex
	lowered map[sample.ProcID]struct{}
}

// New returns an actuator. An existing journal file is loaded, so what an
// earlier governor froze can be thawed by this one.
func New(o Options) *Actuator {
	a := &Actuator{o: o, be: o.Backend, protect: map[uint32]bool{}, lowered: map[sample.ProcID]struct{}{}}
	if a.be == nil {
		a.be = osBackend{}
	}
	self, anc := o.Self, o.Ancestors
	if self == 0 {
		self, anc = uint32(os.Getpid()), ipc.Ancestors(64)
	}
	a.protect[self] = true
	for _, pid := range anc {
		a.protect[pid] = true
	}
	a.journal = openJournal(o.Journal)
	return a
}

// denied are executables nothing is ever done to, whatever tree they are in:
// the operating system's own processes, the terminals people type in, and
// the governor itself.
var denied = map[string]bool{brand.Name: true, brand.Alias: true}

func init() {
	for _, n := range strings.Fields(`
		system registry idle smss csrss wininit winlogon services lsass lsaiso svchost dwm explorer fontdrvhost
		sihost taskhostw ctfmon searchhost startmenuexperiencehost shellexperiencehost runtimebroker dllhost
		spoolsv audiodg msmpeng nissrv securityhealthservice memcompression vmmem vmmemwsl vmwp wslservice wsl
		wslhost wslrelay conhost openconsole windowsterminal wt cmder conemu conemu64 conemuc conemuc64 mintty
		alacritty wezterm wezterm-gui kitty hyper tabby warp iterm2 terminal gnome-terminal gnome-terminal-server
		konsole xterm tilix foot tmux screen zellij sshd ssh-agent login sudo su doas systemd systemd-journald
		systemd-logind systemd-udevd init launchd kernel_task windowserver loginwindow dbus-daemon dbus-broker
		xorg xwayland gnome-shell kwin_wayland kwin_x11 plasmashell gdm sddm lightdm polkitd networkmanager
		taskmgr procexp procexp64`) {
		denied[n] = true
	}
}

func exeName(name string) string {
	n := strings.ToLower(name)
	if i := strings.LastIndexAny(n, `/\`); i >= 0 {
		n = n[i+1:]
	}
	return strings.TrimSuffix(n, ".exe")
}

// Denied reports whether an executable is on the list nothing is ever done to.
func Denied(name string) bool { return denied[exeName(name)] }

// allowed is every rule that needs no call to the operating system. It is
// the heart of safety rule S10 and what T-ACT-01 tests.
func (a *Actuator) allowed(act Action, id sample.ProcID, why KillReason) (Info, error) {
	if id.PID == 0 || a.protect[id.PID] {
		return Info{}, ErrSelf
	}
	if act == Thaw {
		// Only what the journal lists is ever resumed, and all of it can be,
		// tracked or not: nothing stays frozen (S12), and nothing that
		// suspended itself on purpose is woken by us.
		e, ok := a.journal.get(id)
		if !ok {
			return Info{}, ErrNotFrozen
		}
		return Info{ID: id, Name: e.Name}, nil
	}
	if a.o.Members == nil {
		return Info{}, ErrNotMember
	}
	in, ok := a.o.Members.Lookup(id)
	if !ok || in.ID != id {
		return Info{}, ErrNotMember
	}
	switch {
	case Denied(in.Name):
		return in, ErrDenied
	case in.Observe:
		return in, ErrObserveOnly
	case in.Interactive:
		return in, ErrInteractive
	}
	switch in.Cat {
	case detect.CatWork, detect.CatJob, detect.CatBrowser:
	case detect.CatMCP, detect.CatLSP:
		opted := false
		for _, c := range a.o.Also {
			opted = opted || c == in.Cat
		}
		if !opted {
			return in, ErrCategory
		}
	default: // root, harness and anything not yet known
		return in, ErrCategory
	}
	if act == Kill {
		switch {
		case why == KillOnRed && a.o.KillOnRed:
		case why == KillReap:
		default:
			return in, ErrKill
		}
	}
	return in, nil
}

// act is the single choke point: every action on another process passes
// through here and nowhere else.
func (a *Actuator) act(act Action, id sample.ProcID, why KillReason) error {
	if _, err := a.allowed(act, id, why); err != nil {
		return err
	}
	same, err := a.be.SameUser(id)
	if err != nil {
		return err
	}
	if !same {
		return ErrOtherUser
	}
	switch act {
	case Lower:
		return a.be.Lower(id, a.o.Idle)
	case Freeze:
		return a.be.Freeze(id)
	case Thaw:
		return a.be.Thaw(id)
	case Trim:
		return a.be.Trim(id)
	case Kill:
		return a.be.Kill(id)
	}
	return fmt.Errorf("unknown action %d", act)
}

// SetIdle switches between "below normal" and the lowest priority (mode
// background). Work that was already lowered is lowered again at the new
// class the next time it is asked for.
func (a *Actuator) SetIdle(idle bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.o.Idle != idle {
		a.o.Idle = idle
		a.lowered = map[sample.ProcID]struct{}{}
	}
}

// Check says whether the rules would allow the action, without doing it and
// without asking the operating system.
func (a *Actuator) Check(act Action, id sample.ProcID, why KillReason) error {
	_, err := a.allowed(act, id, why)
	return err
}

// Lower lowers the priority of one work process. It is done once per process:
// asking again costs nothing, whatever the first answer was.
func (a *Actuator) Lower(id sample.ProcID) error {
	a.mu.Lock()
	_, done := a.lowered[id]
	a.lowered[id] = struct{}{}
	a.mu.Unlock()
	if done {
		return nil
	}
	return a.act(Lower, id, 0)
}

// Remembered is how many processes the actuator keeps a note about. The
// governor clears out the dead ones (Forget) on a timer and whenever this
// number is far above the number of processes it tracks.
func (a *Actuator) Remembered() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.lowered)
}

// Forget drops what is remembered about processes that no longer exist.
func (a *Actuator) Forget(alive func(id sample.ProcID) bool) {
	a.mu.Lock()
	for id := range a.lowered {
		if !alive(id) {
			delete(a.lowered, id)
		}
	}
	a.mu.Unlock()
}

// Result is what happened to one process of a tree.
type Result struct {
	ID  sample.ProcID
	Err error
}

// FreezeTree suspends the given processes in order (the caller passes
// children before parents). Every process that passes the rules is written to
// the freeze journal before the first one is suspended (safety rule S12). A
// process the journal already lists is left alone: suspending twice would
// need resuming twice.
func (a *Actuator) FreezeTree(ids []sample.ProcID) []Result {
	out := make([]Result, len(ids))
	todo := make([]bool, len(ids))
	var entries []Entry
	now := time.Now().Unix()
	for i, id := range ids {
		out[i].ID = id
		if a.Frozen(id) {
			continue
		}
		in, err := a.allowed(Freeze, id, 0)
		if err != nil {
			out[i].Err = err
			continue
		}
		todo[i] = true
		entries = append(entries, Entry{PID: id.PID, Create: id.Create, Name: in.Name, At: now})
	}
	if len(entries) == 0 {
		return out
	}
	if err := a.journal.add(entries); err != nil {
		// No record, no freeze.
		for i := range out {
			if todo[i] {
				out[i].Err = fmt.Errorf("the freeze journal could not be written: %w", err)
			}
		}
		return out
	}
	var undo []sample.ProcID
	for i := range out {
		if !todo[i] {
			continue
		}
		if err := a.act(Freeze, out[i].ID, 0); err != nil {
			out[i].Err = err
			undo = append(undo, out[i].ID)
		}
	}
	a.journal.remove(undo)
	return out
}

// ThawTree resumes the given processes in order (the caller passes parents
// before children) and takes them out of the journal. A process that has
// exited, or that the journal does not list, counts as thawed.
func (a *Actuator) ThawTree(ids []sample.ProcID) []Result {
	out := make([]Result, len(ids))
	var done []sample.ProcID
	for i, id := range ids {
		out[i].ID = id
		err := a.act(Thaw, id, 0)
		switch {
		case errors.Is(err, ErrNotFrozen):
			err = nil
		case err == nil, errors.Is(err, ErrGone), errors.Is(err, ErrStale):
			err = nil
			done = append(done, id)
		}
		out[i].Err = err
	}
	a.journal.remove(done)
	return out
}

// Frozen reports whether the journal lists the process as frozen.
func (a *Actuator) Frozen(id sample.ProcID) bool {
	_, ok := a.journal.get(id)
	return ok
}

// FrozenIDs lists what the journal holds, oldest process first.
func (a *Actuator) FrozenIDs() []sample.ProcID {
	es := a.journal.entries()
	ids := make([]sample.ProcID, len(es))
	for i, e := range es {
		ids[i] = sample.ProcID{PID: e.PID, Create: e.Create}
	}
	return ids
}

// FrozenCount is how many processes the journal lists.
func (a *Actuator) FrozenCount() int { return a.journal.len() }

// Entries lists the journal, oldest process first.
func (a *Actuator) Entries() []Entry { return a.journal.entries() }

// ThawAll resumes everything in the journal, whatever the tracker knows, the
// oldest process first (a parent is older than its children). A stopping,
// crashing or stuck governor calls it, and so does `thaw --all`. It returns
// how many processes it resumed (or found gone) and what it could not resume.
func (a *Actuator) ThawAll() (int, []error) {
	n := 0
	var errs []error
	for _, r := range a.ThawTree(a.FrozenIDs()) {
		if r.Err != nil {
			errs = append(errs, fmt.Errorf("pid %d: %w", r.ID.PID, r.Err))
			continue
		}
		n++
	}
	return n, errs
}

// Trim releases the working set of a frozen process so the ones still
// running can use the memory. Only a process in the journal is trimmed.
func (a *Actuator) Trim(id sample.ProcID) error {
	if !a.Frozen(id) {
		return ErrNotFrozen
	}
	return a.act(Trim, id, 0)
}

// Kill ends one process. why must be a reason the rules accept.
func (a *Actuator) Kill(id sample.ProcID, why KillReason) error {
	err := a.act(Kill, id, why)
	if err == nil || errors.Is(err, ErrGone) {
		a.journal.remove([]sample.ProcID{id})
	}
	return err
}

// Recover thaws what a governor that is no longer running left frozen. Every
// command calls it before anything else. The check that nothing needs doing
// is one file lookup. lockPath is the governor's lock file: while a governor
// holds it the journal is that governor's business.
//
// It returns how many processes it resumed (or found gone), what it could not
// resume, and a sentence for the log when the journal itself was damaged.
func Recover(journalPath, lockPath string) (int, []error, string) {
	if st, err := os.Stat(journalPath); err != nil || st.Size() == 0 {
		return 0, nil, ""
	}
	lock, err := ipc.Lock(lockPath)
	if err != nil {
		return 0, nil, ""
	}
	defer lock.Close()
	a := New(Options{Journal: journalPath})
	note := a.Repair()
	n, errs := a.ThawAll()
	return n, errs, note
}

// Repair puts a damaged journal file back in order (see journal.repair) and
// returns a sentence for the log, "" when the file was sound. The governor
// calls it when it starts.
func (a *Actuator) Repair() string { return a.journal.repair() }
