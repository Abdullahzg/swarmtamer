package daemon

import (
	"encoding/json"
	"os"
	"syscall"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/collect"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/govern"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

const (
	maxEvents     = 400
	maxEventBytes = 4 << 20
)

func (d *Daemon) openEvents() {
	path := d.o.Paths.File("events.jsonl")
	if st, err := os.Stat(path); err == nil {
		d.evBytes = st.Size()
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		d.evFile = f
	}
}

// event records something the user may want to read later (`log`). The caller
// holds the lock (or is still single-threaded).
func (d *Daemon) event(e ipc.Event) {
	if e.T.IsZero() {
		e.T = time.Now()
	}
	d.events = append(d.events, e)
	if len(d.events) > maxEvents {
		d.events = append(d.events[:0], d.events[len(d.events)-maxEvents*3/4:]...)
	}
	if d.evFile == nil {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	if d.evBytes > maxEventBytes {
		// Keep one old file; the log never grows without bound.
		d.evFile.Close()
		path := d.o.Paths.File("events.jsonl")
		os.Remove(path + ".1")
		os.Rename(path, path+".1")
		d.evBytes = 0
		d.evFile, _ = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if d.evFile == nil {
			return
		}
	}
	n, _ := d.evFile.Write(append(b, '\n'))
	d.evBytes += int64(n)
}

func (d *Daemon) routes(s *ipc.Server) {
	s.Handle("/v1/ping", d.handlePing)
	s.Handle("/v1/state", d.handleState)
	s.Handle("/v1/events", d.handleEvents)
	s.Handle("/v1/acquire", d.handleAcquire)
	s.Handle("/v1/release", d.handleRelease)
	s.Handle("/v1/bind", d.handleBind)
	s.Handle("/v1/session", d.handleSession)
	s.Handle("/v1/subagent", d.handleSubagent)
	s.Handle("/v1/spawn", d.handleSpawn)
	s.Handle("/v1/shutdown", d.handleShutdown)
	s.Handle("/v1/ticket", d.handleTicket)
	s.Handle("/v1/thaw", d.handleThaw)
	s.Handle("/v1/reap", d.handleReap)
	s.Handle("/v1/mode", d.handleMode)
	s.Handle("/v1/adopt", d.handleAdopt)
	s.Handle("/v1/chat", d.handleChat)
}

// handleTicket reports where a ticket stands (`wait`).
func (d *Daemon) handleTicket(r *ipc.Req) {
	var req ipc.ReleaseReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	l := ipc.AcquireLine{Ticket: req.Ticket, State: ipc.Gone, Slots: d.engine.Cfg.Slots, Level: d.level.String()}
	if tk := d.tickets[req.Ticket]; tk != nil {
		l = d.line(tk, time.Now())
		if !tk.parkedAt.IsZero() {
			tk.parkedAt = time.Now() // someone is still waiting for it
		}
	}
	d.mu.Unlock()
	reply(r, l)
}

func reply(r *ipc.Req, v any) { r.Send(v) }

func read(r *ipc.Req, v any) bool {
	if err := r.Decode(v); err != nil {
		r.Fail("bad request")
		return false
	}
	return true
}

func (d *Daemon) touch() { d.lastBusy = time.Now() }

func (d *Daemon) handlePing(r *ipc.Req) {
	d.mu.Lock()
	p := ipc.Pong{Version: ipc.Version(), PID: os.Getpid(), Mode: d.cfg.Mode, Level: d.level.String()}
	d.mu.Unlock()
	reply(r, p)
}

func (d *Daemon) handleState(r *ipc.Req) {
	var q ipc.StateReq
	if !read(r, &q) {
		return
	}
	// Someone is looking, so the answer also says what holds memory besides
	// agents. The state the governor writes for itself every second does not.
	vo := detect.ViewOptions{Home: collect.Home(), ShowArgs: q.Args, Members: q.Members, Others: true}
	// A view that shows the graphics cards says so, and this is when they
	// are read (at most about once a second, and before the lock). A card
	// that is slow to answer does not hold the view up: see gpuFirst. Any
	// other question (`status`, `capacity`) gets
	// the last reading while it is recent, and reads nothing.
	if q.GPU {
		vo.GPU = d.gpu.Look(gpuFresh, gpuFirst, gpuNext)
	} else {
		vo.GPU = d.gpu.Latest(gpuKeep)
	}
	d.mu.Lock()
	vo.ShowArgs = vo.ShowArgs || d.cfg.ShowArgs // the settings can change while the governor runs
	d.watchTill = time.Now().Add(watching)
	s := d.snapshot(vo)
	d.mu.Unlock()
	reply(r, s)
}

func (d *Daemon) handleEvents(r *ipc.Req) {
	var q ipc.EventsReq
	if !read(r, &q) {
		return
	}
	n := q.N
	if n <= 0 {
		n = 50
	}
	d.mu.Lock()
	ev := d.events
	if len(ev) > n {
		ev = ev[len(ev)-n:]
	}
	out := append([]ipc.Event{}, ev...)
	d.mu.Unlock()
	reply(r, out)
}

// line describes a ticket for the acquire stream. The caller holds the lock.
func (d *Daemon) line(tk *ticket, now time.Time) ipc.AcquireLine {
	l := ipc.AcquireLine{Ticket: tk.id, Running: d.engine.Running(), Slots: d.engine.Cfg.Slots, Level: d.level.String()}
	j := d.engine.Get(tk.id)
	switch {
	case j == nil:
		l.State = ipc.Gone
	case j.State == govern.JobQueued:
		l.State, l.Pos, l.Reason = ipc.Queued, d.engine.Position(tk.id, now), j.Reason
		l.WaitMs = now.Sub(j.Enqueued).Milliseconds()
	default:
		l.State, l.Forced = ipc.Admitted, j.Forced
		l.WaitMs = j.Admitted.Sub(j.Enqueued).Milliseconds()
	}
	return l
}

// parked finds a ticket the same session left in the queue for the same
// command (gate mode B: the agent was told to retry).
func (d *Daemon) parked(req *ipc.AcquireReq) *ticket {
	if req.Session == "" {
		return nil
	}
	for _, tk := range d.tickets {
		if tk.attached == 0 && !tk.parkedAt.IsZero() && tk.req.Session == req.Session && tk.req.Sig == req.Sig &&
			tk.req.Class == req.Class && tk.req.Subagent == req.Subagent {
			if j := d.engine.Get(tk.id); j != nil && !j.Bound {
				return tk
			}
		}
	}
	return nil
}

// handleAcquire queues one heavy command and streams the ticket's state, one
// JSON line at a time, until it is admitted. The first line is immediate and
// a line follows at least every two seconds, so a caller can tell a busy
// queue from a daemon that has hung. A caller that goes away gives up its
// place (unless it parked the ticket).
func (d *Daemon) handleAcquire(r *ipc.Req) {
	var req ipc.AcquireReq
	if !read(r, &req) {
		return
	}
	send := func(l ipc.AcquireLine) bool { return r.Send(l) }

	now := time.Now()
	d.mu.Lock()
	d.touch()
	if d.cfg.Mode == config.ModeObserve || d.chatOff(req.Caller) {
		// Nothing is queued in observe mode, or for a chat that is off.
		l := ipc.AcquireLine{State: ipc.Admitted, Observe: true, Slots: d.engine.Cfg.Slots, Level: d.level.String()}
		d.mu.Unlock()
		send(l)
		return
	}
	// A command comes from a turn, whether or not we heard the prompt.
	d.inTurn(d.sessionFor(req.Caller))
	tk := d.parked(&req)
	if tk == nil {
		j := d.engine.Enqueue(govern.Request{Session: req.Session, Subagent: req.Subagent, ToolUseID: req.ToolUseID,
			Class: req.Class, Cmd: req.Cmd, Sig: req.Sig, Repo: req.Cwd, EstMB: req.EstMB, Exclusive: req.Exclusive,
			Server: req.Server, Now: req.Now}, now)
		tk = &ticket{id: j.ID, req: req, done: make(chan struct{})}
		d.tickets[j.ID] = tk
		d.event(ipc.Event{Kind: "queue", Job: j.ID, Class: req.Class, Cmd: req.Cmd, Session: req.Session, MB: j.EstMB})
		d.resolve()
	} else {
		// The retry carries the new tool call: bind and release by its ids.
		tk.req.ToolUseID, tk.req.Caller = req.ToolUseID, req.Caller
		if j := d.engine.Get(tk.id); j != nil {
			j.Req.ToolUseID = req.ToolUseID
			if j.State != govern.JobQueued {
				// Its turn came while the agent was away: the command starts now.
				j.Admitted = now
				tk.admitClock, _ = d.sampler.Clock()
			}
		}
	}
	tk.attached++
	tk.parkedAt = time.Time{}
	d.step(now) // decide at once on the last reading; the next sample refines it
	l := d.line(tk, now)
	d.mu.Unlock()
	d.kickNow()

	leave := func(gone bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		tk.attached--
		j := d.engine.Get(tk.id)
		if j == nil || j.State != govern.JobQueued || !gone || tk.attached > 0 {
			return
		}
		if req.Park {
			tk.parkedAt = time.Now()
			return
		}
		d.engine.Cancel(tk.id)
		tk.finish()
		delete(d.tickets, tk.id)
		d.event(ipc.Event{Kind: "cancel", Job: tk.id, Class: req.Class, Cmd: req.Cmd, Session: req.Session, Note: "the caller went away"})
	}
	if !send(l) {
		leave(true)
		return
	}
	if l.State != ipc.Queued {
		leave(false)
		return
	}
	beat := time.NewTicker(2 * time.Second)
	defer beat.Stop()
	woken := tk.done
	for {
		select {
		case <-r.Gone():
			leave(true)
			return
		case <-woken:
			woken = nil // a closed channel is always ready: read it once
		case <-beat.C:
		}
		d.mu.Lock()
		l = d.line(tk, time.Now())
		d.mu.Unlock()
		if !send(l) {
			leave(true)
			return
		}
		if l.State != ipc.Queued {
			leave(false)
			return
		}
	}
}

// alive reports whether a job still has processes. The caller holds the lock.
func (d *Daemon) alive(id int) bool {
	found := false
	d.tracker.EachMember(func(m *detect.Member) {
		if m.JobID == id {
			found = true
		}
	})
	return found
}

func (d *Daemon) handleRelease(r *ipc.Req) {
	var req ipc.ReleaseReq
	if !read(r, &req) {
		return
	}
	now := time.Now()
	d.mu.Lock()
	d.touch()
	var j *govern.Job
	if req.Ticket != 0 {
		j = d.engine.Get(req.Ticket)
	} else {
		j = d.engine.ByToolUse(req.Session, req.ToolUseID)
	}
	if s := d.sessions[req.Session]; s != nil && req.Session != "" {
		s.heard = now
	}
	note := "no such job"
	resp := ipc.ReleaseResp{OK: true}
	if j != nil && !j.Told {
		// What happened to it while it ran, told once.
		resp.FrozenSecs, resp.Killed = j.FrozenFor(now).Seconds(), j.Killed
		j.Told = true
	}
	switch {
	case j == nil:
	case j.State == govern.JobQueued:
		// The tool call ended without ever being admitted (it was denied or
		// the agent moved on): give the place back.
		d.engine.Cancel(j.ID)
		if tk := d.tickets[j.ID]; tk != nil {
			tk.finish()
			delete(d.tickets, j.ID)
		}
		note = "cancelled"
	case j.Bound && d.alive(j.ID):
		// The tool call returned but something it started is still running:
		// keep counting its memory, give the slot back.
		d.engine.Demote(j.ID)
		note = "slot returned; its processes are still running"
	default:
		why := "the tool call ended"
		if req.Failed {
			why = "the tool call failed"
		}
		d.finish(j.ID, now, why)
		note = "finished"
	}
	// A job the governor already saw end left its story behind.
	if key := (toolKey{req.Session, req.ToolUseID}); req.ToolUseID != "" {
		if o, ok := d.outcomes[key]; ok {
			resp.FrozenSecs, resp.Killed = o.frozen.Seconds(), o.killed
			delete(d.outcomes, key)
		}
	}
	resp.Note = note
	d.step(now)
	d.mu.Unlock()
	d.kickNow()
	reply(r, resp)
}

func (d *Daemon) handleBind(r *ipc.Req) {
	var req ipc.BindReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	ok := false
	if tk := d.tickets[req.Ticket]; tk != nil {
		tk.bindPID, tk.runner = req.PID, req.Runner
		d.fastTill = time.Now().Add(5 * time.Second)
		ok = true
	}
	d.mu.Unlock()
	d.kickNow()
	reply(r, ipc.OK{OK: ok})
}

func (d *Daemon) handleSession(r *ipc.Req) {
	var req ipc.SessionReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	switch req.Event {
	case "end":
		// Tickets of a session that ended are nobody's any more.
		for id, tk := range d.tickets {
			if tk.req.Session != req.Session || req.Session == "" {
				continue
			}
			if j := d.engine.Get(id); j != nil && !j.Bound {
				d.engine.Cancel(id)
				tk.finish()
				delete(d.tickets, id)
			}
		}
		delete(d.sessions, req.Session)
		d.event(ipc.Event{Kind: "session-end", Session: req.Session})
	case "turn-start":
		// The user sent a prompt: the agent works on it until it says it is done.
		if s := d.sessionFor(req.Caller); s != nil {
			opened := !s.turn
			s.told = true
			d.inTurn(s)
			if opened {
				n := 0
				if a := d.tracker.AgentByRoot(s.agent); a != nil {
					n = a.N
				}
				d.event(ipc.Event{Kind: "turn-start", Session: req.Session, Agent: n})
			}
		}
	case "turn-end":
		// The agent finished its answer: it waits for its user again.
		if s := d.sessions[req.Session]; s != nil && req.Session != "" {
			s.told = true
			if s.turn {
				s.turn = false
				d.event(ipc.Event{Kind: "turn-end", Session: req.Session})
			}
		}
	default:
		if s := d.sessionFor(req.Caller); s != nil {
			n := 0
			if a := d.tracker.AgentByRoot(s.agent); a != nil {
				n = a.N
			}
			d.event(ipc.Event{Kind: "session-start", Session: req.Session, Agent: n, Note: req.Source})
		}
	}
	d.mu.Unlock()
	d.kickNow()
	reply(r, ipc.OK{OK: true})
}

func (d *Daemon) handleSubagent(r *ipc.Req) {
	var req ipc.SubagentReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	if s := d.sessionFor(req.Caller); s != nil && req.ID != "" {
		if req.Event == "stop" {
			delete(s.subs, req.ID)
			s.heard = time.Now()
		} else {
			if len(s.subs) < 64 {
				s.subs[req.ID] = &subagent{id: req.ID, typ: req.Type, started: time.Now()}
			}
			d.inTurn(s) // a subagent is started from a turn
		}
	}
	d.mu.Unlock()
	reply(r, ipc.OK{OK: true})
}

func (d *Daemon) handleSpawn(r *ipc.Req) {
	var req ipc.SpawnReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	d.inTurn(d.sessionFor(req.Caller))
	resp := ipc.SpawnResp{Level: d.level.String(), Agents: len(d.tracker.Agents())}
	switch {
	case d.cfg.Mode == config.ModeObserve, d.level < govern.Orange, d.chatOff(req.Caller):
		resp.Allow = true
	case d.level >= govern.Red && d.cfg.BlockSpawnAtRed:
		resp.Block = true
		resp.Reason = "memory is critically low (RED)"
	default:
		resp.Wait = true
		resp.Reason = "memory is tight (" + d.level.String() + ")"
	}
	if resp.Block {
		d.event(ipc.Event{Kind: "spawn-blocked", Session: req.Session, Level: resp.Level, Note: req.Type})
	}
	d.mu.Unlock()
	reply(r, resp)
}

// handleMode switches mode on the running governor. Nothing is restarted, so
// nobody in the queue is dropped.
func (d *Daemon) handleMode(r *ipc.Req) {
	var req ipc.ModeReq
	if !read(r, &req) {
		return
	}
	switch req.Mode {
	case config.ModeBalanced, config.ModeBackground, config.ModeObserve:
	default:
		r.Fail("unknown mode")
		return
	}
	d.mu.Lock()
	d.touch()
	old := d.cfg.Mode
	if old != req.Mode {
		d.applyMode(req.Mode, time.Now())
	}
	d.mu.Unlock()
	d.Tick()
	reply(r, ipc.OK{OK: true, Note: old})
}

// applyMode makes a mode take effect: slots, pressure lines, priority class,
// and for observe, letting go of everything held. The caller holds the lock.
func (d *Daemon) applyMode(mode string, now time.Time) {
	d.cfg.Mode = mode
	th := d.cfg.Levels(d.total)
	if d.o.BudgetMB > 0 {
		th.OrangeCommitPct, th.RedCommitPct, th.OrangePSISome, th.RedPSIFull = 0, 0, 0, 0
	}
	d.th = th
	d.ladder.Th = th
	d.engine.Cfg.Slots = d.cfg.SlotCount(d.total)
	d.engine.Cfg.Pack = d.cfg.PackLimit(d.threads())
	d.engine.Cfg.FloorMB = int(th.AdmitFloor >> 20)
	if d.act != nil {
		d.act.SetIdle(mode == config.ModeBackground)
	}
	if mode == config.ModeObserve {
		d.thawEverything(now, "observe mode")
	}
	d.fastTill = now.Add(5 * time.Second)
	d.event(ipc.Event{Kind: "mode", Level: d.level.String(), Note: mode})
	d.logf("mode is now %s", mode)
}

func (d *Daemon) handleShutdown(r *ipc.Req) {
	var req ipc.ShutdownReq
	r.Decode(&req)
	if req.Reason == "" {
		req.Reason = "asked to stop"
	}
	reply(r, ipc.OK{OK: true})
	d.requestStop(req.Reason)
}
