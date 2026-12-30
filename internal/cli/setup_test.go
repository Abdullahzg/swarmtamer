package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
)

// T-SET-01 through the commands a user types. Everything lives in temp
// folders: the home directory, the Claude Code settings folder, this
// program's own folder and PATH all point there, so a mistake here cannot
// reach the real settings of whoever runs the tests.

const mySettings = `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "~/bin/mine.sh"}]}
    ]
  },
  "statusLine": {"type": "command", "command": "~/.claude/statusline.sh"}
}
`

type sandbox struct {
	t        *testing.T
	home     string
	claude   string // the Claude Code settings folder
	settings string
	state    string // this program's folder
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	root := t.TempDir()
	s := &sandbox{t: t, home: filepath.Join(root, "home"), state: filepath.Join(root, "own")}
	s.claude = filepath.Join(s.home, ".claude")
	s.settings = filepath.Join(s.claude, "settings.json")
	empty := filepath.Join(root, "bin")
	for _, d := range []string{s.claude, empty} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", s.home)
	t.Setenv("USERPROFILE", s.home)
	t.Setenv("CLAUDE_CONFIG_DIR", s.claude)
	t.Setenv("PATH", empty)
	t.Setenv(brand.Env("HOME"), s.state)
	t.Setenv(brand.Env("DISABLE"), "")
	if h, _ := os.UserHomeDir(); h != s.home {
		t.Fatalf("the test home is not in effect (%s)", h)
	}
	return s
}

func (s *sandbox) write(content string) {
	s.t.Helper()
	if err := os.WriteFile(s.settings, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sandbox) read(path string) string {
	s.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// run executes one command line with the given typed input.
func (s *sandbox) run(input string, args ...string) (code int, out, errOut string) {
	s.t.Helper()
	var o, e bytes.Buffer
	code = RunEnv(&Env{Stdin: strings.NewReader(input), Stdout: &o, Stderr: &e}, args)
	return code, o.String(), e.String()
}

func ls(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

const fakeExe = "/opt/tools/swarmtamer"

func hookOpts() setup.HookOptions {
	return setup.HookOptions{Exe: setup.HookExe(fakeExe), MaxWaitSecs: 480, SpawnWaitSecs: 120}
}

func TestSetupShowsThePlanAndChangesNothingUntilToldTo(t *testing.T) {
	s := newSandbox(t)
	s.write(mySettings)
	for name, tc := range map[string]struct {
		input string
		args  []string
		say   string
	}{
		"dry run":      {"", []string{"setup", "--dry-run", "--exe", fakeExe}, "Dry run: nothing was changed."},
		"dry run wins": {"y\n", []string{"setup", "--dry-run", "--yes", "--exe", fakeExe}, "Dry run: nothing was changed."},
		"no answer":    {"", []string{"setup", "--exe", fakeExe}, "Nothing was changed."},
		"answer no":    {"n\n", []string{"setup", "--exe", fakeExe}, "Nothing was changed."},
		"answer other": {"maybe\n", []string{"setup", "--exe", fakeExe}, "Nothing was changed."},
	} {
		code, out, errOut := s.run(tc.input, tc.args...)
		if code != 0 || errOut != "" {
			t.Errorf("%s: exit %d, stderr %q", name, code, errOut)
		}
		for _, want := range []string{
			"Agent tools found:", "Claude Code", "Planned changes:", s.settings,
			"A backup is made first.", "+ " + strings.Repeat(" ", 8) + `"matcher": "Bash|PowerShell",`, "config.toml", tc.say,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: the output does not say %q:\n%s", name, want, out)
			}
		}
		if strings.Contains(out, "Wrote ") {
			t.Errorf("%s: claims to have written something:\n%s", name, out)
		}
		if got := s.read(s.settings); got != mySettings {
			t.Errorf("%s: the settings file was changed", name)
		}
		if got := ls(t, s.claude); len(got) != 1 {
			t.Errorf("%s: files appeared next to the settings: %v", name, got)
		}
		if got := ls(t, s.state); len(got) != 0 {
			t.Errorf("%s: files appeared in our own folder: %v", name, got)
		}
	}
}

func TestSetupAndUninstallRoundTrip(t *testing.T) {
	for _, how := range []string{"--yes", "typed"} {
		s := newSandbox(t)
		s.write(mySettings)
		args, input := []string{"setup", "--exe", fakeExe}, "Y\n"
		if how == "--yes" {
			args, input = append(args, "--yes"), ""
		}
		code, out, errOut := s.run(input, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%s: setup: exit %d, stderr %q\n%s", how, code, errOut, out)
		}
		if !setup.Installed([]byte(s.read(s.settings)), hookOpts()) {
			t.Fatalf("%s: the hooks are not in the settings file:\n%s", how, s.read(s.settings))
		}
		files := ls(t, s.claude)
		if len(files) != 2 || !strings.HasPrefix(files[1], "settings.json.swarmtamer-backup-") {
			t.Fatalf("%s: want the settings file and one backup, have %v", how, files)
		}
		backup := filepath.Join(s.claude, files[1])
		if s.read(backup) != mySettings {
			t.Errorf("%s: the backup is not the original", how)
		}
		for _, want := range []string{"Wrote " + s.settings, files[1], "swarmtamer uninstall", "swarmtamer run -- <command>", "AGENTS.md",
			"Your status line is left as it is"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: setup does not say %q:\n%s", how, want, out)
			}
		}
		if got := s.read(filepath.Join(s.state, "config.toml")); !strings.Contains(got, "mode") {
			t.Errorf("%s: no settings file of our own was written", how)
		}

		// Again: nothing to do, nothing asked, nothing written.
		before := s.read(s.settings)
		code, out, _ = s.run("", "setup", "--exe", fakeExe)
		if code != 0 || !strings.Contains(out, "already has the hooks") || strings.Contains(out, "[y/N]") {
			t.Errorf("%s: a second setup should have nothing to do:\n%s", how, out)
		}
		if s.read(s.settings) != before || len(ls(t, s.claude)) != 2 {
			t.Errorf("%s: a second setup changed something: %v", how, ls(t, s.claude))
		}

		// Uninstall asks first; no answer means no.
		code, out, _ = s.run("", "uninstall")
		if code != 0 || !strings.Contains(out, "byte for byte") || !strings.Contains(out, "Nothing was changed.") {
			t.Errorf("%s: uninstall without an answer:\n%s", how, out)
		}
		if s.read(s.settings) != before {
			t.Errorf("%s: uninstall changed the file without a yes", how)
		}

		code, out, errOut = s.run("yes\n", "uninstall")
		if code != 0 || errOut != "" || !strings.Contains(out, "Restored "+s.settings) {
			t.Errorf("%s: uninstall: exit %d, stderr %q\n%s", how, code, errOut, out)
		}
		if got := s.read(s.settings); got != mySettings {
			t.Errorf("%s: uninstall did not give the original back\n--- want\n%s--- got\n%s", how, mySettings, got)
		}
		if got := ls(t, s.claude); len(got) != 1 {
			t.Errorf("%s: uninstall left files next to the settings: %v", how, got)
		}
		if got := ls(t, s.state); len(got) != 1 || got[0] != "config.toml" {
			t.Errorf("%s: without --purge only our settings file should remain, have %v", how, got)
		}

		// A second uninstall finds nothing; --purge then removes our folder.
		code, out, _ = s.run("", "uninstall", "--yes", "--purge")
		if code != 0 || !strings.Contains(out, "nothing of ours in it") {
			t.Errorf("%s: second uninstall:\n%s", how, out)
		}
		if _, err := os.Stat(s.state); !os.IsNotExist(err) {
			t.Errorf("%s: --purge left our folder behind: %v", how, ls(t, s.state))
		}
		if s.read(s.settings) != mySettings {
			t.Errorf("%s: the second uninstall changed the settings", how)
		}
	}
}

func TestPurgeDeletesOnlyOurOwnFiles(t *testing.T) {
	s := newSandbox(t)
	s.write(mySettings)
	if code, out, _ := s.run("", "setup", "--yes", "--exe", fakeExe); code != 0 {
		t.Fatalf("setup:\n%s", out)
	}
	theirs := filepath.Join(s.state, "something-else.txt")
	os.WriteFile(theirs, []byte("not ours"), 0o644)
	os.WriteFile(filepath.Join(s.state, "events.jsonl"), []byte("{}\n"), 0o600)
	for _, name := range []string{"estimates.json.damaged", "freeze-journal.json.damaged", "overlay.js"} {
		os.WriteFile(filepath.Join(s.state, name), []byte("x"), 0o600)
	}
	if code, out, _ := s.run("", "overlay"); code != 0 {
		t.Fatalf("overlay:\n%s", out)
	}
	if code, out, _ := s.run("", "uninstall", "--yes", "--purge"); code != 0 {
		t.Fatalf("uninstall:\n%s", out)
	}
	if got := ls(t, s.state); len(got) != 1 || got[0] != "something-else.txt" {
		t.Errorf("--purge should delete our files and nothing else, left %v", got)
	}
}

func TestSetupForOneProject(t *testing.T) {
	s := newSandbox(t)
	s.write(mySettings)
	project := filepath.Join(s.home, "code", "app")
	os.MkdirAll(project, 0o755)
	local := filepath.Join(project, ".claude", "settings.local.json")

	code, out, errOut := s.run("", "setup", "--yes", "--project", project, "--exe", fakeExe)
	if code != 0 || errOut != "" || !strings.Contains(out, "new file with the Claude Code hooks") {
		t.Fatalf("setup --project: exit %d, stderr %q\n%s", code, errOut, out)
	}
	if !setup.Installed([]byte(s.read(local)), hookOpts()) {
		t.Errorf("the project file does not hold the hooks")
	}
	if want := `"statusLine": {"type": "command", "command": "` + hookOpts().Exe + ` statusline"}`; !strings.Contains(out, want) {
		t.Errorf("a file with no status line should get the optional line offered (%s):\n%s", want, out)
	}
	if s.read(s.settings) != mySettings {
		t.Errorf("setup --project touched the user settings")
	}
	// Uninstall finds the project file from its record, with no flag, and
	// names it by its real path: the temp folder can be a link (macOS) or a
	// short name (C:\Users\RUNNER~1 on GitHub's Windows machines).
	realLocal, err := filepath.EvalSymlinks(local)
	if err != nil {
		t.Fatal(err)
	}
	code, out, _ = s.run("", "uninstall", "--yes")
	if code != 0 || !strings.Contains(out, "Deleted "+realLocal) {
		t.Errorf("uninstall (want %q):\n%s", "Deleted "+realLocal, out)
	}
	if got := ls(t, project); len(got) != 0 {
		t.Errorf("uninstall left %v in the project", got)
	}
	if s.read(s.settings) != mySettings {
		t.Errorf("uninstall touched the user settings")
	}
	if code, _, errOut := s.run("", "setup", "--settings", s.settings, "--project", project); code != 2 || errOut == "" {
		t.Errorf("--settings with --project should be refused (exit %d)", code)
	}
}

func TestSetupWithoutClaudeCodeInstallsNoHooks(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	os.Remove(s.claude)
	code, out, _ := s.run("", "setup", "--yes", "--exe", fakeExe)
	if code != 0 || !strings.Contains(out, "Claude Code was not found") || !strings.Contains(out, "none yet") {
		t.Errorf("setup with no agent tools:\n%s", out)
	}
	if _, err := os.Stat(s.claude); !os.IsNotExist(err) {
		t.Errorf("setup created a Claude Code folder for a tool that is not installed")
	}
	if !strings.Contains(out, "swarmtamer run -- <command>") {
		t.Errorf("the rules for other tools are still worth printing:\n%s", out)
	}
}

func TestSetupLeavesABrokenSettingsFileAlone(t *testing.T) {
	s := newSandbox(t)
	broken := "{\n  \"model\": \"opus\",\n}\n"
	s.write(broken)
	code, out, _ := s.run("", "setup", "--yes", "--exe", fakeExe)
	if code != 1 || !strings.Contains(out, "cannot be edited safely and is left alone") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if s.read(s.settings) != broken || len(ls(t, s.claude)) != 1 {
		t.Errorf("a broken settings file was touched: %v", ls(t, s.claude))
	}
	code, out, _ = s.run("", "uninstall", "--yes")
	if code != 1 || !strings.Contains(out, "cannot be edited safely and is left alone") || s.read(s.settings) != broken {
		t.Errorf("uninstall on a broken file: exit %d\n%s", code, out)
	}
}

func TestUninstallKeepsLaterEditsAndSaysWhereTheBackupIs(t *testing.T) {
	s := newSandbox(t)
	s.write(mySettings)
	s.run("", "setup", "--yes", "--exe", fakeExe)
	edited := strings.Replace(s.read(s.settings), `"opus"`, `"sonnet"`, 1)
	s.write(edited)
	code, out, _ := s.run("", "uninstall", "--yes")
	if code != 0 || !strings.Contains(out, "changed since setup") || !strings.Contains(out, "Cleaned "+s.settings) || !strings.Contains(out, "an earlier copy is kept at") {
		t.Errorf("uninstall after an edit:\n%s", out)
	}
	if got, want := s.read(s.settings), strings.Replace(mySettings, `"opus"`, `"sonnet"`, 1); got != want {
		t.Errorf("--- want\n%s--- got\n%s", want, got)
	}
	if got := ls(t, s.claude); len(got) != 2 {
		t.Errorf("the backup should still be there: %v", got)
	}
}

func TestSetupUsesTheWaitLimitsFromTheConfig(t *testing.T) {
	s := newSandbox(t)
	s.write(mySettings)
	os.MkdirAll(s.state, 0o700)
	os.WriteFile(filepath.Join(s.state, "config.toml"), []byte("max_wait_secs = 100\nspawn_wait_secs = 40\n"), 0o600)
	if code, out, _ := s.run("", "setup", "--yes", "--exe", fakeExe); code != 0 || strings.Contains(out, "config.toml\n    new file") {
		t.Fatalf("setup:\n%s", out)
	}
	got := s.read(s.settings)
	if !strings.Contains(got, `"timeout": 160`) || !strings.Contains(got, `"timeout": 70`) {
		t.Errorf("hook timeouts should sit just above the configured waits (160 and 70):\n%s", got)
	}
}
