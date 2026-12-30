package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
)

// The README's generated parts say exactly what the recorded files give
// (gate G5: "README numbers match the CSV"). Fix a failure with
// `go run ./tools/dev readme`, never by typing numbers into the README.
func TestReadmeGeneratedPartsMatchTheRecordedFiles(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	blocks, err := readmeBlocks(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range blocks {
		got, ok := block(doc, name)
		if !ok {
			t.Errorf("README.md has no generated part %q", name)
			continue
		}
		if got != strings.Trim(want, "\n") {
			t.Errorf("README.md part %q differs from what the recorded files give. Run: go run ./tools/dev readme\n--- README ---\n%s\n--- generated ---\n%s", name, got, want)
		}
	}
	// The picture the README points at is the one the rows give, byte for
	// byte; with no benchmark there is no picture.
	rows, err := benchRows(root)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(root, "bench", "chart.svg"))
	switch want := chartSVG(rows); {
	case want == "" && err == nil:
		t.Error("bench/chart.svg exists and there is no benchmark to draw. Run: go run ./tools/dev readme")
	case want != "" && err != nil:
		t.Errorf("bench/chart.svg: %v. Run: go run ./tools/dev readme", err)
	case want != "" && strings.ReplaceAll(string(file), "\r\n", "\n") != want:
		t.Error("bench/chart.svg differs from what bench/results.csv gives. Run: go run ./tools/dev readme")
	}
	// The banner carries the headline's counts, so it is held to the rows in
	// the same way, and the README shows it.
	file, err = os.ReadFile(filepath.Join(root, "docs", "banner.svg"))
	if err != nil {
		t.Errorf("docs/banner.svg: %v. Run: go run ./tools/dev readme", err)
	} else if strings.ReplaceAll(string(file), "\r\n", "\n") != bannerSVG(rows) {
		t.Error("docs/banner.svg differs from what bench/results.csv gives. Run: go run ./tools/dev readme")
	}
	if !strings.Contains(doc, `src="docs/banner.svg"`) {
		t.Error("README.md does not show docs/banner.svg")
	}
}

// Outside the generated parts the README states no measurement of its own:
// no "N times", no milliseconds, no percentages of agents or memory saved.
// (Sizes that are settings, like the 1.5 GB demo box, are fine.)
func TestReadmeHasNoHandTypedMeasurements(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, name := range []string{"headline", "numbers", "chart", "view", "agent-prompt", "benchmark", "by-size", "job-times", "hook-speed", "governor-cost", "host-capacity"} {
		begin, end := markers(name)
		i, j := strings.Index(doc, begin), strings.Index(doc, end)
		if i < 0 || j < i {
			t.Fatalf("README.md has no generated part %q", name)
		}
		doc = doc[:i] + doc[j+len(end):]
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b\d+(\.\d+)?\s*(x|times)\s+(more|as many|faster|the agents)`),
		regexp.MustCompile(`(?i)\b\d+(\.\d+)?\s*ms\b`),
		regexp.MustCompile(`(?i)\b\d+(\.\d+)?\s*%\s+(less|more|faster|fewer|of the time)`),
		regexp.MustCompile(`(?i)\b(100|\d{3,})\s+agents`),
	} {
		if m := re.FindString(doc); m != "" {
			t.Errorf("README.md states a measurement outside the generated parts: %q", m)
		}
	}
}

// The text a person pastes into their agent carries the program's own rules
// word for word, the two install lines the README gives, and the two things
// the agent must show the person before it does them.
func TestAgentPromptCarriesTheProgramsOwnRules(t *testing.T) {
	got := agentPrompt()
	if !strings.HasPrefix(got, "```text\n") || !strings.HasSuffix(got, "\n```\n") {
		t.Errorf("the prompt is not one copyable block:\n%s", got)
	}
	for _, want := range []string{
		strings.TrimRight(setup.Rules(), "\n"),
		"irm https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.ps1 | iex",
		"curl -fsSL https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.sh | sh",
		"Show me the command first.",
		"`swarmtamer setup --dry-run` and show me what it would change. Only when I say yes",
		"swarmtamer run -- <command>",
		"swarmtamer capacity --json",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt does not hold %q:\n%s", want, got)
		}
	}
	// The install lines are the README's own, so the two cannot differ.
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"\nirm https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.ps1 | iex\n",
		"\ncurl -fsSL https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.sh | sh\n",
	} {
		if !strings.Contains(strings.ReplaceAll(string(data), "\r\n", "\n"), line) {
			t.Errorf("README.md does not give the install line %q by itself", strings.TrimSpace(line))
		}
	}
}

func TestSpliceAndBlock(t *testing.T) {
	begin, end := markers("x")
	doc := "a\n" + begin + "\nold\n" + end + "\nb\n"
	got, err := splice(doc, "x", "new line\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a\n" + begin + "\nnew line\n" + end + "\nb\n"; got != want {
		t.Errorf("splice:\n%q\nwant\n%q", got, want)
	}
	if b, ok := block(got, "x"); !ok || b != "new line" {
		t.Errorf("block: %q, %v", b, ok)
	}
	if _, err := splice("no markers", "x", "t"); err == nil {
		t.Error("splice into a document without the part must fail")
	}
	// Doing it twice changes nothing.
	again, _ := splice(got, "x", "new line")
	if again != got {
		t.Errorf("splice is not stable:\n%q\n%q", got, again)
	}
}

// The rehearsal is shown only while there is no benchmark, and never without
// the words that say it is not the benchmark.
func TestBenchmarkBlockShowsTheRehearsalOnlyWithoutABenchmark(t *testing.T) {
	dir := t.TempDir()
	got, err := benchmarkBlock(dir)
	if err != nil || got != "No benchmark has been run yet.\n" {
		t.Fatalf("nothing recorded: %q, %v", got, err)
	}
	head := strings.Join(bench.Header(), ",") + "\n"
	mini := bench.Row{When: "2026-12-29T12:00:00", OS: "windows", Arm: bench.ArmHook, N: 2, Repeat: 1, Seed: 1, CageMB: 320, IdleMB: 4, JobMB: 56,
		JobsEach: 4, JobWorkS: 2, Jobs: 8, Completed: 8, WallS: 30, PeakCageMB: 150}
	os.WriteFile(filepath.Join(dir, "rehearsal.csv"), []byte(head+strings.Join(mini.Record(), ",")+"\n"), 0o644)
	got, err = benchmarkBlock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "No benchmark has been run yet.\n") || !strings.Contains(got, "A rehearsal, not the benchmark") || !strings.Contains(got, "320 MB memory cage") {
		t.Errorf("rehearsal only:\n%s", got)
	}
	full := mini
	full.CageMB, full.IdleMB, full.JobMB, full.JobWorkS = 5120, 250, 1200, 6
	os.WriteFile(filepath.Join(dir, "results.csv"), []byte(head+strings.Join(full.Record(), ",")+"\n"), 0o644)
	got, err = benchmarkBlock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "rehearsal") || strings.Contains(got, "320 MB") || !strings.Contains(got, "5.0 GB memory cage") {
		t.Errorf("with a benchmark the rehearsal must not be shown:\n%s", got)
	}
	os.WriteFile(filepath.Join(dir, "rehearsal.csv"), []byte("a,b\n1,2\n"), 0o644)
	os.Remove(filepath.Join(dir, "results.csv"))
	if _, err := benchmarkBlock(dir); err == nil {
		t.Error("a rehearsal file with other columns was accepted")
	}
}

// The host capacity measurement (T-CAP-01) is told as what it is: one
// machine, idle pretend agents, and where it stopped.
func TestHostCapacityText(t *testing.T) {
	dir := t.TempDir()
	if got := hostCapacity(dir); got != "Not measured yet.\n" {
		t.Errorf("no files: %q", got)
	}
	file := filepath.Join(dir, "host-capacity-windows.json")
	os.WriteFile(file, []byte(`{"os":"windows","when":"2026-12-29T15:42:25-05:00","total_mb":15710,"avail_start_mb":7536,"cage_mb":5169,
		"agent_mb":300,"left_green":true,"agents_when_it_stopped":15,"avail_when_it_stopped_mb":3141,"room_estimate_with_one_agent":6}`), 0o644)
	got := hostCapacity(dir)
	for _, want := range []string{
		"One measurement on one machine (windows, 2026-12-29; 15.3 GB of memory, 7.4 GB of it available at the start)",
		"idle pretend agents holding 300 MB each",
		"The memory level left GREEN with 15 of them up, at 3.1 GB available, and everything was stopped there.",
		"They only sat idle",
		`had said "room for about 6 more"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the text does not say %q:\n%s", want, got)
		}
	}
	// Still GREEN with every agent up: said as that, not as a limit.
	os.WriteFile(file, []byte(`{"os":"windows","when":"2026-12-29T15:42:25-05:00","total_mb":15710,"avail_start_mb":9000,
		"agent_mb":300,"left_green":false,"agents_when_it_stopped":16,"avail_when_it_stopped_mb":4100,"room_estimate_with_one_agent":-1}`), 0o644)
	got = hostCapacity(dir)
	if !strings.Contains(got, "All 16 that the test may start were up and the memory level was still GREEN") || strings.Contains(got, "had said") {
		t.Errorf("still GREEN, no estimate recorded:\n%s", got)
	}
}

func TestHookSpeedTable(t *testing.T) {
	dir := t.TempDir()
	if got := hookSpeed(dir); got != "Not measured yet.\n" {
		t.Errorf("no files: %q", got)
	}
	os.WriteFile(filepath.Join(dir, "hook-latency-windows.json"), []byte(`{"os":"windows","when":"2026-12-29T08:44:55-05:00",
		"series":[{"name":"program start alone","runs":200,"P50":13.823,"P95":15.281,"Max":44.3}]}`), 0o644)
	got := hookSpeed(dir)
	if !strings.Contains(got, "| windows, 2026-12-29 | program start alone | 200 | 13.8 ms | 15.3 ms |") {
		t.Errorf("table:\n%s", got)
	}
}
