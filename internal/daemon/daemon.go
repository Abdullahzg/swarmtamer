// Package daemon is the governor process: one loop that samples the machine,
// keeps the agent trees, runs the queue and publishes the state, plus a small
// local HTTP surface the commands talk to.
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/collect"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/govern"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/overlay"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Options configures a daemon.
type Options struct {
	Paths    config.Paths
	Cfg      config.Config
	Problems []string // config problems, shown by doctor
	// BudgetMB replaces the machine's memory with a fixed budget: total is the
	// budget and available is the budget minus what the tracked trees use.
	// Tests and the benchmark use it so a small cage behaves like a small PC.
	BudgetMB int
	// ScopeRoot limits tracking to one process tree.
	ScopeRoot uint32
	// Stay keeps the daemon up when nothing is happening.
	Stay    bool
	Sampler sample.Sampler
	Log     io.Writer
	// Heartbeat, when set, is a file a test keeps fresh. The daemon exits when
	// it goes stale, so a governor under test can never be left behind.
	Heartbeat string
	// Moved, when set, reports that this program's own files are now kept in
	// another folder than Paths (on Windows `setup` moves them out of AppData
	// once; see config.Legacy). A governor that stayed behind in the old
	// folder would be a second governor beside the one every new command
	// talks to, so it stops, and the next command starts one in the right
	// place.
	Moved func() bool
	// Backend replaces the operating system for every action on a process.
	// Tests with an invented process table use actuate.Fake.
	Backend actuate.Backend
	// Settle replaces the 5 s waits of the pressure ladder and of recovery
	// (level step-down, the calm stretch before thawing, the gap between
	// thaws). Tests use it to run in less time.
	Settle time.Duration
	// Threads replaces the number of processor threads, which is the ceiling
	// for heavy jobs of a measured size. Zero asks the system. Tests set it so
	// that they do not depend on the machine they run on.
	Threads int
	// TurnQuiet replaces the time after which an open turn that nobody closed
	// is forgotten (turnQuiet). Tests use it to run in less time.
	TurnQuiet time.Duration
	// GPU replaces the reader of the machine's graphics cards. Tests use it
	// with invented cards.
	GPU *gpu.Source
}

func (d *Daemon) threads() int {
	if d.o.Threads > 0 {
		return d.o.Threads
	}
	return runtime.NumCPU()
}

// heartbeatStale is how old the test heartbeat may get (safety rule S7).
const heartbeatStale = 15 * time.Second

// movedEvery is how often the governor looks whether its files have moved.
const movedEvery = 2 * time.Second

// ErrAlreadyRunning means another daemon holds the lock.
var ErrAlreadyRunning = errors.New("the governor is already running")

type ticket struct {
	id       int
	req      ipc.AcquireReq
	done     chan struct{} // closed when admitted or dropped
	closed   bool
	attached int       // streams waiting on it
	parkedAt time.Time // set while nobody waits on a parked ticket
	agent    sample.ProcID
	bindPID  uint32
	runner   uint32
	adopted  bool
	root     sample.ProcID
	cands    map[sample.ProcID]time.Time
	// admitClock is the process clock's reading when the ticket was let
	// through. The command it stands for starts after that instant.
	admitClock int64
}

func (t *ticket) finish() {
	if !t.closed {
		t.closed = true
		close(t.done)
	}
}

type subagent struct {
	id, typ string
	started time.Time
}

type session struct {
	id      string
	agent   sample.ProcID
	cwd     string
	started time.Time
	subs    map[string]*subagent
	// turn is true while the agent works on a prompt: from the prompt, or the
	// first heavy command or subagent we hear of, until the agent says it has
	// finished its answer. The model thinks on a server, so in between the
	// agent's own processes may burn nothing at all.
	turn bool
	// told is true once the session itself has reported a turn's start or
	// end. A turn of a session that never has (an older set of hooks, another
	// agent tool) is only inferred from its commands.
	told bool
	// heard is when the session last gave a sign of life: one of its hooks
	// ran, or its processes used the processor.
	heard time.Time
}

// turnQuiet is how long an open turn may give no sign of life before it is
// forgotten. The end of a turn does not always reach us (the user pressed Esc,
// the connection to the model broke), and an agent must not read "working"
// for hours after that. It is longer than the longest wait for a slot.
const turnQuiet = 10 * time.Minute

// inferredShare shortens that time for a turn we only inferred from a command
// or a subagent, in a session that has never reported a turn itself (an older
// set of hooks, a governor started in the middle of a turn). Such a turn has
// no end we can count on, so it is forgotten after turnQuiet/inferredShare
// (100 s) without a sign of life.
const inferredShare = 6

// turnBusyCPU is the processor use (percent of one core, over all of an
// agent's processes) from which an agent counts as showing a sign of life.
const turnBusyCPU = 1.0

// turnQuiet is the quiet time after which a session's open turn is forgotten.
func (d *Daemon) turnQuiet(s *session) time.Duration {
	q := turnQuiet
	if d.o.TurnQuiet > 0 {
		q = d.o.TurnQuiet
	}
	if !s.told {
		q /= inferredShare
	}
	return q
}

// inTurn notes that a session is in the middle of a turn. The caller holds the
// lock.
func (d *Daemon) inTurn(s *session) {
	if s == nil {
		return
	}
	if !s.turn {
		d.fastTill = time.Now().Add(2 * time.Second) // whoever watches sees it at once
	}
	s.turn, s.heard = true, time.Now()
}

// closeTurns forgets the turns that nobody closed: the session has been
// silent, has no command queued or running, and its agent's processes have
// been still for turnQuiet. The caller holds the lock.
func (d *Daemon) closeTurns(now time.Time) {
	var working map[string]bool
	for _, s := range d.sessions {
		if !s.turn {
			continue
		}
		if working == nil {
			working = map[string]bool{}
			for _, tk := range d.tickets {
				working[tk.req.Session] = true
			}
		}
		alive := working[s.id]
		if a := d.tracker.AgentByRoot(s.agent); a != nil && !alive {
			var cpu float64
			for _, m := range a.Members {
				cpu += m.CPUPct
			}
			alive = cpu >= turnBusyCPU
		}
		switch quiet := d.turnQuiet(s); {
		case alive:
			s.heard = now
		case now.Sub(s.heard) > quiet:
			s.turn = false
			d.event(ipc.Event{Kind: "turn-end", Session: s.id, Note: "no sign of life for " + quiet.String()})
		}
	}
}

// Daemon is the running governor.
type Daemon struct {
	o   Options
	cfg config.Config

	// gpu reads the graphics cards for the views, and only when a view asks:
	// nothing is governed by them. Nil when the setting `gpu` is off or the
	// governor runs on a made-up budget instead of the machine.
	gpu *gpu.Source

	mu       sync.Mutex
	sampler  sample.Sampler
	tracker  *detect.Tracker
	engine   *govern.Engine
	ladder   govern.Ladder
	th       govern.Thresholds
	total    uint64
	last     *sample.Snapshot
	avail    uint64
	level    govern.Level
	tickets  map[int]*ticket
	sessions map[string]*session
	// off are the chats the governor was turned off for, by their agent's
	// root process; offMissed is since when one of them has not been seen.
	off       map[sample.ProcID]bool
	offMissed map[sample.ProcID]time.Time
	events    []ipc.Event
	started   time.Time
	lastBusy  time.Time
	tickMs    float64
	hz        int
	selfCPU   time.Duration
	selfAt    time.Time
	selfPct   float64
	selfRSS   uint64
	fastTill  time.Time
	// lastWalk is when the whole process table was last read; walks and
	// glances count the two kinds of look (see glance).
	lastWalk time.Time
	walks    uint64
	glances  uint64
	// watchTill: someone asked for the state lately (top, status), so the
	// processes are read every second.
	watchTill time.Time
	// busy is the time the loop has spent working since busyAt; busyPct is
	// that as a share of the time between the last two publishes.
	busy    time.Duration
	busyAt  time.Time
	busyPct float64

	// Governing (govern.go).
	act        *actuate.Actuator
	freezer    *govern.Freezer
	light      map[sample.ProcID]*lightUnit // work trees that are not jobs, by their top process
	lightSeq   int
	hot        map[sample.ProcID]time.Time // trees over the CPU threshold, since when
	refused    map[sample.ProcID]time.Time // processes the system would not let us freeze: retry after
	noFreeze   map[int]time.Time           // units nothing of which could be frozen: retry after
	holdOff    time.Time                   // no freezing before this (`thaw --all`)
	held       map[sample.ProcID]*heldMem  // memory frozen processes gave up and will take back
	heldLinger time.Duration               // how long a thawed process is given to take it back
	owed       uint64                      // what frozen processes will take back when they run
	returning  uint64                      // what just-thawed processes are still taking back
	availEff   uint64                      // available memory minus both: what new work may use
	lastForget time.Time
	// outcomes is what the governor did to jobs that are already gone, kept
	// for a short while: a tool's own "finished" report can arrive after the
	// governor has seen the job's processes exit.
	outcomes map[toolKey]outcome
	sig      govern.Signals // the reading the level was last worked out from
	lastPass atomic.Int64   // wall clock of the latest pass, for watchStuck

	kick    chan struct{}
	stop    chan string
	lock    *os.File
	srv     *ipc.Server
	evFile  *os.File
	evBytes int64
	lastPub time.Time
	lastEst time.Time
	// overlayOn is whether the stream overlay page is installed, as of the
	// latest publish; its data is only worked out while it is.
	overlayOn atomic.Bool
}

func (d *Daemon) logf(format string, a ...any) {
	if d.o.Log != nil {
		fmt.Fprintf(d.o.Log, time.Now().Format("2006-01-02 15:04:05 ")+format+"\n", a...)
	}
}

// Run holds the daemon lock, serves until asked to stop, and cleans up.
func Run(o Options) error {
	normalPriority()
	d, err := New(o)
	if err != nil {
		return err
	}
	return d.Serve()
}

// Stop asks a serving daemon to exit.
func (d *Daemon) Stop(reason string) { d.requestStop(reason) }

// Sizes reports how many entries each of the daemon's own tables holds.
// They must not grow with the number of processes that have come and gone.
func (d *Daemon) Sizes() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := map[string]int{
		"tickets": len(d.tickets), "sessions": len(d.sessions), "events": len(d.events), "light": len(d.light), "hot": len(d.hot),
		"refused": len(d.refused), "noFreeze": len(d.noFreeze), "held": len(d.held), "tracked": d.tracker.MemberCount(),
		"outcomes": len(d.outcomes),
	}
	if d.act != nil {
		m["lowered"] = d.act.Remembered()
	}
	return m
}

// Tick samples and runs one pass right now, on the caller's goroutine. Tests
// use it to avoid waiting for the next timer tick.
func (d *Daemon) Tick() {
	snap, err := d.sampler.Sample()
	if err != nil {
		return
	}
	d.mu.Lock()
	d.tick(snap)
	d.mu.Unlock()
}

// New takes the daemon lock, reads the machine once and starts listening.
func New(o Options) (*Daemon, error) {
	if err := o.Paths.EnsureState(); err != nil {
		return nil, err
	}
	lock, err := ipc.Lock(o.Paths.File(ipc.LockFile))
	if err != nil {
		return nil, ErrAlreadyRunning
	}
	d := &Daemon{o: o, cfg: o.Cfg, sampler: o.Sampler, tickets: map[int]*ticket{}, sessions: map[string]*session{},
		kick: make(chan struct{}, 1), stop: make(chan string, 1), started: time.Now(), lastBusy: time.Now(), lock: lock}
	if err := d.init(); err != nil {
		lock.Close()
		return nil, err
	}
	switch {
	case o.GPU != nil:
		d.gpu = o.GPU
	case o.Cfg.GPU && o.BudgetMB == 0 && o.Sampler == nil:
		// The real cards go with the real process table: a governor on a
		// made-up budget or an invented table (tests) does not read them.
		d.gpu = gpu.NewSource()
	}
	return d, nil
}

func (d *Daemon) init() error {
	o := d.o
	if d.sampler == nil {
		d.sampler = sample.New()
	}
	d.tracker = detect.NewTracker(detect.Options{Extra: d.cfg.Signatures(), ScopeRoot: o.ScopeRoot,
		Cwd: d.sampler.Cwd, Self: uint32(os.Getpid())})

	first, err := d.sampler.Sample()
	if err != nil {
		return fmt.Errorf("cannot read the process table: %w", err)
	}
	d.total = first.Mem.Total
	if o.BudgetMB > 0 {
		d.total = uint64(o.BudgetMB) << 20
	}
	d.th = d.cfg.Levels(d.total)
	if o.BudgetMB > 0 {
		// A budget has no commit charge or stall information of its own.
		d.th.OrangeCommitPct, d.th.RedCommitPct, d.th.OrangePSISome, d.th.RedPSIFull = 0, 0, 0, 0
	}
	d.ladder = govern.Ladder{Th: d.th, Hold: o.Settle}
	est := govern.NewEstimates()
	for _, p := range o.Problems {
		d.logf("%s", p)
	}
	d.loadOff()
	if path := o.Paths.File("estimates.json"); true {
		if b, err := os.ReadFile(path); err == nil {
			if loaded, err := govern.LoadEstimates(b); err == nil {
				est = loaded
			} else {
				// Out of the way, so the next start is clean; kept, so the
				// damage can be looked at.
				kept := "; the damaged file is kept as estimates.json.damaged"
				if ipc.RetryFS(func() error { return os.Rename(path, path+".damaged") }) != nil {
					os.Remove(path)
					kept = ""
				}
				d.logf("estimates.json was unreadable and is ignored (%v)%s", err, kept)
			}
		}
	}
	ec := govern.DefaultEngineConfig(d.total, d.th)
	ec.Slots = d.cfg.SlotCount(d.total)
	ec.Pack = d.cfg.PackLimit(d.threads())
	ec.FloorMB = int(d.th.AdmitFloor >> 20)
	ec.SoftGrace = time.Duration(d.cfg.SoftGraceSecs) * time.Second
	ec.MaxWait = time.Duration(d.cfg.MaxWaitSecs) * time.Second
	ec.ServerWarm = time.Duration(d.cfg.ServerWarmSecs) * time.Second
	d.engine = govern.NewEngine(ec, est)
	d.openEvents()
	d.initGovern()
	d.mu.Lock()
	d.tick(first)
	d.mu.Unlock()

	l, ep, err := ipc.Listen(o.Paths)
	if err != nil {
		return err
	}
	d.srv = ipc.NewServer(l, ep)
	d.srv.OnPanic = d.crashed
	d.routes(d.srv)
	go d.srv.Serve()
	if err := ipc.WriteEndpoint(o.Paths, ep); err != nil {
		d.srv.Close(0)
		return err
	}
	d.logf("started: pid %d, %s %s, %d slots, measured jobs by memory fit up to %d, budget %d MB, scope %d", os.Getpid(), ep.Network, ep.Addr, ec.Slots, ec.Pack, o.BudgetMB, o.ScopeRoot)
	d.event(ipc.Event{Kind: "start", Note: fmt.Sprintf("version %s, %d slots", ipc.Version(), ec.Slots)})
	return nil
}

// Serve runs the loop until the daemon is asked to stop, then cleans up.
func (d *Daemon) Serve() error {
	o := d.o
	defer d.lock.Close()
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, stopSignals...)
	defer signal.Stop(sig)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-sig:
			d.requestStop("signal")
		case <-done:
		}
	}()
	go d.watchStuck(done)
	d.overlayOn.Store(overlay.Installed(o.Paths.State))

	reason := d.loop()

	// Nothing stays frozen once the governor is not there to thaw it (S12).
	d.mu.Lock()
	d.thawEverything(time.Now(), "the governor is stopping")
	d.mu.Unlock()

	ipc.RemoveEndpoint(o.Paths)
	// Nobody waits on a daemon that is going away: every queued ticket is
	// dropped, which its waiter reads as "go ahead" (fail-open).
	d.mu.Lock()
	for id, tk := range d.tickets {
		d.engine.Cancel(id)
		tk.finish()
	}
	d.mu.Unlock()
	d.srv.Close(time.Second)
	d.mu.Lock()
	d.saveEstimates(true)
	d.event(ipc.Event{Kind: "stop", Note: reason})
	d.mu.Unlock()
	ipc.RetryFS(func() error { return os.Remove(o.Paths.File("state.json")) })
	if d.evFile != nil {
		d.evFile.Close()
	}
	d.logf("stopped: %s", reason)
	return nil
}

// crashed is where a panic in a request handler ends up. A handler may have
// died holding the lock, so nothing here can be trusted to still work: write
// down what happened and leave. Every caller fails open on a dead daemon and
// the next heavy command starts a fresh one.
//
// One thing is still tried: thawing what is frozen (safety rule S12). The
// choke point has its own locks, so this works even if the daemon's lock is
// held by the code that died. If it does not finish in two seconds the
// process leaves anyway: the journal stays on disk and the next command of
// any kind thaws from it.
func (d *Daemon) crashed(v any) {
	stack := debug.Stack()
	d.logf("crashed: %v\n%s", v, stack)
	if d.o.Log == nil {
		fmt.Fprintf(os.Stderr, "%s: the governor crashed: %v\n%s", brand.Name, v, stack)
	}
	if d.act != nil && d.act.FrozenCount() > 0 {
		done := make(chan int, 1)
		go func() {
			n, _ := d.act.ThawAll()
			done <- n
		}()
		select {
		case n := <-done:
			d.logf("thawed %d processes before leaving", n)
		case <-time.After(2 * time.Second):
			d.logf("could not thaw in time; the next command will")
		}
	}
	os.Exit(2)
}

func (d *Daemon) requestStop(reason string) {
	select {
	case d.stop <- reason:
	default:
	}
}

// kickNow asks the loop for a fresh sample right away.
func (d *Daemon) kickNow() {
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

const (
	fastTick = 250 * time.Millisecond
	minTick  = 100 * time.Millisecond
)

func (d *Daemon) loop() string {
	defer func() {
		if v := recover(); v != nil {
			d.crashed(v) // thaws, logs and exits
		}
	}()
	timer := time.NewTimer(fastTick)
	defer timer.Stop()
	lastSample := time.Now()
	lastMoved := lastSample
	for {
		asked := false
		select {
		case reason := <-d.stop:
			return reason
		case <-d.kick:
			asked = true
			if wait := minTick - time.Since(lastSample); wait > 0 {
				time.Sleep(wait)
			}
		case <-timer.C:
		}
		start := time.Now()
		lastSample = start
		if d.o.Heartbeat != "" {
			if st, err := os.Stat(d.o.Heartbeat); err != nil || start.Sub(st.ModTime()) > heartbeatStale {
				return "the test that started this governor is gone"
			}
		}
		if d.o.Moved != nil && start.Sub(lastMoved) >= movedEvery {
			lastMoved = start
			if d.o.Moved() {
				return "its files are in another folder now; the next command starts a governor there"
			}
		}
		// Whoever asked for a look gets a full one. Otherwise, when there is
		// nothing to act on, memory alone is read and the rest waits.
		if !asked {
			if every, ok := d.glance(start); ok {
				d.worked(time.Since(start))
				timer.Reset(max(every-time.Since(start), 20*time.Millisecond))
				continue
			}
		}
		snap, err := d.sampler.Sample()
		if err != nil {
			d.logf("sample failed: %v", err)
			timer.Reset(time.Second)
			continue
		}
		d.mu.Lock()
		d.tick(snap)
		interval := govern.SampleInterval(d.level)
		if start.Before(d.fastTill) || d.engine.Queued() > 0 {
			interval = fastTick
		}
		d.hz = int(time.Second / interval)
		var pub, page []byte
		if start.Sub(d.lastPub) >= time.Second {
			d.lastPub = start
			if !d.busyAt.IsZero() && start.After(d.busyAt) {
				d.busyPct = 100 * float64(d.busy) / float64(start.Sub(d.busyAt))
			}
			d.busy, d.busyAt = 0, start
			// The graphics cards are not read for this: the state file gets
			// what the last view asked for, while that is still recent.
			view := d.snapshot(detect.ViewOptions{Home: collect.Home(), ShowArgs: d.cfg.ShowArgs, GPU: d.gpu.Latest(gpuKeep)})
			pub, _ = json.Marshal(view)
			if d.overlayOn.Load() {
				page = overlay.Data(view)
			}
		}
		d.saveEstimates(false)
		idle := !d.o.Stay && d.cfg.IdleExitSecs > 0 && start.Sub(d.lastBusy) > time.Duration(d.cfg.IdleExitSecs)*time.Second
		took := time.Since(start)
		d.tickMs = 0.8*d.tickMs + 0.2*float64(took.Microseconds())/1000
		d.mu.Unlock()
		if pub != nil {
			d.publish(pub, page)
		}
		d.worked(time.Since(start))
		if idle {
			return "nothing to govern"
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(max(interval-time.Since(start), 20*time.Millisecond))
	}
}

// publish writes the state file and, while the stream overlay page is
// installed, the page's data. Whether the page is there is looked up here,
// outside the lock, so the data starts with the publish after the page appears
// and stops with the one after it is removed.
func (d *Daemon) publish(b, page []byte) {
	tmp := d.o.Paths.File("state.json.tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		if os.Rename(tmp, d.o.Paths.File("state.json")) != nil {
			os.Remove(tmp)
		}
	}
	on := overlay.Installed(d.o.Paths.State)
	was := d.overlayOn.Swap(on)
	switch {
	case on && page != nil:
		overlay.WriteData(d.o.Paths.State, page)
	case was && !on:
		// A write can land just after the page was removed; this takes it away.
		os.Remove(d.o.Paths.File(overlay.DataFile))
	}
}

func (d *Daemon) saveEstimates(force bool) {
	now := time.Now()
	if !force && now.Sub(d.lastEst) < 30*time.Second {
		return
	}
	d.lastEst = now
	if !d.engine.Est.Dirty() {
		return
	}
	if b, err := d.engine.Est.Marshal(); err == nil {
		tmp := d.o.Paths.File("estimates.json.tmp")
		if os.WriteFile(tmp, b, 0o600) == nil {
			move := func() error { return os.Rename(tmp, d.o.Paths.File("estimates.json")) }
			var err error
			if force {
				err = ipc.RetryFS(move) // last chance: the daemon is stopping
			} else {
				err = move()
			}
			if err != nil {
				os.Remove(tmp)
			}
		}
	}
}

// worked adds to the loop's own stopwatch. The operating system's count of
// the governor's CPU time moves in steps of a clock tick (15.6 ms on
// Windows), which is three or four whole looks: for the same work it has read
// anything from 0.00% to 1.2% of a core. The stopwatch is exact. It covers
// the loop, which is the whole steady cost: reading, deciding, publishing.
// For that work it can only overstate, because time spent waiting for the
// disk or the processor counts too. Requests are answered outside the loop
// and are not in it.
func (d *Daemon) worked(took time.Duration) {
	d.mu.Lock()
	d.busy += took
	d.mu.Unlock()
}

// How often the whole process table is read when there is nothing to act on:
// no command queued, running or frozen, and nobody watching.
const (
	calmWalk   = 2 * time.Second // GREEN
	yellowWalk = time.Second     // YELLOW
	// watching is how long a request for the state counts as someone looking.
	watching = 3 * time.Second
	// While someone looks at a view the graphics cards are read, at most
	// this often. The state the governor writes for itself shows the last
	// look for as long as gpuKeep.
	gpuFresh = 900 * time.Millisecond
	gpuKeep  = 10 * time.Second
	// How long a view waits for the cards. A sleeping card takes a second
	// or two to answer, so the first look waits for it, but well under the
	// three seconds a view gives the governor to answer. After that the last
	// reading stands in while a new one is under way.
	gpuFirst = 2 * time.Second
	gpuNext  = 250 * time.Millisecond
)

// glance is the cheap look. Reading the whole process table is nearly all the
// governor costs (about 4 ms a time on a desktop with 400 processes), and
// below ORANGE with no command queued, running or frozen, nothing is done
// with the table that cannot wait a moment. So memory alone is read at the
// level's rate (once a second in GREEN, four times in YELLOW), and the table
// every two seconds in GREEN and every second in YELLOW. A reading that
// changes the level, a hook, a command or someone watching brings the full
// look back at once. ok reports that the glance was enough; every is then
// the time until the next look.
func (d *Daemon) glance(now time.Time) (every time.Duration, ok bool) {
	d.mu.Lock()
	level := d.level
	walk := time.Duration(0)
	switch {
	case d.o.BudgetMB > 0:
		// The reading comes from the processes themselves.
	case level == govern.Yellow:
		walk = yellowWalk
	case level == govern.Green && !now.Before(d.watchTill) && !d.overlayOn.Load():
		// Nobody is looking: no view asked lately, and no stream overlay
		// page is reloading its data every second.
		walk = calmWalk
	}
	every = govern.SampleInterval(level)
	ok = walk > 0 && now.Sub(d.lastWalk) < walk-every/2 && !now.Before(d.fastTill) &&
		d.returning == 0 && len(d.tickets) == 0 && d.act.FrozenCount() == 0
	d.mu.Unlock()
	if !ok {
		return 0, false
	}
	mem, err := d.sampler.Memory()
	if err != nil {
		return 0, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.glances++
	d.readLevel(now, collect.SignalsOf(mem))
	return every, d.level == level
}

// tick folds one sample into everything. The caller holds the lock.
func (d *Daemon) tick(snap *sample.Snapshot) {
	now := snap.At
	d.last = snap
	d.lastWalk = now
	d.walks++
	d.tracker.Update(snap)
	d.applyOff(now)
	d.sampler.Track(d.tracker.TrackedIDs())

	sig := collect.SignalsOf(snap.Mem)
	if d.o.BudgetMB > 0 {
		used := d.tracker.TotalMem()
		sig = govern.Signals{}
		if d.total > used {
			sig.Avail = d.total - used
		}
	}
	d.readLevel(now, sig)

	d.resolve()
	d.bind(now)
	d.account(now)
	d.governPass(now)
	d.step(now)
	d.prune(now)

	pid := uint32(os.Getpid())
	for i := range snap.Procs {
		if p := &snap.Procs[i]; p.PID == pid {
			if dt := now.Sub(d.selfAt); dt > 0 && !d.selfAt.IsZero() {
				d.selfPct = 100 * float64(p.CPU-d.selfCPU) / float64(dt)
			}
			d.selfCPU, d.selfAt, d.selfRSS = p.CPU, now, p.Mem
			break
		}
	}
	if len(d.tracker.Agents()) > 0 || len(d.tickets) > 0 {
		d.lastBusy = now
	}
}

// readLevel turns a memory reading into the level. The caller holds the lock.
func (d *Daemon) readLevel(now time.Time, sig govern.Signals) {
	d.avail = sig.Avail
	// Memory that frozen jobs gave up is spoken for: they take it back when
	// they run again. New work is admitted on what is left without it. What
	// just-thawed jobs are still taking back counts for the level too, so a
	// thaw is not mistaken for free room; that can raise the level to ORANGE,
	// while RED is always the real reading.
	d.owed, d.returning = d.reserved(now)
	d.availEff = sig.Avail - min(sig.Avail, d.owed+d.returning)
	if d.returning > 0 {
		sig.Avail = max(sig.Avail-min(sig.Avail, d.returning), min(sig.Avail, d.th.RedFree+d.th.Margin))
	}
	d.sig = sig
	level := d.ladder.Step(now, sig)
	if level != d.level {
		d.event(ipc.Event{Kind: "level", Level: level.String(), MB: int(d.avail >> 20), Note: "was " + d.level.String()})
		d.level = level
	}
}

// step runs the queue with the latest reading and wakes admitted tickets.
func (d *Daemon) step(now time.Time) {
	// Frozen jobs were let through first: while one waits to run again, new
	// heavy work is held to the one-at-a-time rule even if the level is calm.
	level := d.level
	if level == govern.Green && d.engine.FrozenCount() > 0 {
		level = govern.Yellow
	}
	// RED lingers for a few seconds after the reading recovers, so that
	// freezing and thawing do not flap. For the queue those seconds are dead
	// time when nothing heavy is running, nothing is frozen and nothing is
	// owed: the pressure went with our own last job, and the reading is
	// already clear of the ORANGE line by its margin. The next job in line
	// starts now. Only one can: below GREEN the queue is one at a time.
	if level == govern.Red && d.engine.Running() == 0 && d.engine.FrozenCount() == 0 && len(d.held) == 0 && d.owed+d.returning == 0 {
		if calm := d.th.Instant(d.sig, d.th.Margin); calm <= govern.Yellow {
			level = govern.Orange
		}
	}
	avail := int(d.availEff >> 20)
	slots := d.engine.Cfg.Slots
	if d.cfg.Mode == config.ModeObserve {
		// Watch only: whoever was queued when the mode was switched goes ahead.
		level, avail = govern.Green, 1<<30
		d.engine.Cfg.Slots = d.engine.Running() + d.engine.Queued() + 1
	}
	admitted, expired := d.engine.Step(now, level, avail)
	d.engine.Cfg.Slots = slots
	for _, j := range admitted {
		d.fastTill = now.Add(5 * time.Second)
		note := ""
		if j.Forced {
			note = "waited the maximum time and was let through"
		}
		d.event(ipc.Event{Kind: "admit", Job: j.ID, Class: j.Req.Class, Cmd: j.Req.Cmd, Agent: j.Req.Agent, Session: j.Req.Session,
			WaitMs: now.Sub(j.Enqueued).Milliseconds(), MB: j.EstMB, Level: d.level.String(), Note: note})
		if tk := d.tickets[j.ID]; tk != nil {
			// Read before the waiter is told: its command starts after this.
			tk.admitClock, _ = d.sampler.Clock()
			tk.finish()
		}
	}
	for _, j := range expired {
		d.event(ipc.Event{Kind: "expire", Job: j.ID, Class: j.Req.Class, Cmd: j.Req.Cmd, Note: "no process appeared for this ticket"})
		if tk := d.tickets[j.ID]; tk != nil {
			tk.finish()
			delete(d.tickets, j.ID)
		}
	}
}

// agentOf finds the agent a caller belongs to.
func (d *Daemon) agentOf(c ipc.Caller) *detect.Agent {
	if s := d.sessions[c.Session]; s != nil && c.Session != "" {
		if a := d.tracker.AgentByRoot(s.agent); a != nil {
			return a
		}
	}
	for _, pid := range append([]uint32{c.PID}, c.Ancestors...) {
		if pid == 0 {
			continue
		}
		if m := d.tracker.MemberByPID(pid); m != nil && m.Agent.RootAlive {
			return m.Agent
		}
	}
	return nil
}

func (d *Daemon) sessionFor(c ipc.Caller) *session {
	if c.Session == "" {
		return nil
	}
	s := d.sessions[c.Session]
	if s == nil {
		s = &session{id: c.Session, cwd: c.Cwd, started: time.Now(), subs: map[string]*subagent{}}
		d.sessions[c.Session] = s
	}
	if s.agent.IsZero() {
		if a := d.agentOf(c); a != nil {
			s.agent = a.Root
			a.Session = c.Session
		}
	}
	return s
}

// resolve attaches tickets to their agents once the process table shows them.
func (d *Daemon) resolve() {
	for id, tk := range d.tickets {
		if !tk.agent.IsZero() {
			continue
		}
		a := d.agentOf(tk.req.Caller)
		if a == nil {
			continue
		}
		tk.agent = a.Root
		if s := d.sessions[tk.req.Session]; s != nil && s.agent.IsZero() {
			s.agent = a.Root
			a.Session = s.id
		}
		if j := d.engine.Get(id); j != nil {
			j.Req.Agent = a.N
			j.Req.AgentKey = fmt.Sprintf("%d:%d", a.Root.PID, a.Root.Create)
		}
	}
}

var reOwnHook = regexp.MustCompile(`(?i)(^|[\s"])hook\s`)

// ownHook reports whether a process is one of our hook commands.
func ownHook(p *sample.Proc) bool {
	n := strings.ToLower(strings.TrimSuffix(strings.ToLower(p.Name), ".exe"))
	return (n == brand.Name || n == brand.Alias) && reOwnHook.MatchString(p.Cmdline)
}

func wordIn(hay, word string) bool {
	if word == "" {
		return false
	}
	isWord := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_'
	}
	for i := 0; ; {
		k := strings.Index(hay[i:], word)
		if k < 0 {
			return false
		}
		s, e := i+k, i+k+len(word)
		if (s == 0 || !isWord(hay[s-1])) && (e == len(hay) || !isWord(hay[e])) {
			return true
		}
		i = s + 1
	}
}

// matchTokens scores a process tree against the words of a command: 0 means
// the command's program is not in the tree.
func matchTokens(sub []*detect.Member, tokens []string) int {
	if len(tokens) == 0 {
		return 0
	}
	score := 0
	for ti, tok := range tokens {
		tok = strings.ToLower(tok)
		hit := false
		for _, m := range sub {
			name := strings.TrimSuffix(strings.ToLower(m.Proc.Name), ".exe")
			if name == tok || wordIn(strings.ToLower(m.Proc.Cmdline), tok) {
				hit = true
				break
			}
		}
		if ti == 0 && !hit {
			return 0 // the first token is the program itself
		}
		if hit {
			score++
		}
	}
	return score
}

// bindGrace is how long a new process tree may stay unrecognised before the
// oldest one is taken to be the admitted command (see DECISIONS.md D-010).
const bindGrace = time.Second

// bind connects admitted tickets to the process trees they turned into.
func (d *Daemon) bind(now time.Time) {
	for _, j := range d.engine.Jobs() {
		tk := d.tickets[j.ID]
		if tk == nil || j.Bound {
			continue
		}
		var m *detect.Member
		if tk.bindPID != 0 {
			// `run` told us the pid.
			m = d.tracker.MemberByPID(tk.bindPID)
			if m == nil {
				if !tk.adopted && tk.runner != 0 && d.tracker.MemberByPID(tk.runner) == nil && d.tracker.Proc(tk.runner) != nil {
					// Not inside any agent: track the runner so the job is governed.
					label := "run"
					if tk.req.Sig != "" {
						label = "run: " + tk.req.Sig
					}
					if a, ok := d.tracker.Adopt(tk.runner, label); ok {
						tk.adopted = true
						tk.agent = a.Root
						d.kickNow()
					}
				}
				continue
			}
		} else {
			a := d.tracker.AgentByRoot(tk.agent)
			if a == nil {
				continue
			}
			// A start stamp and the admission are compared on the clock the
			// stamps come from (D-021). A stamp may be up to one step early.
			clock, step := d.sampler.Clock()
			if tk.admitClock == 0 {
				tk.admitClock = clock // only what starts from now on can be it
			}
			admitted := tk.admitClock
			var best, oldest *detect.Member
			bestScore := 0
			for _, c := range a.Members {
				if c.Cat != detect.CatWork || c.JobID != 0 || c.Interactive || c.Proc.Create+step < admitted {
					continue
				}
				if pm := a.Members[c.Parent]; pm != nil && pm.Cat == detect.CatWork {
					continue // not the top of a tree
				}
				sub := d.tracker.Subtree(c)
				skip := false
				for _, x := range sub {
					if ownHook(&x.Proc) || x.ID.PID == tk.req.PID {
						skip = true
						break
					}
				}
				if skip {
					continue
				}
				if s := matchTokens(sub, tk.req.Tokens); s > bestScore || (s == bestScore && s > 0 && c.Proc.Create < best.Proc.Create) {
					best, bestScore = c, s
				}
				if tk.cands == nil {
					tk.cands = map[sample.ProcID]time.Time{}
				}
				seen, ok := tk.cands[c.ID]
				if !ok {
					seen = now
					tk.cands[c.ID] = now
				}
				// The system clock moves in steps of up to 16 ms on Windows, so a
				// process stamped with the same instant as the admission may have
				// been started just before it. A recognised command is still
				// taken; an unrecognised tree must be strictly newer.
				if c.Proc.Create+step > admitted && now.Sub(seen) >= bindGrace && (oldest == nil || c.Proc.Create < oldest.Proc.Create) {
					oldest = c
				}
			}
			m = best
			if m == nil {
				m = oldest
			}
			if m == nil {
				continue
			}
		}
		if m.Cat == detect.CatRoot || m.Cat == detect.CatHarness {
			continue
		}
		d.tracker.MarkJob(m, j.ID, true)
		tk.root = m.ID
		tk.cands = nil
		if tk.agent.IsZero() {
			tk.agent = m.Agent.Root
		}
		j.Req.Agent = m.Agent.N
		j.Req.AgentKey = fmt.Sprintf("%d:%d", m.Agent.Root.PID, m.Agent.Root.Create)
		d.engine.Bind(j.ID, now)
		d.event(ipc.Event{Kind: "bind", Job: j.ID, Class: j.Req.Class, Agent: j.Req.Agent, Note: fmt.Sprintf("pid %d", m.ID.PID)})
	}
}

type usage struct {
	mem   uint64
	cpu   float64
	procs int
}

func (d *Daemon) usage() map[int]*usage {
	use := map[int]*usage{}
	d.tracker.EachMember(func(m *detect.Member) {
		if m.JobID == 0 {
			return
		}
		u := use[m.JobID]
		if u == nil {
			u = &usage{}
			use[m.JobID] = u
		}
		u.mem += m.Proc.Mem
		u.cpu += m.CPUPct
		u.procs++
	})
	return use
}

// account records what each bound job uses and ends jobs whose tree is gone.
func (d *Daemon) account(now time.Time) {
	use := d.usage()
	for _, j := range d.engine.Jobs() {
		if !j.Bound {
			continue
		}
		u := use[j.ID]
		if u == nil {
			d.finish(j.ID, now, "its processes exited")
			continue
		}
		d.engine.Usage(j.ID, int(u.mem>>20), u.cpu, u.procs)
	}
}

// toolKey names one tool call of one agent session.
type toolKey struct{ session, toolUse string }

// outcome is what the governor did to a job while it ran.
type outcome struct {
	frozen time.Duration
	killed bool
	at     time.Time
}

const (
	outcomeKept = 3 * time.Minute // how long an unclaimed outcome is remembered
	outcomeMax  = 512
)

// remember keeps what happened to a finished job for the tool that started
// it, when there is something to tell and nobody has been told.
func (d *Daemon) remember(j *govern.Job, now time.Time) {
	frozen := j.FrozenFor(now)
	if j.Told || j.Req.ToolUseID == "" || (frozen <= 0 && !j.Killed) {
		return
	}
	if d.outcomes == nil || len(d.outcomes) >= outcomeMax {
		d.outcomes = map[toolKey]outcome{} // far more than can be pending: start over
	}
	d.outcomes[toolKey{j.Req.Session, j.Req.ToolUseID}] = outcome{frozen: frozen, killed: j.Killed, at: now}
}

func (d *Daemon) finish(id int, now time.Time, why string) {
	j := d.engine.Finish(id, now)
	if tk := d.tickets[id]; tk != nil {
		tk.finish()
		delete(d.tickets, id)
	}
	if j == nil {
		return
	}
	d.remember(j, now)
	ran := int64(0)
	if !j.BoundAt.IsZero() {
		ran = now.Sub(j.BoundAt).Milliseconds()
	}
	d.event(ipc.Event{Kind: "finish", Job: j.ID, Class: j.Req.Class, Cmd: j.Req.Cmd, Agent: j.Req.Agent, Session: j.Req.Session,
		MB: j.PeakMB, RunMs: ran, Note: why})
	d.kickNow() // a slot is free: decide on fresh numbers
}

// parkedFor is how long a ticket nobody waits on keeps its place (gate mode B).
const parkedFor = 3 * time.Minute

// prune drops parked tickets nobody came back for and sessions whose agent
// is gone.
func (d *Daemon) prune(now time.Time) {
	for id, tk := range d.tickets {
		if tk.attached == 0 && !tk.parkedAt.IsZero() && now.Sub(tk.parkedAt) > parkedFor {
			if j := d.engine.Get(id); j != nil && !j.Bound {
				d.engine.Cancel(id)
				tk.finish()
				delete(d.tickets, id)
				d.event(ipc.Event{Kind: "cancel", Job: id, Class: tk.req.Class, Cmd: tk.req.Cmd, Note: "the agent did not come back for its place"})
			}
		}
	}
	for k, o := range d.outcomes {
		if now.Sub(o.at) > outcomeKept {
			delete(d.outcomes, k)
		}
	}
	for id, s := range d.sessions {
		if !s.agent.IsZero() && d.tracker.AgentByRoot(s.agent) == nil {
			delete(d.sessions, id)
		} else if s.agent.IsZero() && now.Sub(s.started) > time.Hour {
			delete(d.sessions, id)
		}
	}
	d.closeTurns(now)
}

// snapshot builds the published state. The caller holds the lock.
func (d *Daemon) snapshot(vo detect.ViewOptions) *state.Snapshot {
	now := d.last.At
	// A job's row is shown by the job's own name, the one the queue uses.
	vo.JobNames = map[int]string{}
	for _, j := range d.engine.Jobs() {
		vo.JobNames[j.ID] = j.Req.Cmd
	}
	s := collect.Build(d.tracker, d.last, vo)
	if d.o.BudgetMB > 0 {
		s.Mem = state.Mem{Total: d.total, Avail: d.avail, Budget: true}
		if d.total > 0 {
			s.Mem.UsedPct = 100 * float64(d.total-min(d.avail, d.total)) / float64(d.total)
		}
	}
	s.Mem.Held = d.owed + d.returning
	s.Level, s.Mode, s.Slots = d.level.String(), d.cfg.Mode, d.engine.Cfg.Slots
	if d.engine.Cfg.Pack > d.engine.Cfg.Slots {
		s.Pack = d.engine.Cfg.Pack
	}
	s.Running, s.Queued, s.Frozen = d.engine.Running(), d.engine.Queued(), d.engine.FrozenCount()
	for _, lu := range d.light {
		if lu.frozen {
			s.Frozen++
		}
	}
	for _, j := range d.engine.Jobs() {
		v := state.Job{ID: j.ID, Class: j.Req.Class, Cmd: j.Req.Cmd, Agent: j.Req.Agent, Subagent: j.Req.Subagent,
			Session: j.Req.Session, State: j.State, Detected: j.Detected, Mem: uint64(j.MemMB) << 20, CPU: j.CPU,
			Procs: j.Procs, EstMB: j.EstMB, FrozenSecs: j.FrozenTotal.Seconds()}
		if !j.BoundAt.IsZero() {
			v.RunSecs = now.Sub(j.BoundAt).Seconds()
		}
		if j.Frozen {
			v.FrozenSecs += now.Sub(j.FrozenSince).Seconds()
		}
		s.Jobs = append(s.Jobs, v)
	}
	waiting := map[int]state.Ticket{}
	for i, j := range d.engine.Queue(now) {
		t := state.Ticket{ID: j.ID, Class: j.Req.Class, Cmd: j.Req.Cmd, Agent: j.Req.Agent, Subagent: j.Req.Subagent,
			Session: j.Req.Session, Pos: i + 1, WaitSecs: now.Sub(j.Enqueued).Seconds(), Reason: j.Reason, EstMB: j.EstMB}
		s.Queue = append(s.Queue, t)
		if _, ok := waiting[t.Agent]; !ok && t.Agent != 0 {
			waiting[t.Agent] = t
		}
	}
	// Subagents in the order they started, so the rows of a live view stay
	// where they are, each with the command it runs or waits for.
	subs := map[string][]state.Subagent{}
	for _, se := range d.sessions {
		list := make([]*subagent, 0, len(se.subs))
		for _, sa := range se.subs {
			list = append(list, sa)
		}
		sort.Slice(list, func(i, j int) bool {
			if !list[i].started.Equal(list[j].started) {
				return list[i].started.Before(list[j].started)
			}
			return list[i].id < list[j].id
		})
		for _, sa := range list {
			subs[se.id] = append(subs[se.id], state.Subagent{ID: sa.id, Type: sa.typ, State: "thinking"}.WithWork(s.Jobs, s.Queue))
		}
	}
	// An agent whose heavy command holds a slot is working, however little CPU
	// that command burns right now (it may wait for the disk or mostly hold
	// memory). Without this the view of a swarm read "idle" for the very
	// agents the governor had let run.
	holding := map[int]bool{}
	for _, j := range s.Jobs {
		if j.Agent != 0 {
			holding[j.Agent] = true
		}
	}
	// So is an agent in the middle of a turn: the model does its thinking on a
	// server, and the agent's own processes only wait for the words. Without
	// this a swarm of real agents read "idle" for most of the time it worked.
	inTurn := map[string]bool{}
	for _, se := range d.sessions {
		if se.turn {
			inTurn[se.id] = true
		}
	}
	for i := range s.Agents {
		a := &s.Agents[i]
		a.Subagents = subs[a.Session]
		if t, ok := waiting[a.N]; ok {
			if a.State == state.StateIdle {
				a.State = state.StateWaiting
			}
			a.Now = fmt.Sprintf("queued #%d: %s", t.Pos, t.Cmd)
			continue
		}
		if a.State == state.StateIdle && holding[a.N] {
			a.State = state.StateWorking
		}
		if a.Session != "" && inTurn[a.Session] {
			if a.State == state.StateIdle {
				a.State = state.StateWorking
			}
			// Nothing of its own to name (or only the helpers it always keeps
			// around): what it does now is wait for the model.
			if a.Now == "-" || (len(a.MCP) > 0 && strings.Contains(a.Now, "MCP server")) {
				a.Now = state.NowThinking
				// It handed the work to subagents and waits for them.
				if n := len(a.Subagents); n > 0 {
					a.Now = state.NowSubagents(n)
				}
			}
		}
		// NOW names the subagent when the command shown is one a subagent started.
		for _, it := range a.Items {
			if it.JobID == 0 || it.Label != a.Now {
				continue
			}
			for _, sa := range a.Subagents {
				if sa.JobID == it.JobID && sa.Type != "" {
					a.Now += "  (subagent " + sa.Type + ")"
				}
			}
			break
		}
	}
	heavy := uint64(1536) << 20
	if d.o.BudgetMB > 0 {
		heavy = min(heavy, d.total/4)
	}
	s.Capacity = govern.AtLevel(govern.EstimateCapacity(d.availEff, d.th, s.Agents, s.Running, heavy), s.Level)
	s.Daemon = &state.Daemon{PID: os.Getpid(), UptimeSecs: time.Since(d.started).Seconds(), CPUPct: d.selfPct,
		RSS: d.selfRSS, TickMs: d.tickMs, Hz: d.hz, ProcsSeen: len(d.last.Procs), Walks: d.walks, Glances: d.glances, BusyPct: d.busyPct}
	s.Notes = append(s.Notes, d.o.Problems...)
	return s
}
