package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// realSwarm turns bench/swarm/result.json into the README's words about the
// real swarm: the record `go run ./tools/dev swarm` wrote for the run the
// terminal screenshots were taken of. It says what ran, what was seen and how
// it ended, and nothing the record does not hold: a run that had room for
// fewer agents than planned, or that was ended early, is told as that.
func realSwarm(dir string) string {
	var r swarmResult
	data, err := os.ReadFile(filepath.Join(dir, "result.json"))
	if err != nil || json.Unmarshal(data, &r) != nil || r.Kind != "claude" || r.Started == 0 {
		return "Not run yet.\n"
	}
	gb := func(mb int) string { return fmt.Sprintf("%.1f GB", float64(mb)/1024) }
	plural := func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	day := r.When
	if t, err := time.Parse(time.RFC3339, r.When); err == nil {
		day = t.Format("2006-01-02")
	}
	var shared, alone, lead, done, self int
	projects := map[string]bool{}
	for _, s := range r.Sessions {
		switch s.Role {
		case "shared":
			shared++
		case "lead":
			lead++
		default:
			alone++
		}
		projects[s.Project] = true
		if s.Ended && !s.Killed && s.Exit == 0 {
			self++
			if strings.Contains(s.Answer, "DONE") {
				done++
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "One real run on one machine (%s, %s; %s of memory, %s of it available at the start). ", r.OS, day, gb(r.TotalMB), gb(r.StartMB))
	// When fewer ran at once than were started, say what set the limit. It was
	// the test's own planning figure when the number is exactly what that
	// figure gives for the cage (the runner's rule, see room in swarm.go).
	together, caution := "all of them at the same time", ""
	if r.MostAgents < r.Started {
		together = fmt.Sprintf("up to **%d at the same time**: there was room for that many, and the next one started when one had finished", r.MostAgents)
		if r.CageMB > 0 && r.MostAgents == (r.CageMB-swarmCageSpare)/swarmCageMB {
			together = fmt.Sprintf("up to **%d at the same time**; the next one started when one had finished", r.MostAgents)
			caution = fmt.Sprintf("The limit of %d came from the test's cage, not from the governor: the cage may be no larger than this laptop's available memory less 3.5 GB, and the test counts every agent with the commands it runs as %d MB of it and keeps %d MB free. Everything in the cage together held at most %s. ",
				r.MostAgents, swarmCageMB, swarmCageSpare, gb(r.CagePeakMB))
		}
	}
	fmt.Fprintf(&b, "**%s** (model `%s`) were started in steps and did their work on this laptop, %s. They ran inside a memory cage of %s, with the governor watching them. %s",
		plural(r.Started, "real Claude Code session", "real Claude Code sessions"), r.Model, together, gb(r.CageMB), caution)
	fmt.Fprintf(&b, "Each had a small coding task of its own in one of %s:\n\n", plural(len(projects), "small Go project", "small Go projects"))
	if shared > 0 {
		// How many of the agents that shared a folder were in it at one moment.
		atOnce := 0
		for _, s := range r.Sessions {
			n := 0
			for _, o := range r.Sessions {
				if s.Role == "shared" && o.Role == "shared" && o.StartS <= s.StartS && (!o.Ended || o.EndS > s.StartS) {
					n++
				}
			}
			atOnce = max(atOnce, n)
		}
		if atOnce == shared {
			fmt.Fprintf(&b, "- **The same job, shared out:** %s in one project folder at the same time, each writing one package of it.\n", plural(shared, "agent", "agents"))
		} else {
			fmt.Fprintf(&b, "- **The same job, shared out:** %s in one project folder, each writing one package of it, up to %d of them at the same moment.\n", plural(shared, "agent", "agents"), atOnce)
		}
	}
	if alone > 0 {
		fmt.Fprintf(&b, "- **Different jobs:** %s, each alone in a project of its own (code, a document, a picture).\n", plural(alone, "agent", "agents"))
	}
	if lead > 0 {
		fmt.Fprintf(&b, "- **Agents with subagents:** %s that handed the work to subagents of their own; at most %s at work at once.\n",
			plural(lead, "lead agent", "lead agents"), plural(r.MostSubs, "subagent was", "subagents were"))
	}
	b.WriteString("\n| What the run's records show | |\n|---|---:|\n")
	row := func(what, value string) { fmt.Fprintf(&b, "| %s | %s |\n", what, value) }
	row("Agents running at the same moment, at most", fmt.Sprint(r.MostAgents))
	row("Of them at work at the same moment, at most", fmt.Sprint(r.MostWorking))
	row("Heavy commands (`go test`) the agents ran", fmt.Sprint(r.HeavyRun))
	row("Heavy commands running side by side, at most", fmt.Sprint(r.MostRunning))
	row("Heavy commands that waited a second or more for their turn", fmt.Sprint(r.HeavyWaited))
	row("Longest wait of a heavy command", fmt.Sprintf("%.0f s", r.LongestWaitS))
	level := strings.Join(r.Levels, ", ")
	if len(r.Levels) == 1 && r.Levels[0] == "GREEN" {
		level = "GREEN the whole time"
	}
	row("Memory level", level)
	row("Lowest available memory during the run", gb(r.LowestAvail))
	row("Memory of all agents together, at most", gb(r.MostAgentsMB))
	row("From the first agent's start to the last one's end", fmt.Sprintf("%.0f s", r.Seconds))
	row("Agents that ended by themselves with their task done", fmt.Sprintf("%d of %d", done, r.Started))
	if len(r.Tests) > 0 {
		ok := 0
		for _, t := range r.Tests {
			if t.Pass {
				ok++
			}
		}
		row("The work, tested once more after the run", fmt.Sprintf("%d of %d packages pass", ok, len(r.Tests)))
	}
	row("What the sessions cost, at API prices", fmt.Sprintf("$%.2f", r.CostUSD))
	b.WriteString("\n")
	if r.Started < r.Planned {
		fmt.Fprintf(&b, "The run was planned for %d agents and started %d: %s. ", r.Planned, r.Started, r.Stopped)
	}
	if r.Aborted != "" {
		fmt.Fprintf(&b, "The run was ended early: %s. ", r.Aborted)
	}
	if self < r.Started {
		fmt.Fprintf(&b, "%s with exit code 0. ", plural(r.Started-self, "session did not end by itself", "sessions did not end by themselves"))
	}
	b.WriteString("An agent is at work while it is in the middle of a turn: thinking, editing files or running a command. " +
		"Only the heavy commands take turns; everything else the agents do runs side by side.\n\n")

	if _, err := os.Stat(filepath.Join(dir, "logo.svg")); err == nil {
		b.WriteString("One of the agents had a picture to draw. This is the logo it left, as it left it:\n\n" +
			"<p align=\"center\">\n  <img src=\"bench/swarm/logo.svg\" alt=\"The logo one of the agents drew for its task\" width=\"128\">\n</p>\n\n")
	}
	b.WriteString("<details>\n<summary>Agent by agent</summary>\n\n| # | Agent | Project | Kind of work | Ran for | Turns | Its last words |\n|---:|---|---|---|---:|---:|---|\n")
	kind := map[string]string{"shared": "one package of a shared project", "lead": "lead, with subagents", "alone": "alone"}
	for i, s := range r.Sessions {
		ran := "did not end"
		if s.Ended {
			ran = fmt.Sprintf("%.0f s", s.EndS-s.StartS)
		}
		if s.Killed {
			ran += " (ended by the run)"
		}
		words := strings.Join(strings.Fields(strings.ReplaceAll(s.Answer, "|", "/")), " ")
		if len(words) > 60 {
			words = words[:60] + "..."
		}
		k := kind[s.Role]
		if k == "" {
			k = kind["alone"]
		}
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %d | %s |\n", i+1, s.Name, s.Project, k, ran, s.Turns, words)
	}
	b.WriteString("\n</details>\n\n")
	b.WriteString(earlierRuns(dir))
	b.WriteString("What was arranged for this run, and how to repeat it: [examples/swarm](examples/swarm/README.md). The record itself is [`bench/swarm/result.json`](bench/swarm/result.json).\n")
	return b.String()
}

// earlierRuns names the real runs that are kept beside the main record, in
// bench/swarm/run-N, each with what its own record holds. A folder without a
// real run's record is not named.
func earlierRuns(dir string) string {
	dirs, _ := filepath.Glob(filepath.Join(dir, "run-*"))
	sort.Strings(dirs)
	var b strings.Builder
	for _, d := range dirs {
		var r swarmResult
		data, err := os.ReadFile(filepath.Join(d, "result.json"))
		if err != nil || json.Unmarshal(data, &r) != nil || r.Kind != "claude" || r.Started == 0 {
			continue
		}
		done := 0
		for _, s := range r.Sessions {
			if s.Ended && !s.Killed && s.Exit == 0 && strings.Contains(s.Answer, "DONE") {
				done++
			}
		}
		sessions := "real Claude Code sessions"
		if r.Started == 1 {
			sessions = "real Claude Code session"
		}
		name := filepath.Base(d)
		fmt.Fprintf(&b, "An earlier real run of the same kind is kept as it was in [`bench/swarm/%s`](bench/swarm/%s): %d %s, %d of them ended by themselves with their task done, at most %d at the same moment, %.0f s, $%.2f.\n\n",
			name, name, r.Started, sessions, done, r.MostAgents, r.Seconds, r.CostUSD)
	}
	return b.String()
}
