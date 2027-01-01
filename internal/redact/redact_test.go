package redact

import (
	"strings"
	"testing"
)

// T-RED-01: tokens, keys and long opaque strings never appear in a view.
//
// The made-up secrets below have the shape of real ones and are put together
// from pieces when the test runs, so that no secret scanner (the one that
// guards a push to GitHub, for one) takes this file for a leak. None of them
// is or ever was a real credential.
func TestScrubRemovesSecrets(t *testing.T) {
	var (
		antKey = "sk-ant-" + "api03-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
		ghTok  = "gh" + "p_16C7e42F292c6912E7710c838347Ae178B4a"
		ghPat  = "github" + "_pat_11ABCDEFG0abcdefghijkl_mnopqrstuvwxyz0123456789ABCDEFGHIJ"
		slack  = "xo" + "xb-123456789012-1234567890123-AbCdEfGhIjKlMnOpQrStUvWx"
		awsKey = "AK" + "IAIOSFODNN7EXAMPLE"
		gKey   = "AI" + "zaSyA-1234567890abcdefghijklmnopqrstuv"
		jwt    = "ey" + "JhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	)
	secrets := []string{
		antKey,
		ghTok,
		ghPat,
		slack,
		awsKey,
		gKey,
		jwt,
		"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"hunter2hunter2",
		"s3cr3tValue",
		"dXNlcjpwYXNzd29yZGFiY2RlZmdoaWprbG1ub3A=",
	}
	lines := []string{
		"curl -H 'Authorization: Bearer " + antKey + "' https://api.example.com",
		"git clone https://user:" + ghTok + "@github.com/o/r.git",
		"GITHUB_TOKEN=" + ghPat + " npm publish",
		"slack-cli --token " + slack + " send",
		"aws configure set aws_access_key_id " + awsKey,
		"node app.js --api-key=" + gKey,
		"mytool --jwt " + jwt,
		"deploy --checksum 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"mysql -u root --password hunter2hunter2 db",
		"DB_PASSWORD=s3cr3tValue ./run.sh",
		"curl -H 'Authorization: Basic dXNlcjpwYXNzd29yZGFiY2RlZmdoaWprbG1ub3A=' https://x",
		"powershell -EncodedCommand JABhACAAPQAgACcAaABpACcAOwAgAFcAcgBpAHQAZQAtAEgAbwBzAHQAIAAkAGEA",
	}
	for _, line := range lines {
		for _, out := range []string{Scrub(line), Short(line)} {
			for _, s := range secrets {
				if strings.Contains(out, s) {
					t.Errorf("secret %q survived in %q (from %q)", s, out, line)
				}
			}
			if strings.Contains(out, "JABhACAAPQAgACcAaABpACcA") {
				t.Errorf("encoded command survived in %q", out)
			}
		}
	}
}

func TestScrubKeepsOrdinaryText(t *testing.T) {
	keep := []string{
		"npm test",
		"cargo build --release",
		"~/src/my-very-long-project-name-with-many-words",
		".../eab1bf9c-a9bb-4798-a84a-63f0f5a707ed/scratch-2026-12-29-a66ab9",
		"python -m pytest tests/unit/test_authentication_module.py",
		"internationalization",
		"C:/Users/u/AppData/Local/Programs/Microsoft VS Code/Code.exe",
	}
	for _, s := range keep {
		if got := Scrub(s); got != s {
			t.Errorf("Scrub changed harmless text:\n in  %q\n out %q", s, got)
		}
	}
}

func TestShort(t *testing.T) {
	cases := map[string]string{
		"npm test":                 "npm test",
		"npm run build -- --watch": "npm run",
		`"C:\Program Files\nodejs\node.exe" "C:\Program Files\nodejs\node_modules\npm\bin\npm-cli.js" test`: "npm test",
		"cargo build --release":                                               "cargo build",
		"cd web && npm test":                                                  "npm test",
		"FOO=bar BAZ=1 pytest -x tests/":                                      "pytest",
		`bash -c "cd /repo && next build"`:                                    "next build",
		`cmd.exe /d /s /c "npm run lint"`:                                     "npm run",
		"python -m pytest -q":                                                 "pytest",
		"python3 manage.py runserver":                                         "manage runserver",
		"npx -y @modelcontextprotocol/server-filesystem /repo":                "npx server-filesystem",
		"go test ./...":                                                       "go test",
		"/usr/bin/git status --short":                                         "git status",
		"claude -p 'write a haiku about secrets'":                             "claude",
		"node --max-old-space-size=4096 ./node_modules/.bin/jest --runInBand": "jest",
		"powershell.exe -NoProfile -NonInteractive -NoLogo -EncodedCommand JABhACAAPQAgACcAaABpACcAOwA=": "powershell",
		`C:\WINDOWS\System32\cmd.exe /q /d /s /c ""C:\WINDOWS\System32\chcp.com" 65001 >nul & "C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "$__claudeCodeScript = $env:CLAUDE_CODE_SHELL_LAUNCHER_SCRIPT; $env:CLAUDE_CODE_SHELL_LAUNCHER_SCRIPT = $null; & ([scriptblock]::Create($__claudeCodeScript))""`: "powershell",
		// What Claude Code's shell tool really starts: its scaffolding around the command.
		`"C:\Program Files\Git\bin\..\usr\bin\bash.exe" -c "source /c/Users/u/.claude/shell-snapshots/snapshot-bash-abc123.sh 2>/dev/null || true && export TEMP='C:\Users\u\AppData\Local\Temp' && \builtin shopt -u extglob failglob 2>/dev/null || true && { \builtin unalias -- 'which'; \builtin unset -f -- 'which'; } >/dev/null 2>&1 || true && _cc_keep=/c/Users/u/AppData && { eval 'go test ./cart/' < /dev/null; } && { case ${PWD-} in /?|/?/*|//*) false;; esac && pwd -PW 2>/dev/null >| /c/Users/u/AppData/Local/Temp/claude-69a7-cwd || pwd -P >| /c/Users/u/AppData/Local/Temp/claude-69a7-cwd; }"`: "go test",
		"": "",
	}
	for in, want := range cases {
		if got := Short(in); got != want {
			t.Errorf("Short(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPath(t *testing.T) {
	if got := Path(`C:\Users\u\src\web`, `C:\Users\u`); got != "~/src/web" {
		t.Errorf("got %q", got)
	}
	if got := Path("/home/u/a/b/c/d", "/home/u"); got != ".../c/d" {
		t.Errorf("got %q", got)
	}
	if got := Path("", "/home/u"); got != "-" {
		t.Errorf("got %q", got)
	}
}

// ShortWords is Short for a command that is already split into words: the one
// a classifier picked out of a longer command line.
func TestShortWords(t *testing.T) {
	cases := []struct {
		words []string
		want  string
	}{
		{[]string{"go", "test", "./..."}, "go test"},
		{[]string{"/usr/bin/npm", "run", "build", "--", "--mode", "production"}, "npm run"},
		{[]string{"python", "-m", "pytest", "-x"}, "pytest"},
		{nil, ""},
	}
	for _, c := range cases {
		if got := ShortWords(c.words); got != c.want {
			t.Errorf("ShortWords(%q) = %q, want %q", c.words, got, c.want)
		}
	}
}
