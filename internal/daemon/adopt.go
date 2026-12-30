package daemon

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

const (
	// maxAdopt is how many programs one name may stand for.
	maxAdopt = 8
	// maxLabel is how long a name given to an agent may be.
	maxLabel = 32
)

// handleAdopt makes a process tree an agent because a person said so
// (`adopt`, `launch`). The tree is then seen and governed like any other;
// nothing remembers it past this governor.
func (d *Daemon) handleAdopt(r *ipc.Req) {
	var req ipc.AdoptReq
	if !read(r, &req) {
		return
	}
	d.mu.Lock()
	d.touch()
	resp := d.adopt(req)
	if len(resp.Agents) > 0 {
		d.fastTill = time.Now().Add(3 * time.Second)
	}
	d.mu.Unlock()
	// A fresh look: the tree's other processes are placed by it, and a
	// process that was not there yet will be for whoever asks again.
	d.kickNow()
	reply(r, resp)
}

func (d *Daemon) adopt(req ipc.AdoptReq) ipc.AdoptResp {
	resp := ipc.AdoptResp{Agents: []ipc.Adopted{}}
	var procs []*sample.Proc
	switch exe := strings.TrimSpace(req.Exe); {
	case req.PID != 0:
		p := d.tracker.Proc(req.PID)
		if p == nil {
			resp.Unknown = true
			return resp
		}
		procs = append(procs, p)
	case exe != "" && detect.IsShell(exe):
		// "bash" or "cmd" names terminals, scripts and other agents' commands
		// all at once.
		resp.Refused = append(resp.Refused, fmt.Sprintf("%s is a shell, and too many different things run in shells; say which one by its pid", cleanLabel(exe)))
		return resp
	case exe != "":
		procs = d.tracker.Named(exe)
		if len(procs) == 0 {
			resp.Unknown = true
			return resp
		}
		if len(procs) > maxAdopt {
			resp.Refused = append(resp.Refused, fmt.Sprintf("%d running programs are named %s; say which one by its pid", len(procs), cleanLabel(exe)))
			return resp
		}
	default:
		resp.Refused = append(resp.Refused, "no pid and no name given")
		return resp
	}
	for _, p := range procs {
		if why := d.notAdoptable(p); why != "" {
			resp.Refused = append(resp.Refused, fmt.Sprintf("pid %d (%s): %s", p.PID, cleanLabel(p.Name), why))
			continue
		}
		label := cleanLabel(req.Label)
		if label == "" {
			label = cleanLabel(strings.TrimSuffix(strings.ToLower(p.Name), ".exe"))
		}
		m := d.tracker.Member(p.ID())
		a, ok := d.tracker.Adopt(p.PID, label)
		if !ok {
			resp.Refused = append(resp.Refused, fmt.Sprintf("pid %d: it has just exited", p.PID))
			continue
		}
		// It was an agent already when the process is a root the table found,
		// or only the wrapper around one.
		renamed := m != nil || a.Root != p.ID()
		resp.Agents = append(resp.Agents, ipc.Adopted{N: a.N, PID: a.Root.PID, Name: label, Renamed: renamed})
		if !renamed {
			d.event(ipc.Event{Kind: "adopt", Agent: a.N, Note: label})
		}
	}
	return resp
}

// notAdoptable says why a process must not become an agent, or "".
func (d *Daemon) notAdoptable(p *sample.Proc) string {
	switch {
	case p.PID == uint32(os.Getpid()):
		return "that is the governor itself"
	case p.PID <= 4, actuate.Denied(p.Name):
		// Everything such a process starts would become agent work: every
		// program on the desktop, every tab of the terminal.
		return "it is a system process or a terminal, and those are never tracked; adopt the program that runs inside it"
	case detect.TypedInto(p):
		// What a person types there is their own work, not an agent's.
		return "it is a shell in a terminal that someone types into, and those are never tracked; adopt the program that runs inside it, or start the tool with `launch`"
	}
	if m := d.tracker.Member(p.ID()); m != nil && m.Cat != detect.CatRoot {
		name := m.Agent.Name
		if m.Agent.Label != "" {
			name = m.Agent.Label
		}
		return fmt.Sprintf("it is already tracked as part of agent #%d (%s)", m.Agent.N, name)
	}
	return ""
}

// cleanLabel makes a name safe to show on a screen and in a log.
func cleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxLabel {
		s = strings.TrimSpace(string(r[:maxLabel]))
	}
	return s
}
