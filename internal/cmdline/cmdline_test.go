package cmdline

import (
	"reflect"
	"strings"
	"testing"
)

func join(cmds [][]string) []string {
	var out []string
	for _, c := range cmds {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func TestSimple(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"npm test", []string{"npm test"}},
		{"cd web && npm test", []string{"cd web", "npm test"}},
		{"cd web; npm ci && npm run build", []string{"cd web", "npm ci", "npm run build"}},
		{"FOO=1 BAR=2 pytest -x", []string{"pytest -x"}},
		{"env NODE_ENV=test npx jest", []string{"npx jest"}},
		{"sudo -E make -j8", []string{"make -j8"}},
		{"npm test | tee out.log", []string{"npm test", "tee out.log"}},
		{"npm test 2>&1 | head -50", []string{"npm test", "head -50"}},
		{"cargo build > build.log 2> err.log", []string{"cargo build"}},
		{`bash -c "cd /repo && next build"`, []string{"cd /repo", "next build"}},
		{`bash -lc 'pnpm install && pnpm test'`, []string{"pnpm install", "pnpm test"}},
		{`cmd /c "npm run lint"`, []string{"npm run lint"}},
		{`cmd.exe /d /s /c "npm test && npm run build"`, []string{"npm test", "npm run build"}},
		{`powershell -NoProfile -Command "npm test; npm run build"`, []string{"npm test", "npm run build"}},
		{`pwsh -Command "& 'C:\tools\cargo.exe' build"`, []string{`C:\tools\cargo.exe build`}},
		{`echo "npm test"`, []string{"echo npm test"}},
		{`(cd web && npm test)`, []string{"cd web", "npm test"}},
		{"timeout 300 go test ./...", []string{"go test ./..."}},
		{`$env:CI = "1"; npm test`, []string{"npm test"}},
		{"", nil},
	}
	for _, c := range cases {
		got := join(Simple(c.in))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Simple(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}

func TestMain(t *testing.T) {
	cases := map[string]string{
		"cd web && npm test":                "npm test",
		"echo start; cargo build; echo end": "cargo build",
		"cd /tmp":                           "cd /tmp",
		`cmd /c ""C:\WINDOWS\System32\chcp.com" 65001 >nul & "C:\Program Files\nodejs\npm.cmd" test"`: `C:\Program Files\nodejs\npm.cmd test`,
	}
	for in, want := range cases {
		if got := strings.Join(Main(in), " "); got != want {
			t.Errorf("Main(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBase(t *testing.T) {
	cases := map[string]string{
		`C:\Program Files\nodejs\npm.cmd`: "npm",
		"/usr/local/bin/Cargo":            "cargo",
		"node.EXE":                        "node",
		"pytest":                          "pytest",
	}
	for in, want := range cases {
		if got := Base(in); got != want {
			t.Errorf("Base(%q) = %q, want %q", in, got, want)
		}
	}
}
