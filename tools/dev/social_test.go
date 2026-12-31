package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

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
