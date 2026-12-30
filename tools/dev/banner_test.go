package main

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

func wellFormed(t *testing.T, svg string) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := dec.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("the picture is not well-formed XML: %v\n%s", err, svg)
		}
	}
}

// The banner's figures are the headline's counts and nothing else: one dot
// for every agent, the two sentences, and the words that it is a simulation
// in the picture itself.
func TestBannerIsDrawnFromTheRows(t *testing.T) {
	var rows []bench.Row
	rows = append(rows, chartRows(bench.ArmNone, 2, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmHook, 2, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 3, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmHook, 3, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 4, 4, 4, 4)...)
	rows = append(rows, chartRows(bench.ArmHook, 4, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 12, 42, 42, 42)...) // 126 of 144 lost
	rows = append(rows, chartRows(bench.ArmHook, 12, 0, 0, 0)...)
	rows = append(rows, chartRows(bench.ArmNone, 16, 64, 64, 64)...)
	rows = append(rows, chartRows(bench.ArmHook, 16, 0, 0, 1)...) // not clean: 16 does not count
	svg := bannerSVG(rows)
	wellFormed(t, svg)
	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"`,
		">swarmtamer</text>",
		`<title id="banner-title">swarmtamer: run more AI coding agents on one PC without freezing it</title>`,
		">Run more AI coding agents on one PC</text>",
		">without freezing it.</text>",
		">Swarm without filling up your RAM.</text>",
		">700% more work finished</text>", // 144 jobs against 18
		"That is 700% more work finished: 144 jobs against 18.",
		">12 agents instead of 3</text>",
		">0 crashed jobs instead of 126</text>",
		">Simulated agents in a 3.25 GB memory cage, on one machine.</text>",
		">No governor</text>", ">With swarmtamer</text>",
		`data-count="none"`, `data-count="hook"`,
		"the most agents that finish every job: 3 with no governor, 12 with swarmtamer.",
		"At 12 agents, 126 of 144 jobs crashed with no governor and none with it.",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("the banner does not hold %q", want)
		}
	}
	if n := strings.Count(svg, `<circle data-arm="none"`); n != 3 {
		t.Errorf("%d dots with no governor, want 3", n)
	}
	if n := strings.Count(svg, `<circle data-arm="hook"`); n != 12 {
		t.Errorf("%d dots with the governor, want 12", n)
	}
	if again := bannerSVG(rows); again != svg {
		t.Error("the banner is not the same when drawn twice")
	}

	// 3 agents never run without the governor: "3" would be a count nobody
	// counted, so the banner carries the name and no figure.
	var gap []bench.Row
	for _, r := range rows {
		if r.N != 3 {
			gap = append(gap, r)
		}
	}
	for name, rows := range map[string][]bench.Row{"a size in between not run": gap, "no benchmark": nil} {
		svg := bannerSVG(rows)
		wellFormed(t, svg)
		if !strings.Contains(svg, ">swarmtamer</text>") {
			t.Errorf("%s: the banner has no name", name)
		}
		for _, not := range []string{"data-arm=", "instead of", "Simulated", "crashed", "% more"} {
			if strings.Contains(svg, not) {
				t.Errorf("%s: the banner holds %q", name, not)
			}
		}
	}

	// Many agents: the dots shrink, the row keeps its room.
	var many []bench.Row
	many = append(many, chartRows(bench.ArmNone, 2, 0)...)
	many = append(many, chartRows(bench.ArmHook, 2, 0)...)
	many = append(many, chartRows(bench.ArmNone, 3, 5)...)
	many = append(many, chartRows(bench.ArmHook, 3, 0)...)
	many = append(many, chartRows(bench.ArmHook, 40, 0)...)
	svg = bannerSVG(many)
	if n := strings.Count(svg, `<circle data-arm="hook"`); n != 40 {
		t.Errorf("%d dots, want 40", n)
	}
	if !strings.Contains(svg, `data-count="hook" x="1180.0"`) || !strings.Contains(svg, `r="2.3"`) {
		t.Errorf("40 dots do not end where the row ends:\n%s", svg)
	}
	if strings.Contains(svg, "crashed jobs instead of") || strings.Contains(svg, "% more") {
		t.Error("40 agents were never run without the governor, and the banner counts jobs lost there")
	}
}

// The tagline is written in one place, the program (internal/brand), and the
// banner, the README and the plugin listing say the same words.
func TestTheTaglineIsTheSameEverywhere(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	plain := strings.ToLower(brand.Tagline[:1]) + strings.TrimSuffix(brand.Tagline[1:], ".")
	if want := brand.Name + ": " + plain; bannerAlt != want {
		t.Errorf("the banner's text is %q, the program says %q", bannerAlt, want)
	}
	for file, wants := range map[string][]string{
		"README.md":                       {`alt="` + bannerAlt + `"`, strings.TrimSuffix(brand.Promise, ".")},
		".claude-plugin/marketplace.json": {brand.Name + ": " + plain + ". " + brand.Promise},
		"docs/banner.svg":                 {bannerAlt, ">" + brand.Promise + "<"},
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s does not hold %q", file, want)
			}
		}
		if strings.Contains(string(data), "without the freeze") {
			t.Errorf("%s still holds the old tagline", file)
		}
	}
}
