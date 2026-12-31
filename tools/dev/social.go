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

// Pictures for a post, in docs/social, written by `go run ./tools/dev readme`
// (or `social`) together with the banner:
//
//	card-wide.svg    the README banner's content at 1200 x 627
//	card-square.svg  the same at 1080 x 1080
//
// The figures on the cards are bench.LeadOf of bench/results.csv, like the
// banner's, and each card says that the agents are simulated.
//
// The terminal pictures in that folder (terminal*.png) are not written here:
// they are screenshots of real terminal windows running the program. A
// picture of the terminal is never drawn.

const postRepo = "github.com/Abdullahzg/swarmtamer"

// cardSVG draws the README banner's content as a picture for a post: wide
// (1200 x 627) or square (1080 x 1080). Like the banner, it shows figures only
// when the rows give an exact comparison.
func cardSVG(rows []bench.Row, square bool) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
	lead, ok := bench.LeadOf(rows)
	figures := ok && lead.Exact
	width, height := 1200, 627
	if square {
		width, height = 1080, 1080
	}
	head, tail, _ := strings.Cut(brand.Tagline, " without ")
	tail = "without " + tail

	var b strings.Builder
	text := func(x, y, size int, weight, fill, s string) {
		w := ""
		if weight != "" {
			w = ` font-weight="` + weight + `"`
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="%d"%s fill="%s">%s</text>`+"\n", x, y, size, w, fill, xmlText.Replace(s))
	}
	// One dot for every agent, both rows on the same step.
	dots := func(y, labelX, labelSize, dotsX, dotsW int, maxStep, maxR float64, countSize int) {
		step := min(maxStep, float64(dotsW)/float64(lead.With))
		r := min(maxR, step/3)
		row := func(y int, label, arm, colour string, n int) {
			fmt.Fprintf(&b, `<text x="%d" y="%d" dy="0.35em" font-size="%d" fill="%s">%s</text>`+"\n", labelX, y, labelSize, bannerInk2, label)
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, `<circle data-arm="%s" cx="%s" cy="%d" r="%s" fill="%s"/>`+"\n", arm, f(float64(dotsX)+step*(float64(i)+0.5)), y, f(r), colour)
			}
			fmt.Fprintf(&b, `<text data-count="%s" x="%s" y="%d" dy="0.35em" font-size="%d" font-weight="700" fill="%s">%d</text>`+"\n",
				arm, f(float64(dotsX)+step*float64(n)+10), y, countSize, bannerInk, n)
		}
		row(y, "No governor", bench.ArmNone, bannerNone, lead.Without)
		row(y+int(step*1.3+12), "With swarmtamer", bench.ArmHook, bannerHook, lead.With)
	}
	mark := func(cx, cy int, scale float64) {
		fmt.Fprintf(&b, `<g transform="translate(%d,%d) scale(%s)">`+"\n", cx, cy, f(scale))
		fmt.Fprintf(&b, `<path d="M0,-30 L26,-15 V15 L0,30 L-26,15 V-15 Z" fill="none" stroke="%s" stroke-width="3" stroke-linejoin="round"/>`+"\n", bannerInk)
		for _, x := range []int{-12, 0, 12} {
			fmt.Fprintf(&b, `<circle cx="%d" cy="0" r="4" fill="%s"/>`+"\n", x, bannerHook)
		}
		b.WriteString("</g>\n")
	}
	simulated := ""
	if figures {
		simulated = fmt.Sprintf("Simulated agents in a %s memory cage, on one machine.", cageSize(lead.CageMB))
	}

	desc := brand.Tagline + " " + brand.Promise
	if figures && lead.More > 0 {
		desc += fmt.Sprintf(" %d%% more work finished: %d jobs against %d, with %d agents instead of %d. %s", lead.More, lead.Jobs, lead.Done, lead.With, lead.Without, simulated)
	}
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-labelledby="card-title card-desc" font-family="system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif">`+"\n",
		width, height, width, height)
	fmt.Fprintf(&b, `<title id="card-title">%s</title>`+"\n", xmlText.Replace(bannerAlt))
	fmt.Fprintf(&b, `<desc id="card-desc">%s</desc>`+"\n", xmlText.Replace(desc))
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="%s"/>`+"\n", width, height, bannerSurface)

	if square {
		const left = 80
		mark(left+38, 150, 1.3)
		fmt.Fprintf(&b, `<text x="%d" y="174" font-size="68" font-weight="700" letter-spacing="-1.5" fill="%s">%s</text>`+"\n", left+92, bannerInk, brand.Name)
		text(left, 300, 42, "600", bannerInk, head)
		text(left, 352, 42, "600", bannerInk, tail)
		text(left, 420, 30, "600", bannerInk, brand.Promise)
		text(left, 470, 20, "", bannerInk2, "Shows what every agent is using. Heavy commands wait their turn.")
		if figures {
			fmt.Fprintf(&b, `<line x1="%d" y1="520" x2="%d" y2="520" stroke="#ffffff" stroke-opacity="0.12" stroke-width="1"/>`+"\n", left, width-left)
			fmt.Fprintf(&b, `<text x="%d" y="572" font-size="15" font-weight="600" letter-spacing="1.5" fill="%s">MOST AGENTS THAT FINISH EVERY JOB</text>`+"\n", left, bannerInk2)
			dots(624, left, 22, 290, 560, 40, 13, 28)
			if lead.More > 0 {
				text(left, 808, 66, "700", bannerInk, fmt.Sprintf("%d%% more work finished", lead.More))
				text(left, 866, 32, "600", bannerInk, fmt.Sprintf("%d agents instead of %d", lead.With, lead.Without))
				text(left, 912, 32, "600", bannerInk, fmt.Sprintf("0 crashed jobs instead of %d", lead.Lost))
			} else {
				text(left, 820, 60, "700", bannerInk, fmt.Sprintf("%d agents instead of %d", lead.With, lead.Without))
				if lead.Lost > 0 {
					text(left, 880, 32, "600", bannerInk, fmt.Sprintf("0 crashed jobs instead of %d", lead.Lost))
				}
			}
			text(left, 972, 19, "", bannerInk2, simulated)
		}
		text(left, 1008, 19, "600", bannerInk, postRepo)
	} else {
		const left, right = 64, 652
		mark(left+28, 132, 1)
		fmt.Fprintf(&b, `<text x="%d" y="150" font-size="52" font-weight="700" letter-spacing="-1" fill="%s">%s</text>`+"\n", left+70, bannerInk, brand.Name)
		text(left, 250, 28, "600", bannerInk, head)
		text(left, 286, 28, "600", bannerInk, tail)
		text(left, 340, 22, "600", bannerInk, brand.Promise)
		text(left, 384, 16, "", bannerInk2, "Shows what every agent is using.")
		text(left, 408, 16, "", bannerInk2, "Heavy commands wait their turn.")
		text(left, 563, 16, "600", bannerInk, postRepo)
		if figures {
			fmt.Fprintf(&b, `<line x1="612" y1="96" x2="612" y2="566" stroke="#ffffff" stroke-opacity="0.12" stroke-width="1"/>`+"\n")
			fmt.Fprintf(&b, `<text x="%d" y="160" font-size="12" font-weight="600" letter-spacing="1.2" fill="%s">MOST AGENTS THAT FINISH EVERY JOB</text>`+"\n", right, bannerInk2)
			dots(206, right, 16, right+162, 264, 24, 8, 20)
			if lead.More > 0 {
				text(right, 362, 38, "700", bannerInk, fmt.Sprintf("%d%% more work finished", lead.More))
				text(right, 406, 20, "600", bannerInk, fmt.Sprintf("%d agents instead of %d", lead.With, lead.Without))
				text(right, 436, 20, "600", bannerInk, fmt.Sprintf("0 crashed jobs instead of %d", lead.Lost))
			} else {
				text(right, 366, 38, "700", bannerInk, fmt.Sprintf("%d agents instead of %d", lead.With, lead.Without))
				if lead.Lost > 0 {
					text(right, 408, 22, "600", bannerInk, fmt.Sprintf("0 crashed jobs instead of %d", lead.Lost))
				}
			}
			text(right, 563, 13, "", bannerInk2, simulated)
		}
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// socialFiles is every picture of docs/social by file name.
func socialFiles(rows []bench.Row) map[string]string {
	return map[string]string{
		"card-wide.svg":   cardSVG(rows, false),
		"card-square.svg": cardSVG(rows, true),
	}
}

// writeSocial keeps docs/social in step with the program and the rows.
func writeSocial(root string, rows []bench.Row) error {
	dir := filepath.Join(root, "docs", "social")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, svg := range socialFiles(rows) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(svg), 0o644); err != nil {
			return err
		}
	}
	return nil
}
