package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
)

func TestRank(t *testing.T) {
	ten := []int64{100, 20, 30, 40, 50, 60, 70, 80, 90, 10}
	for _, c := range []struct {
		p    float64
		want int64
	}{{50, 50}, {95, 100}, {100, 100}, {90, 90}, {1, 10}, {0, 10}} {
		if got := rank(ten, c.p); got != c.want {
			t.Errorf("rank(p%v) = %d, want %d", c.p, got, c.want)
		}
	}
	if rank(nil, 50) != 0 {
		t.Error("no values, and a percentile")
	}
}

// The table of what a single job sees comes from the per-job logs, and a
// size is left out when the logs do not hold exactly the finished jobs the
// CSV counts for it.
func TestJobTimesComeFromThePerJobLogs(t *testing.T) {
	root := t.TempDir()
	raw := filepath.Join(root, "bench", "raw")
	if err := os.MkdirAll(raw, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(raw, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	job := func(ok bool, waitMs, runMs int) string {
		return fmt.Sprintf(`{"agent":"a01","job":1,"ok":%v,"wait_ms":%d,"run_ms":%d}`, ok, waitMs, runMs)
	}
	row := func(arm string, n, repeat, jobs, done int) bench.Row {
		return bench.Row{OS: "windows", Arm: arm, N: n, Repeat: repeat, CageMB: 3328, IdleMB: 162, JobMB: 780, JobsEach: 4, JobWorkS: 6,
			Jobs: jobs, Completed: done, Failed: jobs - done, WallS: 30}
	}
	// 2 agents, two runs of four jobs each: every job finishes in both arms.
	write("none-n02-r1.jsonl", job(true, 0, 7100), job(true, 0, 7120), job(true, 0, 7140), job(true, 0, 7160))
	write("none-n02-r2.jsonl", job(true, 0, 7100), job(true, 0, 7120), job(true, 0, 7140), job(true, 0, 7160))
	write("hook-n02-r1.jsonl", job(true, 0, 7150), job(true, 100, 7150), job(true, 6000, 7170), job(true, 7000, 7170))
	write("hook-n02-r2.jsonl", job(true, 0, 7150), job(true, 200, 7150), job(true, 6500, 7170), job(true, 9000, 7190))
	// 4 agents, one run of eight: without the governor three finish and the
	// rest crash at once; a job that never reported has no line at all.
	write("none-n04-r1.jsonl", job(true, 0, 7130), job(true, 0, 7130), job(true, 0, 7130), job(false, 0, 90), job(false, 0, 70), job(false, 0, 60), job(false, 0, 50))
	write("hook-n04-r1.jsonl", job(true, 0, 7160), job(true, 0, 7160), job(true, 7000, 7160), job(true, 7100, 7160),
		job(true, 14000, 7160), job(true, 14100, 7160), job(true, 21000, 7160), job(true, 21500, 7180))
	// 6 agents: the log holds fewer finished jobs than the CSV counts. Left out.
	write("none-n06-r1.jsonl", job(true, 0, 7130))
	write("hook-n06-r1.jsonl", job(true, 0, 7160), job(true, 5000, 7160))
	rows := []bench.Row{
		row(bench.ArmNone, 2, 1, 4, 4), row(bench.ArmNone, 2, 2, 4, 4), row(bench.ArmHook, 2, 1, 4, 4), row(bench.ArmHook, 2, 2, 4, 4),
		row(bench.ArmNone, 4, 1, 8, 3), row(bench.ArmHook, 4, 1, 8, 8),
		row(bench.ArmNone, 6, 1, 12, 1), row(bench.ArmHook, 6, 1, 12, 12),
		row(bench.ArmHook, 8, 1, 16, 16), // never run without the governor
	}
	got := jobTimes(root, rows)
	for _, want := range []string{
		"| Agents | Jobs that finished with swarmtamer | Typical wait (p50) | Slow case (p95) | Longest wait | A job's own run time, with swarmtamer | A job's own run time, no governor |",
		"| 2 | 8 | 0.2 s | 9.0 s | 9.0 s | 7.15 s | 7.12 s |",
		"| 4 | 8 | 7.1 s | 21.5 s | 21.5 s | 7.16 s | 7.13 s |",
		"a finished job took 7.16 s with the governor (16 jobs) against 7.13 s without it (11 jobs). That is 30 ms more, the governor's check after the job included.",
		"bench/raw/",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the table does not hold %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"\n| 6 |", "\n| 8 |"} { // a row begins with its size
		if strings.Contains(got, not) {
			t.Errorf("the table holds a size it cannot vouch for (%q):\n%s", not, got)
		}
	}
	// No logs at all: no text, and so no table in the README.
	if got := jobTimes(t.TempDir(), rows); got != "" {
		t.Errorf("no logs, and a table:\n%s", got)
	}
	if got := jobTimes(root, nil); got != "" {
		t.Errorf("no benchmark, and a table:\n%s", got)
	}
}
