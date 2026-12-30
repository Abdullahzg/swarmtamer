package govern

import (
	"fmt"
	"sort"
	"time"
)

// EngineConfig tunes admission.
type EngineConfig struct {
	// Slots is how many heavy jobs may run at once when the next one's size
	// is only a guess (the class default): a count, because nothing better is
	// known about it.
	Slots int
	// Pack is how many heavy jobs may run at once when the next one's size
	// has been measured on an earlier run. Then the memory rule decides (the
	// job's measured size must fit above the floor, counting what is promised
	// to jobs still growing) and Pack is only a ceiling. Zero means Slots is
	// the limit for every job: an explicit number in the settings.
	Pack       int
	FloorMB    int           // available memory that must remain after a job's estimate
	SoftGrace  time.Duration // an admitted job with no process gives its slot back after this
	MaxWait    time.Duration // a ticket waiting this long is let through (fail-open)
	Lease      time.Duration // an admitted job that never shows a process is dropped after this
	ServerWarm time.Duration // a server-class job gives its slot back after this
	AgeBoost   time.Duration // a ticket waiting this long ignores session fairness
}

// DefaultEngineConfig returns the shipped values.
func DefaultEngineConfig(total uint64, th Thresholds) EngineConfig {
	return EngineConfig{
		Slots:      DefaultSlots(total),
		FloorMB:    int(th.AdmitFloor / mb),
		SoftGrace:  20 * time.Second,
		MaxWait:    480 * time.Second,
		Lease:      10 * time.Minute,
		ServerWarm: 20 * time.Second,
		AgeBoost:   60 * time.Second,
	}
}

// Job states.
const (
	JobQueued  = "queued"
	JobSoft    = "soft"    // admitted, no process seen yet
	JobRunning = "running" // bound to a process tree
	JobWarm    = "warm"    // a server past its warm-up: runs without a slot
	JobFrozen  = "frozen"
)

// Request is what a client asks a slot for.
type Request struct {
	Session   string
	Agent     int    // display number of the agent, 0 when unknown
	AgentKey  string // stable identity of the agent root, "" when unknown
	Subagent  string
	ToolUseID string
	Class     string
	Cmd       string // redacted short form, for views only
	Sig       string
	Repo      string
	EstMB     int // class default; the engine may replace it with a learned value
	Exclusive bool
	Server    bool
	Now       bool // a human jumping the queue
}

// Job is a ticket through its whole life: queued, admitted, running, done.
type Job struct {
	ID    int
	Req   Request
	State string

	EstMB   int
	Learned bool

	Enqueued time.Time
	Admitted time.Time
	BoundAt  time.Time

	Forced    bool // let through by MaxWait
	HoldsSlot bool
	Bound     bool
	Detected  bool // never gated: found by its size
	PostSeen  bool // the tool reported completion

	MemMB  int
	PeakMB int
	CPU    float64
	Procs  int

	Frozen      bool
	FrozenSince time.Time
	FrozenTotal time.Duration
	Killed      bool // ended by the governor (kill_on_red)
	Told        bool // the tool that started it has been told what happened to it

	Reason string // for queued tickets: why it is still waiting

	// Recorded at admission, for tests and the event log.
	AdmitAvailMB    int
	AdmitReservedMB int
	AdmitOthers     int
	AdmitLevel      Level
}

// Engine is the queue and the admission rule. It is pure: every call gets
// the time and the readings it needs.
type Engine struct {
	Cfg   EngineConfig
	Est   *Estimates
	jobs  map[int]*Job
	next  int
	level Level
}

// NewEngine returns an empty engine.
func NewEngine(cfg EngineConfig, est *Estimates) *Engine {
	if est == nil {
		est = NewEstimates()
	}
	if cfg.Slots < 1 {
		cfg.Slots = 1
	}
	return &Engine{Cfg: cfg, Est: est, jobs: map[int]*Job{}}
}

// Enqueue adds a ticket to the queue.
func (e *Engine) Enqueue(r Request, now time.Time) *Job {
	e.next++
	j := &Job{ID: e.next, Req: r, State: JobQueued, Enqueued: now, EstMB: r.EstMB, Reason: "waiting for the next check"}
	if mb, ok := e.Est.Get(r.Repo, r.Class, r.Sig); ok {
		j.EstMB, j.Learned = mb, true
	}
	if j.EstMB <= 0 {
		j.EstMB = 512
	}
	e.jobs[j.ID] = j
	return j
}

// AddDetected records a heavy job that was never gated, found by its size.
// It holds a slot so new admissions account for it.
func (e *Engine) AddDetected(r Request, memMB int, now time.Time) *Job {
	e.next++
	j := &Job{ID: e.next, Req: r, State: JobRunning, Enqueued: now, Admitted: now, BoundAt: now, Bound: true,
		HoldsSlot: true, Detected: true, EstMB: memMB, MemMB: memMB, PeakMB: memMB}
	e.jobs[j.ID] = j
	return j
}

// Get returns a job by id.
func (e *Engine) Get(id int) *Job { return e.jobs[id] }

// ByToolUse finds a live job by session and tool use id.
func (e *Engine) ByToolUse(session, toolUseID string) *Job {
	if toolUseID == "" {
		return nil
	}
	for _, j := range e.jobs {
		if j.Req.ToolUseID == toolUseID && (session == "" || j.Req.Session == session) {
			return j
		}
	}
	return nil
}

// Cancel removes a queued ticket, or releases an admitted job that never
// showed a process (its client went away). It leaves bound jobs alone.
func (e *Engine) Cancel(id int) bool {
	j := e.jobs[id]
	if j == nil || j.Bound {
		return false
	}
	delete(e.jobs, id)
	return true
}

// Bind marks that the job's process tree has appeared.
func (e *Engine) Bind(id int, now time.Time) {
	j := e.jobs[id]
	if j == nil || j.Bound || j.State == JobQueued {
		return
	}
	j.Bound, j.BoundAt = true, now
	j.State = JobRunning
	j.HoldsSlot = true // a late bind takes its slot back: the command is running either way
}

// Usage records what the job's tree uses right now.
func (e *Engine) Usage(id, memMB int, cpu float64, procs int) {
	j := e.jobs[id]
	if j == nil {
		return
	}
	j.MemMB, j.CPU, j.Procs = memMB, cpu, procs
	if memMB > j.PeakMB {
		j.PeakMB = memMB
	}
}

// SetFrozen records a freeze or a thaw.
func (e *Engine) SetFrozen(id int, frozen bool, now time.Time) {
	j := e.jobs[id]
	if j == nil || j.Frozen == frozen {
		return
	}
	j.Frozen = frozen
	if frozen {
		j.FrozenSince = now
		j.State = JobFrozen
	} else {
		j.FrozenTotal += now.Sub(j.FrozenSince)
		if j.HoldsSlot {
			j.State = JobRunning
		} else {
			j.State = JobWarm
		}
	}
}

// FrozenFor is how long the job has been frozen in all, up to now.
func (j *Job) FrozenFor(now time.Time) time.Duration {
	d := j.FrozenTotal
	if j.Frozen {
		d += now.Sub(j.FrozenSince)
	}
	return d
}

// MarkKilled records that the governor ended the job's processes.
func (e *Engine) MarkKilled(id int) {
	if j := e.jobs[id]; j != nil {
		j.Killed = true
	}
}

// Demote returns a job's slot while its processes live on: the tool call
// ended but something it started is still running.
func (e *Engine) Demote(id int) {
	j := e.jobs[id]
	if j == nil || j.State == JobQueued {
		return
	}
	j.HoldsSlot = false
	j.PostSeen = true
	if !j.Frozen {
		j.State = JobWarm
	}
}

// Finish ends a job and feeds its peak into the estimates.
func (e *Engine) Finish(id int, now time.Time) *Job {
	j := e.jobs[id]
	if j == nil {
		return nil
	}
	delete(e.jobs, id)
	// A job the governor ended itself never reached its real size.
	if j.Bound && !j.Detected && !j.Killed && j.PeakMB > 0 && !j.Req.Server {
		e.Est.Observe(j.Req.Repo, j.Req.Class, j.Req.Sig, j.PeakMB, now)
	}
	return j
}

// Running counts jobs holding a slot.
func (e *Engine) Running() int {
	n := 0
	for _, j := range e.jobs {
		if j.HoldsSlot {
			n++
		}
	}
	return n
}

// Queued counts waiting tickets.
func (e *Engine) Queued() int {
	n := 0
	for _, j := range e.jobs {
		if j.State == JobQueued {
			n++
		}
	}
	return n
}

// FrozenCount counts frozen jobs.
func (e *Engine) FrozenCount() int {
	n := 0
	for _, j := range e.jobs {
		if j.Frozen {
			n++
		}
	}
	return n
}

const (
	reserveHold  = 10 * time.Second // full reservation while a job ramps up
	reserveDecay = 60 * time.Second // nothing reserved after this
)

func (j *Job) reserved(now time.Time) int {
	if !j.HoldsSlot || j.Detected {
		return 0
	}
	if !j.Bound {
		return j.EstMB
	}
	rem := j.EstMB - j.PeakMB
	if rem <= 0 {
		return 0
	}
	if j.Learned {
		// A measured size is what the job is expected to reach, whenever it
		// gets there: what it has not taken yet stays set aside until it ends.
		return rem
	}
	// A guess may be far too high, so it is given up with time.
	age := now.Sub(j.BoundAt)
	switch {
	case age <= reserveHold:
		return rem
	case age >= reserveDecay:
		return 0
	}
	return int(float64(rem) * float64(reserveDecay-age) / float64(reserveDecay-reserveHold))
}

// Reserved is memory promised to admitted jobs that have not reached their
// expected size yet. It shrinks as real usage appears. Free memory minus this
// is what will be left when every running job is as large as it is expected
// to get: the figure a new job has to fit in.
func (e *Engine) Reserved(now time.Time) int {
	total := 0
	for _, j := range e.jobs {
		total += j.reserved(now)
	}
	return total
}

// Jobs returns admitted jobs, oldest admission first.
func (e *Engine) Jobs() []*Job {
	var out []*Job
	for _, j := range e.jobs {
		if j.State != JobQueued {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].Admitted.Equal(out[b].Admitted) {
			return out[a].Admitted.Before(out[b].Admitted)
		}
		return out[a].ID < out[b].ID
	})
	return out
}

// Queue returns waiting tickets in the order they will be admitted.
func (e *Engine) Queue(now time.Time) []*Job {
	perSession := map[string]int{}
	for _, j := range e.jobs {
		if j.HoldsSlot {
			perSession[j.Req.Session]++
		}
	}
	var out []*Job
	for _, j := range e.jobs {
		if j.State == JobQueued {
			out = append(out, j)
		}
	}
	// Fairness: a human first, then the session with the fewest running jobs,
	// then first in, first out. A ticket that has waited long enough ignores
	// the session rule, so a busy session cannot be starved.
	weight := func(j *Job) int {
		if now.Sub(j.Enqueued) >= e.Cfg.AgeBoost && e.Cfg.AgeBoost > 0 {
			return 0
		}
		return perSession[j.Req.Session]
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if x.Req.Now != y.Req.Now {
			return x.Req.Now
		}
		if wx, wy := weight(x), weight(y); wx != wy {
			return wx < wy
		}
		if !x.Enqueued.Equal(y.Enqueued) {
			return x.Enqueued.Before(y.Enqueued)
		}
		return x.ID < y.ID
	})
	return out
}

// Position returns the 1-based place of a ticket in the queue (0 if it is
// not waiting).
func (e *Engine) Position(id int, now time.Time) int {
	for i, j := range e.Queue(now) {
		if j.ID == id {
			return i + 1
		}
	}
	return 0
}

// Limit is the most heavy jobs that may run at once with j as the next one
// in. A job whose size has been measured is limited by memory, up to Pack; a
// job known only by its class default is held to the cautious count.
func (e *Engine) Limit(j *Job) int {
	if j.Learned && e.Cfg.Pack > e.Cfg.Slots {
		return e.Cfg.Pack
	}
	return e.Cfg.Slots
}

func (e *Engine) admit(j *Job, now time.Time, availMB, reserved, others int, level Level) {
	j.State, j.HoldsSlot, j.Admitted, j.Reason = JobSoft, true, now, ""
	j.AdmitAvailMB, j.AdmitReservedMB, j.AdmitOthers, j.AdmitLevel = availMB, reserved, others, level
}

// Step runs the housekeeping and then admits every ticket the rules allow.
// It returns the newly admitted jobs and the jobs it dropped on lease.
func (e *Engine) Step(now time.Time, level Level, availMB int) (admitted, expired []*Job) {
	e.level = level
	for id, j := range e.jobs {
		switch {
		case j.State == JobQueued && !j.Learned:
			// A job of this kind may have finished while this one waited: its
			// measured size replaces the guess.
			if mb, ok := e.Est.Get(j.Req.Repo, j.Req.Class, j.Req.Sig); ok {
				j.EstMB, j.Learned = mb, true
			}
		case j.State == JobSoft && !j.Bound && now.Sub(j.Admitted) >= e.Cfg.Lease:
			// Its process never appeared and nobody reported back.
			delete(e.jobs, id)
			expired = append(expired, j)
		case j.State == JobSoft && j.HoldsSlot && now.Sub(j.Admitted) >= e.Cfg.SoftGrace:
			// Probably sitting at a permission prompt: return the slot, keep the ticket.
			j.HoldsSlot = false
		case j.Req.Server && j.Bound && j.HoldsSlot && !j.Frozen && now.Sub(j.BoundAt) >= e.Cfg.ServerWarm:
			j.HoldsSlot = false
			j.State = JobWarm
		}
	}

	queue := e.Queue(now)
	if len(queue) == 0 {
		return admitted, expired
	}
	running, exclusive := 0, false
	for _, j := range e.jobs {
		if j.HoldsSlot {
			running++
			exclusive = exclusive || j.Req.Exclusive
		}
	}
	reserved := e.Reserved(now)

	// Fail-open: nobody waits longer than MaxWait, whatever the reason.
	for _, j := range queue {
		if e.Cfg.MaxWait > 0 && now.Sub(j.Enqueued) >= e.Cfg.MaxWait {
			e.admit(j, now, availMB, reserved, running, level)
			j.Forced = true
			admitted = append(admitted, j)
			running++
			reserved += j.EstMB
		}
	}

	for {
		// Re-read the order after every admission: the session that just got
		// a slot goes to the back.
		rest := e.Queue(now)
		if len(rest) == 0 {
			break
		}
		j := rest[0]
		limit := e.Limit(j)
		why := ""
		switch {
		case level >= Red:
			why = "memory is critically low (RED); waiting for it to recover"
		case exclusive:
			why = "an exclusive build has the whole machine"
		case j.Req.Exclusive && running > 0:
			why = fmt.Sprintf("needs the whole machine; waiting for %d running job(s)", running)
		case running == 0:
			// Always let one heavy job run below RED: no deadlock.
		case level != Green:
			why = fmt.Sprintf("memory pressure (%s): one heavy job at a time", level)
		case running >= limit:
			switch {
			case e.Cfg.Pack > e.Cfg.Slots && !j.Learned:
				why = fmt.Sprintf("first run of this kind of command, so its size is a guess: waiting for one of the %d running to finish", running)
			case limit == e.Cfg.Pack && e.Cfg.Pack > e.Cfg.Slots:
				why = fmt.Sprintf("%d heavy jobs are running, one for each processor thread: waiting for one to finish", running)
			case limit == 1:
				why = "the one slot is busy"
			default:
				why = fmt.Sprintf("all %d slots are busy", limit)
			}
		case availMB-reserved-j.EstMB < e.Cfg.FloorMB:
			why = fmt.Sprintf("not enough free memory yet (job needs about %d MB)", j.EstMB)
		}
		if why != "" {
			// First in, first out: a blocked head blocks the rest, so a large
			// job is never starved by smaller ones slipping past it.
			j.Reason = why
			for _, k := range rest[1:] {
				k.Reason = "behind an earlier job in the queue"
			}
			break
		}
		e.admit(j, now, availMB, reserved, running, level)
		admitted = append(admitted, j)
		running++
		reserved += j.EstMB
		exclusive = exclusive || j.Req.Exclusive
	}
	return admitted, expired
}
