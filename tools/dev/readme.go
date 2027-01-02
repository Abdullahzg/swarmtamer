package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
	"github.com/Abdullahzg/swarmtamer/internal/state"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

// repo is where the install scripts and the README say the project lives.
const repo = "Abdullahzg/" + brand.Name

// agentPrompt is the text a person pastes into whatever agent they use, so
// that the agent installs the program, connects it and keeps to its rules.
// The rules at its end are the program's own (setup.Rules), word for word:
// the same lines `setup` prints, so the README cannot drift from the program.
// The agent is told to show the install command and setup's changes first:
// nothing is installed or edited behind the person's back. It also asks
// whether the person wants the note in every chat (setup --every-chat), so
// that choice is the person's too.
func agentPrompt() string {
	n := brand.Name
	raw := "https://raw.githubusercontent.com/" + repo + "/main/"
	lines := []string{
		"Set up " + n + " on this computer, then keep to its rules from now on. " + n + " is a small local",
		"program that lets several AI agents share one machine without freezing it.",
		"Its page: https://github.com/" + repo,
		"",
		"1. Run `" + n + " version`. If the command is not found, install it. Show me the command first.",
		"   Windows (PowerShell):  irm " + raw + "install.ps1 | iex",
		"   Linux or macOS:        curl -fsSL " + raw + "install.sh | sh",
		"   If the command is still not found afterwards, use the full path the installer printed.",
		"2. Run `" + n + " setup --dry-run` and show me what it would change. Only when I say yes, run",
		"   `" + n + " setup --yes`.",
		"3. Ask me whether I want " + n + " in every chat: you would then ask me \"Use " + n + " for this?\"",
		"   before you start a swarm. If I say yes, run `" + n + " setup --yes --every-chat`.",
		"4. Put the section below into the rules file you read at the start of every session (AGENTS.md,",
		"   CLAUDE.md, GEMINI.md, or the one your tool uses). Create the file if there is none. If the",
		"   section is already there, leave it as it is.",
		"5. Keep to that section yourself, starting now.",
		"6. Run `" + n + " status` and tell me in one line what it says.",
		"",
	}
	return "```text\n" + strings.Join(lines, "\n") + "\n" + strings.TrimRight(setup.Rules(), "\n") + "\n```\n"
}

// The README holds parts that are generated, never typed: the headline, the
// key numbers under it, the sample view, the benchmark, its sizes in
// percentages, what a single job sees, the hook speed, the governor's cost
// the capacity measurement and the real swarm. Each sits between two marker
// lines.
// `go run ./tools/dev readme` rewrites them; a test fails when the README
// differs from what the recorded files give. So a number in the README can
// only come from bench/results.csv, bench/raw/*.jsonl, bench/perf/*.json,
// bench/swarm/result.json or bench/rivals/*/results.csv.

func markers(name string) (string, string) {
	return "<!-- generated:" + name + ":begin -->", "<!-- generated:" + name + ":end -->"
}

// block returns what the document holds between the markers of a part.
func block(doc, name string) (string, bool) {
	begin, end := markers(name)
	i := strings.Index(doc, begin)
	j := strings.Index(doc, end)
	if i < 0 || j < i {
		return "", false
	}
	return strings.Trim(doc[i+len(begin):j], "\n"), true
}

// splice replaces what is between the markers of a part.
func splice(doc, name, text string) (string, error) {
	begin, end := markers(name)
	i := strings.Index(doc, begin)
	j := strings.Index(doc, end)
	if i < 0 || j < i {
		return "", fmt.Errorf("the document has no %q part (%s ... %s)", name, begin, end)
	}
	return doc[:i+len(begin)] + "\n" + strings.Trim(text, "\n") + "\n" + doc[j:], nil
}

// sampleSnapshot is a made-up swarm for the README's picture of the main
// view. It is drawn by the real renderer; the numbers in it are invented and
// the README says so.
func sampleSnapshot() *state.Snapshot {
	const gb = uint64(1) << 30
	mb := func(n int) uint64 { return uint64(n) << 20 }
	return &state.Snapshot{
		Level: state.Yellow, Mode: "balanced", Slots: 3, Pack: 12, Running: 3, Queued: 2,
		Host:   state.Host{NumCPU: 12}, // CPU below is per core; the view shows the share of all 12
		Mem:    state.Mem{Total: 16 * gb, Avail: 3 * gb, UsedPct: 81, CommitPct: 62},
		Daemon: &state.Daemon{PID: 1},
		Agents: []state.Agent{
			{N: 1, Name: "claude-code", Where: "~/code/shop-api", State: state.StateWorking, Procs: 14, Mem: mb(2310), CPU: 372, Now: "npm test"},
			{N: 2, Name: "claude-code", Where: "~/code/shop-web", State: state.StateWorking, Procs: 21, Mem: mb(2890), CPU: 324, Now: "next build"},
			{N: 3, Name: "codex", Where: "~/code/billing", State: state.StateWorking, Procs: 9, Mem: mb(1740), CPU: 264, Now: "cargo build"},
			{N: 4, Name: "claude-code", Where: "~/code/shop-api", State: state.StateWaiting, Procs: 6, Mem: mb(610), CPU: 12, Now: "queued #1: pytest"},
			{N: 5, Name: "cursor", Where: "~/code/docs-site", State: state.StateWaiting, Procs: 11, Mem: mb(980), CPU: 12, Now: "queued #2: vite build"},
			{N: 6, Name: "claude-code", Where: "~/code/shop-web", State: state.StateWorking, Procs: 4, Mem: mb(450), CPU: 12, Now: state.NowThinking},
			{N: 7, Name: "claude-code", Where: "~/code/mobile", State: state.StateWorking, Procs: 5, Mem: mb(620), CPU: 24, Now: state.NowSubagents(2),
				Subagents: []state.Subagent{{ID: "a", Type: "general-purpose", State: "thinking"}, {ID: "b", Type: "general-purpose", State: "thinking"}}},
			{N: 8, Name: "claude-code", Where: "~/code/infra", State: "idle", Procs: 5, Mem: mb(540), CPU: 0, Now: "-"},
		},
		Leftovers:   []state.Proc{{PID: 1}, {PID: 2}},
		LeftoverMem: mb(730),
		Capacity:    state.Capacity{Room: 1},
	}
}

// perfFile is what the hook speed test writes.
type perfFile struct {
	OS     string `json:"os"`
	When   string `json:"when"`
	Series []struct {
		Name string  `json:"name"`
		Runs int     `json:"runs"`
		P50  float64 `json:"P50"`
		P95  float64 `json:"P95"`
		Max  float64 `json:"Max"`
	} `json:"series"`
}

// plainNames says what each timed series is, in the README's words. The
// numbers stay the test's.
var plainNames = map[string]string{
	"program start alone (`version`)":          "starting the program and nothing else",
	"pre-tool-use, command that needs no slot": "the check before a light command (`git status`)",
	"pre-tool-use, heavy command, slot free":   "the check before a heavy command, with a slot free",
}

// hookSpeed turns bench/perf/hook-latency-*.json into a table.
func hookSpeed(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "hook-latency-*.json"))
	sort.Strings(files)
	var b strings.Builder
	for _, f := range files {
		var p perfFile
		data, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(data, &p) != nil || len(p.Series) == 0 {
			continue
		}
		day := p.When
		if t, err := time.Parse(time.RFC3339, p.When); err == nil {
			day = t.Format("2006-01-02")
		}
		if b.Len() == 0 {
			b.WriteString("| System | What was timed | Runs | Typical (p50) | Slow case (p95) |\n|---|---|---:|---:|---:|\n")
		}
		for _, s := range p.Series {
			name := s.Name
			if plain, ok := plainNames[name]; ok {
				name = plain
			}
			fmt.Fprintf(&b, "| %s, %s | %s | %d | %.1f ms | %.1f ms |\n", p.OS, day, strings.ReplaceAll(name, "|", "/"), s.Runs, s.P50, s.P95)
		}
	}
	if b.Len() == 0 {
		return "Not measured yet.\n"
	}
	b.WriteString("\nEach run starts the program fresh, as an agent tool does. The first row is the cost of starting any program of this size; the rows below it are what the check adds on top.\n")
	return b.String()
}

// costFile is what the governor cost tests write.
type costFile struct {
	OS   string    `json:"os"`
	When string    `json:"when"`
	Rows []costRow `json:"rows"`
}

type costRow struct {
	Name     string  `json:"name"`
	Hz       int     `json:"hz"`
	Procs    int     `json:"system_processes"`
	CPUMean  float64 `json:"cpu_pct_mean"`  // the usual count: coarse
	CPUExact float64 `json:"cpu_pct_exact"` // processor cycles or scheduler nanoseconds
	Exact    bool    `json:"cpu_exact_measured"`
	RSSMB    float64 `json:"rss_mb_max"`
	Walks    float64 `json:"process_tables_per_sec"`
}

// costNames says what the governor was doing in each measured row, in the
// README's words and in the README's order. The numbers stay the test's.
var costNames = []struct{ test, plain string }{
	{"real readings, GREEN, nobody watching", "memory is calm, nothing is queued, no view is open"},
	{"real readings, YELLOW", "memory is getting tight (YELLOW), nothing is queued"},
	{"real process table, calm", "memory is calm; a view is open or a heavy command is running"},
	{"real process table, under pressure", "commands are queued, or memory is tight and there is work to follow"},
	{"real process table + 16 agents, calm", "memory is calm, a view is open, 16 agents in view"},
	{"real process table + 16 agents, under pressure", "commands are queued or memory is tight, 16 agents in view"},
}

// governorCost turns bench/perf/governor-cost*.json into a table.
func governorCost(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "governor-cost*.json"))
	sort.Strings(files)
	type line struct {
		rank int
		text string
	}
	var lines []line
	coarse := false
	for _, f := range files {
		var c costFile
		data, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(data, &c) != nil || len(c.Rows) == 0 {
			continue
		}
		day := c.When
		if t, err := time.Parse(time.RFC3339, c.When); err == nil {
			day = t.Format("2006-01-02")
		}
		for _, row := range c.Rows {
			rank, name := len(costNames), strings.ReplaceAll(row.Name, "|", "/")
			for i, n := range costNames {
				if n.test == row.Name {
					rank, name = i, n.plain
				}
			}
			cpu := fmt.Sprintf("%.2f%%", row.CPUExact)
			if !row.Exact {
				cpu, coarse = fmt.Sprintf("about %.1f%% \\*", row.CPUMean), true
			}
			reads := fmt.Sprintf("%.1f", row.Walks)
			if row.Walks == 0 {
				reads = fmt.Sprintf("%d", row.Hz) // recorded before the reads were counted: every look read them
			}
			// The rank keeps the README's order; the system and day break ties.
			lines = append(lines, line{rank, fmt.Sprintf("| %s, %s | %s | %s | %s | %.1f MB | %d |",
				c.OS, day, name, reads, cpu, row.RSSMB, row.Procs)})
		}
	}
	if len(lines) == 0 {
		return "Not measured yet.\n"
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].rank < lines[j].rank })
	var b strings.Builder
	b.WriteString("| System | While | Reads of every process, per second | Share of one CPU core | Memory | Processes on the machine |\n|---|---|---:|---:|---:|---:|\n")
	for _, l := range lines {
		b.WriteString(l.text + "\n")
	}
	b.WriteString("\nReading the list of every process is nearly all of the cost, so the governor does it only as often as it has something to follow; in between it reads the memory figure alone. The share of a core is the system's exact count of the governor's CPU time (processor cycles on Windows) over 20 to 40 seconds, on one machine.\n")
	if coarse {
		b.WriteString("\n\\* Taken from the system's usual count, which moves in steps too large for a program this small. Read it as a rough figure.\n")
	}
	return b.String()
}

// capacityFile is what the host capacity test (T-CAP-01) records.
type capacityFile struct {
	OS         string `json:"os"`
	When       string `json:"when"`
	TotalMB    int    `json:"total_mb"`
	StartMB    int    `json:"avail_start_mb"`
	EachMB     int    `json:"agent_mb"`
	LeftGreen  bool   `json:"left_green"`
	Agents     int    `json:"agents_when_it_stopped"`
	EndMB      int    `json:"avail_when_it_stopped_mb"`
	FirstGuess int    `json:"room_estimate_with_one_agent"`
}

// hostCapacity turns bench/perf/host-capacity-<os>.json into a few sentences:
// how many idle pretend agents one real machine took before its memory level
// left GREEN. It is reported apart from the benchmark and as one machine.
func hostCapacity(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "host-capacity-*.json"))
	sort.Strings(files)
	gb := func(mb int) string { return fmt.Sprintf("%.1f GB", float64(mb)/1024) }
	var parts []string
	for _, f := range files {
		var c capacityFile
		data, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(data, &c) != nil || c.Agents == 0 || c.EachMB == 0 {
			continue
		}
		day := c.When
		if t, err := time.Parse(time.RFC3339, c.When); err == nil {
			day = t.Format("2006-01-02")
		}
		var b strings.Builder
		fmt.Fprintf(&b, "One measurement on one machine (%s, %s; %s of memory, %s of it available at the start): with the governor running, idle pretend agents holding %d MB each were started one after another. ",
			c.OS, day, gb(c.TotalMB), gb(c.StartMB), c.EachMB)
		if c.LeftGreen {
			fmt.Fprintf(&b, "The memory level left GREEN with %d of them up, at %s available, and everything was stopped there.", c.Agents, gb(c.EndMB))
		} else {
			fmt.Fprintf(&b, "All %d that the test may start were up and the memory level was still GREEN, at %s available.", c.Agents, gb(c.EndMB))
		}
		b.WriteString(" They only sat idle: no builds, no tests, no browsers.")
		if c.FirstGuess >= 0 {
			fmt.Fprintf(&b, " With the first one up, `%s capacity` had said \"room for about %d more\": it keeps memory back for the heavy work that real agents do.", name, c.FirstGuess)
		}
		parts = append(parts, b.String())
	}
	if len(parts) == 0 {
		return "Not measured yet.\n"
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// benchmarkBlock is the README's benchmark part: the benchmark's summary
// from results.csv. Only while no benchmark has been run does the rehearsal
// (rehearsal.csv) appear under it, below words that say what it is; once the
// benchmark exists the rehearsal is not shown.
func benchmarkBlock(dir string) (string, error) {
	read := func(name string) ([]bench.Row, error) {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, nil // not there: nothing has been run
		}
		defer f.Close()
		rows, err := bench.ReadCSV(f)
		if err != nil {
			return nil, fmt.Errorf("bench/%s: %w", name, err)
		}
		return rows, nil
	}
	rows, err := read("results.csv")
	if err != nil {
		return "", err
	}
	text := bench.Summary(rows)
	if len(rows) == 0 {
		mini, err := read("rehearsal.csv")
		if err != nil {
			return "", err
		}
		if r := bench.RehearsalSummary(mini); r != "" {
			text += "\n" + r
		}
	}
	return text, nil
}

// readmeBlocks builds every generated part from the files in the repository.
func readmeBlocks(root string) (map[string]string, error) {
	out := map[string]string{}
	out["view"] = "```text\n" + ui.FleetTable(sampleSnapshot(), ui.Options{}) + "```"
	out["agent-prompt"] = agentPrompt()

	text, err := benchmarkBlock(filepath.Join(root, "bench"))
	if err != nil {
		return nil, err
	}
	out["benchmark"] = text
	rows, err := benchRows(root)
	if err != nil {
		return nil, err
	}
	out["headline"] = bench.Headline(rows)
	// The same benchmark in percentages: the short table under the headline,
	// every size one by one, and what a single job sees (from bench/raw).
	out["numbers"] = bench.KeyNumbers(rows)
	out["by-size"] = bench.BySize(rows)
	out["job-times"] = jobTimes(root, rows)
	// The picture is a file of its own (bench/chart.svg, written by the same
	// task); the README only points at it, and only when there is one.
	out["chart"] = ""
	if chartSVG(rows) != "" {
		out["chart"] = "![" + chartAlt + "](bench/chart.svg)\n"
	}
	out["hook-speed"] = hookSpeed(filepath.Join(root, "bench", "perf"))
	out["governor-cost"] = governorCost(filepath.Join(root, "bench", "perf"))
	out["host-capacity"] = hostCapacity(filepath.Join(root, "bench", "perf"))
	// The real swarm the terminal screenshots were taken of (bench/swarm).
	out["real-swarm"] = realSwarm(filepath.Join(root, "bench", "swarm"))
	side, err := sideRows(root)
	if err != nil {
		return nil, err
	}
	out["side-by-side"] = bench.SideBySide(side)
	return out, nil
}

// sideRows reads the comparison with two other programs: one CSV for each
// machine it ran on.
func sideRows(root string) ([]bench.Row, error) {
	files, _ := filepath.Glob(filepath.Join(root, "bench", "rivals", "*", "results.csv"))
	sort.Strings(files)
	var all []bench.Row
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		rows, err := bench.ReadCSV(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		all = append(all, rows...)
	}
	return all, nil
}

// sideDoc gives bench/RIVALS.md as it is and as the recorded rows make it:
// its table is generated like the README's parts.
func sideDoc(root string) (path, have, want string, err error) {
	path = filepath.Join(root, "bench", "RIVALS.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return path, "", "", err
	}
	have = strings.ReplaceAll(string(data), "\r\n", "\n")
	rows, err := sideRows(root)
	if err != nil {
		return path, have, "", err
	}
	want, err = splice(have, "side-by-side-table", bench.SideBySideTable(rows))
	return path, have, want, err
}

// taskReadme rewrites the generated parts of README.md in place.
func taskReadme(root string) int {
	path := filepath.Join(root, "README.md")
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "readme:", err)
		return 1
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	blocks, err := readmeBlocks(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "readme:", err)
		return 1
	}
	names := make([]string, 0, len(blocks))
	for n := range blocks {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if doc, err = splice(doc, n, blocks[n]); err != nil {
			fmt.Fprintln(os.Stderr, "readme:", err)
			return 1
		}
	}
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "readme:", err)
		return 1
	}
	rows, err := benchRows(root)
	if err == nil {
		err = writeChart(root, rows)
	}
	if err == nil {
		var side, want string
		if side, _, want, err = sideDoc(root); err == nil {
			err = os.WriteFile(side, []byte(want), 0o644)
		}
	}
	if err == nil {
		err = writeBanner(root, rows)
	}
	if err == nil {
		err = writeSocial(root, rows)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "readme:", err)
		return 1
	}
	fmt.Println("README.md: generated parts are up to date:", strings.Join(names, ", "))
	return 0
}
