// Package ui renders the published snapshot: fleet table, tree, doctor report,
// status line and the web page. Every view reads the same state.Snapshot.
package ui

import (
	"fmt"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// Options for text rendering.
type Options struct {
	Color bool
	Width int // terminal width, 0 = unlimited
}

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cRed    = "\x1b[31m"
	cGreen  = "\x1b[32m"
	cYellow = "\x1b[33m"
	cCyan   = "\x1b[36m"
	cOrange = "\x1b[38;5;208m"
)

func (o Options) paint(color, s string) string {
	if !o.Color || color == "" {
		return s
	}
	return color + s + cReset
}

func levelColor(level string) string {
	switch level {
	case state.Green:
		return cGreen
	case state.Yellow:
		return cYellow
	case state.Orange:
		return cOrange
	case state.Red:
		return cRed
	}
	return ""
}

func stateColor(st string) string {
	switch st {
	case state.StateWorking:
		return cGreen
	case state.StateWaiting:
		return cYellow
	case state.StateFrozen:
		return cCyan
	}
	return cDim
}

// Share turns CPU use counted against one processor core (what the collector
// measures: 100 is one core kept busy) into the share of the whole machine,
// the way Task Manager counts it: every core busy is 100. Every view shows
// this, so all agents together never stand above 100%. The snapshot itself
// (--json) keeps the count per core. A snapshot that does not say how many
// processors the machine has is shown as it is.
func Share(cpu float64, s *state.Snapshot) float64 {
	if s == nil || s.Host.NumCPU < 2 {
		return cpu
	}
	return cpu / float64(s.Host.NumCPU)
}

// GB formats bytes as "2.31 GB".
func GB(b uint64) string { return fmt.Sprintf("%.2f GB", float64(b)/(1<<30)) }

// GB1 formats bytes as "5.1 GB".
func GB1(b uint64) string { return fmt.Sprintf("%.1f GB", float64(b)/(1<<30)) }

// Clock formats seconds as m:ss.
func Clock(secs float64) string {
	s := int(secs + 0.5)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func bar(pct float64, width int) string {
	n := int(pct/100*float64(width) + 0.5)
	n = max(0, min(width, n))
	return strings.Repeat("#", n) + strings.Repeat("-", width-n)
}

func clip(s string, w int) string {
	if w <= 0 || len(s) <= w {
		return s
	}
	if w <= 2 {
		return s[:w]
	}
	return s[:w-2] + ".."
}

// gpuShown is how many graphics cards the header gives a line each.
const gpuShown = 2

// gpuLines are the header's lines about the graphics cards, one per card,
// under the memory line and laid out like it: how full the card's own
// memory is, how much of it is free, how busy the card is, and its name.
// The cards are shown, not governed, so the bar has no level colour.
func gpuLines(s *state.Snapshot, o Options) []string {
	var out []string
	pad := strings.Repeat(" ", len(brand.Title)+3)
	for i, g := range s.GPUs {
		if i == gpuShown {
			break
		}
		var line string
		if g.Total > 0 {
			used := min(g.Used, g.Total)
			pct := 100 * float64(used) / float64(g.Total)
			line = fmt.Sprintf("%sGPU %s %2.0f%%   free %s   busy %2.0f%%   %s", pad, bar(pct, 16), pct, GB1(g.Total-used), g.Busy, gpu.Short(g.Name))
		} else {
			line = fmt.Sprintf("%sGPU busy %2.0f%%   memory in use %s   %s", pad, g.Busy, GB1(g.Used), gpu.Short(g.Name))
		}
		if i == gpuShown-1 && len(s.GPUs) > gpuShown {
			line += fmt.Sprintf("   (+%d more: %s gpu)", len(s.GPUs)-gpuShown, brand.Name)
		}
		if o.Width > 0 {
			line = clip(line, o.Width)
		}
		out = append(out, line)
	}
	return out
}

// usesGPU reports whether what something uses of the graphics cards is
// worth showing: at least 8 MB of their memory, or half a percent of their
// time.
func usesGPU(busy float64, mem uint64) bool { return gpu.Use{Busy: busy, Mem: mem}.Shown() }

// gpuNote is the note on a row of the tree view: "gpu 0.81 GB 34%".
func gpuNote(busy float64, mem uint64) string {
	if !usesGPU(busy, mem) {
		return ""
	}
	return fmt.Sprintf("gpu %s %.0f%%", GB(mem), busy)
}

// Header is the summary at the top of the fleet table: one line about memory
// and the governor, and under it one line for each graphics card the
// machine reports on.
func Header(s *state.Snapshot, o Options) string {
	var b strings.Builder
	b.WriteString(o.paint(cBold, brand.Title))
	what := "RAM"
	if s.Mem.Budget {
		what = "BUDGET"
	}
	fmt.Fprintf(&b, "   %s %s %2.0f%%   free %s", what, o.paint(levelColor(s.Level), bar(s.Mem.UsedPct, 16)), s.Mem.UsedPct, GB1(s.Mem.Avail))
	if s.Mem.CommitPct > 0 {
		fmt.Fprintf(&b, "   commit %.0f%%", s.Mem.CommitPct)
	}
	if s.Mem.PSISome > 0 || s.Mem.PSIFull > 0 {
		fmt.Fprintf(&b, "   psi %.1f", s.Mem.PSISome)
	}
	b.WriteString("   " + o.paint(levelColor(s.Level)+cBold, s.Level))
	if s.Daemon != nil {
		if s.Pack > 0 {
			// By memory fit: there is no fixed number to be "out of".
			fmt.Fprintf(&b, "   heavy %d running   queued %d", s.Running, s.Queued)
		} else {
			fmt.Fprintf(&b, "   slots %d/%d   queued %d", s.Running, s.Slots, s.Queued)
		}
		if s.Frozen > 0 {
			fmt.Fprintf(&b, "   frozen %d", s.Frozen)
		}
		if s.Mode != "" && s.Mode != "balanced" {
			b.WriteString("   mode " + s.Mode)
		}
	} else {
		b.WriteString("   " + o.paint(cDim, "governor not running"))
	}
	for _, line := range gpuLines(s, o) {
		b.WriteString("\n" + line)
	}
	return b.String()
}

// FleetTable renders View A.
func FleetTable(s *state.Snapshot, o Options) string {
	var b strings.Builder
	b.WriteString(Header(s, o))
	b.WriteByte('\n')

	rows := append(append([]state.Agent{}, s.Agents...), s.Observed...)
	wName, wWhere := 16, 17
	for _, a := range rows {
		wName = max(wName, len(displayName(a))+1)
		wWhere = max(wWhere, min(len(a.Where)+1, 30))
	}
	// The two columns about the graphics cards are there when an agent uses one.
	gpuHead, withGPU := "", false
	for _, a := range rows {
		if usesGPU(a.GPU, a.GPUMem) {
			gpuHead, withGPU = fmt.Sprintf("%-9s %4s  ", "GPU MEM", "GPU"), true
			break
		}
	}
	head := fmt.Sprintf(" %-2s %-*s %-*s %-13s %5s   %-9s %5s  %s%s", "#", wName, "AGENT", wWhere, "WHERE", "STATE", "PROCS", "RAM", "CPU", gpuHead, "NOW")
	b.WriteString(o.paint(cDim, head))
	b.WriteByte('\n')
	if len(rows) == 0 {
		b.WriteString(o.paint(cDim, " (no agents detected)") + "\n")
	}
	for _, a := range rows {
		st := a.State
		switch {
		case a.Kind == "observe":
			st = "observe-only"
		case a.Off:
			st += " (off)" // `chat off`: shown, not governed
		}
		line := fmt.Sprintf(" %-2d %-*s %-*s ", a.N, wName, displayName(a), wWhere, clip(a.Where, wWhere))
		nums := fmt.Sprintf(" %5d   %-9s %4.0f%%  ", a.Procs, GB(a.Mem), Share(a.CPU, s))
		if withGPU {
			nums += fmt.Sprintf("%-9s %3.0f%%  ", GB(a.GPUMem), a.GPU)
		}
		// In a window the row ends at its right edge: NOW, the last column,
		// gives way. A row that wraps would push every row under it down.
		now := a.Now
		if room := o.Width - len(line) - 13 - len(nums); o.Width > 0 && room >= 4 {
			now = clip(now, room)
		}
		line += o.paint(stateColor(st), fmt.Sprintf("%-13s", st)) + nums + now
		if o.Width > 0 && !o.Color {
			line = clip(line, o.Width)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for _, q := range s.Queue {
		if q.Agent != 0 {
			continue // shown in the agent's own row
		}
		fmt.Fprintf(&b, " %s %s   #%d in line %s  (%s)\n", o.paint(cYellow, "queued:"), q.Cmd, q.Pos, Clock(q.WaitSecs), q.Reason)
	}
	if len(s.Leftovers) > 0 {
		noun := "processes"
		if len(s.Leftovers) == 1 {
			noun = "process"
		}
		fmt.Fprintf(&b, " leftovers: %d %s, %s   (%s reap)\n", len(s.Leftovers), noun, GB(s.LeftoverMem), brand.Name)
	}
	for _, a := range s.Observed {
		if a.Name == "wsl-vm" {
			fmt.Fprintf(&b, " %s\n", o.paint(cDim, "WSL shows as one VM from Windows. Run "+brand.Name+" inside WSL to see the agents in it."))
			break
		}
	}
	if line := swarmLine(s, o); line != "" {
		b.WriteString(" " + line + "   " + CapacityLine(s) + "\n")
	} else {
		b.WriteString(" " + CapacityLine(s) + "\n")
	}
	return b.String()
}

// SwarmLine counts the swarm in one line: how many agents there are, how many
// of them are in each state, and how many subagents work for them. It is
// empty when there is no agent. Programs that are only watched are not agents.
func SwarmLine(s *state.Snapshot) string {
	n := len(s.Agents)
	if n == 0 {
		return ""
	}
	count := map[string]int{}
	subs := 0
	for _, a := range s.Agents {
		count[a.State]++
		subs += len(a.Subagents)
	}
	var parts []string
	for _, st := range []string{state.StateWorking, state.StateWaiting, state.StateFrozen, state.StateIdle} {
		if count[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[st], st))
		}
	}
	line := fmt.Sprintf("%d agents: %s", n, strings.Join(parts, ", "))
	if n == 1 {
		line = "1 agent: " + strings.Join(parts, ", ")
	}
	switch {
	case subs == 1:
		line += "   1 subagent"
	case subs > 1:
		line += fmt.Sprintf("   %d subagents", subs)
	}
	return line
}

// swarmLine is SwarmLine with the count in bold.
func swarmLine(s *state.Snapshot, o Options) string {
	line := SwarmLine(s)
	if i := strings.Index(line, ":"); i > 0 {
		return o.paint(cBold, line[:i+1]) + line[i+1:]
	}
	return line
}

func displayName(a state.Agent) string {
	if a.Label != "" && a.Label != a.Name {
		return a.Label
	}
	return a.Name
}

// CapacityLine is the "room for about N more agents" sentence.
func CapacityLine(s *state.Snapshot) string {
	switch n := s.Capacity.Room; {
	case n <= 0:
		return "no room for more agents right now"
	case n == 1:
		return "room for about 1 more agent"
	default:
		return fmt.Sprintf("room for about %d more agents", n)
	}
}

// The label column of the tree view. The layout in the spec gives it 41
// columns; a real subagent type ("general-purpose") and a command need more,
// so the column grows with the longest label up to a limit.
const (
	treeLabelMin = 41
	treeLabelMax = 72
	treeNameMin  = 24 // "subagent general-purpose"
	treeNameLow  = 14 // what is left of a subagent's name when room is short
)

func treeLabelWidth(longest int, o Options) int {
	w := min(max(treeLabelMin, longest), treeLabelMax)
	if o.Width > 0 {
		// 22 columns for the branch, memory and CPU; 25 for the note on the right.
		w = min(w, max(treeLabelMin, o.Width-47))
	}
	return w
}

// Tree renders View B for every agent (or only agent n when n > 0).
func Tree(s *state.Snapshot, n int, o Options) string {
	var b strings.Builder
	b.WriteString(Header(s, o))
	b.WriteByte('\n')
	var shown []state.Agent
	var rows [][]treeRow
	longest := 0
	for _, a := range append(append([]state.Agent{}, s.Agents...), s.Observed...) {
		if n > 0 && a.N != n {
			continue
		}
		rs := agentRows(a, s)
		for _, r := range rs {
			longest = max(longest, r.want())
		}
		shown, rows = append(shown, a), append(rows, rs)
	}
	w := treeLabelWidth(longest, o)
	for i, a := range shown {
		b.WriteString(renderAgent(a, Share(a.CPU, s), rows[i], w, o))
	}
	if len(s.Leftovers) > 0 {
		fmt.Fprintf(&b, "leftovers  %d processes, %s\n", len(s.Leftovers), GB(s.LeftoverMem))
		for i, p := range s.Leftovers {
			branch := "|-"
			if i == len(s.Leftovers)-1 {
				branch = "`-"
			}
			fmt.Fprintf(&b, "   %s %-*s %9s %4.0f%%   pid %d (was %s)\n", branch, w, clip(p.Cmd, w), GB(p.Mem), Share(p.CPU, s), p.PID, p.Agent)
		}
	}
	// The whole swarm in one line, under the tree of all agents.
	if line := swarmLine(s, o); n == 0 && line != "" {
		b.WriteString(" " + line + "\n")
	}
	return b.String()
}

type treeRow struct {
	name  string // "subagent <type>" on a subagent's row, else empty
	label string // the whole label, or on a subagent's row what follows its name
	mem   uint64
	cpu   float64
	extra string
	blank bool // no measurable process (in-process subagent that is thinking)
}

// withGPU adds what the row uses of the graphics cards to its note.
func (r treeRow) withGPU(busy float64, mem uint64) treeRow {
	if n := gpuNote(busy, mem); n != "" {
		if r.extra != "" {
			r.extra += "  "
		}
		r.extra += n
	}
	return r
}

// want is the width the row needs to show its label whole.
func (r treeRow) want() int {
	if r.name == "" {
		return len(r.label)
	}
	return max(len(r.name), treeNameMin) + 1 + len(r.label)
}

// text is the label cut to w columns. A subagent's name gives way before its
// command does: the command is what the reader is looking for.
func (r treeRow) text(w int) string {
	if r.name == "" {
		return clip(r.label, w)
	}
	nameW := max(len(r.name), treeNameMin)
	if over := nameW + 1 + len(r.label) - w; over > 0 {
		nameW = max(treeNameLow, nameW-over)
	}
	return clip(fmt.Sprintf("%-*s %s", nameW, clip(r.name, nameW), r.label), w)
}

// AgentTree renders one agent with its harness, subagents, work and servers.
func AgentTree(a state.Agent, s *state.Snapshot, o Options) string {
	rows := agentRows(a, s)
	longest := 0
	for _, r := range rows {
		longest = max(longest, r.want())
	}
	return renderAgent(a, Share(a.CPU, s), rows, treeLabelWidth(longest, o), o)
}

// jobNote is the right-hand note of a row that shows a heavy job.
func jobNote(j state.Job) string {
	note := fmt.Sprintf("job %d  %s  %s", j.ID, j.Class, Clock(j.RunSecs))
	if j.Detected {
		note = fmt.Sprintf("job %d  heavy (detected)  %s", j.ID, Clock(j.RunSecs))
	}
	if j.State == "frozen" {
		note += "  frozen " + Clock(j.FrozenSecs)
	}
	return note
}

// agentRows lists what is under one agent: the harness, each subagent with
// the command it runs or waits for, then the work and servers no subagent
// accounts for, then what the agent itself has in line.
func agentRows(a state.Agent, s *state.Snapshot) []treeRow {
	jobByID := map[int]state.Job{}
	for _, j := range s.Jobs {
		jobByID[j.ID] = j
	}
	claimed := map[int]bool{} // job ids shown under a subagent
	inLine := map[int]bool{}  // places in line shown under a subagent
	itemOfJob := map[int]state.Item{}
	var rows []treeRow
	for _, it := range a.Items {
		if it.Kind == "harness" {
			rows = append(rows, treeRow{label: "harness", mem: it.Mem, cpu: Share(it.CPU, s)}.withGPU(it.GPU, it.GPUMem))
		}
		if it.JobID != 0 {
			itemOfJob[it.JobID] = it
		}
	}
	for _, sa := range a.Subagents {
		name := "subagent " + sa.Type
		if sa.State == "queued" {
			inLine[sa.Pos] = true
		}
		switch sa.State {
		case "running":
			r := treeRow{name: name, label: "> " + sa.Now, mem: sa.Mem, cpu: Share(sa.CPU, s)}
			if j, ok := jobByID[sa.JobID]; ok {
				r.extra = jobNote(j)
				if j.Procs > 1 {
					r.extra += fmt.Sprintf("  %d procs", j.Procs)
				}
				claimed[sa.JobID] = true
			}
			if it, ok := itemOfJob[sa.JobID]; ok && sa.JobID != 0 {
				r = r.withGPU(it.GPU, it.GPUMem)
			}
			rows = append(rows, r)
		case "queued":
			rows = append(rows, treeRow{name: name, label: "~ queued: " + sa.Now, blank: true, extra: fmt.Sprintf("#%d in line", sa.Pos)})
		default:
			rows = append(rows, treeRow{name: name, label: ". thinking", blank: true})
		}
	}
	for _, it := range a.Items {
		if it.Kind == "harness" {
			continue
		}
		if it.JobID != 0 && claimed[it.JobID] {
			continue
		}
		r := treeRow{label: fmt.Sprintf("%-5s %s", it.Kind, it.Label), mem: it.Mem, cpu: Share(it.CPU, s)}
		if j, ok := jobByID[it.JobID]; ok && it.JobID != 0 {
			r.extra = jobNote(j)
		} else if it.Frozen {
			r.extra = "frozen"
		}
		if it.Procs > 1 {
			if r.extra != "" {
				r.extra += "  "
			}
			r.extra += fmt.Sprintf("%d procs", it.Procs)
		}
		rows = append(rows, r.withGPU(it.GPU, it.GPUMem))
	}
	// What waits in line and is not on a subagent's row: the agent's own
	// commands, a subagent's second one, and commands of a subagent whose
	// start was never reported.
	for _, q := range s.Queue {
		if q.Agent == a.N && !inLine[q.Pos] {
			rows = append(rows, treeRow{label: "queued: " + q.Cmd, blank: true, extra: fmt.Sprintf("#%d in line %s", q.Pos, Clock(q.WaitSecs))})
		}
	}
	return rows
}

// renderAgent prints one agent's title line and its rows with a label column
// of w. cpu is the agent's share of the whole machine (Share).
func renderAgent(a state.Agent, cpu float64, rows []treeRow, w int, o Options) string {
	var b strings.Builder
	title := fmt.Sprintf("v %d %s  %s", a.N, displayName(a), a.Where)
	st := o.paint(stateColor(a.State), a.State)
	if n := gpuNote(a.GPU, a.GPUMem); n != "" {
		st += "   " + n
	}
	fmt.Fprintf(&b, "%-*s %9s %4.0f%%   %s\n", w+6, clip(title, w+6), GB(a.Mem), cpu, st)
	for i, r := range rows {
		branch := "|-"
		if i == len(rows)-1 {
			branch = "`-"
		}
		if r.blank {
			fmt.Fprintf(&b, "   %s %-*s %9s %5s   %s\n", branch, w, r.text(w), "-", "-", r.extra)
		} else {
			fmt.Fprintf(&b, "   %s %-*s %9s %4.0f%%   %s\n", branch, w, r.text(w), GB(r.mem), r.cpu, r.extra)
		}
	}
	return strings.TrimRight(b.String(), " \n") + "\n"
}

// StatusLine renders View C.
func StatusLine(s *state.Snapshot) string {
	running := s.Running
	line := fmt.Sprintf("%s: %d agents | RAM %.0f%% | %d running | %d queued | %s",
		strings.ToUpper(brand.Name[:1])+brand.Name[1:], len(s.Agents), s.Mem.UsedPct, running, s.Queued, s.Level)
	if s.Frozen > 0 {
		line += fmt.Sprintf(" | %d frozen", s.Frozen)
		if s.Mem.Held > 0 {
			line += " (" + GB(s.Mem.Held) + " held for them)"
		}
	}
	return line
}
