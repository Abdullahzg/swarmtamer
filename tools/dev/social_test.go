package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

func TestAnsiSpans(t *testing.T) {
	got := ansiSpans("a \x1b[2mdim\x1b[0m b \x1b[33m\x1b[1mYELLOW\x1b[0m \x1b[1;36mlogo\x1b[0m \x1b[38;5;208morange\x1b[0m")
	want := []span{
		{"a ", "", false}, {"dim", termDim, false}, {" b ", "", false}, {"YELLOW", termYellow, true},
		{" ", "", false}, {"logo", termCyan, true}, {" ", "", false}, {"orange", termOrange, false},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d runs, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("run %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// The terminal picture holds what the program prints: its start banner, the
// sentence `up` says, and the main view of a made-up swarm. It says in its
// own text that the swarm is made up.
func TestTerminalPictureIsTheProgramsOwnText(t *testing.T) {
	svg := terminalSVG()
	wellFormed(t, svg)
	rows := ui.LogoRows(brand.Name)
	if len(rows) < 4 {
		t.Fatal("no big letters")
	}
	swarm := postSwarm()
	plain := ui.FleetTable(swarm, ui.Options{})
	for _, want := range []string{
		xmlText.Replace(strings.TrimRight(rows[0], " ")), xmlText.Replace(strings.TrimRight(rows[3], " ")),
		brand.Tagline, brand.Promise, "v" + brand.Version,
		"The governor is running (pid 9412). Watch it with: " + brand.Name + " top",
		brand.Name + " up", brand.Name + " top",
		"made-up swarm of 12 agents", "Not a measurement.",
		xmlText.Replace(strings.TrimSpace(strings.Split(plain, "\n")[1])), // the column heads
		"no room for more agents right now",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("the terminal picture does not hold %q", want)
		}
	}
	if len(swarm.Agents) != 12 {
		t.Fatalf("%d agents in the made-up swarm, the tests and the benchmark stand behind 12", len(swarm.Agents))
	}
	for _, a := range swarm.Agents {
		if !strings.Contains(svg, xmlText.Replace(a.Where)) || !strings.Contains(svg, ui.GB(a.Mem)) {
			t.Errorf("agent %d (%s, %s) is not in the picture", a.N, a.Where, ui.GB(a.Mem))
		}
	}
	if strings.Contains(svg, "\x1b") {
		t.Error("a colour code is left in the picture")
	}
	if again := terminalSVG(); again != svg {
		t.Error("the picture is not the same when drawn twice")
	}

	// The sentence in the picture is the one `up` prints.
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(root, "internal", "cli", "govern.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `"`+upLine+`\n"`) {
		t.Errorf("internal/cli/govern.go no longer prints %q", upLine)
	}
}

func TestCardsAreDrawnFromTheRows(t *testing.T) {
	var rows []bench.Row
	rows = append(rows, chartRows(bench.ArmNone, 2, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmHook, 2, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 3, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmHook, 3, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 4, 4, 4, 4)...)
	rows = append(rows, chartRows(bench.ArmHook, 4, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 12, 42, 42, 42)...) // 126 of 144 lost
	rows = append(rows, chartRows(bench.ArmHook, 12, 0, 0, 0)...)
	for name, square := range map[string]bool{"wide": false, "square": true} {
		svg := cardSVG(rows, square)
		wellFormed(t, svg)
		for _, want := range []string{
			">" + brand.Name + "</text>", ">Run more AI coding agents on one PC</text>", ">without freezing it.</text>",
			">" + brand.Promise + "</text>",
			">700% more work finished</text>", ">12 agents instead of 3</text>", ">0 crashed jobs instead of 126</text>",
			">Simulated agents in a 3.25 GB memory cage, on one machine.</text>",
			">" + postRepo + "</text>",
		} {
			if !strings.Contains(svg, want) {
				t.Errorf("%s card does not hold %q", name, want)
			}
		}
		if n := strings.Count(svg, `<circle data-arm="none"`); n != 3 {
			t.Errorf("%s card: %d dots with no governor, want 3", name, n)
		}
		if n := strings.Count(svg, `<circle data-arm="hook"`); n != 12 {
			t.Errorf("%s card: %d dots with the governor, want 12", name, n)
		}
		// No benchmark: the name and what it is for, no figure.
		bare := cardSVG(nil, square)
		wellFormed(t, bare)
		for _, not := range []string{"data-arm=", "instead of", "Simulated", "% more"} {
			if strings.Contains(bare, not) {
				t.Errorf("%s card with no benchmark holds %q", name, not)
			}
		}
	}
}

func TestPostPicturesMatchTheRecordedFiles(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := benchRows(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range socialFiles(rows) {
		got, err := os.ReadFile(filepath.Join(root, "docs", "social", name))
		if err != nil {
			t.Errorf("docs/social/%s: %v. Run: go run ./tools/dev readme", name, err)
			continue
		}
		if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
			t.Errorf("docs/social/%s differs from what the program and bench/results.csv give. Run: go run ./tools/dev readme", name)
		}
	}
}
