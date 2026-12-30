package bench

import (
	"fmt"
	"strings"
)

// The benchmark in percentages. Every figure here is worked out from the
// rows of the CSV and from nothing else, and each percentage stands next to
// the two counts it was worked out from, so a reader can check it.

// More is how much more a is than b, as a whole percentage: 144 against 17
// is 747. It is 0 when there is nothing to compare against (b is 0) or when
// a is not more than b.
func More(a, b int) int {
	if b <= 0 || a <= b {
		return 0
	}
	return (200*(a-b) + b) / (2 * b)
}

// Fewer is how much fewer a is than b, as a whole percentage: 36 against 436
// is 92. It is 0 when a is not fewer.
func Fewer(a, b int) int {
	if b <= 0 || a >= b {
		return 0
	}
	return Percent(b-a, b)
}

// pair is both arms at one number of agents.
type pair struct {
	n          int
	none, hook Cell
}

// pairs gives the sizes that were run in both arms with the same number of
// jobs, smallest first. Only those can be compared job for job.
func pairs(cells []Cell) []pair {
	var out []pair
	for _, c := range cells { // rising N, "none" before "hook"
		if c.Arm != ArmNone {
			continue
		}
		for _, h := range cells {
			if h.Arm == ArmHook && h.N == c.N && h.Jobs == c.Jobs && c.Jobs > 0 {
				out = append(out, pair{c.N, c, h})
			}
		}
	}
	return out
}

func moreText(with, without int) string {
	switch {
	case without == 0 && with > 0:
		return "none finished without it"
	case with == without:
		return "the same"
	case with < without:
		return fmt.Sprintf("%d%% fewer", Fewer(with, without))
	}
	return fmt.Sprintf("**%d%% more**", More(with, without))
}

func fewerText(with, without int) string {
	switch {
	case with == without:
		return "the same"
	case with > without:
		return fmt.Sprintf("%d%% more", More(with, without))
	}
	return fmt.Sprintf("**%d%% fewer**", Fewer(with, without))
}

func share(part, whole int) string {
	return fmt.Sprintf("%d of %d (%d%%)", part, whole, Percent(part, whole))
}

// KeyNumbers is the short table under the headline: the size the headline is
// about, then every size together, then the price and the governor's own
// cost. It is empty when the rows do not show the governed arm ahead.
func KeyNumbers(rows []Row) string {
	l, ok := LeadOf(rows)
	if !ok {
		return ""
	}
	cells := Cells(rows)
	ps := pairs(cells)
	var b strings.Builder
	b.WriteString("| | No governor | With swarmtamer | Difference |\n|---|---:|---:|---:|\n")
	var at *pair
	for i := range ps {
		if ps[i].n == l.With {
			at = &ps[i]
		}
	}
	if at != nil {
		fmt.Fprintf(&b, "| **%d agents:** heavy jobs finished | %s | %s | %s |\n", at.n,
			share(at.none.Completed, at.none.Jobs), share(at.hook.Completed, at.hook.Jobs), moreText(at.hook.Completed, at.none.Completed))
		fmt.Fprintf(&b, "| **%d agents:** heavy jobs crashed | %s | %s | %s |\n", at.n,
			share(at.none.Failed, at.none.Jobs), share(at.hook.Failed, at.hook.Jobs), fewerText(at.hook.Failed, at.none.Failed))
		fmt.Fprintf(&b, "| **%d agents:** runs in which every job finished | %d of %d | %d of %d | |\n", at.n,
			at.none.CleanRuns, at.none.Runs, at.hook.CleanRuns, at.hook.Runs)
	}
	if l.Without > 0 {
		// A size in between that was never run only bounds the count, and so
		// it only bounds the gain.
		against, gain := fmt.Sprint(l.Without), moreText(l.With, l.Without)
		if !l.Exact {
			against, gain = "at most "+against, fmt.Sprintf("at least %d%% more", More(l.With, l.Without))
		}
		fmt.Fprintf(&b, "| Most agents that finish every job, same memory | %s | %d | %s |\n", against, l.With, gain)
	}
	if len(ps) > 1 {
		var jobs, doneNone, doneHook, lostNone, lostHook, runs int
		for _, p := range ps {
			jobs += p.none.Jobs
			doneNone += p.none.Completed
			doneHook += p.hook.Completed
			lostNone += p.none.Failed
			lostHook += p.hook.Failed
			runs += p.none.Runs + p.hook.Runs
		}
		fmt.Fprintf(&b, "| **Every size, %d to %d agents (%d runs):** heavy jobs finished | %s | %s | %s |\n",
			ps[0].n, ps[len(ps)-1].n, runs, share(doneNone, jobs), share(doneHook, jobs), moreText(doneHook, doneNone))
		fmt.Fprintf(&b, "| **Every size:** heavy jobs crashed | %s | %s | %s |\n", share(lostNone, jobs), share(lostHook, jobs), fewerText(lostHook, lostNone))
	}
	if at != nil && at.none.MedianWallS > 0 && at.hook.MedianWallS > 0 {
		fmt.Fprintf(&b, "| The price, %d agents: time for the whole run | %.0f s | %.0f s | slower: jobs wait their turn instead of crashing |\n",
			at.n, at.none.MedianWallS, at.hook.MedianWallS)
		fmt.Fprintf(&b, "| The price, %d agents: longest any job waited | %.0f s | %.0f s | |\n", at.n, at.none.LongestWait, at.hook.LongestWait)
	}
	var cpu, rss float64
	hookRuns := 0
	for _, c := range cells {
		if c.Arm == ArmHook {
			cpu += c.DaemonCPU * float64(c.Runs)
			hookRuns += c.Runs
			rss = max(rss, c.DaemonRSSMB)
		}
	}
	if hookRuns > 0 && rss > 0 {
		fmt.Fprintf(&b, "| What the governor itself uses | | %.1f%% of one CPU core, at most %.0f MB | |\n", cpu/float64(hookRuns), rss)
	}
	b.WriteString("\nSimulated agents in a memory cage, on one machine. Every figure is worked out from [`bench/results.csv`](bench/results.csv); the sizes one by one are [further down](#every-size-in-percentages).\n")
	return b.String()
}

// BySize is the benchmark size by size, in percentages: how many jobs
// finished and crashed in each arm, how much more work the governed arm
// finished, and what it cost in time. Only sizes run in both arms appear.
// No rows: no text.
func BySize(rows []Row) string {
	ps := pairs(Cells(rows))
	if len(ps) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("| Agents | Finished, no governor | Finished, with swarmtamer | Work finished | Crashed, no governor | Crashed, with swarmtamer | Time, no governor | Time, with swarmtamer |\n")
	b.WriteString("|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	var jobs, doneNone, doneHook, lostNone, lostHook int
	slower := 0
	for _, p := range ps {
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %d%% | %d%% | %.0f s | %.0f s |\n", p.n,
			share(p.none.Completed, p.none.Jobs), share(p.hook.Completed, p.hook.Jobs), moreText(p.hook.Completed, p.none.Completed),
			Percent(p.none.Failed, p.none.Jobs), Percent(p.hook.Failed, p.hook.Jobs), p.none.MedianWallS, p.hook.MedianWallS)
		jobs += p.none.Jobs
		doneNone += p.none.Completed
		doneHook += p.hook.Completed
		lostNone += p.none.Failed
		lostHook += p.hook.Failed
		if p.hook.MedianWallS > p.none.MedianWallS {
			slower++
		}
	}
	if len(ps) > 1 {
		fmt.Fprintf(&b, "| **All** | %s | %s | %s | %d%% | %d%% | | |\n", share(doneNone, jobs), share(doneHook, jobs), moreText(doneHook, doneNone),
			Percent(lostNone, jobs), Percent(lostHook, jobs))
	}
	b.WriteString("\n")
	// How a percentage is worked out, on the largest gain in the table.
	best := ps[0]
	for _, p := range ps {
		if More(p.hook.Completed, p.none.Completed) > More(best.hook.Completed, best.none.Completed) {
			best = p
		}
	}
	if m := More(best.hook.Completed, best.none.Completed); m > 0 {
		fmt.Fprintf(&b, "- \"Work finished\" compares the heavy jobs that finished with the governor against those that finished without it, at the same number of agents and over the same runs. At %d agents that is %d against %d: %d more on top of %d, which is %d%% more.\n",
			best.n, best.hook.Completed, best.none.Completed, best.hook.Completed-best.none.Completed, best.none.Completed, m)
	}
	b.WriteString("- Every job is the same size, so jobs finished is work finished. A crashed job's work is lost.\n")
	switch first, last := ps[0], ps[len(ps)-1]; {
	case slower == len(ps) && len(ps) > 1:
		fmt.Fprintf(&b, "- The price is time: the governed run took longer at every size, from %.0f s against %.0f s at %d agents to %.0f s against %.0f s at %d. The runs with no governor are short because nothing waits there: a job runs at once or crashes at once.\n",
			first.hook.MedianWallS, first.none.MedianWallS, first.n, last.hook.MedianWallS, last.none.MedianWallS, last.n)
	case slower == len(ps):
		fmt.Fprintf(&b, "- The price is time: the governed run took %.0f s against %.0f s.\n", first.hook.MedianWallS, first.none.MedianWallS)
	case slower > 0:
		fmt.Fprintf(&b, "- The price is time: the governed run took longer at %d of the %d sizes.\n", slower, len(ps))
	}
	return b.String()
}
