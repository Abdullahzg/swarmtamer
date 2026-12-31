package cli

import (
	"fmt"
	"strings"
	"testing"
)

// A live frame that is taller than the window would scroll its own header
// away. It is cut instead: the top stays, one line says how much was left
// out, and the last line (the count of the swarm) stays.
func TestALiveFrameTallerThanTheWindowKeepsItsHeaderAndItsLastLine(t *testing.T) {
	var b strings.Builder
	b.WriteString("HEADER\n\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "row %d\n", i)
	}
	b.WriteString(" 12 agents: 12 working\n")
	frame := b.String()

	got := fitFrame(frame, 80, 20)
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("the cut frame does not end with a line break: %q", got)
	}
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	// 20 rows, less the blank line and the help line the live view adds.
	if len(lines) != 18 {
		t.Fatalf("the cut frame has %d lines, want 18:\n%s", len(lines), got)
	}
	if lines[0] != "HEADER" || lines[15] != "row 14" {
		t.Errorf("the top of the frame was not kept: first %q, sixteenth %q", lines[0], lines[15])
	}
	if !strings.Contains(lines[16], "26 more lines") {
		t.Errorf("the line before the last does not say how many lines were left out: %q", lines[16])
	}
	if lines[17] != " 12 agents: 12 working" {
		t.Errorf("the last line was not kept: %q", lines[17])
	}

	if got := fitFrame(frame, 80, 45); got != frame {
		t.Errorf("a frame that fits was changed")
	}
	if got := fitFrame(frame, 80, 0); got != frame {
		t.Errorf("with an unknown height the frame was changed")
	}
	if got := fitFrame(frame, 80, 5); got != frame {
		t.Errorf("a window too small to cut for was not left alone")
	}

	// A line wider than the window takes two rows, colour codes take none.
	wide := "HEADER\n" + strings.Repeat("x", 100) + "\n\x1b[1m" + strings.Repeat("y", 60) + "\x1b[0m\nc\nd\ne\nf\nLAST\n"
	got = fitFrame(wide, 80, 9) // 7 rows for the frame; whole, it would take 9
	lines = strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 6 || lines[0] != "HEADER" || !strings.Contains(lines[4], "3 more lines") || lines[5] != "LAST" {
		t.Errorf("wide lines were not counted as the rows they take:\n%s", got)
	}
}
