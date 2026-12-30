package govern

import (
	"sort"
	"time"
)

// Unit is one process tree the governor can freeze as a whole: a heavy job
// (gated or found by its size), or at RED any other work tree of an agent.
type Unit struct {
	ID          int // job id for a heavy unit; any other stable number for a light one
	Heavy       bool
	Started     time.Time // age: when the job was admitted or the tree first seen
	Frozen      bool
	FrozenSince time.Time
	// NoRoom marks a frozen unit whose memory left RAM while it was frozen
	// (trimmed or swapped out) when there is not enough available for it to
	// come back. Thawing it would only bring the pressure back, so recovery
	// waits. The MaxFreeze limit still applies.
	NoRoom bool
}

// FreezeConfig tunes freezing.
type FreezeConfig struct {
	// MaxFreeze is the longest a job may stay frozen while the level is below
	// RED.
	MaxFreeze time.Duration
	// Settle is how long the level must be YELLOW or better before thawing
	// starts.
	Settle time.Duration
	// ThawGap is the pause between two thaws during recovery.
	ThawGap time.Duration
	// KillOnRed ends the newest heavy job at RED (the owner's opt-in).
	KillOnRed bool
	// KillGap is the pause between two kills, so memory can come back first.
	KillGap time.Duration
}

// DefaultFreezeConfig returns the shipped values.
func DefaultFreezeConfig() FreezeConfig {
	return FreezeConfig{MaxFreeze: 180 * time.Second, Settle: 5 * time.Second, ThawGap: 5 * time.Second, KillGap: 10 * time.Second}
}

// Plan is what to do this pass.
type Plan struct {
	Freeze []int // newest first
	Thaw   []int // in this order
	Kill   []int // at most one per pass
	Why    map[int]string
}

// Freezer decides which trees are frozen. It is pure: it never touches a
// process, it only answers with a plan. The rules (spec 5.5):
//
//	GREEN, YELLOW  nothing new is frozen. Once the level has been YELLOW or
//	               better for Settle, frozen jobs are thawed one at a time,
//	               the longest frozen first, ThawGap apart, and only while
//	               there is room for the memory they take back.
//	ORANGE         one heavy job runs; the others are frozen, newest first.
//	               The running job changes often enough that none waits
//	               longer than MaxFreeze.
//	RED            every tree is frozen except the oldest heavy job. With
//	               KillOnRed the newest heavy job is ended.
//
// Below RED at least one heavy job always runs, and no job stays frozen
// longer than MaxFreeze.
type Freezer struct {
	Cfg FreezeConfig

	calm      bool
	calmSince time.Time
	roomSince time.Time // since when the first job in line has had room to come back
	lastThaw  time.Time
	lastKill  time.Time
	wasRed    bool
	redLeft   time.Time // when the level last came down from RED

	keeper      int // the heavy job that runs at ORANGE and RED (0: none chosen)
	keeperSince time.Time
	// immune jobs were thawed because they reached MaxFreeze: they are not
	// frozen again before the time given.
	immune map[int]time.Time
}

// NewFreezer returns a freezer with the given settings.
func NewFreezer(cfg FreezeConfig) *Freezer {
	d := DefaultFreezeConfig()
	if cfg.MaxFreeze <= 0 {
		cfg.MaxFreeze = d.MaxFreeze
	}
	if cfg.Settle <= 0 {
		cfg.Settle = d.Settle
	}
	if cfg.ThawGap <= 0 {
		cfg.ThawGap = d.ThawGap
	}
	if cfg.KillGap <= 0 {
		cfg.KillGap = d.KillGap
	}
	return &Freezer{Cfg: cfg, immune: map[int]time.Time{}}
}

// Keeper is the heavy job currently chosen to run under pressure (0: none).
func (f *Freezer) Keeper() int { return f.keeper }

// frozenFor is how long a unit has been frozen for the MaxFreeze rule: time
// spent frozen at RED does not count.
func (f *Freezer) frozenFor(u *Unit, now time.Time) time.Duration {
	since := u.FrozenSince
	if f.redLeft.After(since) {
		since = f.redLeft
	}
	return now.Sub(since)
}

// Plan decides what to freeze, thaw or end given the level and the trees.
func (f *Freezer) Plan(now time.Time, level Level, units []Unit) Plan {
	p := Plan{Why: map[int]string{}}
	us := make([]*Unit, len(units))
	for i := range units {
		us[i] = &units[i]
	}
	// Oldest first.
	sort.SliceStable(us, func(a, b int) bool {
		if !us[a].Started.Equal(us[b].Started) {
			return us[a].Started.Before(us[b].Started)
		}
		return us[a].ID < us[b].ID
	})

	calm := level <= Yellow
	if calm && !f.calm {
		f.calmSince = now
	}
	if !calm {
		f.roomSince = time.Time{}
	}
	f.calm = calm
	if f.wasRed && level < Red {
		// Time frozen at RED does not count, and the job that was kept
		// running starts a fresh turn.
		f.redLeft, f.keeperSince = now, now
	}
	f.wasRed = level >= Red

	present := map[int]bool{}
	var heavy, light []*Unit
	for _, u := range us {
		present[u.ID] = true
		if u.Heavy {
			heavy = append(heavy, u)
		} else {
			light = append(light, u)
		}
	}
	for id, until := range f.immune {
		if !present[id] || !now.Before(until) {
			delete(f.immune, id)
		}
	}
	if f.keeper != 0 && !present[f.keeper] {
		f.keeper = 0
	}

	// What each unit will be after this plan.
	frozen := map[int]bool{}
	for _, u := range us {
		frozen[u.ID] = u.Frozen
	}
	heavyThawed := false
	thaw := func(u *Unit, why string) {
		if frozen[u.ID] {
			frozen[u.ID] = false
			p.Thaw = append(p.Thaw, u.ID)
			p.Why[u.ID] = why
			if u.Heavy {
				heavyThawed = true
				f.lastThaw = now
			}
		}
	}
	freeze := func(u *Unit, why string) {
		if !frozen[u.ID] {
			frozen[u.ID] = true
			p.Freeze = append(p.Freeze, u.ID)
			p.Why[u.ID] = why
		}
	}
	setKeeper := func(u *Unit) {
		if f.keeper != u.ID {
			f.keeper, f.keeperSince = u.ID, now
		}
	}
	// longest returns the heavy unit that has been frozen the longest.
	longest := func() *Unit {
		var best *Unit
		for _, u := range heavy {
			if !frozen[u.ID] {
				continue
			}
			if best == nil || u.FrozenSince.Before(best.FrozenSince) {
				best = u
			}
		}
		return best
	}
	running := func() []*Unit {
		var out []*Unit
		for _, u := range heavy {
			if !frozen[u.ID] {
				out = append(out, u)
			}
		}
		return out
	}

	if level >= Red {
		// Keep one tree running: the chosen heavy job, else the oldest heavy
		// job that is running, else the oldest heavy job, else the oldest tree.
		var keep *Unit
		for _, u := range heavy {
			if u.ID == f.keeper && !u.Frozen {
				keep = u
			}
		}
		if keep == nil {
			if r := running(); len(r) > 0 {
				keep = r[0]
			} else if len(heavy) > 0 {
				keep = heavy[0]
			}
		}
		if keep != nil {
			setKeeper(keep)
		} else {
			for _, u := range light {
				if !u.Frozen {
					keep = u
					break
				}
			}
		}
		if f.Cfg.KillOnRed && len(heavy) > 0 && now.Sub(f.lastKill) >= f.Cfg.KillGap {
			victim := heavy[len(heavy)-1]
			p.Kill = append(p.Kill, victim.ID)
			p.Why[victim.ID] = "memory is critically low (RED) and kill_on_red is on: ending the newest heavy job"
			f.lastKill = now
			frozen[victim.ID] = true // nothing more to do to it this pass
			if keep == victim {
				keep = nil
			}
		}
		for i := len(us) - 1; i >= 0; i-- { // newest first
			u := us[i]
			if u != keep {
				freeze(u, "memory is critically low (RED)")
			}
		}
		return p
	}

	// Below RED: light trees are never kept frozen.
	for _, u := range light {
		thaw(u, "memory is no longer critically low")
	}
	if len(heavy) == 0 {
		f.keeper = 0
		return p
	}

	// No job waits longer than MaxFreeze: this rule wins over "one at a time".
	slice := f.Cfg.MaxFreeze / time.Duration(len(heavy))
	for _, u := range heavy {
		if frozen[u.ID] && f.frozenFor(u, now) >= f.Cfg.MaxFreeze {
			thaw(u, "frozen for the maximum time")
			f.immune[u.ID] = now.Add(slice)
			setKeeper(u)
		}
	}
	// At least one heavy job always runs.
	if len(running()) == 0 {
		u := longest()
		thaw(u, "no other heavy job is running")
		setKeeper(u)
	}

	if level == Orange {
		run := running()
		// Take turns: with n heavy jobs each runs for MaxFreeze/n, so none is
		// frozen for more than MaxFreeze*(n-1)/n.
		if next := longest(); next != nil && f.keeper != 0 && now.Sub(f.keeperSince) >= slice {
			thaw(next, "its turn to run")
			setKeeper(next)
			run = running()
		}
		if len(run) > 1 {
			var keep *Unit
			for _, u := range run {
				if u.ID == f.keeper {
					keep = u
				}
			}
			if keep == nil {
				keep = run[0] // the oldest
			}
			setKeeper(keep)
			for i := len(run) - 1; i >= 0; i-- { // newest first
				u := run[i]
				if u == keep {
					continue
				}
				if _, ok := f.immune[u.ID]; ok {
					continue
				}
				freeze(u, "memory pressure (ORANGE): one heavy job at a time")
			}
		} else if len(run) == 1 {
			setKeeper(run[0])
		}
		return p
	}

	// GREEN or YELLOW: recover, one job at a time.
	// The order is strict: if the first in line does not fit, a smaller job
	// behind it does not jump ahead. Room must have been there for Settle as
	// well, so a brief dip in someone else's memory use does not start a thaw.
	u := longest()
	switch {
	case u == nil || u.NoRoom:
		f.roomSince = time.Time{}
	case f.roomSince.IsZero():
		f.roomSince = now
	}
	if u != nil && !u.NoRoom && !heavyThawed && now.Sub(f.calmSince) >= f.Cfg.Settle && now.Sub(f.roomSince) >= f.Cfg.Settle &&
		now.Sub(f.lastThaw) >= f.Cfg.ThawGap {
		thaw(u, "memory pressure has eased")
	}
	if longest() == nil {
		f.keeper = 0
	}
	return p
}
