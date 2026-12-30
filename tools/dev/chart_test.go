package main

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
)

// chartRows makes the rows of one cell: one run for every entry of failed.
func chartRows(arm string, n int, failed ...int) []bench.Row {
	var out []bench.Row
	for i, f := range failed {
		jobs := n * 4
		out = append(out, bench.Row{OS: "windows", Arm: arm, N: n, Repeat: i + 1, CageMB: 3328, IdleMB: 162, JobMB: 780,
			JobsEach: 4, JobWorkS: 6, Jobs: jobs, Completed: jobs - f, Failed: f, WallS: 30})
	}
	return out
}

// The picture says what the rows say and nothing else: one column for every
// arm and number of agents, as tall as the share of jobs that finished, with
// the figure on every column that is not full, and the words that it is a
// simulation in the picture itself.
func TestChartIsDrawnFromTheRows(t *testing.T) {
	if got := chartSVG(nil); got != "" {
		t.Fatalf("no rows, and a picture: %q", got)
	}
	var rows []bench.Row
	rows = append(rows, chartRows(bench.ArmNone, 2, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmHook, 2, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 4, 4, 4, 4)...) // 36 of 48
	rows = append(rows, chartRows(bench.ArmHook, 4, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 12, 42, 42, 42)...) // 18 of 144
	rows = append(rows, chartRows(bench.ArmHook, 12, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 16, 64, 64, 64)...) // none of 192
	rows = append(rows, chartRows(bench.ArmHook, 16, 0, 0, 1)...)    // 191 of 192
	svg := chartSVG(rows)

	// Well-formed, so that it renders at all.
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("the picture is not well-formed XML: %v\n%s", err, svg)
		}
	}
	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"`,
		"Simulated agents in a 3.25 GB memory cage, on one machine.",
		"4 heavy jobs of 780 MB per agent, 3 runs per bar",
		">No governor</text>", ">With the governor</text>",
		"At 2 agents: 24 of 24 jobs finished with no governor, 24 of 24 with the governor.",
		"At 4 agents: 36 of 48 jobs finished with no governor, 48 of 48 with the governor.",
		"At 12 agents: 18 of 144 jobs finished with no governor, 144 of 144 with the governor.",
		"At 16 agents: 0 of 192 jobs finished with no governor, 191 of 192 with the governor.",
		`data-value="none" x="`, // a figure on a column that is not full
		">75%</text>", ">13%</text>", ">0%</text>",
		">99%</text>", // 191 of 192 is not "100%": one job was lost
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("the picture does not hold %q", want)
		}
	}
	// One column for every cell that finished anything: 4 with the governor,
	// 3 without (at 16 agents nothing finished, so nothing is drawn there).
	if n := strings.Count(svg, `<path data-arm="hook"`); n != 4 {
		t.Errorf("%d columns with the governor, want 4", n)
	}
	if n := strings.Count(svg, `<path data-arm="none"`); n != 3 {
		t.Errorf("%d columns with no governor, want 3", n)
	}
	// Full columns carry no figure: three with the governor are full, one is
	// not; "100%" appears once, on the axis.
	if n := strings.Count(svg, `data-value="hook"`); n != 1 {
		t.Errorf("%d figures on governed columns, want 1 (only the one that is not full)", n)
	}
	if n := strings.Count(svg, ">100%</text>"); n != 1 {
		t.Errorf("\"100%%\" is written %d times, want once (the axis)", n)
	}
	// A full column reaches the 100% line and no column goes above it.
	if !strings.Contains(svg, `<path data-arm="hook" data-agents="2" d="M`) || !strings.Contains(svg, " Q") {
		t.Errorf("the columns are not drawn as paths with a rounded end")
	}
	// The same rows give the same bytes.
	if again := chartSVG(rows); again != svg {
		t.Error("the picture is not the same when drawn twice")
	}
}

func TestChartPercentages(t *testing.T) {
	for _, c := range []struct{ done, jobs, want int }{
		{0, 0, 0}, {0, 48, 0}, {48, 48, 100}, {36, 48, 75}, {18, 144, 13},
		{191, 192, 99}, // never 100 with a job lost
		{1, 400, 1},    // never 0 with a job finished
		{26, 192, 14},
	} {
		if got := pct(c.done, c.jobs); got != c.want {
			t.Errorf("pct(%d, %d) = %d, want %d", c.done, c.jobs, got, c.want)
		}
	}
	for mb, want := range map[int]string{3328: "3.25 GB", 5120: "5 GB", 3840: "3.75 GB", 3500: "3.42 GB"} {
		if got := cageSize(mb); got != want {
			t.Errorf("cageSize(%d) = %q, want %q", mb, got, want)
		}
	}
}
