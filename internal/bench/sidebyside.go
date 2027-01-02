package bench

import (
	"fmt"
	"math"
	"strings"
)

// The comparison with two other programs (bench/RIVALS.md) in words and
// tables. Everything here is worked out from the rows in bench/rivals and
// from nothing else, and a sentence that says who did better appears only
// when the rows say so.

// sideArm is one line of the comparison.
type sideArm struct {
	arm, name string
	shipped   bool // another program, with the settings it ships with
}

// sideArms are the lines in the order the tables show them. ArmLoadguardSet
// is not among them: its settings were ours and did not fit the box, which
// RIVALS.md says.
var sideArms = []sideArm{
	{ArmHook, "swarmtamer", false},
	{ArmLoadguard, "[agent-loadguard](https://github.com/weivwang/agent-loadguard) 0.1.0, as shipped", true},
	{ArmHeavyq, "[heavyq](https://github.com/LysCongThanh/heavyq) v0.5.2, as shipped", true},
	{ArmHeavyqSet, "heavyq v0.5.2, set by hand for this job size", false},
	{ArmNone, "nothing in front of the jobs", false},
}

// sideCells gives the cells by arm and size, and the sizes that swarmtamer
// was run at, smallest first.
func sideCells(rows []Row) (map[string]map[int]Cell, []int) {
	by := map[string]map[int]Cell{}
	var sizes []int
	for _, c := range Cells(rows) { // rising N
		if by[c.Arm] == nil {
			by[c.Arm] = map[int]Cell{}
		}
		by[c.Arm][c.N] = c
		if c.Arm == ArmHook {
			sizes = append(sizes, c.N)
		}
	}
	return by, sizes
}

// lost says how many jobs a cell lost, or nothing when it lost none.
func lost(c Cell) string {
	if c.Completed == c.Jobs {
		return ""
	}
	return fmt.Sprintf("%d of %d jobs lost", c.Jobs-c.Completed, c.Jobs)
}

// lessTime is how much less time a is than b, as a whole percentage; it is
// below 0 when a is more.
func lessTime(a, b float64) int { return int(math.Round(100 * (1 - a/b))) }

func list(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// SideBySide is the README's part: one line for each program, one column for
// each number of agents.
func SideBySide(rows []Row) string {
	by, sizes := sideCells(rows)
	if len(sizes) == 0 {
		return "Not measured yet.\n"
	}
	first := rows[0]
	runs := by[ArmHook][sizes[0]].Runs
	var b strings.Builder
	fmt.Fprintf(&b, "The same test with two other programs in swarmtamer's place. The figure is the time until the last agent was done (the middle one of %d runs), in a memory box of %s. **Every job finished, unless the cell says otherwise.**\n\n", runs, gb(first.CageMB))
	b.WriteString("| In front of the heavy jobs |")
	for _, n := range sizes {
		fmt.Fprintf(&b, " %d agents |", n)
	}
	b.WriteString("\n|---|" + strings.Repeat("---:|", len(sizes)) + "\n")
	for _, a := range sideArms {
		if by[a.arm] == nil {
			continue
		}
		bold := ""
		if a.arm == ArmHook {
			bold = "**"
		}
		fmt.Fprintf(&b, "| %s%s%s |", bold, a.name, bold)
		for _, n := range sizes {
			c, ok := by[a.arm][n]
			if !ok {
				b.WriteString(" |")
				continue
			}
			fmt.Fprintf(&b, " %s%.0f s%s", bold, c.MedianWallS, bold)
			if l := lost(c); l != "" {
				b.WriteString(", " + l)
			}
			b.WriteString(" |")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")

	// As shipped: who finished everything, and how the times compare.
	allDone, allFaster := true, true
	var less []string
	for _, n := range sizes {
		us := by[ArmHook][n]
		allDone = allDone && us.Completed == us.Jobs
		lo, hi := 101, -1
		for _, a := range sideArms {
			c, ok := by[a.arm][n]
			if !a.shipped {
				continue
			}
			if !ok {
				allDone, allFaster = false, false
				continue
			}
			allDone = allDone && c.Completed == c.Jobs
			p := lessTime(us.MedianWallS, c.MedianWallS)
			allFaster = allFaster && p > 0
			lo, hi = min(lo, p), max(hi, p)
		}
		span := fmt.Sprintf("%d%% to %d%% less at %d agents", lo, hi, n)
		if lo == hi {
			span = fmt.Sprintf("%d%% less at %d agents", lo, n)
		}
		less = append(less, span)
	}
	if allDone {
		b.WriteString("- **With the settings they ship with, all three finished every job.**")
		if allFaster {
			fmt.Fprintf(&b, " swarmtamer needed the least time: %s.", list(less))
		}
		b.WriteString("\n")
	}
	if set := by[ArmHeavyqSet]; set != nil {
		ahead := true
		var lostAt []string
		for _, n := range sizes {
			c, ok := set[n]
			ahead = ahead && ok && c.MedianWallS < by[ArmHook][n].MedianWallS
			if l := lost(c); ok && l != "" {
				lostAt = append(lostAt, fmt.Sprintf("%s at %d agents", l, n))
			}
		}
		if ahead {
			b.WriteString("- **heavyq set by hand was a little faster than swarmtamer at every size**")
			if len(lostAt) > 0 {
				fmt.Fprintf(&b, " (%s)", list(lostAt))
			}
			b.WriteString(". It was told how large a job is. swarmtamer was told only how large the box is; it measures the jobs itself.\n")
		}
	}
	b.WriteString("- Both are made for larger machines. With its own settings heavyq plans 3 GB for a job and keeps 2 GB back, and agent-loadguard runs one job for every 32 GB of memory, so in a box this small they mostly run one job at a time. On a larger machine the difference can be smaller, or gone.\n")
	b.WriteString("- Both do things this test does not measure: heavyq can reuse a result and send a job to another machine, and agent-loadguard ends a command that takes too much memory. Both name Linux and macOS as their systems; swarmtamer runs on Windows and Linux, and not on macOS yet.\n")
	fmt.Fprintf(&b, "- We made this test and ran it ourselves, on GitHub's Linux machines on %s, with pretend agents and one kind of job. How it was done, what went wrong with one of our settings, every row, and how to run it again: [bench/RIVALS.md](bench/RIVALS.md).\n", day(first.When))
	return b.String()
}

// SideBySideTable is the longer table in bench/RIVALS.md.
func SideBySideTable(rows []Row) string {
	by, sizes := sideCells(rows)
	if len(sizes) == 0 {
		return "Not measured yet.\n"
	}
	var b strings.Builder
	b.WriteString("| Agents | In front of the jobs | Jobs finished | Median time | Longest wait | Most jobs at once |\n|---:|---|---:|---:|---:|---:|\n")
	for _, n := range sizes {
		for _, a := range sideArms {
			if c, ok := by[a.arm][n]; ok {
				fmt.Fprintf(&b, "| %d | %s | %d of %d | %.0f s | %.0f s | %d |\n", n, plainArm(a.arm), c.Completed, c.Jobs, c.MedianWallS, c.LongestWait, c.MaxAtOnce)
			}
		}
	}
	return b.String()
}

// plainArm names an arm without links or versions.
func plainArm(arm string) string {
	switch arm {
	case ArmHook:
		return "swarmtamer"
	case ArmHeavyq:
		return "heavyq, as shipped"
	case ArmHeavyqSet:
		return "heavyq, set by hand"
	case ArmLoadguard:
		return "agent-loadguard, as shipped"
	case ArmLoadguardSet:
		return "agent-loadguard, set by hand"
	}
	return "nothing"
}

func day(when string) string {
	d, _, _ := strings.Cut(when, "T")
	return d
}
