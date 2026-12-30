package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
)

// The benchmark as one picture for the README: for every number of agents,
// the share of heavy jobs that ran to their end, with no governor and with
// it. It is drawn from the rows of bench/results.csv and from nothing else,
// like the table under it, and it says in its own text that the agents are
// simulated. `go run ./tools/dev readme` writes it to bench/chart.svg.

// chartAlt is the picture's text for a reader who does not see it.
const chartAlt = "Share of heavy jobs that finished, with and without the governor, by number of agents"

// The two series are told apart by hue and by the legend, and every figure
// is also in the table below the picture. Text is never in a series colour.
// The pair is slots 1 and 2 of a palette checked for colour-blind separation
// on a white surface.
const (
	chartHook = "#257de0" // with the governor
	chartNone = "#f47230" // no governor
	chartInk  = "#191919" // title, figures
	chartInk2 = "#666666" // axis, legend, subtitle
	chartGrid = "#e7e7e7"
	chartBase = "#c2c2c2"
)

// benchRows reads bench/results.csv. No file: no rows and no error.
func benchRows(root string) ([]bench.Row, error) {
	f, err := os.Open(filepath.Join(root, "bench", "results.csv"))
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	rows, err := bench.ReadCSV(f)
	if err != nil {
		return nil, fmt.Errorf("bench/results.csv: %w", err)
	}
	return rows, nil
}

// cageSize writes a cage the way the summary does: "3.25 GB", "5 GB".
func cageSize(mb int) string {
	s := strconv.FormatFloat(float64(mb)/1024, 'f', 2, 64)
	s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	return s + " GB"
}

// pct is the share of jobs that finished, as a whole percentage. It never
// says 100 unless every job finished, and never 0 unless none did.
func pct(done, jobs int) int { return bench.Percent(done, jobs) }

var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// chartSVG draws the picture. No rows: no picture.
func chartSVG(rows []bench.Row) string {
	cells := bench.Cells(rows)
	if len(cells) == 0 {
		return ""
	}
	type group struct {
		n          int
		none, hook *bench.Cell
	}
	var groups []group
	for i := range cells { // rising number of agents
		c := &cells[i]
		if len(groups) == 0 || groups[len(groups)-1].n != c.N {
			groups = append(groups, group{n: c.N})
		}
		g := &groups[len(groups)-1]
		switch c.Arm {
		case bench.ArmNone:
			g.none = c
		case bench.ArmHook:
			g.hook = c
		}
	}

	const (
		width, height = 720, 380
		left, right   = 56, 24
		top, bottom   = 100, 318 // where 100% and 0% are
		barW, gap     = 22, 2
		radius        = 4
	)
	band := float64(width-left-right) / float64(len(groups))
	yOf := func(p int) float64 { return bottom - float64(bottom-top)*float64(p)/100 }
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

	first := rows[0]
	sub := fmt.Sprintf("Simulated agents in a %s memory cage, on one machine.", cageSize(first.CageMB))
	note := fmt.Sprintf("%d heavy jobs of %d MB per agent", first.JobsEach, first.JobMB)
	if r := cells[0].Runs; r > 1 {
		same := true
		for _, c := range cells {
			same = same && c.Runs == r
		}
		if same {
			note += fmt.Sprintf(", %d runs per bar", r)
		}
	}

	var desc strings.Builder
	for _, g := range groups {
		fmt.Fprintf(&desc, "At %d agents:", g.n)
		if g.none != nil {
			fmt.Fprintf(&desc, " %d of %d jobs finished with no governor", g.none.Completed, g.none.Jobs)
		}
		if g.none != nil && g.hook != nil {
			desc.WriteString(",")
		}
		if g.hook != nil {
			fmt.Fprintf(&desc, " %d of %d with the governor", g.hook.Completed, g.hook.Jobs)
		}
		desc.WriteString(". ")
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-labelledby="chart-title chart-desc" font-family="system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif">`+"\n",
		width, height, width, height)
	fmt.Fprintf(&b, `<title id="chart-title">%s</title>`+"\n", xmlText.Replace(chartAlt))
	fmt.Fprintf(&b, `<desc id="chart-desc">%s</desc>`+"\n", xmlText.Replace(strings.TrimSpace(desc.String())))
	fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%d" height="%d" rx="8" fill="#ffffff" stroke="#0b0b0b" stroke-opacity="0.1"/>`+"\n", width-1, height-1)
	fmt.Fprintf(&b, `<text x="%d" y="34" font-size="16" font-weight="600" fill="%s">Heavy jobs that ran to the end, out of all that were started</text>`+"\n", left, chartInk)
	fmt.Fprintf(&b, `<text x="%d" y="54" font-size="12" fill="%s">%s</text>`+"\n", left, chartInk2, xmlText.Replace(sub))

	// Legend: a swatch and a name for each series, in the order they are drawn.
	fmt.Fprintf(&b, `<rect x="%d" y="68" width="10" height="10" rx="2" fill="%s"/>`+"\n", left, chartNone)
	fmt.Fprintf(&b, `<text x="%d" y="77" font-size="12" fill="%s">No governor</text>`+"\n", left+16, chartInk2)
	fmt.Fprintf(&b, `<rect x="%d" y="68" width="10" height="10" rx="2" fill="%s"/>`+"\n", left+112, chartHook)
	fmt.Fprintf(&b, `<text x="%d" y="77" font-size="12" fill="%s">With the governor</text>`+"\n", left+128, chartInk2)
	fmt.Fprintf(&b, `<text x="%d" y="77" font-size="12" text-anchor="end" fill="%s">%s</text>`+"\n", width-right, chartInk2, xmlText.Replace(note))

	// Grid: solid hairlines, the baseline one step darker.
	for _, p := range []int{100, 75, 50, 25, 0} {
		colour := chartGrid
		if p == 0 {
			colour = chartBase
		}
		y := f(yOf(p))
		fmt.Fprintf(&b, `<line x1="%d" y1="%s" x2="%d" y2="%s" stroke="%s" stroke-width="1"/>`+"\n", left, y, width-right, y, colour)
		fmt.Fprintf(&b, `<text x="%d" y="%s" dy="0.35em" font-size="11" text-anchor="end" fill="%s">%d%%</text>`+"\n", left-8, y, chartInk2, p)
	}

	// Columns: square at the baseline, rounded at the data end, a gap of
	// surface between the two of a group. A column that is not full carries
	// its figure; a full one is read off the 100% line.
	bar := func(x float64, c *bench.Cell, colour, arm string) {
		if c == nil {
			return
		}
		p := pct(c.Completed, c.Jobs)
		y := yOf(p)
		if p > 0 {
			r := float64(radius)
			if hgt := float64(bottom) - y; hgt < r {
				r = hgt
			}
			fmt.Fprintf(&b, `<path data-arm="%s" data-agents="%d" d="M%s,%d V%s Q%s,%s %s,%s H%s Q%s,%s %s,%s V%d Z" fill="%s"/>`+"\n",
				arm, c.N, f(x), bottom, f(y+r), f(x), f(y), f(x+r), f(y), f(x+barW-r), f(x+barW), f(y), f(x+barW), f(y+r), bottom, colour)
		}
		if p < 100 {
			fmt.Fprintf(&b, `<text data-value="%s" x="%s" y="%s" font-size="11" text-anchor="middle" fill="%s">%d%%</text>`+"\n",
				arm, f(x+barW/2), f(y-5), chartInk, p)
		}
	}
	for i, g := range groups {
		cx := float64(left) + band*(float64(i)+0.5)
		bar(cx-gap/2-barW, g.none, chartNone, bench.ArmNone)
		bar(cx+gap/2, g.hook, chartHook, bench.ArmHook)
		fmt.Fprintf(&b, `<text x="%s" y="%d" font-size="12" text-anchor="middle" fill="%s">%d</text>`+"\n", f(cx), bottom+18, chartInk2, g.n)
	}
	fmt.Fprintf(&b, `<text x="%s" y="%d" font-size="12" text-anchor="middle" fill="%s">Agents running at the same time</text>`+"\n",
		f(float64(left+width-right)/2), bottom+40, chartInk2)
	b.WriteString("</svg>\n")
	return b.String()
}

// writeChart keeps bench/chart.svg in step with the rows: the picture when
// there is a benchmark, no file when there is none.
func writeChart(root string, rows []bench.Row) error {
	path := filepath.Join(root, "bench", "chart.svg")
	svg := chartSVG(rows)
	if svg == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, []byte(svg), 0o644)
}
