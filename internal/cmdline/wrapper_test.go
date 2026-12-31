package cmdline

import (
	"strings"
	"testing"
)

// The shell command an agent harness really starts is its own scaffolding
// around the command it was asked to run. These are the forms Claude Code
// uses (the first one was read from a running process on Windows; the user
// name and the file names are made up). What a view shows, and what the
// classifier looks at, must be the command inside, not the scaffolding.
func claudeBashWrapper(cmd string) string {
	cmd = strings.ReplaceAll(cmd, `"`, `\"`) // as the command line of the process has it
	return `"C:\Program Files\Git\bin\..\usr\bin\bash.exe" -c "source /c/Users/u/.claude/shell-snapshots/snapshot-bash-abc123.sh 2>/dev/null || true ` +
		`&& export TEMP='C:\Users\u\AppData\Local\Temp' TMP='C:\Users\u\AppData\Local\Temp' ` +
		`&& \builtin shopt -u extglob failglob 2>/dev/null || true ` +
		`&& { \builtin unalias -- 'which'; \builtin unset -f -- 'which'; } >/dev/null 2>&1 || true ` +
		`&& _cc_keep=/c/Users/u/AppData && { eval '` + cmd + `' < /dev/null; } ` +
		`&& { case ${PWD-} in /?|/?/*|//*) false;; esac && pwd -PW 2>/dev/null >| /c/Users/u/AppData/Local/Temp/claude-69a7-cwd || pwd -P >| /c/Users/u/AppData/Local/Temp/claude-69a7-cwd; }"`
}

func claudeZshWrapper(cmd string) string {
	cmd = strings.ReplaceAll(cmd, `"`, `\"`)
	return `/bin/zsh -c -l "source /Users/u/.claude/shell-snapshots/snapshot-zsh-1.sh && setopt NO_EXTENDED_GLOB 2>/dev/null || true && eval '` + cmd +
		`' \< /dev/null && pwd -P >| /tmp/claude-1a2b-cwd"`
}

func TestMainSeesThroughAnAgentsShellWrapper(t *testing.T) {
	cases := []struct{ cmd, want string }{
		{"go test ./cart/", "go test ./cart/"},
		{"cd web && npm run build", "npm run build"},
		{"go test ./... 2>&1 | head -50", "go test ./..."},
		{`grep -rn "a b" src`, "grep -rn a b src"}, // plumbing alone: still the command, never the scaffolding
		{"ls -la", "ls -la"},
		{"pwd", "pwd"},
	}
	for _, c := range cases {
		for name, wrap := range map[string]func(string) string{"bash on Windows": claudeBashWrapper, "zsh": claudeZshWrapper} {
			if got := strings.Join(Main(wrap(c.cmd)), " "); got != c.want {
				t.Errorf("%s, command %q: Main = %q, want %q", name, c.cmd, got, c.want)
			}
		}
	}
	// An eval whose text is not a command line stays what it was.
	if got := strings.Join(Main(`eval "$(ssh-agent -s)" && npm test`), " "); got != "npm test" {
		t.Errorf("eval with a substitution: Main = %q, want %q", got, "npm test")
	}
}

func TestSegmentsKeepExpansionsAndForcedRedirectionsWhole(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"echo ${HOME} && make", []string{"echo ${HOME}", "make"}},
		{"case ${PWD-} in /tmp) make;; esac", []string{"case ${PWD-} in /tmp", "make", "esac"}},
		{"pwd -P >| /tmp/out && make", []string{"pwd -P", "make"}},
		{"make >|/tmp/out 2>&1 | tee log", []string{"make", "tee log"}},
	}
	for _, c := range cases {
		got := segments(c.in)
		if strings.Join(got, " ## ") != strings.Join(c.want, " ## ") {
			t.Errorf("segments(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}
