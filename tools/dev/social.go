package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

// Pictures for a post, in docs/social, written by `go run ./tools/dev readme`
// (or `social`) together with the banner:
//
//	terminal.svg     the program's start banner and its main view in a terminal
//	                 window. The text is what the real program prints (ui.Logo,
//	                 ui.FleetTable); the swarm in it is made up, and the picture
//	                 says so in its own text.
//	card-wide.svg    the README banner's content at 1200 x 627
//	card-square.svg  the same at 1080 x 1080
//
// The figures on the cards are bench.LeadOf of bench/results.csv, like the
// banner's, and each card says that the agents are simulated.

const postRepo = "github.com/Abdullahzg/swarmtamer"

// postSwarm is the made-up swarm of the terminal picture: twelve agents on a
// 16 GB machine with 12 processors, three heavy commands running, four
// waiting their turn. CPU is counted per core here, as the collector counts
// it (372 is 3.72 cores busy); the view shows the share of the whole machine
// (ui.Share: 31%), so the column adds up to less than 100.
func postSwarm() *state.Snapshot {
	const gb = uint64(1) << 30
	mb := func(n int) uint64 { return uint64(n) << 20 }
	return &state.Snapshot{
		Level: state.Yellow, Mode: "balanced", Slots: 3, Pack: 12, Running: 3, Queued: 4,
		Host:   state.Host{NumCPU: 12},
		Mem:    state.Mem{Total: 16 * gb, Avail: 3 * gb, UsedPct: 81, CommitPct: 68},
		Daemon: &state.Daemon{PID: 1},
		Agents: []state.Agent{
			{N: 1, Name: "claude-code", Where: "~/code/shop-api", State: state.StateWorking, Procs: 14, Mem: mb(1966), CPU: 372, Now: "npm test"},
			{N: 2, Name: "claude-code", Where: "~/code/shop-web", State: state.StateWorking, Procs: 21, Mem: mb(2263), CPU: 324, Now: "next build"},
			{N: 3, Name: "codex", Where: "~/code/billing", State: state.StateWorking, Procs: 9, Mem: mb(1444), CPU: 264, Now: "cargo build"},
			{N: 4, Name: "claude-code", Where: "~/code/shop-api", State: state.StateWaiting, Procs: 6, Mem: mb(532), CPU: 12, Now: "queued #1: pytest"},
			{N: 5, Name: "cursor", Where: "~/code/docs-site", State: state.StateWaiting, Procs: 11, Mem: mb(625), CPU: 12, Now: "queued #2: vite build"},
			{N: 6, Name: "claude-code", Where: "~/code/mobile", State: state.StateWaiting, Procs: 7, Mem: mb(492), CPU: 0, Now: "queued #3: gradle build"},
			{N: 7, Name: "aider", Where: "~/code/search", State: state.StateWaiting, Procs: 4, Mem: mb(451), CPU: 0, Now: "queued #4: go test ./..."},
			{N: 8, Name: "claude-code", Where: "~/code/auth", State: state.StateWorking, Procs: 6, Mem: mb(481), CPU: 12, Now: "git diff"},
			{N: 9, Name: "gemini", Where: "~/code/reports", State: state.StateWorking, Procs: 5, Mem: mb(399), CPU: 24, Now: "rg TODO"},
			{N: 10, Name: "claude-code", Where: "~/code/infra", State: state.StateIdle, Procs: 5, Mem: mb(420), CPU: 0, Now: "-"},
			{N: 11, Name: "opencode", Where: "~/code/landing", State: state.StateIdle, Procs: 4, Mem: mb(369), CPU: 0, Now: "-"},
			{N: 12, Name: "claude-code", Where: "~/code/shop-web", State: state.StateIdle, Procs: 5, Mem: mb(358), CPU: 0, Now: "-"},
		},
		Leftovers:   []state.Proc{{PID: 1}, {PID: 2}},
		LeftoverMem: mb(730),
		Capacity:    state.Capacity{Room: 0},
	}
}

// upLine is what `up` prints after the banner (internal/cli/govern.go).
const upLine = "The governor is running (pid %d). Watch it with: %s top"

// terminalLines is the text of the terminal picture, colour codes included.
func terminalLines() []string {
	o := ui.Options{Color: true}
	split := func(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }
	prompt := func(cmd string) string { return "\x1b[2mPS C:\\code>\x1b[0m " + cmd }
	lines := []string{prompt(brand.Name + " up")}
	lines = append(lines, split(ui.Logo(o))...)
	lines = append(lines, fmt.Sprintf(upLine, 9412, brand.Name), "", prompt(brand.Name+" top"))
	return append(lines, split(ui.FleetTable(postSwarm(), o))...)
}

// postNote is the terminal picture's own small print.
func postNote() string {
	return fmt.Sprintf("A sample: the program's own start-up and main view, drawn from a made-up swarm of %d agents. Not a measurement.", len(postSwarm().Agents))
}

// The terminal picture's colours: a dark window and the usual terminal hues.
const (
	termBack   = "#0d1117"
	termBar    = "#161b22"
	termInk    = "#e6edf3"
	termDim    = "#8b949e"
	termRed    = "#ff7b72"
	termGreen  = "#3fb950"
	termYellow = "#d29922"
	termCyan   = "#39c5cf"
	termOrange = "#f0883e"
)

// span is a run of text in one colour.
type span struct {
	text string
	fill string // "" is the window's own ink
	bold bool
}

// ansiSpans turns a line with the colour codes ui writes into runs of text.
func ansiSpans(line string) []span {
	var out []span
	fill, bold := "", false
	add := func(s string) {
		if s != "" {
			out = append(out, span{s, fill, bold})
		}
	}
	for line != "" {
		i := strings.Index(line, "\x1b[")
		if i < 0 {
			add(line)
			break
		}
		add(line[:i])
		rest := line[i+2:]
		j := strings.IndexByte(rest, 'm')
		if j < 0 {
			break
		}
		codes := strings.Split(rest[:j], ";")
		for k := 0; k < len(codes); k++ {
			switch codes[k] {
			case "", "0":
				fill, bold = "", false
			case "1":
				bold = true
			case "2":
				fill = termDim
			case "31":
				fill = termRed
			case "32":
				fill = termGreen
			case "33":
				fill = termYellow
			case "36":
				fill = termCyan
			case "38": // 38;5;N, a colour by number
				if k+2 < len(codes) && codes[k+1] == "5" {
					if codes[k+2] == "208" {
						fill = termOrange
					}
					k += 2
				}
			}
		}
		line = rest[j+1:]
	}
	return out
}

// terminalSVG draws the terminal picture.
func terminalSVG() string {
	const (
		width = 1400
		pad   = 40 // around the window
		bar   = 44 // the window's title bar
		textX = pad + 32
		size  = 20
		lineH = 25 // a terminal's own line spacing: the big letters join up
	)
	lines := terminalLines()
	first := pad + bar + 44 // the first line's baseline
	winH := bar + 44 + (len(lines)-1)*lineH + 30
	height := pad + winH + 62

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" role="img" aria-labelledby="term-title term-desc">`+"\n", width, height, width, height)
	fmt.Fprintf(&b, `<title id="term-title">%s in a terminal: the start banner and the main view</title>`+"\n", brand.Name)
	fmt.Fprintf(&b, `<desc id="term-desc">%s %s %s</desc>`+"\n", xmlText.Replace(brand.Tagline), xmlText.Replace(brand.Promise), xmlText.Replace(postNote()))
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="%s"/>`+"\n", width, height, bannerSurface)
	fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="14" fill="%s" stroke="#ffffff" stroke-opacity="0.14"/>`+"\n", pad, pad, width-2*pad, winH, termBack)
	fmt.Fprintf(&b, `<path d="M%d,%d h%d a14,14 0 0 1 14,14 v%d h-%d v-%d a14,14 0 0 1 14,-14 z" fill="%s"/>`+"\n", pad+14, pad, width-2*pad-28, bar-14, width-2*pad, bar-14, termBar)
	for i, c := range []string{"#ff5f57", "#febc2e", "#28c840"} {
		fmt.Fprintf(&b, `<circle cx="%d" cy="%d" r="7" fill="%s"/>`+"\n", pad+26+i*22, pad+bar/2, c)
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" dy="0.35em" text-anchor="middle" font-family="system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif" font-size="14" fill="%s">%s</text>`+"\n", width/2, pad+bar/2, termDim, brand.Name)

	fmt.Fprintf(&b, `<g font-family="'Cascadia Mono', 'Cascadia Code', Consolas, 'DejaVu Sans Mono', Menlo, monospace" font-size="%d" fill="%s">`+"\n", size, termInk)
	for i, line := range lines {
		if line == "" {
			continue
		}
		// Every line keeps its own spaces: a browser does not take that from the group.
		fmt.Fprintf(&b, `<text x="%d" y="%d" xml:space="preserve" style="white-space:pre">`, textX, first+i*lineH)
		for _, s := range ansiSpans(line) {
			attr := ""
			if s.fill != "" {
				attr += fmt.Sprintf(` fill="%s"`, s.fill)
			}
			if s.bold {
				attr += ` font-weight="700"`
			}
			if attr == "" {
				b.WriteString(xmlText.Replace(s.text))
			} else {
				fmt.Fprintf(&b, `<tspan%s>%s</tspan>`, attr, xmlText.Replace(s.text))
			}
		}
		b.WriteString("</text>\n")
	}
	b.WriteString("</g>\n")
	fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif" font-size="15" fill="%s">%s</text>`+"\n", pad+4, pad+winH+36, bannerInk2, xmlText.Replace(postNote()))
	b.WriteString("</svg>\n")
	return b.String()
}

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
		"terminal.svg":    terminalSVG(),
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
