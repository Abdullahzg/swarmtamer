package daemon

import (
	"encoding/json"
	"os"
	"sort"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/govern"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// OffFile lists the chats the governor was turned off for (`chat off`), so a
// governor that is started again (an update, `down` and `up`) still leaves
// them alone. An entry goes when its agent has ended.
const OffFile = "chats-off.json"

// offGrace is how long an off chat may be missing from the process table
// before it is forgotten. Right after a start not every agent is seen yet.
const offGrace = time.Minute

type offEntry struct {
	PID    uint32 `json:"pid"`
	Create int64  `json:"create"`
}

func (d *Daemon) loadOff() {
	d.off, d.offMissed = map[sample.ProcID]bool{}, map[sample.ProcID]time.Time{}
	b, err := os.ReadFile(d.o.Paths.File(OffFile))
	if err != nil {
		return
	}
	var list []offEntry
	if json.Unmarshal(b, &list) != nil {
		return
	}
	for _, e := range list {
		d.off[sample.ProcID{PID: e.PID, Create: e.Create}] = true
	}
}

func (d *Daemon) saveOff() {
	path := d.o.Paths.File(OffFile)
	if len(d.off) == 0 {
		os.Remove(path)
		return
	}
	list := make([]offEntry, 0, len(d.off))
	for id := range d.off {
		list = append(list, offEntry{id.PID, id.Create})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].PID < list[j].PID })
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil && os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}

// applyOff marks the agents whose chat is off and forgets the entries whose
// agent has ended. It runs after every look at the process table. The caller
// holds the lock.
func (d *Daemon) applyOff(now time.Time) {
	if len(d.off) == 0 {
		return
	}
	seen := map[sample.ProcID]bool{}
	for _, a := range d.tracker.Agents() {
		if d.off[a.Root] && a.RootAlive {
			a.Off = true
			seen[a.Root] = true
		}
	}
	changed := false
	for id := range d.off {
		if seen[id] {
			delete(d.offMissed, id)
			continue
		}
		since, ok := d.offMissed[id]
		if !ok {
			d.offMissed[id] = now
		} else if now.Sub(since) > offGrace {
			delete(d.off, id)
			delete(d.offMissed, id)
			changed = true
		}
	}
	if changed {
		d.saveOff()
	}
}

// handleChat turns the governor off or on for one chat: the agent the caller
// runs in (`chat off`, `chat on`). An off chat is still shown, and nothing of
// it is queued, slowed, frozen or ended; every other chat is governed as
// before.
func (d *Daemon) handleChat(r *ipc.Req) {
	var req ipc.ChatReq
	if !read(r, &req) {
		return
	}
	now := time.Now()
	d.mu.Lock()
	d.touch()
	var resp ipc.ChatResp
	if a := d.agentOf(req.Caller); a != nil {
		resp.Found, resp.Agent, resp.Name = true, a.N, a.Name
		if a.Label != "" {
			resp.Name = a.Label
		}
		switch {
		case req.Set == "off" && !a.Off:
			a.Off = true
			d.off[a.Root] = true
			d.saveOff()
			// Nothing of this chat stays paused or in line. The next pass
			// pauses again what other chats still need paused.
			d.thawEverything(now, "a chat was turned off")
			for id, tk := range d.tickets {
				j := d.engine.Get(id)
				if tk.agent != a.Root || j == nil || j.Bound || j.State != govern.JobQueued {
					continue
				}
				d.engine.Cancel(id)
				tk.finish()
				delete(d.tickets, id)
			}
			d.event(ipc.Event{Kind: "chat-off", Agent: a.N, Session: a.Session, Note: "its user turned the governor off for this chat"})
			d.logf("agent #%d (%s): the governor is off for this chat", a.N, resp.Name)
		case req.Set == "on" && a.Off:
			a.Off = false
			delete(d.off, a.Root)
			delete(d.offMissed, a.Root)
			d.saveOff()
			d.event(ipc.Event{Kind: "chat-on", Agent: a.N, Session: a.Session})
			d.logf("agent #%d (%s): the governor is on again for this chat", a.N, resp.Name)
		}
		resp.Off = a.Off
	}
	d.mu.Unlock()
	d.kickNow()
	reply(r, resp)
}

// chatOff reports whether the caller's chat is off. The caller holds the lock.
func (d *Daemon) chatOff(c ipc.Caller) bool {
	if len(d.off) == 0 {
		return false
	}
	a := d.agentOf(c)
	return a != nil && a.Off
}
