package setup

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

const isWindows = runtime.GOOS == "windows"

// Tool is an agent tool found on this machine.
type Tool struct {
	Name  string
	Found string // what gave it away: a program on PATH or a settings folder
	Hooks bool   // setup can wire hooks into it
}

type probe struct {
	name string
	bins []string // program names looked up on PATH
	dirs []string // settings folders under the home directory
}

// probes are the tools setup looks for. Finding one only changes what setup
// prints: every tool is watched and governed by its processes whether or not
// it is listed here.
var probes = []probe{
	{"Claude Code", []string{"claude"}, []string{".claude"}},
	{"Codex CLI", []string{"codex"}, []string{".codex"}},
	{"Gemini CLI", []string{"gemini"}, []string{".gemini"}},
	{"Cursor", []string{"cursor", "cursor-agent"}, []string{".cursor"}},
	{"Windsurf", []string{"windsurf"}, []string{".codeium/windsurf"}},
	{"VS Code", []string{"code", "code-insiders", "codium"}, []string{".vscode"}},
	{"Antigravity", []string{"antigravity"}, []string{".antigravity"}},
	{"Zed", []string{"zed"}, []string{".config/zed"}},
	{"Kiro", []string{"kiro"}, []string{".kiro"}},
	{"OpenCode", []string{"opencode"}, []string{".config/opencode"}},
	{"Aider", []string{"aider"}, nil},
	{"Goose", []string{"goose"}, []string{".config/goose"}},
	{"Amp", []string{"amp"}, []string{".config/amp"}},
	{"Droid", []string{"droid"}, []string{".factory"}},
	{"Copilot CLI", []string{"copilot"}, []string{".copilot"}},
	{"Qwen Code", []string{"qwen"}, []string{".qwen"}},
	{"Pi", []string{"pi"}, []string{".pi"}},
}

// Discover lists the agent tools installed for this user. look is
// exec.LookPath; home is the user's home directory.
func Discover(home string, look func(string) (string, error)) []Tool {
	var out []Tool
	for _, p := range probes {
		found := ""
		for _, b := range p.bins {
			if path, err := look(b); err == nil {
				found = path
				break
			}
		}
		if found == "" && home != "" {
			for _, d := range p.dirs {
				dir := filepath.Join(home, filepath.FromSlash(d))
				if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
					found = dir
					break
				}
			}
		}
		if found != "" {
			out = append(out, Tool{Name: p.name, Found: found, Hooks: p.name == "Claude Code"})
		}
	}
	return out
}

// ClaudeSettings is the user-level Claude Code settings file.
func ClaudeSettings(home string) string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json")
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// ProjectSettings is the per-project Claude Code settings file that is not
// shared with the team.
func ProjectSettings(dir string) string {
	return filepath.Join(dir, ".claude", "settings.local.json")
}

// HookExe is the form of a program path written into hooks: absolute, with
// forward slashes, which Windows accepts and JSON does not have to escape.
func HookExe(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	return filepath.ToSlash(path)
}

// EveryChat is what an agent is told at the start of every chat when its user
// chose that at setup (`setup --every-chat`): that this program is here, and
// to ask before a swarm whether to use it. Claude Code gets it from a hook;
// other tools read it from their rules file (see RulesBlock).
func EveryChat() string {
	n := brand.Name
	return strings.Join([]string{
		"`" + n + "` is installed on this computer. It lets several AI agents work at the same time without filling up the memory: heavy commands (builds, tests, installs, browsers) take turns, and it says how many agents fit right now.",
		"",
		"When the user asks for a swarm, for several agents or subagents at once, or for work to be done in parallel, ask them one short question before you start: \"Use " + n + " for this?\"",
		"",
		"- If they say yes: run `" + n + " capacity` and start at most that many agents at once. Run it again before each further wave. Heavy commands wait their turn without you doing anything.",
		"- If they say no: run `" + n + " chat off`, then do the work in parallel as they asked. It leaves this chat alone from then on (`" + n + " chat on` turns it back on).",
		"",
		"Ask once in a chat, and only when they want parallel work. Do not ask again after they have answered, and do not bring it up for ordinary work.",
	}, "\n")
}

// Rules is the text for AGENTS.md, CLAUDE.md, GEMINI.md or any other rules
// file an agent tool reads. It asks; the governor is what enforces.
func Rules() string {
	n := brand.Name
	return strings.Join([]string{
		"## Heavy commands on this machine (" + n + ")",
		"",
		"Several AI agents share this computer. `" + n + "` keeps it responsive by letting heavy commands take turns.",
		"",
		"- Run builds, tests, installs and browsers through the queue: `" + n + " run -- <command>`.",
		"- Before starting subagents or parallel workers, run `" + n + " capacity --json` and start at most that many. Check again before each new wave.",
		"- Never start a dev server or a watcher and leave it running. Stop what you started before you finish.",
		"",
	}, "\n")
}
