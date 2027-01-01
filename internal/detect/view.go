package detect

import (
	"sort"
	"strconv"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/cmdline"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/redact"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// ViewOptions controls how trees are turned into the published snapshot.
type ViewOptions struct {
	Home     string
	ShowArgs bool // show full (still scrubbed) command lines instead of the short form
	Members  bool // include every member process
	// JobNames gives the name of each heavy job by its number: the command
	// that made it heavy. A job's row and the NOW column show that name.
	JobNames map[int]string
	Others   bool // also list the largest programs that are not agents
	// GPU is the last look at the graphics cards, or nil. With it every
	// agent, item and process says what it uses of them.
	GPU *gpu.Reading
}

func cmdFor(p *sample.Proc, showArgs bool) string {
	if p.Cmdline == "" {
		return redact.Scrub(redact.Base(p.Name))
	}
	if showArgs {
		return redact.Scrub(p.Cmdline)
	}
	if s := redact.Short(p.Cmdline); s != "" {
		return s
	}
	return redact.Scrub(redact.Base(p.Name))
}

var catOrder = map[Category]int{CatRoot: 0, CatHarness: 1, CatJob: 2, CatWork: 3, CatBrowser: 4, CatMCP: 5, CatLSP: 6}

// mcpName shortens an MCP server command to a readable name.
func mcpName(short string) string {
	f := strings.Fields(short)
	if len(f) == 0 {
		return "mcp"
	}
	n := f[len(f)-1]
	if len(f) > 1 && (f[0] == "npx" || f[0] == "uvx" || f[0] == "bunx" || f[0] == "pnpx") {
		n = f[1]
	}
	for _, pre := range []string{"mcp-server-", "server-", "mcp-"} {
		n = strings.TrimPrefix(n, pre)
	}
	for _, suf := range []string{"-mcp-server", "-mcp", "-server"} {
		n = strings.TrimSuffix(n, suf)
	}
	if n == "" {
		return "mcp"
	}
	return n
}

// View converts the tracked trees to snapshot rows.
func (t *Tracker) View(o ViewOptions) (agents, observed []state.Agent, leftovers []state.Proc, leftoverMem uint64) {
	for _, a := range t.Agents() {
		av := t.agentView(a, o)
		if a.Kind == KindObserve {
			observed = append(observed, av)
		} else {
			agents = append(agents, av)
		}
	}
	for _, m := range t.Leftovers() {
		u := o.GPU.Use(m.ID.PID)
		leftovers = append(leftovers, state.Proc{
			PID: m.ID.PID, PPID: m.Proc.PPID, Create: m.ID.Create, Name: m.Proc.Name,
			Cat: string(m.Cat), Mem: m.Proc.Mem, CPU: m.CPUPct, GPU: u.Busy, GPUMem: u.Mem,
			Cmd: cmdFor(&m.Proc, o.ShowArgs), Agent: m.Agent.Name, Frozen: m.Frozen,
		})
		leftoverMem += m.Proc.Mem
	}
	return
}

func (t *Tracker) agentView(a *Agent, o ViewOptions) state.Agent {
	av := state.Agent{
		N: a.N, Name: a.Name, Label: a.Label, Kind: string(a.Kind),
		RootPID: a.Root.PID, Started: a.Started.Unix(), Session: a.Session, Off: a.Off,
		Cats: map[string]state.CatSum{}, Verified: a.Sig != nil && a.Sig.Verified,
	}
	if a.Parent != nil && a.Parent.RootAlive {
		av.Parent = a.Parent.N
	}
	switch {
	case a.Cwd != "":
		av.Where = redact.Path(a.Cwd, o.Home)
	case a.Parent != nil && a.Parent.RootAlive:
		av.Where = "(in " + a.Parent.Name + ")"
	default:
		av.Where = "-"
	}

	kids := map[sample.ProcID][]*Member{}
	for _, m := range a.Members {
		kids[m.Parent] = append(kids[m.Parent], m)
	}
	var harness state.Item
	harness.Kind, harness.Label = "harness", "harness"
	var items []state.Item
	var workCPU float64
	frozen := 0
	// The processes of the whole agent and of its harness, for what they use
	// of the graphics cards. A group's share is not the sum of its members'
	// (see gpu.Use), so each group is asked for as a whole.
	var allPIDs, harnessPIDs, itemPIDs []uint32
	for _, m := range a.Members {
		if o.GPU != nil {
			allPIDs = append(allPIDs, m.ID.PID)
			if m.Cat == CatRoot || m.Cat == CatHarness {
				harnessPIDs = append(harnessPIDs, m.ID.PID)
			}
		}
		c := av.Cats[string(m.Cat)]
		c.Procs++
		c.Mem += m.Proc.Mem
		c.CPU += m.CPUPct
		av.Cats[string(m.Cat)] = c
		av.Procs++
		av.Mem += m.Proc.Mem
		av.CPU += m.CPUPct
		if m.Frozen {
			frozen++
		}
		switch m.Cat {
		case CatRoot, CatHarness:
			harness.Procs++
			harness.Mem += m.Proc.Mem
			harness.CPU += m.CPUPct
			av.IdleMem += m.Proc.Mem
			continue
		case CatMCP, CatLSP:
			av.IdleMem += m.Proc.Mem
		default:
			workCPU += m.CPUPct
		}
		// A top-level item is a member whose parent is the harness (or is gone,
		// or belongs to a different category).
		pm := a.Members[m.Parent]
		if pm != nil && pm.Cat == m.Cat {
			continue
		}
		it := state.Item{Kind: string(m.Cat), PID: m.ID.PID, JobID: m.JobID, Heavy: m.Heavy,
			Label: cmdFor(&m.Proc, o.ShowArgs), AgeSec: t.now.Sub(m.FirstSeen).Seconds()}
		// A wrapper shell says nothing by itself ("powershell"): label the item
		// by the first telling command underneath it instead.
		bare := !o.ShowArgs && cmdline.IsShell(it.Label)
		queue := []*Member{m}
		itemPIDs = itemPIDs[:0]
		for i := 0; i < len(queue); i++ {
			x := queue[i]
			if x.Cat != m.Cat {
				continue
			}
			if o.GPU != nil {
				itemPIDs = append(itemPIDs, x.ID.PID)
			}
			it.Procs++
			it.Mem += x.Proc.Mem
			it.CPU += x.CPUPct
			if x.Frozen {
				it.Frozen = true
			}
			if bare && x != m {
				if l := cmdFor(&x.Proc, false); l != "" && !cmdline.IsShell(l) {
					it.Label = l
					bare = false
				}
			}
			ch := kids[x.ID]
			sort.Slice(ch, func(a, b int) bool { return ch[a].Proc.Create < ch[b].Proc.Create })
			queue = append(queue, ch...)
		}
		if u := o.GPU.Use(itemPIDs...); u.Busy > 0 || u.Mem > 0 {
			it.GPU, it.GPUMem = u.Busy, u.Mem
		}
		if n := o.JobNames[m.JobID]; n != "" && m.JobID != 0 && !o.ShowArgs {
			it.Label = n
		}
		if m.Cat == CatMCP {
			it.Label = mcpName(redact.Short(m.Proc.Cmdline))
			av.MCP = append(av.MCP, it.Label)
		}
		if m.Cat == CatLSP && !o.ShowArgs {
			// Name the server by what made it a language server.
			if hit := reLSP.FindString(m.Proc.Cmdline); hit != "" {
				it.Label = strings.ToLower(strings.TrimSuffix(strings.Fields(hit)[0], ".exe"))
			}
		}
		if m.Interactive && !o.ShowArgs {
			it.Label = "terminal (" + redact.Base(m.Proc.Name) + ")"
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		ci, cj := catOrder[Category(items[i].Kind)], catOrder[Category(items[j].Kind)]
		if ci != cj {
			return ci < cj
		}
		if items[i].Mem != items[j].Mem {
			return items[i].Mem > items[j].Mem
		}
		return items[i].PID < items[j].PID
	})
	sort.Strings(av.MCP)
	if u := o.GPU.Use(harnessPIDs...); u.Busy > 0 || u.Mem > 0 {
		harness.GPU, harness.GPUMem = u.Busy, u.Mem
	}
	if u := o.GPU.Use(allPIDs...); u.Busy > 0 || u.Mem > 0 {
		av.GPU, av.GPUMem = u.Busy, u.Mem
	}
	av.Items = append([]state.Item{harness}, items...)

	// State and the NOW column from what the processes are doing.
	switch {
	case frozen > 0:
		av.State = state.StateFrozen
	case workCPU >= 3 || av.CPU >= 25:
		av.State = state.StateWorking
	default:
		av.State = state.StateIdle
	}
	av.Now = "-"
	var top *state.Item
	for i := range items {
		it := &items[i]
		if it.Kind == string(CatMCP) || it.Kind == string(CatLSP) {
			continue
		}
		if top == nil || it.CPU > top.CPU || (it.CPU == top.CPU && it.Mem > top.Mem) {
			top = it
		}
	}
	switch {
	case top != nil && (top.CPU >= 1 || top.Mem >= 64<<20 || top.JobID != 0):
		av.Now = top.Label
	case len(av.MCP) > 0:
		av.Now = strconv.Itoa(len(av.MCP)) + " MCP server"
		if len(av.MCP) > 1 {
			av.Now += "s"
		}
	}

	if o.Members {
		ms := make([]*Member, 0, len(a.Members))
		for _, m := range a.Members {
			ms = append(ms, m)
		}
		sort.Slice(ms, func(i, j int) bool {
			ci, cj := catOrder[ms[i].Cat], catOrder[ms[j].Cat]
			if ci != cj {
				return ci < cj
			}
			if ms[i].Proc.Mem != ms[j].Proc.Mem {
				return ms[i].Proc.Mem > ms[j].Proc.Mem
			}
			return ms[i].ID.PID < ms[j].ID.PID
		})
		for _, m := range ms {
			u := o.GPU.Use(m.ID.PID)
			av.Members = append(av.Members, state.Proc{
				PID: m.ID.PID, PPID: m.Proc.PPID, Create: m.ID.Create, Name: m.Proc.Name,
				Cat: string(m.Cat), Mem: m.Proc.Mem, CPU: m.CPUPct, GPU: u.Busy, GPUMem: u.Mem,
				Cmd: cmdFor(&m.Proc, o.ShowArgs), Frozen: m.Frozen, Heavy: m.Heavy,
			})
		}
	}
	return av
}
