package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// A rules file is the file an agent tool reads at the start of every session,
// whatever the project: AGENTS.md in the tool's own folder, GEMINI.md and so
// on. Claude Code is told by a hook; for the tools below, `setup
// --every-chat` puts a marked block into that file, and `uninstall` (or
// `setup --no-every-chat`) takes it out again.
//
// The places are the ones each tool's own documentation gives for its
// user-level instructions. A file is only written where the tool's folder is
// already there, so nothing is created for a tool that is not in use.
type rulesTarget struct {
	tool string
	env  string // a variable that names the folder instead, "" if there is none
	dir  string // the tool's folder, under the home directory
	file string // the file inside it
}

var rulesTargets = []rulesTarget{
	{"Codex CLI", "CODEX_HOME", ".codex", "AGENTS.md"},
	{"Gemini CLI", "", ".gemini", "GEMINI.md"}, // Antigravity reads the same file
	{"Copilot CLI", "COPILOT_HOME", ".copilot", "copilot-instructions.md"},
	{"Qwen Code", "QWEN_HOME", ".qwen", "QWEN.md"},
	{"OpenCode", "", ".config/opencode", "AGENTS.md"},
	{"Amp", "", ".config/amp", "AGENTS.md"},
	{"Kiro", "", ".kiro", "steering/AGENTS.md"},
	{"Pi", "PI_CODING_AGENT_DIR", ".pi/agent", "AGENTS.md"},
}

// RulesFile is one rules file setup may write.
type RulesFile struct {
	Tool string
	Path string
}

// RulesFiles lists the rules files of the agent tools whose folder exists
// for this user.
func RulesFiles(home string) []RulesFile {
	var out []RulesFile
	for _, t := range rulesTargets {
		dir := ""
		switch {
		case t.env != "" && os.Getenv(t.env) != "":
			dir = os.Getenv(t.env)
		case t.tool == "Gemini CLI" && os.Getenv("GEMINI_CLI_HOME") != "":
			dir = filepath.Join(os.Getenv("GEMINI_CLI_HOME"), ".gemini")
		case home != "":
			dir = filepath.Join(home, filepath.FromSlash(t.dir))
		}
		if fi, err := os.Stat(dir); dir == "" || err != nil || !fi.IsDir() {
			continue
		}
		out = append(out, RulesFile{Tool: t.tool, Path: filepath.Join(dir, filepath.FromSlash(t.file))})
	}
	return out
}

// The block is fenced by two comment lines, so it can be found and taken out
// again whatever else is in the file.
var (
	rulesBegin = "<!-- " + brand.Name + ":begin (added by `" + brand.Name + " setup --every-chat`; `" + brand.Name + " uninstall` takes it out) -->"
	rulesEnd   = "<!-- " + brand.Name + ":end -->"
	beginMark  = "<!-- " + brand.Name + ":begin"
)

// RulesBlock is the block as it is written, with nl as the line ending.
func RulesBlock(nl string) string {
	lines := []string{rulesBegin, "## " + brand.Name, ""}
	lines = append(lines, strings.Split(EveryChat(), "\n")...)
	lines = append(lines, rulesEnd)
	return strings.Join(lines, nl) + nl
}

// findRules returns where our block starts and ends in a rules file (the end
// is just after its last line ending), or ok false.
func findRules(src []byte) (start, end int, ok bool) {
	start = bytes.Index(src, []byte(beginMark))
	if start < 0 || (start > 0 && src[start-1] != '\n') {
		return 0, 0, false
	}
	i := bytes.Index(src[start:], []byte(rulesEnd))
	if i < 0 {
		return 0, 0, false
	}
	end = start + i + len(rulesEnd)
	if bytes.HasPrefix(src[end:], []byte("\r\n")) {
		end += 2
	} else if bytes.HasPrefix(src[end:], []byte("\n")) {
		end++
	}
	return start, end, true
}

// HasRules reports whether a rules file holds our block.
func HasRules(src []byte) bool {
	_, _, ok := findRules(src)
	return ok
}

func lineEnding(src []byte) string {
	if bytes.Contains(src, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

// MergeRules puts our block into a rules file: at the end, after an empty
// line, or in place of an earlier copy of it. Everything else in the file
// keeps its place and its exact bytes.
func MergeRules(src []byte) (out []byte, changed bool) {
	nl := lineEnding(src)
	block := []byte(RulesBlock(nl))
	if s, e, ok := findRules(src); ok {
		if bytes.Equal(src[s:e], block) {
			return src, false
		}
		return append(append(append([]byte{}, src[:s]...), block...), src[e:]...), true
	}
	out = append([]byte{}, src...)
	switch {
	case len(bytes.TrimSpace(src)) == 0:
	case bytes.HasSuffix(src, []byte("\n")):
		out = append(out, nl...)
	default:
		out = append(out, nl+nl...)
	}
	return append(out, block...), true
}

// RemoveRules takes our block out of a rules file, with the empty line that
// was put before it.
func RemoveRules(src []byte) (out []byte, changed bool) {
	s, e, ok := findRules(src)
	if !ok {
		return src, false
	}
	head := src[:s]
	for _, blank := range []string{"\r\n\r\n", "\n\n"} {
		if bytes.HasSuffix(head, []byte(blank)) {
			head = head[:len(head)-len(blank)/2]
			break
		}
	}
	return append(append([]byte{}, head...), src[e:]...), true
}

// isRulesPath tells a rules file from a Claude Code settings file by its
// name: settings are JSON.
func isRulesPath(path string) bool {
	return !strings.EqualFold(filepath.Ext(path), ".json")
}

// oursIn reports whether a file of either kind holds anything of ours.
func oursIn(path string, src []byte) bool {
	if isRulesPath(path) {
		return HasRules(src)
	}
	return HasOurs(src)
}

// removeFrom takes what is ours out of a file of either kind.
func removeFrom(path string, src []byte) (out []byte, changed bool, err error) {
	if isRulesPath(path) {
		out, changed = RemoveRules(src)
		return out, changed, nil
	}
	return Remove(src)
}

// PlanRules works out what putting our block into a rules file would write.
// It changes nothing.
func PlanRules(tool, path string) Change {
	c := Change{Tool: tool, Path: path, Real: realPath(path)}
	c.Before, c.Existed, c.Err = readIfThere(c.Real)
	if c.Err != nil {
		return c
	}
	c.After, _ = MergeRules(c.Before)
	return c
}
