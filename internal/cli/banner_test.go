package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/ui"
)

// bigLetters is one row of the name in big letters: in the output exactly
// when the start banner is.
func bigLetters(t *testing.T) string {
	t.Helper()
	rows := ui.LogoRows(brand.Name)
	if len(rows) < 3 {
		t.Fatalf("the name %q has no big letters", brand.Name)
	}
	return strings.TrimRight(rows[2], " ")
}

func TestHelpOnAPipeIsPlainText(t *testing.T) {
	s := newSandbox(t)
	t.Setenv(brand.Env("BANNER"), "")
	art := bigLetters(t)
	for _, args := range [][]string{nil, {"help"}, {"--help"}} {
		code, out, errOut := s.run("", args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: exit %d, stderr %q", args, code, errOut)
		}
		first := brand.Name + " " + brand.Version + ": run more AI coding agents on one PC without freezing it.\n\nUsage: "
		if !strings.HasPrefix(out, first) {
			t.Errorf("%v: the help does not start with the plain line:\n%s", args, out)
		}
		if strings.Contains(out, art) || strings.Contains(out, "\x1b") {
			t.Errorf("%v: big letters or colour codes on a pipe:\n%s", args, out)
		}
	}
}

func TestHelpInAFileIsPlainText(t *testing.T) {
	newSandbox(t)
	t.Setenv(brand.Env("BANNER"), "")
	f, err := os.Create(filepath.Join(t.TempDir(), "help.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var e bytes.Buffer
	if code := RunEnv(&Env{Stdin: strings.NewReader(""), Stdout: f, Stderr: &e}, []string{"help"}); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, e.String())
	}
	f.Close()
	got, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), bigLetters(t)) || !strings.HasPrefix(string(got), brand.Name+" "+brand.Version+": ") {
		t.Errorf("the help written to a file is not the plain one:\n%s", got)
	}
}

func TestBannerSwitch(t *testing.T) {
	s := newSandbox(t)
	art := bigLetters(t)

	t.Setenv(brand.Env("BANNER"), "1")
	code, out, _ := s.run("", "help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{art, brand.Tagline, brand.Promise, "v" + brand.Version, "\nUsage: " + brand.Name + " <command>", "  top "} {
		if !strings.Contains(out, want) {
			t.Errorf("with the banner asked for, the help lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, brand.Name+" "+brand.Version+": ") {
		t.Errorf("the plain first line and the banner both printed:\n%s", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("colour codes written to something that is not a terminal:\n%s", out)
	}

	t.Setenv(brand.Env("BANNER"), "0")
	if _, out, _ := s.run("", "help"); strings.Contains(out, art) {
		t.Errorf("the banner printed although it is turned off:\n%s", out)
	}
}

// Whatever reads a program's output must never get the banner: not the
// version, not a hook (an agent tool parses what a hook prints), not an
// unknown command's message, even with the banner forced on.
func TestOnlyTheHelpAndTheStartShowTheBanner(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	t.Setenv(brand.Env("BANNER"), "1")
	t.Setenv(brand.Env("DISABLE"), "1")
	art := bigLetters(t)
	hookInput := `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"npm test"},"session_id":"s1","cwd":"."}`
	for _, c := range []struct {
		input string
		args  []string
	}{
		{"", []string{"version"}},
		{"", []string{"no-such-command"}},
		{"", []string{"up"}},
		{"", []string{"demo", "--json", "--agents", "99"}},
		{hookInput, []string{"hook", "pre-tool-use"}},
		{hookInput, []string{"hook", "post-tool-use"}},
		{hookInput, []string{"hook", "session-start"}},
		{"", []string{"statusline"}},
		{"", []string{"capacity", "--json"}},
	} {
		_, out, errOut := s.run(c.input, c.args...)
		if strings.Contains(out, art) || strings.Contains(errOut, art) {
			t.Errorf("%v printed the banner:\nstdout:\n%s\nstderr:\n%s", c.args, out, errOut)
		}
	}
}
