package bench

import (
	"strings"
	"testing"
)

// A percentage is worked out from two counts, rounded to the nearest whole
// number, and never invented where there is nothing to compare against.
func TestMoreAndFewer(t *testing.T) {
	for _, c := range []struct{ a, b, want int }{
		{144, 17, 747}, {96, 22, 336}, {156, 19, 721}, {12, 3, 300}, {48, 34, 41}, {576, 176, 227},
		{5, 5, 0}, // not more
		{2, 5, 0}, // fewer is not "more"
		{3, 0, 0}, // nothing to compare against
	} {
		if got := More(c.a, c.b); got != c.want {
			t.Errorf("More(%d, %d) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	for _, c := range []struct{ a, b, want int }{
		{36, 436, 92}, {0, 127, 100}, {5, 5, 0}, {9, 5, 0}, {3, 0, 0},
		{435, 436, 1}, // one fewer is not "0% fewer"
		{1, 436, 99},  // one left is not "100% fewer"
	} {
		if got := Fewer(c.a, c.b); got != c.want {
			t.Errorf("Fewer(%d, %d) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// metricRows is a benchmark with the shape of the recorded one: clean up to
// 3 agents without the governor and up to 12 with it, both arms losing jobs
// at 16.
func metricRows() []Row {
	var all []Row
	all = append(all, rows(ArmNone, 2, []int{0, 0, 0}, 34)...)
	all = append(all, rows(ArmHook, 2, []int{0, 0, 0}, 41)...)
	all = append(all, rows(ArmNone, 3, []int{0, 0, 0}, 34)...)
	all = append(all, rows(ArmHook, 3, []int{0, 0, 0}, 54)...)
	all = append(all, rows(ArmNone, 4, []int{4, 5, 5}, 34)...) // 34 of 48 finish
	all = append(all, rows(ArmHook, 4, []int{0, 0, 0}, 66)...)
	all = append(all, rows(ArmNone, 12, []int{42, 42, 43}, 30)...) // 17 of 144 finish
	all = append(all, rows(ArmHook, 12, []int{0, 0, 0}, 331)...)
	all = append(all, rows(ArmNone, 16, []int{57, 58, 58}, 30)...) // 19 of 192 finish
	all = append(all, rows(ArmHook, 16, []int{12, 12, 12}, 360)...)
	return all
}

// The table under the headline: every percentage next to the two counts it
// comes from, the price, and the governor's own cost.
func TestKeyNumbers(t *testing.T) {
	if got := KeyNumbers(nil); got != "" {
		t.Errorf("no rows, and a table: %q", got)
	}
	got := KeyNumbers(metricRows())
	for _, want := range []string{
		"| | No governor | With swarmtamer | Difference |",
		"| **12 agents:** heavy jobs finished | 17 of 144 (12%) | 144 of 144 (100%) | **747% more** |",
		"| **12 agents:** heavy jobs crashed | 127 of 144 (88%) | 0 of 144 (0%) | **100% fewer** |",
		"| **12 agents:** runs in which every job finished | 0 of 3 | 3 of 3 | |",
		"| Most agents that finish every job, same memory | 3 | 12 | **300% more** |",
		"| **Every size, 2 to 16 agents (30 runs):** heavy jobs finished | 130 of 444 (29%) | 408 of 444 (92%) | **214% more** |",
		"| **Every size:** heavy jobs crashed | 314 of 444 (71%) | 36 of 444 (8%) | **89% fewer** |",
		"| The price, 12 agents: time for the whole run | 31 s | 332 s | slower: jobs wait their turn instead of crashing |",
		"| The price, 12 agents: longest any job waited | 0 s | 321 s | |",
		"| What the governor itself uses | | 0.5% of one CPU core, at most 15 MB | |",
		"Simulated agents in a memory cage, on one machine.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the table does not hold %q:\n%s", want, got)
		}
	}
	if l, ok := LeadOf(metricRows()); !ok || l.More != 747 || l.Done != 17 {
		t.Errorf("the headline's percentage: %+v, %v", l, ok)
	}
	if h := Headline(metricRows()); !strings.Contains(h, "**747% more work finished on the same memory.**") ||
		!strings.Contains(h, "144 of 144 heavy jobs finished with the governor and 17 of 144 without it; the other 127 crashed (88%).") {
		t.Errorf("the headline and the table must give the same figure:\n%s", h)
	}

	// The governed arm is not ahead: no table, as there is no headline.
	var same []Row
	same = append(same, rows(ArmNone, 2, []int{0}, 40)...)
	same = append(same, rows(ArmHook, 2, []int{0}, 60)...)
	if got := KeyNumbers(same); got != "" {
		t.Errorf("both arms the same, and a table:\n%s", got)
	}

	// 3 agents never run without the governor: the most is only bounded, and
	// the row says "at most".
	var gap []Row
	for _, r := range metricRows() {
		if r.N != 3 {
			gap = append(gap, r)
		}
	}
	if got := KeyNumbers(gap); !strings.Contains(got, "| Most agents that finish every job, same memory | at most 3 | 12 | at least 300% more |") {
		t.Errorf("a size in between not run:\n%s", got)
	}
}

// Size by size: only sizes run in both arms, the sum of them, how a
// percentage is worked out, and the price in time said in so many words.
func TestBySize(t *testing.T) {
	if got := BySize(nil); got != "" {
		t.Errorf("no rows, and a table: %q", got)
	}
	got := BySize(metricRows())
	for _, want := range []string{
		"| 2 | 24 of 24 (100%) | 24 of 24 (100%) | the same | 0% | 0% | 35 s | 42 s |",
		"| 4 | 34 of 48 (71%) | 48 of 48 (100%) | **41% more** | 29% | 0% | 35 s | 67 s |",
		"| 12 | 17 of 144 (12%) | 144 of 144 (100%) | **747% more** | 88% | 0% | 31 s | 332 s |",
		"| 16 | 19 of 192 (10%) | 156 of 192 (81%) | **721% more** | 90% | 19% | 31 s | 361 s |",
		"| **All** | 130 of 444 (29%) | 408 of 444 (92%) | **214% more** | 71% | 8% | | |",
		"At 12 agents that is 144 against 17: 127 more on top of 17, which is 747% more.",
		"The price is time: the governed run took longer at every size, from 42 s against 35 s at 2 agents to 361 s against 31 s at 16.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the table does not hold %q:\n%s", want, got)
		}
	}
	// A size run in one arm only is not in the table, and neither is one
	// where the arms were given different numbers of jobs.
	extra := append(metricRows(), rows(ArmHook, 20, []int{0, 0, 0}, 400)...)
	extra = append(extra, rows(ArmNone, 24, []int{90, 90, 90}, 30)...)
	extra = append(extra, rows(ArmHook, 24, []int{0, 0}, 500)...) // two runs against three
	if got2 := BySize(extra); got2 != got {
		t.Errorf("sizes that cannot be compared job for job changed the table:\n%s", got2)
	}
	// Nothing lost anywhere: no percentage to explain.
	var calm []Row
	calm = append(calm, rows(ArmNone, 2, []int{0}, 40)...)
	calm = append(calm, rows(ArmHook, 2, []int{0}, 60)...)
	if got := BySize(calm); strings.Contains(got, "% more") || !strings.Contains(got, "| 2 | 8 of 8 (100%) | 8 of 8 (100%) | the same |") ||
		!strings.Contains(got, "The price is time: the governed run took 60 s against 40 s.") {
		t.Errorf("nothing lost in either arm:\n%s", got)
	}
}
