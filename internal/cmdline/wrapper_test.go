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

// A shell script that is only plumbing (a harness reading the user's shell
// set-up at the start of a session, say) is named by its shell, never by a
// word of the plumbing: "bash" says more than "source" or "declare".
func TestMainNamesAScriptOfOnlyPlumbingByItsShell(t *testing.T) {
	snapshot := `"C:\Program Files\Git\bin\bash.exe" -c -l "SNAPSHOT_FILE=/c/Users/u/.claude/shell-snapshots/snapshot-bash-1.sh; ` +
		`source /c/Users/u/.bashrc < /dev/null; echo '# Snapshot file' >| $SNAPSHOT_FILE; declare -f > /dev/null 2>&1; ` +
		`declare -F | cut -d' ' -f3 | grep -vE '^_' | while read func; do encoded=$(declare -f $func | base64); echo $encoded >> $SNAPSHOT_FILE; done; ` +
		`shopt -p | head -n 1000 >> $SNAPSHOT_FILE; set -o | grep on | awk '{print $1}' >> $SNAPSHOT_FILE; ` +
		`alias | sed 's/^alias //g' | head -n 1000 >> $SNAPSHOT_FILE; export PATH=/usr/bin"`
	cases := map[string]string{
		snapshot:                           `C:\Program Files\Git\bin\bash.exe`,
		`bash -c "cd /repo && echo done"`:  "bash",
		`sh -c "export A=1; unset B"`:      "sh",
		`bash -c "cd /repo && next build"`: "next build", // a telling command inside is still the answer
		"cd /tmp":                          "cd /tmp",    // no shell around it: as before
	}
	for in, want := range cases {
		if got := strings.Join(Main(in), " "); got != want {
			t.Errorf("Main(%q) = %q, want %q", in, got, want)
		}
	}
}
