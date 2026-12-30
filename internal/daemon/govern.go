package daemon

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/govern"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/redact"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// This file is the Govern job (spec 5.5): lower the priority of work, find
// heavy trees nobody asked a slot for, and freeze and thaw under memory
// pressure. Every action on a process goes through d.act, the choke point.

const (
	// cpuSustain is how long a tree must stay over the CPU threshold before
	// it is labelled heavy.
	cpuSustain = 10 * time.Second
	// refuseRetry is how long a process the system would not let us freeze
	// is left alone before the next try.
	refuseRetry = 30 * time.Second
	// thawHold is how long nothing is frozen after `thaw --all`.
	thawHold = 60 * time.Second
	// stuckAfter is how long the loop may go without a pass, while something
	// is frozen, before everything is thawed and the governor exits.
	stuckAfter = 15 * time.Second
)

// trackerMembers lets the choke point ask the tracker what a process is. The
// tracker is only read under the daemon's lock, and every action that needs
// this answer is taken under that lock.
type trackerMembers struct{ t *detect.Tracker }

func (v trackerMembers) Lookup(id sample.ProcID) (actuate.Info, bool) {
	m := v.t.Member(id)
	if m == nil {
		return actuate.Info{}, false
	}
	return actuate.Info{ID: m.ID, Name: m.Proc.Name, Cat: m.Cat, Interactive: m.Interactive, Observe: !m.Agent.Governable()}, true
}

// heldMem is the memory a process had when it was frozen. A frozen process is
// trimmed on Windows (and swapped out under pressure anywhere): its memory
// then counts as available, but it comes straight back when the process runs.
type heldMem struct {
	mem    uint64
	thawed time.Time // zero while frozen
}

// reserved is how much of the available memory is spoken for: owed to
// processes that are still frozen, and returning to processes that were just
// thawed (they are given a little time to take it).
func (d *Daemon) reserved(now time.Time) (owed, returning uint64) {
	for id, h := range d.held {
		m := d.tracker.Member(id)
		if m == nil || m.Proc.Mem >= h.mem || (!h.thawed.IsZero() && now.Sub(h.thawed) >= d.heldLinger) {
			if m == nil || !h.thawed.IsZero() {
				delete(d.held, id)
			}
			continue
		}
		if h.thawed.IsZero() {
			owed += h.mem - m.Proc.Mem
		} else {
			returning += h.mem - m.Proc.Mem
		}
	}
	return owed, returning
}

// noRoom reports whether the memory the frozen processes ms will take back
// is more than the machine can give without going straight back to ORANGE.
func (d *Daemon) noRoom(ms []*detect.Member) bool {
	var need uint64
	for _, m := range ms {
		if h := d.held[m.ID]; h != nil && h.thawed.IsZero() && h.mem > m.Proc.Mem {
			need += h.mem - m.Proc.Mem
		}
	}
	if need == 0 {
		return false
	}
	room := d.avail - min(d.avail, d.returning)
	return room < need+d.th.OrangeFree+d.th.Margin
}

// hold notes what a process had just before it was frozen.
func (d *Daemon) hold(m *detect.Member) {
	if h := d.held[m.ID]; h != nil {
		// Frozen again before it had everything back: keep the larger figure.
		h.mem, h.thawed = max(h.mem, m.Proc.Mem), time.Time{}
		return
	}
	d.held[m.ID] = &heldMem{mem: m.Proc.Mem}
}

// lightUnit is a work tree that is not a heavy job. It is frozen at RED only.
type lightUnit struct {
	n      int // the number the planner knows it by (negative: job ids are positive)
	frozen bool
	since  time.Time
}

// governable reports whether the governor may act on a process at all. The
// choke point checks the same rules again; this keeps refused calls out of
// the plans and the log.
func governable(m *detect.Member) bool {
	switch m.Cat {
	case detect.CatWork, detect.CatJob, detect.CatBrowser:
	default:
		return false
	}
	return !m.Interactive && m.Agent.Governable() && !actuate.Denied(m.Proc.Name)
}

// depthOf is how far a process sits below the top of its agent's tree.
func depthOf(m *detect.Member) int {
	n := 0
	for p := m.Agent.Members[m.Parent]; p != nil && n < 64; p = p.Agent.Members[p.Parent] {
		n++
	}
	return n
}

// parentsFirst orders processes so that every parent comes before its
// children. The order comes from the tree, not from start stamps: on a coarse
// clock a parent and its child can carry the same stamp.
func parentsFirst(ms []*detect.Member) {
	depth := make(map[*detect.Member]int, len(ms))
	for _, m := range ms {
		depth[m] = depthOf(m)
	}
	sort.SliceStable(ms, func(a, b int) bool {
		x, y := ms[a], ms[b]
		if depth[x] != depth[y] {
			return depth[x] < depth[y]
		}
		if x.Proc.Create != y.Proc.Create {
			return x.Proc.Create < y.Proc.Create
		}
		return x.ID.PID < y.ID.PID
	})
}

// childrenFirst is the reverse: every child before its parent.
func childrenFirst(ms []*detect.Member) {
	parentsFirst(ms)
	for i, j := 0, len(ms)-1; i < j; i, j = i+1, j-1 {
		ms[i], ms[j] = ms[j], ms[i]
	}
}

func (d *Daemon) initGovern() {
	ao := actuate.Options{Members: trackerMembers{d.tracker}, Journal: d.o.Paths.File(actuate.JournalFile),
		KillOnRed: d.cfg.KillOnRed, Idle: d.cfg.Mode == config.ModeBackground, Backend: d.o.Backend}
	if d.o.Backend != nil {
		ao.Self = ^uint32(0) // an invented process table: no real pid is special in it
	}
	d.act = actuate.New(ao)
	if note := d.act.Repair(); note != "" {
		d.logf("%s", note)
	}
	d.light = map[sample.ProcID]*lightUnit{}
	d.hot = map[sample.ProcID]time.Time{}
	d.refused = map[sample.ProcID]time.Time{}
	d.noFreeze = map[int]time.Time{}
	d.held = map[sample.ProcID]*heldMem{}
	d.heldLinger = 2 * govern.StepDownAfter
	if d.o.Settle > 0 {
		d.heldLinger = 2 * d.o.Settle
	}
	d.freezer = govern.NewFreezer(govern.FreezeConfig{
		MaxFreeze: time.Duration(d.cfg.MaxFreezeSecs) * time.Second, KillOnRed: d.cfg.KillOnRed,
		Settle: d.o.Settle, ThawGap: d.o.Settle})
	// Whatever an earlier governor left frozen runs again before anything else.
	if n := d.act.FrozenCount(); n > 0 {
		done, errs := d.act.ThawAll()
		d.logf("thawed %d of %d processes an earlier governor left frozen (%d errors)", done, n, len(errs))
		d.event(ipc.Event{Kind: "thaw-all", Note: fmt.Sprintf("%d processes left frozen by an earlier governor", done)})
	}
}

// governPass runs once per sample, after jobs are bound and accounted for and
// before the queue is stepped.
func (d *Daemon) governPass(now time.Time) {
	d.lastPass.Store(time.Now().UnixNano())
	if d.act == nil || d.cfg.Mode == config.ModeObserve {
		return
	}
	d.lowerPriority()
	d.detectHeavy(now)
	d.freezePass(now)
	// Notes about processes that are gone are cleared every 30 s, and at once
	// when they pile up: work that starts thousands of short-lived processes
	// must not make the governor grow (T-CHA-06).
	if now.Sub(d.lastForget) >= 30*time.Second || d.act.Remembered() > 4*d.tracker.MemberCount()+1024 {
		d.lastForget = now
		d.act.Forget(func(id sample.ProcID) bool { return d.tracker.Member(id) != nil })
		for id, until := range d.refused {
			if now.After(until) || d.tracker.Member(id) == nil {
				delete(d.refused, id)
			}
		}
		for id, until := range d.noFreeze {
			if now.After(until) {
				delete(d.noFreeze, id)
			}
		}
	}
}

// lowerPriority puts every work process of an agent below normal priority,
// once. Roots, harness, MCP and language servers keep theirs.
func (d *Daemon) lowerPriority() {
	if !d.cfg.LowerPriority {
		return
	}
	d.tracker.EachMember(func(m *detect.Member) {
		if m.Frozen || !governable(m) {
			return
		}
		if err := d.act.Lower(m.ID); err != nil && !errors.Is(err, actuate.ErrGone) && !errors.Is(err, actuate.ErrStale) {
			d.logf("priority of pid %d (%s) not lowered: %v", m.ID.PID, m.Proc.Name, err)
		}
	})
}

// lightTops lists the tops of the work trees that are not jobs, oldest first.
func (d *Daemon) lightTops() []*detect.Member {
	var out []*detect.Member
	for _, a := range d.tracker.Agents() {
		if !a.Governable() {
			continue
		}
		for _, m := range a.Members {
			if m.JobID != 0 || !governable(m) {
				continue
			}
			if pm := a.Members[m.Parent]; pm != nil && pm.JobID == 0 && governable(pm) {
				continue // inside a tree, not the top of one
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Proc.Create != out[j].Proc.Create {
			return out[i].Proc.Create < out[j].Proc.Create
		}
		return out[i].ID.PID < out[j].ID.PID
	})
	return out
}

// treeOf lists the governable processes of the light tree under top, parents
// before children. It stops at anything the governor may not act on.
func (d *Daemon) treeOf(top *detect.Member) []*detect.Member {
	in := map[sample.ProcID]bool{top.ID: true}
	out := []*detect.Member{top}
	for _, m := range d.tracker.Subtree(top)[1:] {
		if in[m.Parent] && m.JobID == 0 && governable(m) {
			in[m.ID] = true
			out = append(out, m)
		}
	}
	return out
}

// detectHeavy labels a tree nobody asked a slot for as a heavy job once it is
// large (spec 5.5: "heavy (detected)"). From then on it holds a slot and is
// governed like any other heavy job.
func (d *Daemon) detectHeavy(now time.Time) {
	memTh := uint64(d.cfg.HeavyDetectMB) << 20
	if memTh == 0 {
		return
	}
	// A tree may be the command an admitted ticket is still waiting to be
	// matched with. Leave those to the matching.
	pending := map[sample.ProcID]int64{}
	for id, tk := range d.tickets {
		if j := d.engine.Get(id); j != nil && j.State != govern.JobQueued && !j.Bound && !tk.agent.IsZero() {
			if cur, ok := pending[tk.agent]; !ok || tk.admitClock < cur {
				pending[tk.agent] = tk.admitClock
			}
		}
	}
	_, step := d.sampler.Clock()
	live := map[sample.ProcID]bool{}
	for _, top := range d.lightTops() {
		live[top.ID] = true
		if c, ok := pending[top.Agent.Root]; ok && top.Proc.Create+step >= c {
			continue
		}
		var mem uint64
		var cpu float64
		tree := d.treeOf(top)
		for _, m := range tree {
			mem += m.Proc.Mem
			cpu += m.CPUPct
		}
		why := ""
		switch {
		case mem >= memTh:
			why = fmt.Sprintf("it uses %d MB", mem>>20)
		case cpu >= d.cfg.HeavyDetectCPU:
			if since, ok := d.hot[top.ID]; !ok {
				d.hot[top.ID] = now
			} else if now.Sub(since) >= cpuSustain {
				why = fmt.Sprintf("it has used %.0f%% CPU for %d s", cpu, int(now.Sub(since).Seconds()))
			}
		default:
			delete(d.hot, top.ID)
		}
		if why == "" {
			continue
		}
		delete(d.hot, top.ID)
		a := top.Agent
		j := d.engine.AddDetected(govern.Request{Session: a.Session, Agent: a.N,
			AgentKey: fmt.Sprintf("%d:%d", a.Root.PID, a.Root.Create), Class: "detected",
			Cmd: redact.Short(top.Proc.Cmdline)}, int(mem>>20), now)
		if lu := d.light[top.ID]; lu != nil && lu.frozen {
			d.engine.SetFrozen(j.ID, true, lu.since)
		}
		delete(d.light, top.ID)
		d.tracker.MarkJob(top, j.ID, true)
		d.engine.Usage(j.ID, int(mem>>20), cpu, len(tree))
		d.fastTill = now.Add(5 * time.Second)
		d.event(ipc.Event{Kind: "detect", Job: j.ID, Class: j.Req.Class, Cmd: j.Req.Cmd, Agent: a.N, MB: int(mem >> 20),
			PID: top.ID.PID, Note: "heavy (detected): never asked for a slot, " + why})
	}
	for id := range d.hot {
		if !live[id] {
			delete(d.hot, id)
		}
	}
}

// unitInfo is what freezePass knows about one unit.
type unitInfo struct {
	job     *govern.Job // heavy units
	light   *lightUnit  // light units
	top     *detect.Member
	members []*detect.Member
	frozen  bool // after this pass's plan
}

// freezePass asks the planner what should be frozen and makes the processes
// match. The process-level work is a reconcile: every governable process of a
// frozen unit should be in the freeze journal and nothing else should. That
// one rule also covers children that appear after a freeze, processes that
// exit while frozen and whatever an odd sequence leaves behind.
func (d *Daemon) freezePass(now time.Time) {
	byJob := map[int][]*detect.Member{}
	d.tracker.EachMember(func(m *detect.Member) {
		if m.JobID != 0 && governable(m) {
			byJob[m.JobID] = append(byJob[m.JobID], m)
		}
	})
	info := map[int]*unitInfo{}
	var units []govern.Unit
	for _, j := range d.engine.Jobs() {
		ms := byJob[j.ID]
		if !j.Bound || len(ms) == 0 {
			if j.Frozen {
				d.engine.SetFrozen(j.ID, false, now) // nothing of it is left to hold
			}
			continue
		}
		if until, ok := d.noFreeze[j.ID]; ok && now.Before(until) && !j.Frozen {
			continue
		}
		units = append(units, govern.Unit{ID: j.ID, Heavy: true, Started: j.Admitted, Frozen: j.Frozen, FrozenSince: j.FrozenSince,
			NoRoom: j.Frozen && d.noRoom(ms)})
		info[j.ID] = &unitInfo{job: j, members: ms, frozen: j.Frozen}
	}
	// Light trees matter at RED, and afterwards until they all run again.
	if d.level >= govern.Red || len(d.light) > 0 {
		live := map[sample.ProcID]bool{}
		for _, top := range d.lightTops() {
			live[top.ID] = true
			lu := d.light[top.ID]
			if lu == nil {
				d.lightSeq--
				lu = &lightUnit{n: d.lightSeq}
				d.light[top.ID] = lu
			}
			units = append(units, govern.Unit{ID: lu.n, Started: top.FirstSeen, Frozen: lu.frozen, FrozenSince: lu.since})
			info[lu.n] = &unitInfo{light: lu, top: top, members: d.treeOf(top), frozen: lu.frozen}
		}
		for id := range d.light {
			if !live[id] {
				delete(d.light, id)
			}
		}
	}
	if len(units) == 0 && d.act.FrozenCount() == 0 {
		return
	}

	var plan govern.Plan
	if len(units) > 0 {
		plan = d.freezer.Plan(now, d.level, units)
	}
	if now.Before(d.holdOff) {
		plan.Freeze, plan.Kill = nil, nil // the user said thaw: leave things alone for a while
	}
	for _, id := range plan.Kill {
		d.killUnit(info[id], plan.Why[id])
		info[id].frozen = false
	}
	for _, id := range plan.Freeze {
		info[id].frozen = true
	}
	for _, id := range plan.Thaw {
		info[id].frozen = false
	}

	// Freeze what should be frozen and is not: the units of this plan first
	// (newest first), then stragglers of units frozen earlier. Within a unit,
	// children before parents.
	order := append([]int(nil), plan.Freeze...)
	planned := map[int]bool{}
	for _, id := range plan.Freeze {
		planned[id] = true
	}
	for _, u := range units {
		if info[u.ID].frozen && !planned[u.ID] {
			order = append(order, u.ID)
		}
	}
	want := map[sample.ProcID]bool{}
	trim := d.cfg.TrimFrozen && (runtime.GOOS == "windows" || d.o.Backend != nil)
	for _, id := range order {
		ui := info[id]
		var todo []*detect.Member
		byID := map[sample.ProcID]*detect.Member{}
		for _, m := range ui.members {
			if until, ok := d.refused[m.ID]; ok && now.Before(until) {
				continue
			}
			want[m.ID] = true
			if !d.act.Frozen(m.ID) {
				todo = append(todo, m)
				byID[m.ID] = m
			}
		}
		childrenFirst(todo)
		ids := make([]sample.ProcID, len(todo))
		for i, m := range todo {
			ids[i] = m.ID
		}
		for _, r := range d.act.FreezeTree(ids) {
			m := byID[r.ID]
			switch {
			case r.Err == nil:
				m.Frozen = true
				d.hold(m)
				if trim {
					d.act.Trim(r.ID)
				}
			case errors.Is(r.Err, actuate.ErrGone), errors.Is(r.Err, actuate.ErrStale):
				delete(want, r.ID)
			default:
				delete(want, r.ID)
				d.refused[r.ID] = now.Add(refuseRetry)
				d.logf("could not freeze pid %d (%s): %v", r.ID.PID, m.Proc.Name, r.Err)
			}
		}
	}

	// Thaw what is frozen and should not be: processes that are no longer
	// tracked first (they have exited), then the rest, parents before
	// children.
	var extra []sample.ProcID
	var tracked []*detect.Member
	for _, id := range d.act.FrozenIDs() {
		if want[id] {
			continue
		}
		if m := d.tracker.Member(id); m != nil {
			tracked = append(tracked, m)
		} else {
			extra = append(extra, id)
		}
	}
	parentsFirst(tracked)
	for _, m := range tracked {
		extra = append(extra, m.ID)
	}
	for _, r := range d.act.ThawTree(extra) {
		if m := d.tracker.Member(r.ID); m != nil && r.Err == nil {
			m.Frozen = false
		}
		if h := d.held[r.ID]; h != nil && h.thawed.IsZero() {
			h.thawed = now
		}
		if r.Err != nil {
			d.logf("could not thaw pid %d: %v", r.ID.PID, r.Err)
		}
	}

	// Record what happened to the units.
	for _, id := range plan.Freeze {
		ui := info[id]
		n := 0
		for _, m := range ui.members {
			if m.Frozen {
				n++
			}
		}
		if n == 0 {
			// Nothing of it could be frozen: leave it out of the plans for a
			// while instead of trying on every pass.
			d.noFreeze[id] = now.Add(refuseRetry)
			continue
		}
		d.setUnitFrozen(ui, true, now)
		d.unitEvent("freeze", ui, fmt.Sprintf("%s (%d processes)", plan.Why[id], n), 0)
	}
	for _, id := range plan.Thaw {
		ui := info[id]
		was := d.frozenSince(ui)
		d.setUnitFrozen(ui, false, now)
		d.unitEvent("thaw", ui, plan.Why[id], now.Sub(was))
	}
	if len(plan.Freeze)+len(plan.Thaw)+len(plan.Kill) > 0 {
		d.fastTill = now.Add(5 * time.Second)
	}
	if d.level < govern.Red {
		for id, lu := range d.light {
			if !lu.frozen {
				delete(d.light, id)
			}
		}
	}
}

func (d *Daemon) frozenSince(ui *unitInfo) time.Time {
	if ui.job != nil {
		return ui.job.FrozenSince
	}
	return ui.light.since
}

func (d *Daemon) setUnitFrozen(ui *unitInfo, frozen bool, now time.Time) {
	if ui.job != nil {
		d.engine.SetFrozen(ui.job.ID, frozen, now)
		return
	}
	ui.light.frozen = frozen
	if frozen {
		ui.light.since = now
	}
}

// unitEvent logs something that happened to a whole unit. frozenFor is how
// long it had been frozen (thaw events).
func (d *Daemon) unitEvent(kind string, ui *unitInfo, note string, frozenFor time.Duration) {
	e := ipc.Event{Kind: kind, Level: d.level.String(), Note: note, WaitMs: frozenFor.Milliseconds()}
	var mem uint64
	for _, m := range ui.members {
		mem += m.Proc.Mem
	}
	e.MB = int(mem >> 20)
	if j := ui.job; j != nil {
		e.Job, e.Class, e.Cmd, e.Agent, e.Session = j.ID, j.Req.Class, j.Req.Cmd, j.Req.Agent, j.Req.Session
	} else if ui.top != nil {
		e.PID, e.Cmd, e.Agent = ui.top.ID.PID, redact.Short(ui.top.Proc.Cmdline), ui.top.Agent.N
	}
	d.event(e)
}

// killUnit ends a heavy job's tree, parents first so nothing is restarted.
// Only kill_on_red reaches this, and the choke point checks that again.
func (d *Daemon) killUnit(ui *unitInfo, why string) {
	ms := append([]*detect.Member(nil), ui.members...)
	parentsFirst(ms)
	n := 0
	for _, m := range ms {
		err := d.act.Kill(m.ID, actuate.KillOnRed)
		delete(d.held, m.ID)
		if err == nil {
			n++
			m.Frozen = false
		} else if !errors.Is(err, actuate.ErrGone) && !errors.Is(err, actuate.ErrStale) {
			d.logf("could not end pid %d (%s): %v", m.ID.PID, m.Proc.Name, err)
		}
	}
	if ui.job != nil {
		d.engine.MarkKilled(ui.job.ID)
	}
	d.unitEvent("kill", ui, fmt.Sprintf("%s (%d processes)", why, n), 0)
}

// thawEverything resumes all the governor froze. The caller holds the lock.
func (d *Daemon) thawEverything(now time.Time, why string) (int, []error) {
	if d.act == nil {
		return 0, nil
	}
	n, errs := d.act.ThawAll()
	for _, j := range d.engine.Jobs() {
		if j.Frozen {
			d.engine.SetFrozen(j.ID, false, now)
		}
	}
	for _, lu := range d.light {
		lu.frozen = false
	}
	for _, h := range d.held {
		if h.thawed.IsZero() {
			h.thawed = now
		}
	}
	d.tracker.EachMember(func(m *detect.Member) {
		if m.Frozen {
			m.Frozen = d.act.Frozen(m.ID)
		}
	})
	if n > 0 || len(errs) > 0 {
		d.event(ipc.Event{Kind: "thaw-all", Level: d.level.String(), Note: fmt.Sprintf("%s: %d processes resumed, %d could not be", why, n, len(errs))})
	}
	return n, errs
}

// watchStuck thaws everything and ends the governor when the loop has
// stopped making passes while processes are frozen. A governor that cannot
// run must not leave anything frozen (safety rule S12).
func (d *Daemon) watchStuck(done <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	prev := time.Now()
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			gap := now.Sub(prev)
			prev = now
			if gap > 3*time.Second {
				// This goroutine was not running either: the whole machine
				// slept or stalled. Give the loop time to catch up.
				d.lastPass.Store(now.UnixNano())
				continue
			}
			if d.act == nil || d.act.FrozenCount() == 0 {
				continue
			}
			if idle := now.Sub(time.Unix(0, d.lastPass.Load())); idle > stuckAfter {
				n, _ := d.act.ThawAll()
				d.logf("the governor loop has not run for %v: thawed %d processes and stopping", idle.Round(time.Second), n)
				os.Exit(3)
			}
		}
	}
}

func (d *Daemon) handleThaw(r *ipc.Req) {
	d.mu.Lock()
	d.touch()
	now := time.Now()
	n, errs := d.thawEverything(now, "thaw --all")
	d.holdOff = now.Add(thawHold)
	d.mu.Unlock()
	resp := ipc.ThawResp{Thawed: n, HoldSecs: int(thawHold.Seconds())}
	for _, e := range errs {
		resp.Errors = append(resp.Errors, e.Error())
	}
	reply(r, resp)
}

// handleReap lists the processes that outlived their agent and, when asked,
// ends them. Nothing else is ever ended here: the list is exactly what
// `status` shows as leftovers.
func (d *Daemon) handleReap(r *ipc.Req) {
	var req ipc.ReapReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	var resp ipc.ReapResp
	left := d.tracker.Leftovers()
	// Parents first, so a supervisor cannot restart what was just ended.
	parentsFirst(left)
	// A person's yes covers the list they saw. Without one, every leftover
	// is meant.
	only := make(map[sample.ProcID]bool, len(req.Only))
	for _, id := range req.Only {
		only[sample.ProcID{PID: id.PID, Create: id.Create}] = true
	}
	asked := 0
	for _, m := range left {
		p := ipc.ReapProc{PID: m.ID.PID, Create: m.ID.Create, Name: m.Proc.Name, Cmd: redact.Short(m.Proc.Cmdline), Agent: m.Agent.Name, MB: int(m.Proc.Mem >> 20)}
		switch {
		case !req.Yes:
		case len(only) > 0 && !only[m.ID]:
			p.Reason = "not in the list that was confirmed"
		default:
			asked++
			switch err := d.act.Kill(m.ID, actuate.KillReap); {
			case err == nil, errors.Is(err, actuate.ErrGone):
				p.Ended = true
				resp.Ended++
				m.Frozen = false
			default:
				p.Reason = err.Error()
			}
		}
		resp.Procs = append(resp.Procs, p)
	}
	if asked > 0 {
		d.event(ipc.Event{Kind: "reap", Note: fmt.Sprintf("%d of %d leftover processes ended", resp.Ended, asked)})
		d.kickNow()
	}
	d.mu.Unlock()
	reply(r, resp)
}
