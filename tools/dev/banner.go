package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// The banner at the top of the README: the name, what the tool is for, and,
// when the benchmark shows it, the same counts as the headline under it
// (bench.LeadOf), with one dot for every agent. Like the chart, it is written
// by `go run ./tools/dev readme` from the rows of bench/results.csv and from
// nothing else, and it says in its own text that the agents are simulated.
// The file is docs/banner.svg.

// bannerAlt is the banner's text for a reader who does not see it. It holds
// no figure: those are in the headline right under the banner.
const bannerAlt = "swarmtamer: run more AI coding agents on one PC without freezing it"

// The banner is a dark card of its own, so it reads the same on a light page
// and on a dark one. The two dot colours are the chart's two hues at the
// steps their palette gives for a dark surface. Text is never in a dot colour.
const (
	bannerSurface = "#191919"
	bannerInk     = "#efefef" // name, tagline, figures
	bannerInk2    = "#9c9c9c" // labels, the small print
	bannerHook    = "#338ced" // with the governor
	bannerNone    = "#e76624" // no governor
)

// bannerSVG draws the banner. The figures on its right side are drawn only
// when the rows give an exact comparison: with a size in between that was
// never run, a row of dots would show a count nobody counted.
func bannerSVG(rows []bench.Row) string {
	const (
		width, height = 1280, 360
		leftX         = 64
		rightX        = 728 // where the figures start
		dotsX         = 890 // where the rows of dots start
		dotsW         = 280 // the room the longer row may take
	)
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
	lead, ok := bench.LeadOf(rows)
	figures := ok && lead.Exact

	desc := "A small background governor for swarms of AI coding agents. Swarm without filling up your RAM: it shows what every agent is using, makes heavy commands wait their turn, and keeps memory out of the red."
	if figures {
		desc += fmt.Sprintf(" In a %s memory cage, the most agents that finish every job: %d with no governor, %d with swarmtamer.", cageSize(lead.CageMB), lead.Without, lead.With)
		if lead.Lost > 0 {
			desc += fmt.Sprintf(" At %d agents, %d of %d jobs crashed with no governor and none with it.", lead.With, lead.Lost, lead.Jobs)
		}
		if lead.More > 0 {
			desc += fmt.Sprintf(" That is %d%% more work finished: %d jobs against %d.", lead.More, lead.Jobs, lead.Done)
		}
		desc += " Simulated agents, on one machine."
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-labelledby="banner-title banner-desc" font-family="system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif">`+"\n",
		width, height, width, height)
	fmt.Fprintf(&b, `<title id="banner-title">%s</title>`+"\n", xmlText.Replace(bannerAlt))
	fmt.Fprintf(&b, `<desc id="banner-desc">%s</desc>`+"\n", xmlText.Replace(desc))
	fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%d" height="%d" rx="16" fill="%s" stroke="#ffffff" stroke-opacity="0.1"/>`+"\n", width-1, height-1, bannerSurface)

	// The mark: one cell of a hive with three agents in line.
	fmt.Fprintf(&b, `<path d="M92,70 L118,85 V115 L92,130 L66,115 V85 Z" fill="none" stroke="%s" stroke-width="3" stroke-linejoin="round"/>`+"\n", bannerInk)
	for _, x := range []int{80, 92, 104} {
		fmt.Fprintf(&b, `<circle cx="%d" cy="100" r="4" fill="%s"/>`+"\n", x, bannerHook)
	}
	fmt.Fprintf(&b, `<text x="134" y="118" font-size="52" font-weight="700" letter-spacing="-1" fill="%s">swarmtamer</text>`+"\n", bannerInk)
	// The tagline on two lines, the promise under it: the program's own words.
	head, tail, _ := strings.Cut(brand.Tagline, " without ")
	fmt.Fprintf(&b, `<text x="%d" y="186" font-size="28" font-weight="600" fill="%s">%s</text>`+"\n", leftX, bannerInk, xmlText.Replace(head))
	fmt.Fprintf(&b, `<text x="%d" y="222" font-size="28" font-weight="600" fill="%s">without %s</text>`+"\n", leftX, bannerInk, xmlText.Replace(tail))
	fmt.Fprintf(&b, `<text x="%d" y="268" font-size="20" font-weight="600" fill="%s">%s</text>`+"\n", leftX, bannerInk, xmlText.Replace(brand.Promise))
	fmt.Fprintf(&b, `<text x="%d" y="300" font-size="16" fill="%s">Shows what every agent is using. Heavy commands wait their turn.</text>`+"\n", leftX, bannerInk2)

	if figures {
		fmt.Fprintf(&b, `<line x1="692" y1="56" x2="692" y2="304" stroke="#ffffff" stroke-opacity="0.1" stroke-width="1"/>`+"\n")
		fmt.Fprintf(&b, `<text x="%d" y="78" font-size="12" font-weight="600" letter-spacing="1.2" fill="%s">MOST AGENTS THAT FINISH EVERY JOB</text>`+"\n", rightX, bannerInk2)
		// One dot for every agent, both rows on the same step, so that the
		// lengths can be compared. The count is written after each row.
		step := min(24, float64(dotsW)/float64(lead.With))
		r := min(8, step/3)
		row := func(y int, label, arm, colour string, n int) {
			fmt.Fprintf(&b, `<text x="%d" y="%d" dy="0.35em" font-size="16" fill="%s">%s</text>`+"\n", rightX, y, bannerInk2, label)
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, `<circle data-arm="%s" cx="%s" cy="%d" r="%s" fill="%s"/>`+"\n", arm, f(dotsX+step*(float64(i)+0.5)), y, f(r), colour)
			}
			fmt.Fprintf(&b, `<text data-count="%s" x="%s" y="%d" dy="0.35em" font-size="20" font-weight="700" fill="%s">%d</text>`+"\n",
				arm, f(dotsX+step*float64(n)+10), y, bannerInk, n)
		}
		row(118, "No governor", bench.ArmNone, bannerNone, lead.Without)
		row(154, "With swarmtamer", bench.ArmHook, bannerHook, lead.With)
		if lead.More > 0 {
			// The percentage first, then the counts it stands on.
			fmt.Fprintf(&b, `<text x="%d" y="226" font-size="36" font-weight="700" fill="%s">%d%% more work finished</text>`+"\n", rightX, bannerInk, lead.More)
			fmt.Fprintf(&b, `<text x="%d" y="258" font-size="19" font-weight="600" fill="%s">%d agents instead of %d</text>`+"\n", rightX, bannerInk, lead.With, lead.Without)
			fmt.Fprintf(&b, `<text x="%d" y="284" font-size="19" font-weight="600" fill="%s">0 crashed jobs instead of %d</text>`+"\n", rightX, bannerInk, lead.Lost)
		} else {
			fmt.Fprintf(&b, `<text x="%d" y="228" font-size="36" font-weight="700" fill="%s">%d agents instead of %d</text>`+"\n", rightX, bannerInk, lead.With, lead.Without)
			if lead.Lost > 0 {
				fmt.Fprintf(&b, `<text x="%d" y="264" font-size="22" font-weight="600" fill="%s">0 crashed jobs instead of %d</text>`+"\n", rightX, bannerInk, lead.Lost)
			}
		}
		fmt.Fprintf(&b, `<text x="%d" y="318" font-size="13" fill="%s">Simulated agents in a %s memory cage, on one machine.</text>`+"\n", rightX, bannerInk2, cageSize(lead.CageMB))
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// writeBanner keeps docs/banner.svg in step with the rows.
func writeBanner(root string, rows []bench.Row) error {
	dir := filepath.Join(root, "docs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "banner.svg"), []byte(bannerSVG(rows)), 0o644)
}
