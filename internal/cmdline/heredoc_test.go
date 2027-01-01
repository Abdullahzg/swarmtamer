package cmdline

import (
	"strings"
	"testing"
)

// An agent often writes a file with a here-document and runs its tests in the
// same command. The text of the here-document is what the file gets: it is
// not a list of commands, and no word of it names what the agent is doing.
// The commands below are the ones real Claude Code sessions ran (shortened).
func TestAHeredocsTextIsNotReadAsCommands(t *testing.T) {
	cases := []struct{ in, simple, main string }{
		{"cat > store/store.go <<'EOF'\n// Package store is an in-memory todo store.\npackage store\n\nimport (\n\t\"errors\"\n)\n\n" +
			"func limit() int64 { return 1<<20 }\nEOF\ngo test ./store/",
			"cat | go test ./store/", "go test ./store/"},
		// Two here-documents, one of them fed to a program, then more commands.
		{"cat > report/report.go.new <<'EOF'\nEOF\nrm report/report.go.new\npython - <<'EOF'\np='report/report.go'\nimport io\n" +
			"s=open(p).read()\nEOF\ngofmt -l report; go test ./...",
			"cat | rm report/report.go.new | python - | gofmt -l report | go test ./...", "rm report/report.go.new"},
		// After cd, and with other commands on the last line.
		{"cd \"/c/Users/u/code/todo-api\" && cat > new.py <<'EOF'\nimport io\nbody='''func New(s Store) http.Handler {\n'''\nEOF\n" +
			"python -I new.py; rm new.py; go test ./api/",
			"cd /c/Users/u/code/todo-api | cat | python -I new.py | rm new.py | go test ./api/", "python -I new.py"},
		// A file of prose that talks about commands does not run them.
		{"cat > README.md <<'EOF'\n# money\n\nRun the package's tests with:\n\n    go test ./...\n\nnpm run build is not needed.\nEOF",
			"cat", "cat"},
		// The other ways to write the end word.
		{"cat > a.txt <<\"END\"\nnpm test\nEND\nmake build", "cat | make build", "make build"},
		{"cat > a.txt <<END\nnpm test\nEND\nmake build", "cat | make build", "make build"},
		{"cat > a.txt <<-END\n\tnpm test\n\tEND\nmake build", "cat | make build", "make build"},
		{"cat <<EOF > a.txt && make build\nnpm test\nEOF\ncargo build", "cat | make build | cargo build", "make build"},
		// Two on one line are read one after the other.
		{"cat <<A <<B\nnpm test\nA\ncargo test\nB\nmake build", "cat | make build", "make build"},
		// A here-document that never ends takes the rest.
		{"cat > a.txt <<'EOF'\nnpm test\ncargo build", "cat", "cat"},
		// A shell that is fed a here-document runs it: those are commands.
		{"bash <<'EOF'\nnpm run build\nEOF", "bash | npm run build | EOF", "bash"},
		// A here-string and a shift are no here-documents.
		{"grep -c x <<< \"$text\"\ngo test ./...", "grep -c x | go test ./...", "go test ./..."},
		{"let n=1<<3\ngo build ./...", "let n=1 | go build ./...", "go build ./..."},
	}
	for _, c := range cases {
		var got []string
		for _, argv := range Simple(c.in) {
			got = append(got, strings.Join(argv, " "))
		}
		if s := strings.Join(got, " | "); s != c.simple {
			t.Errorf("Simple(%q)\n got  %q\n want %q", c.in, s, c.simple)
		}
		if m := strings.Join(Main(c.in), " "); m != c.main {
			t.Errorf("Main(%q) = %q, want %q", c.in, m, c.main)
		}
	}
}
