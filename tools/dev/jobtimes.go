package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
)

// What a single job sees: how long it waited for its turn and how long it
// then ran. The benchmark writes one line per job to bench/raw/ (one file
// per run: <arm>-n<agents>-r<repeat>.jsonl); this reads them. A size is
// shown only when the logs hold exactly the finished jobs the CSV counts
// for it, in both arms, so the table cannot drift from the benchmark.

type jobLine struct {
	OK     bool  `json:"ok"`
	WaitMs int64 `json:"wait_ms"`
	RunMs  int64 `json:"run_ms"`
}

// finishedJobs reads every run of one arm at one size and returns the jobs
// that finished.
func finishedJobs(dir, arm string, n int) []jobLine {
	files, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("%s-n%02d-r*.jsonl", arm, n)))
	sort.Strings(files)
	var out []jobLine
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			var j jobLine
			if line := strings.TrimSpace(sc.Text()); line != "" && json.Unmarshal([]byte(line), &j) == nil && j.OK {
				out = append(out, j)
			}
		}
		f.Close()
	}
	return out
}

// rank is the value at a percentile by the nearest-rank rule: the smallest
// value with at least p percent of the values at or below it. 0 for no values.
func rank(ms []int64, p float64) int64 {
	if len(ms) == 0 {
		return 0
	}
	s := append([]int64(nil), ms...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	return s[min(max(i, 0), len(s)-1)]
}

func secs(ms int64, decimals int) string {
	return fmt.Sprintf("%.*f s", decimals, float64(ms)/1000)
}

// jobTimes turns the per-job logs into a table, one row for every size the
// benchmark ran in both arms. No logs, or logs that do not match the CSV:
// no text.
func jobTimes(root string, rows []bench.Row) string {
	dir := filepath.Join(root, "bench", "raw")
	cells := bench.Cells(rows)
	done := map[string]int{}
	for _, c := range cells {
		done[fmt.Sprintf("%s/%d", c.Arm, c.N)] = c.Completed
	}
	var b strings.Builder
	var allHook, allNone []int64
	shown := 0
	for _, c := range cells {
		if c.Arm != bench.ArmHook {
			continue
		}
		wantNone, both := done[fmt.Sprintf("%s/%d", bench.ArmNone, c.N)]
		if !both {
			continue
		}
		hook, none := finishedJobs(dir, bench.ArmHook, c.N), finishedJobs(dir, bench.ArmNone, c.N)
		if len(hook) != c.Completed || len(none) != wantNone || len(hook) == 0 {
			continue
		}
		var waits, runHook, runNone []int64
		for _, j := range hook {
			waits = append(waits, j.WaitMs)
			runHook = append(runHook, j.RunMs)
		}
		for _, j := range none {
			runNone = append(runNone, j.RunMs)
		}
		if shown == 0 {
			b.WriteString("| Agents | Jobs that finished with swarmtamer | Typical wait (p50) | Slow case (p95) | Longest wait | A job's own run time, with swarmtamer | A job's own run time, no governor |\n")
			b.WriteString("|---:|---:|---:|---:|---:|---:|---:|\n")
		}
		shown++
		noneRun := "none finished"
		if len(runNone) > 0 {
			noneRun = secs(rank(runNone, 50), 2)
		}
		fmt.Fprintf(&b, "| %d | %d | %s | %s | %s | %s | %s |\n", c.N, len(hook),
			secs(rank(waits, 50), 1), secs(rank(waits, 95), 1), secs(rank(waits, 100), 1), secs(rank(runHook, 50), 2), noneRun)
		allHook = append(allHook, runHook...)
		allNone = append(allNone, runNone...)
	}
	if shown == 0 {
		return ""
	}
	b.WriteString("\n- A wait is the time between an agent asking to start a heavy job and the job starting. Without the governor nothing waits: a job starts at once, and crashes when the memory is not there.\n")
	if len(allNone) > 0 {
		h, n := rank(allHook, 50), rank(allNone, 50)
		// The run time covers the whole tool call from the job's start, so
		// with the governor it includes the check after the job.
		switch d := h - n; {
		case d > 0:
			fmt.Fprintf(&b, "- Once a job is running the governor costs it next to nothing: over all sizes a finished job took %s with the governor (%d jobs) against %s without it (%d jobs). That is %d ms more, the governor's check after the job included.\n",
				secs(h, 2), len(allHook), secs(n, 2), len(allNone), d)
		default:
			fmt.Fprintf(&b, "- Once a job is running the governor costs it nothing that shows: over all sizes a finished job took %s with the governor (%d jobs) and %s without it (%d jobs).\n",
				secs(h, 2), len(allHook), secs(n, 2), len(allNone))
		}
	}
	b.WriteString("- Worked out from the per-job logs in [`bench/raw/`](bench/raw), one line for every job; p50 and p95 are by the nearest-rank rule.\n")
	return b.String()
}
