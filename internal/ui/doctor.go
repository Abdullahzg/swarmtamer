package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/gpu"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// DoctorInfo carries facts the snapshot does not hold.
type DoctorInfo struct {
	Problems []string // config problems found by the caller
	GreenMB  int      // the GREEN line, for the explanation
}

// MCPDup is one MCP server that runs more than once.
type MCPDup struct {
	Name   string
	Count  int
	Mem    uint64 // total across all copies
	Saving uint64 // what sharing one copy would free
}

// MCPDuplicates finds MCP servers started by more than one agent and estimates
// the saving from sharing a single copy (keep the largest, free the rest).
func MCPDuplicates(s *state.Snapshot) (dups []MCPDup, saving uint64) {
	type acc struct {
		count      int
		total, top uint64
	}
	m := map[string]*acc{}
	for _, a := range s.Agents {
		for _, it := range a.Items {
			if it.Kind != "mcp" {
				continue
			}
			x := m[it.Label]
			if x == nil {
				x = &acc{}
				m[it.Label] = x
			}
			x.count++
			x.total += it.Mem
			x.top = max(x.top, it.Mem)
		}
	}
	for name, x := range m {
		if x.count < 2 {
			continue
		}
		d := MCPDup{Name: name, Count: x.count, Mem: x.total, Saving: x.total - x.top}
		dups = append(dups, d)
		saving += d.Saving
	}
	sort.Slice(dups, func(i, j int) bool {
		if dups[i].Saving != dups[j].Saving {
			return dups[i].Saving > dups[j].Saving
		}
		return dups[i].Name < dups[j].Name
	})
	return dups, saving
}

// Doctor renders View E: a one-shot audit ending in three numbers.
func Doctor(s *state.Snapshot, info DoctorInfo, o Options) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s doctor   %s\n\n", o.paint(cBold, brand.Title), s.At.Format("2006-01-02 15:04:05"))

	fmt.Fprintf(&b, "Machine\n")
	fmt.Fprintf(&b, "  %s, %d logical CPUs, %s RAM, %s available (%.0f%% used)", s.Host.OS, s.Host.NumCPU, GB1(s.Mem.Total), GB1(s.Mem.Avail), s.Mem.UsedPct)
	if s.Mem.CommitPct > 0 {
		fmt.Fprintf(&b, ", commit %.0f%%", s.Mem.CommitPct)
	}
	if up := upText(s.Host.UptimeSecs); up != "" {
		fmt.Fprintf(&b, ", up %s", up)
	}
	b.WriteByte('\n')
	if s.Host.InWSL {
		fmt.Fprintf(&b, "  Running inside WSL: the %s above is the WSL VM's memory cap, not the laptop's.\n", GB1(s.Mem.Total))
		fmt.Fprintf(&b, "  Agents on the Windows side are not visible from here.\n")
	}
	fmt.Fprintf(&b, "  Pressure level: %s", o.paint(levelColor(s.Level), s.Level))
	if info.GreenMB > 0 && s.Level != state.Green {
		fmt.Fprintf(&b, "  (GREEN needs %.1f GB available)", float64(info.GreenMB)/1024)
	}
	b.WriteByte('\n')
	if s.Frozen > 0 {
		jobs := "jobs"
		if s.Frozen == 1 {
			jobs = "job"
		}
		fmt.Fprintf(&b, "  Frozen (paused) right now: %d %s.", s.Frozen, jobs)
		if s.Mem.Held > 0 {
			fmt.Fprintf(&b, " They will take back %s when they continue, so that much of the available memory is spoken for.", GB(s.Mem.Held))
		}
		fmt.Fprintf(&b, "\n  They continue by themselves when memory allows. By hand: %s thaw --all\n", brand.Name)
	}
	b.WriteByte('\n')

	b.WriteString(whereTheMemoryIs(s))
	b.WriteString(GPUReport(s))

	fmt.Fprintf(&b, "Agents (%d)\n", len(s.Agents))
	if len(s.Agents) == 0 {
		b.WriteString("  none detected\n")
	}
	for _, a := range s.Agents {
		sig := ""
		if !a.Verified {
			sig = "  [unverified signature]"
		}
		fmt.Fprintf(&b, "  %-2d %-16s %-22s %-8s %3d procs  %9s  %4.0f%%%s\n", a.N, displayName(a), clip(a.Where, 22), a.Kind, a.Procs, GB(a.Mem), Share(a.CPU, s), sig)
		var parts []string
		for _, k := range []string{"harness", "job", "work", "browser", "mcp", "lsp"} {
			c := a.Cats[k]
			if k == "harness" {
				r := a.Cats["root"]
				c.Procs += r.Procs
				c.Mem += r.Mem
			}
			if c.Procs > 0 {
				parts = append(parts, fmt.Sprintf("%s %s", k, GB(c.Mem)))
			}
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "     %s\n", strings.Join(parts, " | "))
		}
	}
	for _, a := range s.Observed {
		fmt.Fprintf(&b, "  -  %-16s %-22s %-8s %3d procs  %9s  (observe only, never governed)\n", a.Name, "-", a.Kind, a.Procs, GB(a.Mem))
	}
	b.WriteByte('\n')

	// Biggest users across all agents.
	type big struct {
		label string
		mem   uint64
	}
	var bigs []big
	for _, a := range s.Agents {
		for _, it := range a.Items {
			if it.Mem == 0 {
				continue
			}
			bigs = append(bigs, big{fmt.Sprintf("%s #%d: %s %s", displayName(a), a.N, it.Kind, labelFor(it)), it.Mem})
		}
	}
	sort.Slice(bigs, func(i, j int) bool { return bigs[i].mem > bigs[j].mem })
	if len(bigs) > 0 {
		b.WriteString("Biggest users\n")
		for i, x := range bigs {
			if i == 5 {
				break
			}
			fmt.Fprintf(&b, "  %9s  %s\n", GB(x.mem), clip(x.label, 64))
		}
		b.WriteByte('\n')
	}

	dups, dupSave := MCPDuplicates(s)
	b.WriteString("Duplicated MCP servers\n")
	if len(dups) == 0 {
		b.WriteString("  none\n")
	}
	for _, d := range dups {
		fmt.Fprintf(&b, "  %-24s x%d  %9s total   sharing one copy would free about %s\n", clip(d.Name, 24), d.Count, GB(d.Mem), GB(d.Saving))
	}
	b.WriteByte('\n')

	b.WriteString("Leftovers (processes that outlived their agent)\n")
	if len(s.Leftovers) == 0 {
		b.WriteString("  none\n")
	}
	for i, p := range s.Leftovers {
		if i == 8 {
			fmt.Fprintf(&b, "  ... and %d more\n", len(s.Leftovers)-8)
			break
		}
		fmt.Fprintf(&b, "  pid %-7d %9s  %s  (was %s)\n", p.PID, GB(p.Mem), clip(p.Cmd, 40), p.Agent)
	}
	if len(s.Leftovers) > 0 {
		fmt.Fprintf(&b, "  remove them with: %s reap\n", brand.Name)
	}
	b.WriteByte('\n')

	if len(info.Problems) > 0 {
		b.WriteString("Things to fix\n")
		for _, p := range info.Problems {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
		b.WriteByte('\n')
	}

	b.WriteString("Summary\n")
	fmt.Fprintf(&b, "  agents running now:   %d\n", len(s.Agents))
	fmt.Fprintf(&b, "  room for about:       %d more  (%s)\n", max(0, s.Capacity.Room), s.Capacity.Reason)
	fmt.Fprintf(&b, "  savings available:    %s  (duplicated MCP servers %s, leftovers %s)\n", GB(dupSave+s.LeftoverMem), GB(dupSave), GB(s.LeftoverMem))
	return b.String()
}

// whereTheMemoryIs is the part of the audit that looks past the agents: what
// they hold together, the largest programs that are not agents, what the
// operating system holds for itself, and what is left. On a full machine the
// agents are often the smaller part, and then the advice that helps is which
// other program to close. Empty when the snapshot carries none of this (a
// governor that looks at a limited part of the machine).
func whereTheMemoryIs(s *state.Snapshot) string {
	if len(s.Others) == 0 && s.OtherMem == 0 && s.Mem.Kernel == 0 {
		return ""
	}
	var b strings.Builder
	row := func(indent, name string, mem uint64, note string) {
		fmt.Fprintf(&b, "%s%-*s %9s%s\n", indent, 38-len(indent), clip(name, 38-len(indent)), GB(mem), note)
	}
	var agents uint64
	for _, a := range s.Agents {
		agents += a.Mem
	}
	b.WriteString("Where the memory is\n")
	row("  ", fmt.Sprintf("agents (%d)", len(s.Agents)), agents, "")
	if s.OtherProcs > 0 {
		row("  ", fmt.Sprintf("other programs (%d processes)", s.OtherProcs), s.OtherMem, "")
		for _, o := range s.Others {
			name := o.Name
			if o.Procs > 1 {
				name += fmt.Sprintf(" (%d)", o.Procs)
			}
			row("      ", name, o.Mem, "")
		}
	}
	if s.Mem.Kernel > 0 {
		note := ""
		if s.Mem.KernelFixed > 0 {
			note = fmt.Sprintf("   (%s of it can never be moved out of memory)", GB(s.Mem.KernelFixed))
		}
		row("  ", systemName(s.Host.OS), s.Mem.Kernel, note)
	}
	row("  ", "available", s.Mem.Avail, "")
	b.WriteByte('\n')
	return b.String()
}

// GPUReport is the part of the audit about the graphics cards: each card
// with how full and how busy it is, and who uses them most, agents and
// other programs alike. Empty when the snapshot has no card.
func GPUReport(s *state.Snapshot) string {
	if len(s.GPUs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Graphics cards\n")
	for _, g := range s.GPUs {
		name := clip(gpu.Short(g.Name), 34)
		if g.Total > 0 {
			used := min(g.Used, g.Total)
			fmt.Fprintf(&b, "  %-34s %s of %s in use (%.0f%%)   busy %.0f%%", name, GB(g.Used), GB(g.Total), 100*float64(used)/float64(g.Total), g.Busy)
		} else {
			fmt.Fprintf(&b, "  %-34s %s in use   busy %.0f%%", name, GB(g.Used), g.Busy)
		}
		if g.Shared >= 8<<20 {
			fmt.Fprintf(&b, "   and %s of main memory", GB(g.Shared))
		}
		b.WriteByte('\n')
	}
	if len(s.GPUUsers) > 0 {
		b.WriteString("  Who uses them\n")
		for _, u := range s.GPUUsers {
			name := u.Name
			switch {
			case u.Agent != 0:
				name += fmt.Sprintf(" #%d", u.Agent)
			case u.Procs > 1:
				name += fmt.Sprintf(" (%d)", u.Procs)
			}
			fmt.Fprintf(&b, "      %-32s %9s  %3.0f%%\n", clip(name, 32), GB(u.Mem), u.Busy)
		}
	}
	fmt.Fprintf(&b, "  Shown, not governed: %s holds nothing back because of a graphics card.\n\n", brand.Name)
	return b.String()
}

// GPUProblem is the advice for a graphics card whose own memory is nearly
// all in use: what is put on it from now on does not fit. Cards with less
// than 1 GB of their own are left out (the small share a built-in card is
// given is always nearly full, and it simply uses main memory besides).
// Empty when there is nothing to say.
func GPUProblem(s *state.Snapshot) string {
	for _, g := range s.GPUs {
		if g.Total < 1<<30 || g.Used*100 < g.Total*90 {
			continue
		}
		who := ""
		if len(s.GPUUsers) > 0 && s.GPUUsers[0].Mem*2 >= g.Used {
			who = fmt.Sprintf(" (%s holds %s)", s.GPUUsers[0].Name, GB(s.GPUUsers[0].Mem))
		}
		return fmt.Sprintf("The memory of the graphics card %s is %.0f%% in use%s. Anything else that wants room on it will be slow or fail until that is closed. %s does not govern graphics memory; it only shows it.",
			gpu.Short(g.Name), 100*float64(min(g.Used, g.Total))/float64(g.Total), who, capitalFirst(brand.Name))
	}
	return ""
}

func systemName(goos string) string {
	switch goos {
	case "windows":
		return "Windows itself"
	case "linux":
		return "the Linux kernel"
	}
	return "the system itself"
}

// upText says how long the system has been running, in the largest unit
// that fits; empty for a system that started less than an hour ago or whose
// uptime is not known.
func upText(secs int64) string {
	switch {
	case secs >= 2*86400:
		return fmt.Sprintf("%d days", secs/86400)
	case secs >= 2*3600:
		return fmt.Sprintf("%d hours", secs/3600)
	case secs >= 3600:
		return "1 hour"
	}
	return ""
}

// KernelProblem is the advice for a machine whose operating system holds far
// more memory for itself than is normal: more than 1 GB, and more than 8% of
// the machine, that can never be moved out. That is nearly always a driver
// that has been leaking since the last restart, no program can be closed to
// get it back, and it is easy to miss because no process shows it. Empty
// when there is nothing to say.
func KernelProblem(s *state.Snapshot) string {
	fixed := s.Mem.KernelFixed
	if s.Mem.Budget || fixed <= 1<<30 || fixed*100 <= s.Mem.Total*8 {
		return ""
	}
	since := ""
	if up := upText(s.Host.UptimeSecs); up != "" {
		since = fmt.Sprintf(" (it has been running for %s)", up)
	}
	return fmt.Sprintf("%s holds %s of memory, and %s of that can never be moved out. That is far above normal and usually means a driver has been leaking since the system last started%s. Restarting the computer gives it back; closing programs does not.",
		capitalFirst(systemName(s.Host.OS)), GB1(s.Mem.Kernel), GB1(fixed), since)
}

func capitalFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func labelFor(it state.Item) string {
	if it.Kind == "harness" {
		return ""
	}
	return it.Label
}
