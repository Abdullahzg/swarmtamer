package setup

import (
	"fmt"
	"strings"
)

// same treats a line that only gained or lost its trailing comma as
// unchanged: in JSON that happens to the line before every addition, and
// showing it as a removal would make an addition look like an edit.
func same(a, b string) bool {
	return a == b || strings.TrimSuffix(a, ",") == strings.TrimSuffix(b, ",")
}

// Diff shows what a change does to a file, line by line: "+" added, "-"
// removed, with a few unchanged lines around each place for bearings.
func Diff(before, after []byte, context int) []string {
	a, b := lines(before), lines(after)
	// What both share at the top and bottom needs no comparing.
	pre := 0
	for pre < len(a) && pre < len(b) && same(a[pre], b[pre]) {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && same(a[len(a)-1-suf], b[len(b)-1-suf]) {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]

	type op struct {
		kind byte // ' ', '-', '+'
		text string
		line int // line number in the new file (old file for removals)
	}
	var ops []op
	for i := 0; i < pre; i++ {
		ops = append(ops, op{' ', b[i], i + 1})
	}
	if len(am)*len(bm) > 1_000_000 {
		// Too big to line up; show the middle as replaced.
		for i, s := range am {
			ops = append(ops, op{'-', s, pre + i + 1})
		}
		for i, s := range bm {
			ops = append(ops, op{'+', s, pre + i + 1})
		}
	} else {
		// Longest common subsequence of the two middles.
		n, m := len(am), len(bm)
		lcs := make([][]int32, n+1)
		for i := range lcs {
			lcs[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				switch {
				case same(am[i], bm[j]):
					lcs[i][j] = lcs[i+1][j+1] + 1
				case lcs[i+1][j] >= lcs[i][j+1]:
					lcs[i][j] = lcs[i+1][j]
				default:
					lcs[i][j] = lcs[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && same(am[i], bm[j]):
				ops = append(ops, op{' ', bm[j], pre + j + 1})
				i++
				j++
			case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
				ops = append(ops, op{'+', bm[j], pre + j + 1})
				j++
			default:
				ops = append(ops, op{'-', am[i], pre + i + 1})
				i++
			}
		}
	}
	for i := 0; i < suf; i++ {
		ops = append(ops, op{' ', b[len(b)-suf+i], len(b) - suf + i + 1})
	}

	// Keep the changed lines and `context` lines around them.
	keep := make([]bool, len(ops))
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		for k := i - context; k <= i+context; k++ {
			if k >= 0 && k < len(ops) {
				keep[k] = true
			}
		}
	}
	var out []string
	last := -2
	for i, o := range ops {
		if !keep[i] {
			continue
		}
		if i != last+1 {
			out = append(out, fmt.Sprintf("@@ line %d", o.line))
		}
		out = append(out, string(o.kind)+" "+o.text)
		last = i
	}
	return out
}

// Count returns how many lines a change adds and removes.
func Count(diff []string) (added, removed int) {
	for _, l := range diff {
		switch {
		case strings.HasPrefix(l, "+ "):
			added++
		case strings.HasPrefix(l, "- "):
			removed++
		}
	}
	return
}

func lines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.TrimPrefix(string(b), string(bom))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}
