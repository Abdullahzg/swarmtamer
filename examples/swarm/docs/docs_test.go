package docs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"unicode"
)

// readLines returns the lines of a file in the project root. It fails the
// test if the file is missing.
func readLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("cannot read %s: %v", name, err)
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
}

// isFence reports whether the line opens or closes a fenced code block.
func isFence(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "```")
}

// hasHeading reports whether one of the lines, outside fenced code blocks,
// is exactly the heading.
func hasHeading(lines []string, heading string) bool {
	inFence := false
	for _, line := range lines {
		switch {
		case isFence(line):
			inFence = !inFence
		case !inFence && strings.TrimSpace(line) == heading:
			return true
		}
	}
	return false
}

// wordCount counts the words of s that have at least one letter.
func wordCount(s string) int {
	n := 0
	for _, word := range strings.Fields(s) {
		if strings.IndexFunc(word, unicode.IsLetter) >= 0 {
			n++
		}
	}
	return n
}

func TestReadmeHeadings(t *testing.T) {
	lines := readLines(t, "README.md")
	for _, heading := range []string{"# money", "## Install", "## Usage", "## Rounding"} {
		if !hasHeading(lines, heading) {
			t.Errorf("README.md has no line that is exactly %q", heading)
		}
	}
}

func TestReadmeGoExample(t *testing.T) {
	inFence := false
	for _, line := range readLines(t, "README.md") {
		if !isFence(line) {
			continue
		}
		if !inFence && strings.HasPrefix(strings.TrimSpace(line), "```go") {
			return
		}
		inFence = !inFence
	}
	t.Errorf("README.md has no fenced code block that opens with ```go")
}

func TestReadmeLength(t *testing.T) {
	text := strings.Join(readLines(t, "README.md"), "\n")
	if n := len(strings.Fields(text)); n < 120 {
		t.Errorf("README.md has %d words, want at least 120", n)
	}
}

func TestAPIHeading(t *testing.T) {
	if !hasHeading(readLines(t, "API.md"), "# API") {
		t.Errorf("API.md has no line that is exactly %q", "# API")
	}
}

// exported returns the exported identifiers of package money: its types,
// functions, constants and variables by name, its methods as "Type.Method".
func exported(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "money/money.go", nil, 0)
	if err != nil {
		t.Fatalf("cannot parse money/money.go: %v", err)
	}
	var names []string
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() {
				continue
			}
			if d.Recv == nil {
				names = append(names, d.Name.Name)
				continue
			}
			recv := d.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			if id, ok := recv.(*ast.Ident); ok && id.IsExported() {
				names = append(names, id.Name+"."+d.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.IsExported() {
						names = append(names, s.Name.Name)
					}
				case *ast.ValueSpec:
					for _, id := range s.Names {
						if id.IsExported() {
							names = append(names, id.Name)
						}
					}
				}
			}
		}
	}
	return names
}

// documented reports whether one of the lines has the name alone in
// backticks, followed on the same line by at least three words. A method
// "Type.Method" may also be written as just "Method".
func documented(lines []string, name string) bool {
	accepted := []string{name}
	if _, method, ok := strings.Cut(name, "."); ok {
		accepted = append(accepted, method)
	}
	for _, line := range lines {
		// The odd parts are the texts inside backticks.
		parts := strings.Split(line, "`")
		for i := 1; i+1 < len(parts); i += 2 {
			for _, want := range accepted {
				if strings.TrimSpace(parts[i]) == want && wordCount(strings.Join(parts[i+1:], " ")) >= 3 {
					return true
				}
			}
		}
	}
	return false
}

func TestAPIDocumentsEveryExportedIdentifier(t *testing.T) {
	lines := readLines(t, "API.md")
	names := exported(t)
	if len(names) == 0 {
		t.Fatalf("found no exported identifiers in money/money.go")
	}
	for _, name := range names {
		if !documented(lines, name) {
			t.Errorf("API.md does not document %s: it needs a line with `%s` in backticks, "+
				"followed on the same line by at least three words", name, name)
		}
	}
}
