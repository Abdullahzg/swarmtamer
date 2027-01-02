package main

import (
	"encoding/json"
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
	if _, have, want, err := sideDoc(root); err != nil || have != want {
		t.Errorf("bench/RIVALS.md differs from what bench/rivals gives (%v). Run: go run ./tools/dev readme", err)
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
	for _, name := range []string{"headline", "numbers", "chart", "view", "agent-prompt", "benchmark", "by-size", "job-times", "hook-speed", "governor-cost", "host-capacity", "real-swarm", "side-by-side"} {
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
		"Ask me whether I want swarmtamer in every chat",
		"If I say yes, run `swarmtamer setup --yes --every-chat`.",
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

// The real swarm is told from its record and from nothing else: how many real
// sessions ran, the three kinds of parallel work, what the timeline showed and
// how the work tested afterwards. A run that had room for fewer agents than
// planned, or that was ended early, says so.
func TestRealSwarmText(t *testing.T) {
	dir := t.TempDir()
	if got := realSwarm(dir); got != "Not run yet.\n" {
		t.Errorf("no record: %q", got)
	}
	file := filepath.Join(dir, "result.json")
	// A rehearsal is not a real swarm and is never shown as one.
	os.WriteFile(file, []byte(`{"kind":"sim","started":4,"planned":4}`), 0o644)
	if got := realSwarm(dir); got != "Not run yet.\n" {
		t.Errorf("a rehearsal's record was shown: %q", got)
	}
	os.WriteFile(file, []byte(`{"run":"swarm-1","kind":"claude","when":"2027-01-01T03:10:00+05:00","os":"windows","model":"sonnet",
		"total_mb":15710,"avail_start_mb":7536,"cage_mb":4036,"planned":4,"started":4,"seconds":251.4,
		"sessions":[
		 {"name":"shop-cart","project":"shop","role":"shared","start_s":1,"end_s":141,"exit":0,"ended":true,"turns":9,"answer":"DONE cart","cost_usd":0.2},
		 {"name":"storefront","project":"storefront","role":"lead","start_s":21,"end_s":251,"exit":0,"ended":true,"turns":6,"answer":"DONE storefront"},
		 {"name":"shop-pricing","project":"shop","role":"shared","start_s":33,"end_s":190,"exit":0,"ended":true,"turns":8,"answer":"DONE pricing"},
		 {"name":"blog","project":"blog","role":"alone","start_s":34,"end_s":200,"exit":0,"ended":true,"turns":7,"answer":"DONE blog | ok"}],
		"most_agents_at_once":4,"most_working_at_once":4,"most_waiting_for_a_slot":1,"most_heavy_commands_at_once":3,"most_queued":1,
		"most_subagents_at_once":2,"levels_seen":["GREEN"],"lowest_available_mb":4198,"most_agent_memory_mb":1322,"cage_peak_mb":2100,
		"heavy_commands_run":14,"heavy_commands_that_waited":3,"longest_wait_s":21.6,"cost_usd":1.234,
		"tests":[{"project":"shop","package":"shop/cart","pass":true},{"project":"shop","package":"shop/pricing","pass":true},{"project":"blog","package":"blog/render","pass":true}]}`), 0o644)
	got := realSwarm(dir)
	for _, want := range []string{
		"One real run on one machine (windows, 2027-01-01; 15.3 GB of memory, 7.4 GB of it available at the start).",
		"**4 real Claude Code sessions** (model `sonnet`) were started in steps and did their work on this laptop, all of them at the same time.",
		"inside a memory cage of 3.9 GB",
		"in one of 3 small Go projects",
		"**The same job, shared out:** 2 agents in one project folder at the same time, each writing one package of it.",
		"**Different jobs:** 1 agent, each alone",
		"**Agents with subagents:** 1 lead agent that handed the work to subagents of their own; at most 2 subagents were at work at once.",
		"| Agents running at the same moment, at most | 4 |",
		"| Of them at work at the same moment, at most | 4 |",
		"| Heavy commands (`go test`) the agents ran | 14 |",
		"| Heavy commands running side by side, at most | 3 |",
		"| Heavy commands that waited a second or more for their turn | 3 |",
		"| Longest wait of a heavy command | 22 s |",
		"| Memory level | GREEN the whole time |",
		"| Lowest available memory during the run | 4.1 GB |",
		"| From the first agent's start to the last one's end | 251 s |",
		"| Agents that ended by themselves with their task done | 4 of 4 |",
		"| The work, tested once more after the run | 3 of 3 packages pass |",
		"| What the sessions cost, at API prices | $1.23 |",
		"| 1 | shop-cart | shop | one package of a shared project | 140 s | 9 | DONE cart |",
		"| 4 | blog | blog | alone | 166 s | 7 | DONE blog / ok |",
		"[examples/swarm](examples/swarm/README.md)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the text does not say %q:\n%s", want, got)
		}
	}
	// More sessions than there was room for at once: said as that.
	var rec map[string]any
	data, _ := os.ReadFile(file)
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	rec["most_agents_at_once"], rec["most_working_at_once"] = 3, 3
	data, _ = json.Marshal(rec)
	os.WriteFile(file, data, 0o644)
	if waves := realSwarm(dir); !strings.Contains(waves, "up to **3 at the same time**: there was room for that many, and the next one started when one had finished.") ||
		!strings.Contains(waves, "| Agents running at the same moment, at most | 3 |") {
		t.Errorf("four sessions, three at once:\n%s", waves)
	}
	// When the number at once is exactly what the cage's planning figure gives,
	// the text says that the limit was the test's caution, with the figures.
	rec["cage_mb"] = 1500
	data, _ = json.Marshal(rec)
	os.WriteFile(file, data, 0o644)
	if cautious := realSwarm(dir); !strings.Contains(cautious, "up to **3 at the same time**; the next one started when one had finished.") ||
		!strings.Contains(cautious, "The limit of 3 came from the test's cage, not from the governor: the cage may be no larger than this laptop's available memory less 3.5 GB, and the test counts every agent with the commands it runs as 350 MB of it and keeps 400 MB free. Everything in the cage together held at most 2.1 GB.") {
		t.Errorf("a limit set by the cage's planning figure:\n%s", cautious)
	}
	// Agents that shared a folder one after another are not said to have been
	// in it together.
	rec["sessions"].([]any)[2].(map[string]any)["start_s"] = 150
	data, _ = json.Marshal(rec)
	os.WriteFile(file, data, 0o644)
	if apart := realSwarm(dir); !strings.Contains(apart, "**The same job, shared out:** 2 agents in one project folder, each writing one package of it, up to 1 of them at the same moment.") {
		t.Errorf("two agents that shared a folder one after the other:\n%s", apart)
	}
	// The picture an agent drew is shown when the run kept it.
	if strings.Contains(got, "logo.svg") {
		t.Errorf("a logo is shown that the run did not keep:\n%s", got)
	}
	os.WriteFile(filepath.Join(dir, "logo.svg"), []byte("<svg/>"), 0o644)
	if drawn := realSwarm(dir); !strings.Contains(drawn, `<img src="bench/swarm/logo.svg"`) {
		t.Errorf("the kept logo is not shown:\n%s", drawn)
	}
	os.Remove(filepath.Join(dir, "logo.svg"))
	// A real run that was kept beside this one is named, with what its own
	// record holds. A rehearsal kept there is not.
	if strings.Contains(got, "earlier real run") {
		t.Errorf("an earlier run is named that was not kept:\n%s", got)
	}
	os.MkdirAll(filepath.Join(dir, "run-1"), 0o755)
	os.MkdirAll(filepath.Join(dir, "run-2"), 0o755)
	os.WriteFile(filepath.Join(dir, "run-1", "result.json"), []byte(`{"kind":"claude","planned":3,"started":3,"seconds":169.9,
		"most_agents_at_once":2,"cost_usd":1.638,"sessions":[{"name":"a","exit":0,"ended":true,"answer":"DONE a"},
		{"name":"b","exit":0,"ended":true,"answer":"DONE b"},{"name":"c","exit":1,"ended":true}]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "run-2", "result.json"), []byte(`{"kind":"sim","planned":3,"started":3}`), 0o644)
	if earlier := realSwarm(dir); !strings.Contains(earlier, "An earlier real run of the same kind is kept as it was in [`bench/swarm/run-1`](bench/swarm/run-1): "+
		"3 real Claude Code sessions, 2 of them ended by themselves with their task done, at most 2 at the same moment, 170 s, $1.64.") ||
		strings.Contains(earlier, "run-2") {
		t.Errorf("an earlier real run kept beside this one:\n%s", earlier)
	}
	os.RemoveAll(filepath.Join(dir, "run-1"))
	os.RemoveAll(filepath.Join(dir, "run-2"))
	for _, not := range []string{"was planned for", "ended early", "did not end by themselves"} {
		if strings.Contains(got, not) {
			t.Errorf("a clean run is told as a troubled one (%q):\n%s", not, got)
		}
	}

	// Fewer agents than planned, an early end, a session that was ended and a
	// package that fails: each is said.
	os.WriteFile(file, []byte(`{"kind":"claude","when":"2027-01-01T03:10:00+05:00","os":"windows","model":"sonnet","total_mb":15710,
		"avail_start_mb":7536,"cage_mb":4036,"planned":12,"started":2,"seconds":60,
		"stopped_adding":"no room for agent 3: the cage holds 3000 of 4036 MB, an agent counted as 400 MB",
		"aborted":"the memory level left GREEN (YELLOW, 3200 MB available): safety rule S5",
		"sessions":[{"name":"shop-cart","project":"shop","role":"shared","start_s":1,"end_s":50,"exit":0,"ended":true,"answer":"DONE cart"},
		 {"name":"storefront","project":"storefront","role":"lead","start_s":21,"end_s":60,"exit":1,"ended":true,"killed":true}],
		"levels_seen":["GREEN","YELLOW"],"most_agents_at_once":2,"most_working_at_once":2,
		"tests":[{"project":"shop","package":"shop/cart","pass":true},{"project":"storefront","package":"storefront/handlers","pass":false}]}`), 0o644)
	got = realSwarm(dir)
	for _, want := range []string{
		"**2 real Claude Code sessions**",
		"The run was planned for 12 agents and started 2: no room for agent 3: the cage holds 3000 of 4036 MB, an agent counted as 400 MB.",
		"The run was ended early: the memory level left GREEN (YELLOW, 3200 MB available): safety rule S5.",
		"1 session did not end by itself with exit code 0.",
		"| Memory level | GREEN, YELLOW |",
		"| Agents that ended by themselves with their task done | 1 of 2 |",
		"| The work, tested once more after the run | 1 of 2 packages pass |",
		"| 2 | storefront | storefront | lead, with subagents | 39 s (ended by the run) | 0 |  |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the text does not say %q:\n%s", want, got)
		}
	}
}
