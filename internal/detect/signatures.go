// Package detect finds agent roots in the process table, builds their trees
// with sticky membership, and assigns every member a category.
package detect

import (
	"regexp"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// Kind is the sort of agent tool.
type Kind string

const (
	KindCLI     Kind = "cli"
	KindDesktop Kind = "desktop"
	KindIDE     Kind = "ide"
	KindObserve Kind = "observe" // shown, never governed (local model runners, the WSL VM)
	KindSim     Kind = "sim"     // simulated agents used by tests and the demo
	KindAdopted Kind = "adopted" // tracked by `adopt` or `launch`
)

// Category of a tree member. Only job, browser and work are acted on by default.
type Category string

const (
	CatRoot    Category = "root"
	CatHarness Category = "harness"
	CatMCP     Category = "mcp"
	CatLSP     Category = "lsp"
	CatBrowser Category = "browser"
	CatJob     Category = "job"
	CatWork    Category = "work"
)

// Signature recognises the root process of one agent tool.
type Signature struct {
	Name string
	Kind Kind
	// Exe lists lower-case executable names without ".exe". A trailing "*"
	// makes it a prefix. Empty means any executable (use PathAny or Cmd).
	Exe []string
	// PathAny: the normalised path (lower case, forward slashes) must contain one.
	PathAny []string
	// PathNone: the normalised path must contain none.
	PathNone []string
	// Cmd must match the command line when set.
	Cmd *regexp.Regexp
	// CmdNone must not match (used to skip Electron helper processes).
	CmdNone *regexp.Regexp
	// Verified is true when the signature was captured from a real install.
	Verified bool
}

type normProc struct {
	exe  string // base name of the path, lower case, no .exe
	name string // process name, lower case, no .exe
	path string // lower case, forward slashes
	cmd  string
}

func normalize(p *sample.Proc) normProc {
	path := strings.ToLower(strings.ReplaceAll(p.Path, `\`, "/"))
	name := strings.TrimSuffix(strings.ToLower(p.Name), ".exe")
	exe := name
	if path != "" {
		exe = path
		if i := strings.LastIndexByte(exe, '/'); i >= 0 {
			exe = exe[i+1:]
		}
		exe = strings.TrimSuffix(exe, ".exe")
	}
	return normProc{exe: exe, name: name, path: path, cmd: p.Cmdline}
}

func nameMatches(pat, s string) bool {
	if strings.HasSuffix(pat, "*") {
		return strings.HasPrefix(s, pat[:len(pat)-1])
	}
	return pat == s
}

// Match reports whether the process is a root of this signature.
func (s *Signature) Match(n normProc) bool {
	if len(s.Exe) > 0 {
		ok := false
		for _, e := range s.Exe {
			if nameMatches(e, n.exe) || nameMatches(e, n.name) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(s.PathAny) > 0 {
		ok := false
		for _, x := range s.PathAny {
			if strings.Contains(n.path, x) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, x := range s.PathNone {
		if strings.Contains(n.path, x) {
			return false
		}
	}
	if s.Cmd != nil && !s.Cmd.MatchString(n.cmd) {
		return false
	}
	if s.CmdNone != nil && s.CmdNone.MatchString(n.cmd) {
		return false
	}
	return true
}

var (
	// Electron and Chromium helper processes carry --type=<kind>.
	reHelper = regexp.MustCompile(`--type=[a-z]`)

	claudeDesktopPaths = []string{"/windowsapps/claude_", "/anthropicclaude/", "/claude.app/contents/macos/", "/programs/claude/claude.exe"}
	storeAppPaths      = []string{"/windowsapps/", ".app/contents/"}
	interp             = []string{"node", "bun", "deno"}
	py                 = []string{"python*", "py", "uv", "pipx"}
)

func re(s string) *regexp.Regexp { return regexp.MustCompile("(?i)" + s) }

// Builtin returns the built-in signature table. Entries with Verified were
// captured on a real machine (see test/fixtures/signatures); the rest are best
// guesses and are labelled "unverified signature" in the README.
func Builtin() []Signature {
	return []Signature{
		// Claude. The desktop app, the CLI and the VS Code extension binary all
		// use the executable name "claude": tell them apart by path.
		{Name: "claude-desktop", Kind: KindDesktop, Exe: []string{"claude"}, PathAny: claudeDesktopPaths, CmdNone: reHelper, Verified: true},
		{Name: "claude-code", Kind: KindCLI, Exe: []string{"claude"}, PathNone: claudeDesktopPaths, CmdNone: reHelper, Verified: true},
		{Name: "claude-code", Kind: KindCLI, PathAny: []string{"/claude/versions/"}},
		{Name: "claude-code", Kind: KindCLI, Exe: interp, Cmd: re(`@anthropic-ai[\\/]claude-code`)},

		{Name: "chatgpt-desktop", Kind: KindDesktop, Exe: []string{"chatgpt"}, CmdNone: reHelper},
		{Name: "codex-app", Kind: KindDesktop, Exe: []string{"codex"}, PathAny: storeAppPaths, CmdNone: reHelper},
		{Name: "codex", Kind: KindCLI, Exe: []string{"codex"}, PathNone: storeAppPaths},
		{Name: "codex", Kind: KindCLI, Exe: interp, Cmd: re(`@openai[\\/]codex`)},

		{Name: "gemini", Kind: KindCLI, Exe: []string{"gemini"}},
		{Name: "gemini", Kind: KindCLI, Exe: interp, Cmd: re(`@google[\\/]gemini-cli|[\\/]gemini-cli[\\/]`)},

		{Name: "antigravity", Kind: KindIDE, Exe: []string{"antigravity"}, CmdNone: reHelper},
		{Name: "cursor", Kind: KindIDE, Exe: []string{"cursor"}, CmdNone: reHelper},
		{Name: "cursor-agent", Kind: KindCLI, Exe: []string{"cursor-agent"}},
		{Name: "windsurf", Kind: KindIDE, Exe: []string{"windsurf"}, CmdNone: reHelper},
		{Name: "vscode", Kind: KindIDE, Exe: []string{"code", "code - insiders", "code-insiders", "codium", "vscodium"}, CmdNone: reHelper, Verified: true},
		{Name: "zed", Kind: KindIDE, Exe: []string{"zed", "zed-editor"}},
		{Name: "kiro", Kind: KindIDE, Exe: []string{"kiro"}, CmdNone: reHelper},

		{Name: "opencode", Kind: KindCLI, Exe: []string{"opencode"}},
		{Name: "opencode", Kind: KindCLI, Exe: interp, Cmd: re(`[\\/]opencode(-ai)?[\\/]`)},
		{Name: "aider", Kind: KindCLI, Exe: []string{"aider"}},
		{Name: "aider", Kind: KindCLI, Exe: py, Cmd: re(`(^|[\\/\s"])aider(\.exe)?("|\s|$)|-m\s+aider\b`)},
		{Name: "goose", Kind: KindCLI, Exe: []string{"goose"}},
		{Name: "amp", Kind: KindCLI, Exe: []string{"amp"}},
		{Name: "amp", Kind: KindCLI, Exe: interp, Cmd: re(`@sourcegraph[\\/]amp`)},
		{Name: "droid", Kind: KindCLI, Exe: []string{"droid"}},
		{Name: "copilot-cli", Kind: KindCLI, Exe: []string{"copilot"}},
		{Name: "copilot-cli", Kind: KindCLI, Exe: interp, Cmd: re(`@github[\\/]copilot`)},
		{Name: "qwen-code", Kind: KindCLI, Exe: []string{"qwen"}},
		{Name: "qwen-code", Kind: KindCLI, Exe: interp, Cmd: re(`@qwen-code[\\/]qwen-code`)},
		{Name: "pi", Kind: KindCLI, Exe: []string{"pi"}, PathAny: []string{"/npm/", "/.bun/", "/node_modules/", "/.pi/"}},
		{Name: "pi", Kind: KindCLI, Exe: interp, Cmd: re(`pi-coding-agent`)},

		// Observe only: shown, never governed.
		{Name: "ollama", Kind: KindObserve, Exe: []string{"ollama", "ollama app", "ollama_llama_server"}},
		{Name: "lm-studio", Kind: KindObserve, Exe: []string{"lm studio", "lm-studio", "lms"}},
		{Name: "llama.cpp", Kind: KindObserve, Exe: []string{"llama-server", "llama-cli", "llama-cpp-server"}},
		{Name: "koboldcpp", Kind: KindObserve, Exe: []string{"koboldcpp*"}},
		{Name: "localai", Kind: KindObserve, Exe: []string{"local-ai", "localai"}},
		{Name: "wsl-vm", Kind: KindObserve, Exe: []string{"vmmemwsl", "vmmem"}},

		// Simulated agents (tests and `demo`).
		{Name: "sim-agent", Kind: KindSim, Exe: []string{brand.SimName}, Cmd: re(`(^|\s|")agent(\s|$)`), Verified: true},
		{Name: "sim-agent", Kind: KindSim, Exe: []string{brand.Name}, Cmd: re(`\s__sim\s+agent(\s|$)`), Verified: true},
	}
}

var (
	reLSP = re(`tsserver|typescript-language-server|pyright|pylsp|pylance|rust-analyzer|gopls|clangd|jdtls|omnisharp|lua-language-server|language[-_]?server|languageserver|vscode-(json|css|html|eslint)-language|eslintserver|ruff(\.exe)?"?\s+server|server-node\.js`)
	reMCP = re(`modelcontextprotocol|mcp[-_]server|server[-_]mcp|[-_/\\@.]mcp([-_/\\.@"\s]|$)|(^|[\s"])mcp(\.exe)?([\s"]|$)|fastmcp`)
	// Browsers count only when driven by automation.
	browserExes  = map[string]bool{"chrome": true, "msedge": true, "chromium": true, "chromium-browser": true, "firefox": true, "brave": true, "headless_shell": true, "chrome-headless-shell": true, "webkit": true, "msedgewebview2": false}
	reAutomation = re(`--headless|--remote-debugging|ms-playwright|puppeteer|--enable-automation|playwright|--test-type|cypress`)
)

func isLSP(n normProc) bool { return reLSP.MatchString(n.cmd) || reLSP.MatchString(n.exe) }
func isMCP(n normProc) bool { return reMCP.MatchString(n.cmd) }
func isBrowser(n normProc) bool {
	return browserExes[n.exe] && (reAutomation.MatchString(n.cmd) || reAutomation.MatchString(n.path))
}
