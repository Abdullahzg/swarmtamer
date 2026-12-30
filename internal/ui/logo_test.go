package ui

import (
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

func TestEveryBigLetterIsEvenRowsOfPlainASCII(t *testing.T) {
	for r, g := range glyphs {
		for i, row := range g {
			if len(row) != len(g[0]) {
				t.Errorf("letter %c: row %d is %d wide, row 0 is %d", r, i, len(row), len(g[0]))
			}
			for _, c := range row {
				if c < ' ' || c > '~' {
					t.Errorf("letter %c: row %d holds %q, which is not plain ASCII", r, i, c)
				}
			}
		}
	}
}

func TestLogoRowsDrawTheNameAndFitAnEightyColumnTerminal(t *testing.T) {
	rows := LogoRows(brand.Name)
	if len(rows) != logoHeight {
		t.Fatalf("the name %q has a letter without a big form: got %d rows", brand.Name, len(rows))
	}
	for i, row := range rows {
		if len(row) != len(rows[0]) {
			t.Errorf("row %d is %d wide, row 0 is %d", i, len(row), len(rows[0]))
		}
		if len(row) > 79 {
			t.Errorf("row %d is %d wide: more than a terminal of 80 columns shows on one line", i, len(row))
		}
	}
	if LogoRows("swarm2") != nil {
		t.Error("a name with a letter that has no big form must give no rows")
	}
}

func TestLogoSaysWhatTheProgramIsFor(t *testing.T) {
	got := Logo(Options{})
	rows := LogoRows(brand.Name)
	for _, want := range []string{strings.TrimRight(rows[1], " "), brand.Tagline, brand.Promise, "v" + brand.Version} {
		if !strings.Contains(got, want) {
			t.Errorf("the banner lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Error("without colour the banner must hold no escape codes")
	}
	for i, line := range strings.Split(got, "\n") {
		if line != strings.TrimRight(line, " ") {
			t.Errorf("line %d ends in spaces: %q", i, line)
		}
		if len(line) > 79 {
			t.Errorf("line %d is %d wide", i, len(line))
		}
	}
	if !strings.HasSuffix(got, "\n\n") {
		t.Error("the banner must end with an empty line, so what follows stands apart")
	}
	if !strings.Contains(Logo(Options{Color: true}), "\x1b[") {
		t.Error("with colour the banner must be coloured")
	}
}

func TestLogoFallsBackToThePlainNameInANarrowTerminal(t *testing.T) {
	got := Logo(Options{Width: 40})
	if strings.Contains(got, "###") {
		t.Errorf("big letters in a terminal of 40 columns:\n%s", got)
	}
	for _, want := range []string{brand.Title, brand.Tagline, brand.Promise, "v" + brand.Version} {
		if !strings.Contains(got, want) {
			t.Errorf("the narrow banner lacks %q:\n%s", want, got)
		}
	}
}
