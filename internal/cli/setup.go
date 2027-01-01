package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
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
	// One reader for every question of a command: a second one would not
	// see what the first had already read ahead.
	if e.in == nil {
		e.in = bufio.NewReader(e.Stdin)
	}
	line, _ := e.in.ReadString('\n')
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

// setupRun is one run of `setup`: what it found and what it was asked.
type setupRun struct {
	e      *Env
	target string // the Claude Code settings file
	prog   string // the program path written into the hooks
	cfg    config.Config
	claude bool              // Claude Code is there, or its settings file was named
	rules  []setup.RulesFile // the other tools' rules files
}

// setupPlan is what one pass of setup would write.
type setupPlan struct {
	change   *setup.Change   // the Claude Code settings file
	notes    []setup.Change  // rules files that get the note for every chat
	drops    []setup.Removal // rules files it is taken out of
	older    bool            // an install from before 0.1.2 moves its files
	from, to config.Paths
	config   string // the settings file of this program, when it is new
	todo     int
}

// plan works out and prints what would be written with the note for every
// chat on or off. With changesOnly, files that stay as they are are not
// listed (the second pass, after "put it in every chat?").
func (r *setupRun) plan(every, changesOnly bool) setupPlan {
	e := r.e
	var p setupPlan
	paths := config.Locate()
	if r.claude {
		c := setup.PlanInstall(r.target, setup.HookOptions{Exe: r.prog, MaxWaitSecs: r.cfg.MaxWaitSecs, SpawnWaitSecs: r.cfg.SpawnWaitSecs, EveryChat: every})
		p.change = &c
	}
	m, _ := setup.LoadManifest(paths.File(setup.ManifestName))
	for _, rf := range r.rules {
		if every {
			p.notes = append(p.notes, setup.PlanRules(rf.Tool, rf.Path))
		} else if b, err := os.ReadFile(rf.Path); err == nil && setup.HasRules(b) {
			d := setup.PlanUninstall(rf.Path, m)
			d.Tool = rf.Tool
			p.drops = append(p.drops, d)
		}
	}
	p.from, p.to, p.older = config.Legacy()
	if _, err := os.Stat(paths.Config); os.IsNotExist(err) {
		p.config = paths.Config
		if p.older {
			p.config = p.to.Config
		}
	}

	switch c := p.change; {
	case c == nil:
		if !changesOnly {
			fmt.Fprintln(e.Stdout, "  Claude Code was not found, so no hooks are installed. Run setup again after installing it.")
		}
	case c.Err != nil:
		fmt.Fprintf(e.Stdout, "  %s\n    cannot be edited safely and is left alone: %v\n", c.Path, c.Err)
	case !c.Changed():
		if !changesOnly {
			fmt.Fprintf(e.Stdout, "  %s\n    already has the hooks; nothing to change.\n", c.Path)
		}
	default:
		p.todo++
		diff := setup.Diff(c.Before, c.After, 2)
		added, removed := setup.Count(diff)
		what := fmt.Sprintf("%d lines added", added)
		if removed > 0 {
			what += fmt.Sprintf(", %d removed (an older copy of the hooks)", removed)
		}
		if c.Existed {
			fmt.Fprintf(e.Stdout, "  %s\n    Claude Code hooks: %s. A backup is made first.\n", c.Path, what)
		} else {
			fmt.Fprintf(e.Stdout, "  %s\n    new file with the Claude Code hooks.\n", c.Path)
		}
		for _, l := range diff {
			fmt.Fprintf(e.Stdout, "      %s\n", l)
		}
	}
	for _, c := range p.notes {
		switch {
		case c.Err != nil:
			fmt.Fprintf(e.Stdout, "  %s\n    cannot be edited safely and is left alone: %v\n", c.Path, c.Err)
		case !c.Changed():
			if !changesOnly {
				fmt.Fprintf(e.Stdout, "  %s\n    %s already has the note for every chat; nothing to change.\n", c.Path, c.Tool)
			}
		default:
			p.todo++
			diff := setup.Diff(c.Before, c.After, 1)
			added, _ := setup.Count(diff)
			if c.Existed {
				fmt.Fprintf(e.Stdout, "  %s\n    %s, the note for every chat: %d lines added at the end. A backup is made first.\n", c.Path, c.Tool, added)
			} else {
				fmt.Fprintf(e.Stdout, "  %s\n    new file for %s with the note for every chat.\n", c.Path, c.Tool)
			}
			for _, l := range diff {
				fmt.Fprintf(e.Stdout, "      %s\n", l)
			}
		}
	}
	for _, d := range p.drops {
		if d.Err != nil {
			fmt.Fprintf(e.Stdout, "  %s\n    cannot be edited safely and is left alone: %v\n", d.Path, d.Err)
			continue
		}
		p.todo++
		fmt.Fprintf(e.Stdout, "  %s\n    %s: the note for every chat is taken out.\n", d.Path, d.Tool)
	}
	if p.older {
		p.todo++
		fmt.Fprintf(e.Stdout, "  %s\n    the settings and history of %s itself move here, out of AppData, so that\n    every program on this PC finds the same ones.\n", p.to.State, brand.Name)
	}
	if p.config != "" {
		p.todo++
		fmt.Fprintf(e.Stdout, "  %s\n    new file: the settings of %s itself, all at their defaults.\n", p.config, brand.Name)
	}
	fmt.Fprintln(e.Stdout)
	return p
}

// apply writes a plan. A file of another tool that cannot be written does
// not stop the rest (code 1, and it goes on); the Claude Code settings file
// or this program's own settings do (stopped).
func (r *setupRun) apply(p setupPlan) (code int, stopped bool) {
	e := r.e
	if p.older {
		// First, so that the record of what is written below is kept in the
		// new place.
		cmdDown(&Env{Stdin: e.Stdin, Stdout: io.Discard, Stderr: io.Discard}, nil)
		if err := moveOlder(p.from, p.to); err != nil {
			fmt.Fprintf(e.Stdout, "The settings and history of %s could not be moved (%v). They stay where they are and keep working.\n", brand.Name, err)
		} else {
			fmt.Fprintf(e.Stdout, "Moved the settings and history of %s to %s\n", brand.Name, p.to.State)
		}
	}
	paths := config.Locate()
	manifestPath := paths.File(setup.ManifestName)
	wrote := func(path, backup string) {
		fmt.Fprintf(e.Stdout, "Wrote %s\n", path)
		if backup != "" {
			fmt.Fprintf(e.Stdout, "  backup of the file as it was: %s\n", backup)
		}
	}
	if c := p.change; c != nil && c.Changed() {
		backup, err := setup.Install(*c, manifestPath, time.Now())
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, c.Path, err)
			return 1, true
		}
		wrote(c.Path, backup)
	}
	for _, c := range p.notes {
		if !c.Changed() {
			continue
		}
		backup, err := setup.Install(c, manifestPath, time.Now())
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, c.Path, err)
			code = 1
			continue
		}
		wrote(c.Path, backup)
	}
	for _, d := range p.drops {
		if d.Err != nil {
			continue
		}
		if err := setup.Uninstall(d, manifestPath); err != nil {
			fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, d.Path, err)
			code = 1
			continue
		}
		fmt.Fprintf(e.Stdout, "Cleaned %s\n", d.Path)
	}
	if p.config != "" {
		err := os.MkdirAll(filepath.Dir(paths.Config), 0o700)
		if err == nil {
			err = os.WriteFile(paths.Config, []byte(config.Sample), 0o600)
		}
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s: %s: %v\n", brand.Name, paths.Config, err)
			return 1, true
		}
		fmt.Fprintf(e.Stdout, "Wrote %s\n", paths.Config)
	}
	return code, false
}

func cmdSetup(e *Env, args []string) int {
	fs := newFlags(e, "setup")
	yes := fs.Bool("yes", false, "apply without asking")
	dry := fs.Bool("dry-run", false, "show what would change and stop")
	file := fs.String("settings", "", "the Claude Code settings file to edit (default: your user settings)")
	project := fs.String("project", "", "wire one project only: edits <dir>/.claude/settings.local.json")
	exe := fs.String("exe", "", "program path to write into the hooks (default: this program)")
	every := fs.Bool("every-chat", false, "tell every chat that "+brand.Name+" is here, so your agent asks before a swarm whether to use it")
	noEvery := fs.Bool("no-every-chat", false, "take that note out of every chat again")
	if fs.Parse(args) != nil {
		return 2
	}
	if *every && *noEvery {
		fmt.Fprintf(e.Stderr, "%s: use --every-chat or --no-every-chat, not both\n", brand.Name)
		return 2
	}
	home, _ := os.UserHomeDir()
	r := &setupRun{e: e}
	r.cfg, _ = config.Load(config.Locate().Config)
	target, explicit, ok := settingsTarget(e, *file, *project, home)
	if !ok {
		return 2
	}
	r.target = target
	r.prog = *exe
	if r.prog == "" {
		r.prog, _ = os.Executable()
	}
	r.prog = setup.HookExe(r.prog)

	fmt.Fprintf(e.Stdout, "%s setup\n\n", brand.Name)
	tools := setup.Discover(home, exec.LookPath)
	r.claude = explicit
	fmt.Fprintln(e.Stdout, "Agent tools found:")
	if len(tools) == 0 {
		fmt.Fprintln(e.Stdout, "  none yet. Anything you install later is still watched and governed.")
	}
	for _, t := range tools {
		how := "watched and governed automatically"
		if t.Hooks {
			how = "hooks: its heavy commands wait their turn"
			r.claude = true
		}
		fmt.Fprintf(e.Stdout, "  %-12s %s\n  %-12s found at %s\n", t.Name, how, "", t.Found)
	}
	fmt.Fprintln(e.Stdout)

	// In every chat, or not: what is there now stays unless a flag or an
	// answer says otherwise. The other tools' rules files are the user's as a
	// whole, so a setup of one project or of one named file leaves them be.
	if *file == "" && *project == "" {
		r.rules = setup.RulesFiles(home)
	}
	on := false
	if b, err := os.ReadFile(r.target); err == nil && setup.HasEveryChat(b) {
		on = true
	}
	for _, rf := range r.rules {
		if b, err := os.ReadFile(rf.Path); err == nil && setup.HasRules(b) {
			on = true
		}
	}
	want := on
	switch {
	case *every:
		want = true
	case *noEvery:
		want = false
	}

	fmt.Fprintln(e.Stdout, "Planned changes:")
	p := r.plan(want, false)
	if *dry {
		fmt.Fprintln(e.Stdout, "Dry run: nothing was changed.")
		return 0
	}
	code, applied := 0, false
	if p.todo > 0 {
		if !*yes && !confirm(e, "Apply these changes?") {
			fmt.Fprintf(e.Stdout, "Nothing was changed. To apply without the question: %s setup --yes\n", brand.Name)
			return 0
		}
		var stopped bool
		if code, stopped = r.apply(p); stopped {
			return code
		}
		applied = true
		fmt.Fprintf(e.Stdout, "Undo all of it at any time with: %s uninstall\n\n", brand.Name)
	}

	// The one optional extra. It is asked after the rest is done, so that the
	// first answer is always to "apply these changes?", and only by a setup
	// that had something to do: one that finds everything in place asks
	// nothing.
	if applied && !want && !*noEvery && !*yes && (r.claude || len(r.rules) > 0) {
		fmt.Fprintf(e.Stdout, "Optional: put %s in every chat. Your agent is then told at the start of each\nchat that %s is here, and asks \"Use %s for this?\" before it starts a\nswarm. Saying no turns it off for that chat only.\n", brand.Name, brand.Name, brand.Name)
		if confirm(e, "Put it in every chat?") {
			want = true
			if p2 := r.plan(true, true); p2.todo > 0 {
				if c, _ := r.apply(p2); c != 0 {
					code = c
				}
				p.change = p2.change
			}
		}
	}

	if c := p.change; c != nil && c.Err == nil {
		fmt.Fprintf(e.Stdout, "Claude Code picks the hooks up in its next session. Watch your agents with: %s top\n\n", brand.Name)
		if setup.HasStatusLine(c.After) {
			fmt.Fprintf(e.Stdout, "Your status line is left as it is: %s never replaces one.\n\n", brand.Name)
		} else {
			fmt.Fprintf(e.Stdout, "Optional: a one-line summary in Claude Code's status bar. Add this to the same file:\n\n    %s\n\n", setup.StatusLineSnippet(r.prog))
		}
	}
	switch {
	case want:
		fmt.Fprintf(e.Stdout, "In every chat: your agent is told that %s is here and asks before it starts a\nswarm. Saying no turns it off for that chat only. Take the note out again with:\n%s setup --no-every-chat\n\n", brand.Name, brand.Name)
	case r.claude || len(r.rules) > 0:
		fmt.Fprintf(e.Stdout, "Optional: have your agent ask \"Use %s for this?\" before it starts a swarm:\n%s setup --every-chat\n\n", brand.Name, brand.Name)
	}
	fmt.Fprintf(e.Stdout, "Every other agent tool is watched and governed with no setup. To have one queue\nits heavy commands too, add these lines to the rules file it reads (AGENTS.md,\nGEMINI.md, CLAUDE.md):\n\n")
	for _, l := range strings.Split(strings.TrimRight(setup.Rules(), "\n"), "\n") {
		fmt.Fprintf(e.Stdout, "    %s\n", l)
	}
	if c := p.change; c != nil && c.Err != nil {
		return 1 // the hooks are not in: a script should notice
	}
	return code
}

// carried are the files of an older install that move with it. What only
// means something while a governor runs (where it listens, its lock) stays
// behind and is deleted.
var carried = []string{
	"config.toml", "daemon.log", "events.jsonl", "events.jsonl.1", "state.json",
	"estimates.json", "freeze-journal.json", setup.ManifestName, daemon.OffFile,
	overlay.PageFile, overlay.DataFile,
}

// moveOlder moves the files of an install from before 0.1.2 on Windows into
// the one folder in the home directory (see config.Locate). The governor
// must have stopped. The files are copied into a folder beside the new one,
// which then takes its name in one step: a move that fails half way leaves
// the old install whole and in use. Where the new folder is there already
// (the installer has put the program into it), the copies go in one by one,
// over nothing, and come out again if one of them cannot.
func moveOlder(old, now config.Paths) error {
	tmp := now.State + ".moving"
	clear := func(dir string) {
		for _, f := range ourFiles {
			os.Remove(filepath.Join(dir, f))
		}
		os.Remove(dir) // only if nothing else is in it
	}
	clear(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	copyOne := func(src, dst string) error {
		b, err := os.ReadFile(src)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	}
	var err error
	for _, f := range carried {
		src := filepath.Join(old.State, f)
		if f == "config.toml" {
			src = old.Config
		}
		if err = copyOne(src, filepath.Join(tmp, f)); err != nil {
			break
		}
	}
	if err == nil {
		if _, statErr := os.Stat(now.State); statErr == nil {
			err = moveInto(tmp, now.State)
		} else {
			err = ipc.RenameFS(tmp, now.State)
		}
	}
	clear(tmp)
	if err != nil {
		return err
	}
	clear(old.State)
	clear(filepath.Dir(old.Config))
	return nil
}

// moveInto moves the carried files from one folder into another that is
// there already. Nothing in it is overwritten; if a file cannot go in, the
// ones that did are taken out again.
func moveInto(from, to string) error {
	var done []string
	back := func(err error) error {
		for _, p := range done {
			os.Remove(p)
		}
		return err
	}
	for _, f := range carried {
		src, dst := filepath.Join(from, f), filepath.Join(to, f)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			return back(fmt.Errorf("%s is already there", dst))
		}
		if err := ipc.RenameFS(src, dst); err != nil {
			return back(err)
		}
		done = append(done, dst)
	}
	return nil
}

// ourFiles are the files this program keeps in its own directories. Purge
// deletes these and nothing else, so a wrong <NAME>_HOME cannot take other
// files with it.
var ourFiles = []string{
	"config.toml", "endpoint.json", "daemon.sock", "daemon.lock", "daemon.log",
	"events.jsonl", "events.jsonl.1", "state.json", "state.json.tmp",
	"estimates.json", "estimates.json.tmp", "freeze-journal.json", setup.ManifestName,
	"estimates.json.damaged", "freeze-journal.json.damaged", daemon.OffFile, daemon.OffFile + ".tmp",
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
	// The note for every chat, wherever it still is (the record may be lost).
	for _, rf := range setup.RulesFiles(home) {
		if b, err := os.ReadFile(rf.Path); err == nil && setup.HasRules(b) {
			add(rf.Path)
		}
	}

	fmt.Fprintf(e.Stdout, "%s uninstall\n\n", brand.Name)
	if damaged {
		fmt.Fprintf(e.Stdout, "The record of what setup changed (%s) cannot be read, so our lines are\ntaken out of each file directly and backups are left where they are.\n\n", manifestPath)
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
			fmt.Fprintf(e.Stdout, "    changed since setup: take our lines out (%d) and keep everything else.\n", removed)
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
