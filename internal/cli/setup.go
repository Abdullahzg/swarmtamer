package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/overlay"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
)

func init() {
	register(command{name: "setup", short: "connect to your agent tools: shows every change, asks, backs up (--yes, --dry-run)", run: cmdSetup})
	register(command{name: "uninstall", short: "undo setup and put every file back (--yes, --purge)", run: cmdUninstall})
}

// confirm asks a yes/no question. Anything but a clear yes is a no,
// including no answer at all.
func confirm(e *Env, question string) bool {
	fmt.Fprintf(e.Stdout, "%s [y/N] ", question)
	line, _ := bufio.NewReader(e.Stdin).ReadString('\n')
	fmt.Fprintln(e.Stdout)
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// settingsTarget picks the Claude Code settings file from the flags.
func settingsTarget(e *Env, file, project, home string) (path string, explicit bool, ok bool) {
	switch {
	case file != "" && project != "":
		fmt.Fprintf(e.Stderr, "%s: use --settings or --project, not both\n", brand.Name)
		return "", false, false
	case file != "":
		return file, true, true
	case project != "":
		return setup.ProjectSettings(project), true, true
	}
	return setup.ClaudeSettings(home), os.Getenv("CLAUDE_CONFIG_DIR") != "", true
}

func cmdSetup(e *Env, args []string) int {
	fs := newFlags(e, "setup")
	yes := fs.Bool("yes", false, "apply without asking")
	dry := fs.Bool("dry-run", false, "show what would change and stop")
	file := fs.String("settings", "", "the Claude Code settings file to edit (default: your user settings)")
	project := fs.String("project", "", "wire one project only: edits <dir>/.claude/settings.local.json")
	exe := fs.String("exe", "", "program path to write into the hooks (default: this program)")
	if fs.Parse(args) != nil {
		return 2
	}
	home, _ := os.UserHomeDir()
	paths := config.Locate()
	cfg, _ := config.Load(paths.Config)
	target, explicit, ok := settingsTarget(e, *file, *project, home)
	if !ok {
		return 2
	}
	prog := *exe
	if prog == "" {
		prog, _ = os.Executable()
	}
	prog = setup.HookExe(prog)

	fmt.Fprintf(e.Stdout, "%s setup\n\n", brand.Name)
	tools := setup.Discover(home, exec.LookPath)
	claude := explicit
	fmt.Fprintln(e.Stdout, "Agent tools found:")
	if len(tools) == 0 {
		fmt.Fprintln(e.Stdout, "  none yet. Anything you install later is still watched and governed.")
	}
	for _, t := range tools {
		how := "watched and governed automatically"
		if t.Hooks {
			how = "hooks: its heavy commands wait their turn"
			claude = true
		}
		fmt.Fprintf(e.Stdout, "  %-12s %s\n  %-12s found at %s\n", t.Name, how, "", t.Found)
	}
	fmt.Fprintln(e.Stdout)

	// What would be written.
	var change *setup.Change
	if claude {
		c := setup.PlanInstall(target, setup.HookOptions{Exe: prog, MaxWaitSecs: cfg.MaxWaitSecs, SpawnWaitSecs: cfg.SpawnWaitSecs})
		change = &c
	}
	_, cfgErr := os.Stat(paths.Config)
	newConfig := os.IsNotExist(cfgErr)

	fmt.Fprintln(e.Stdout, "Planned changes:")
	todo := 0
	switch {
	case change == nil:
		fmt.Fprintln(e.Stdout, "  Claude Code was not found, so no hooks are installed. Run setup again after installing it.")
	case change.Err != nil:
		fmt.Fprintf(e.Stdout, "  %s\n    cannot be edited safely and is left alone: %v\n", change.Path, change.Err)
	case !change.Changed():
		fmt.Fprintf(e.Stdout, "  %s\n    already has the hooks; nothing to change.\n", change.Path)
	default:
		todo++
		diff := setup.Diff(change.Before, change.After, 2)
		added, removed := setup.Count(diff)
		what := fmt.Sprintf("%d lines added", added)
		if removed > 0 {
			what += fmt.Sprintf(", %d removed (an older copy of the hooks)", removed)
		}
		if change.Existed {
			fmt.Fprintf(e.Stdout, "  %s\n    Claude Code hooks: %s. A backup is made first.\n", change.Path, what)
		} else {
			fmt.Fprintf(e.Stdout, "  %s\n    new file with the Claude Code hooks.\n", change.Path)
		}
		for _, l := range diff {
			fmt.Fprintf(e.Stdout, "      %s\n", l)
		}
	}
	if newConfig {
		todo++
		fmt.Fprintf(e.Stdout, "  %s\n    new file: the settings of %s itself, all at their defaults.\n", paths.Config, brand.Name)
	}
	fmt.Fprintln(e.Stdout)

	if *dry {
		fmt.Fprintln(e.Stdout, "Dry run: nothing was changed.")
		return 0
	}
	if todo > 0 {
		if !*yes && !confirm(e, "Apply these changes?") {
			fmt.Fprintf(e.Stdout, "Nothing was changed. To apply without the question: %s setup --yes\n", brand.Name)
			return 0
		}
		if change != nil && change.Changed() {
			backup, err := setup.Install(*change, paths.File(setup.ManifestName), time.Now())
			if err != nil {
				fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, change.Path, err)
				return 1
			}
			fmt.Fprintf(e.Stdout, "Wrote %s\n", change.Path)
			if backup != "" {
				fmt.Fprintf(e.Stdout, "  backup of the file as it was: %s\n", backup)
			}
		}
		if newConfig {
			err := os.MkdirAll(filepath.Dir(paths.Config), 0o700)
			if err == nil {
				err = os.WriteFile(paths.Config, []byte(config.Sample), 0o600)
			}
			if err != nil {
				fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, paths.Config, err)
				return 1
			}
			fmt.Fprintf(e.Stdout, "Wrote %s\n", paths.Config)
		}
		fmt.Fprintf(e.Stdout, "Undo all of it at any time with: %s uninstall\n\n", brand.Name)
	}

	if change != nil && change.Err == nil {
		fmt.Fprintf(e.Stdout, "Claude Code picks the hooks up in its next session. Watch your agents with: %s top\n\n", brand.Name)
		if setup.HasStatusLine(change.After) {
			fmt.Fprintf(e.Stdout, "Your status line is left as it is: %s never replaces one.\n\n", brand.Name)
		} else {
			fmt.Fprintf(e.Stdout, "Optional: a one-line summary in Claude Code's status bar. Add this to the same file:\n\n    %s\n\n", setup.StatusLineSnippet(prog))
		}
	}
	fmt.Fprintf(e.Stdout, "Every other agent tool is watched and governed with no setup. To have one queue\nits heavy commands too, add these lines to the rules file it reads (AGENTS.md,\nGEMINI.md, CLAUDE.md):\n\n")
	for _, l := range strings.Split(strings.TrimRight(setup.Rules(), "\n"), "\n") {
		fmt.Fprintf(e.Stdout, "    %s\n", l)
	}
	if change != nil && change.Err != nil {
		return 1 // the hooks are not in: a script should notice
	}
	return 0
}

// ourFiles are the files this program keeps in its own directories. Purge
// deletes these and nothing else, so a wrong <NAME>_HOME cannot take other
// files with it.
var ourFiles = []string{
	"config.toml", "endpoint.json", "daemon.sock", "daemon.lock", "daemon.log",
	"events.jsonl", "events.jsonl.1", "state.json", "state.json.tmp",
	"estimates.json", "estimates.json.tmp", "freeze-journal.json", setup.ManifestName,
	"estimates.json.damaged", "freeze-journal.json.damaged",
	overlay.PageFile, overlay.DataFile, overlay.PageFile + ".tmp", overlay.DataFile + ".tmp",
}

func cmdUninstall(e *Env, args []string) int {
	fs := newFlags(e, "uninstall")
	yes := fs.Bool("yes", false, "do it without asking")
	file := fs.String("settings", "", "a Claude Code settings file to clean as well")
	project := fs.String("project", "", "a project whose .claude/settings.local.json to clean as well")
	purge := fs.Bool("purge", false, "also delete this program's own settings, logs and history")
	if fs.Parse(args) != nil {
		return 2
	}
	home, _ := os.UserHomeDir()
	paths := config.Locate()
	target, _, ok := settingsTarget(e, *file, *project, home)
	if !ok {
		return 2
	}
	manifestPath := paths.File(setup.ManifestName)
	m, damaged := setup.LoadManifest(manifestPath)

	// The file named here (or the default), then every file setup recorded.
	var plans []setup.Removal
	seen := map[string]bool{}
	add := func(path string) {
		r := setup.PlanUninstall(path, m)
		if seen[r.Real] {
			return
		}
		seen[r.Real] = true
		plans = append(plans, r)
	}
	add(target)
	for _, rec := range m.Files {
		add(rec.Path)
	}

	fmt.Fprintf(e.Stdout, "%s uninstall\n\n", brand.Name)
	if damaged {
		fmt.Fprintf(e.Stdout, "The record of what setup changed (%s) cannot be read, so the hooks are\ntaken out of the settings file directly and backups are left where they are.\n\n", manifestPath)
	}
	todo := 0
	for _, r := range plans {
		fmt.Fprintf(e.Stdout, "  %s\n", r.Path)
		switch {
		case r.Err != nil:
			fmt.Fprintf(e.Stdout, "    cannot be edited safely and is left alone: %v\n", r.Err)
		case r.Nothing:
			fmt.Fprintf(e.Stdout, "    nothing of ours in it.\n")
		case r.Delete:
			todo++
			fmt.Fprintf(e.Stdout, "    setup created this file and it has not changed since: delete it.\n")
		case r.Exact:
			todo++
			fmt.Fprintf(e.Stdout, "    not changed since setup: put the original back, byte for byte.\n")
		default:
			todo++
			_, removed := setup.Count(setup.Diff(r.Before, r.After, 0))
			fmt.Fprintf(e.Stdout, "    changed since setup: take our hooks out (%d lines) and keep everything else.\n", removed)
		}
	}
	fmt.Fprintln(e.Stdout, "  Stop the governor if it is running.")
	if *purge {
		fmt.Fprintf(e.Stdout, "  Delete the settings, logs and history of %s in %s\n", brand.Name, paths.State)
	}
	fmt.Fprintln(e.Stdout)
	if (todo > 0 || *purge) && !*yes && !confirm(e, "Go ahead?") {
		fmt.Fprintln(e.Stdout, "Nothing was changed.")
		return 0
	}

	code := 0
	for _, r := range plans {
		if r.Err != nil {
			code = 1
			continue
		}
		if err := setup.Uninstall(r, manifestPath); err != nil {
			fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, r.Path, err)
			code = 1
			continue
		}
		switch {
		case r.Nothing:
		case r.Delete:
			fmt.Fprintf(e.Stdout, "Deleted %s\n", r.Path)
		case r.Exact:
			fmt.Fprintf(e.Stdout, "Restored %s\n", r.Path)
		default:
			fmt.Fprintf(e.Stdout, "Cleaned %s\n", r.Path)
		}
		if !r.Exact {
			for _, b := range r.Backups {
				if _, err := os.Stat(b); err == nil {
					fmt.Fprintf(e.Stdout, "  an earlier copy is kept at %s\n", b)
				}
			}
		}
	}
	cmdDown(e, nil)
	if *purge {
		dirs := []string{paths.State}
		if d := filepath.Dir(paths.Config); d != paths.State {
			dirs = append(dirs, d)
		}
		for _, d := range dirs {
			for _, f := range ourFiles {
				os.Remove(filepath.Join(d, f))
			}
			os.Remove(d) // only if nothing else is in it
		}
		fmt.Fprintf(e.Stdout, "Deleted the files of %s.\n", brand.Name)
	}
	if code == 0 {
		fmt.Fprintf(e.Stdout, "\n%s is disconnected from your agent tools. The program itself is still installed.\n", brand.Name)
	}
	return code
}
