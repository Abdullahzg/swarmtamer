package setup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// The plugin, the marketplace file and the skill are plain files in the
// repository. These tests keep them in step with the program.

func repoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
}

func TestPluginHooksFileMatchesWhatSetupInstalls(t *testing.T) {
	want := PluginHooks()
	path := filepath.Join("..", "..", "plugin", "hooks", "hooks.json")
	if os.Getenv("SWARMTAMER_WRITE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := repoFile(t, "plugin/hooks/hooks.json"); got != want {
		t.Fatalf("plugin/hooks/hooks.json is out of date; regenerate it with SWARMTAMER_WRITE_GOLDEN=1 go test ./internal/setup/\n--- want\n%s--- got\n%s", want, got)
	}

	// The file is wrapped in a top-level "hooks" key, and covers the same
	// events and matchers as setup, with the same limits.
	var doc struct {
		Hooks map[string][]struct {
			Matcher string           `json:"matcher"`
			Hooks   []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(want), &doc); err != nil {
		t.Fatal(err)
	}
	type key struct{ event, matcher string }
	plugin := map[key]map[string]any{}
	for ev, groups := range doc.Hooks {
		for _, g := range groups {
			if len(g.Hooks) != 1 {
				t.Errorf("%s: %d handlers in one group", ev, len(g.Hooks))
			}
			plugin[key{ev, g.Matcher}] = g.Hooks[0]
		}
	}
	installed := handlers(t, decode(t, mustMerge(t, "", opts)))
	if len(plugin) != len(installed) {
		t.Errorf("the plugin has %d hook groups, setup installs %d", len(plugin), len(installed))
	}
	for k, hs := range installed {
		ev, matcher, _ := strings.Cut(k, "|")
		p := plugin[key{ev, matcher}]
		if p == nil {
			t.Errorf("the plugin has no hook for %s", k)
			continue
		}
		cmd, _ := p["command"].(string)
		arg := hs[0]["args"].([]any)[1].(string)
		if p["type"] != "command" || p["shell"] != "bash" || !strings.HasSuffix(strings.Split(cmd, ";")[0]+";", "swarmtamer hook "+arg+";") && !strings.HasSuffix(cmd, " exec swarmtamer hook "+arg) {
			t.Errorf("%s: plugin handler %v does not run `swarmtamer hook %s`", k, p, arg)
		}
		if !strings.HasPrefix(cmd, "command -v swarmtamer >/dev/null 2>&1 ") {
			t.Errorf("%s: the plugin hook must first check that the program is installed: %q", k, cmd)
		}
		if ev == "SessionStart" {
			// The one hook that speaks when the program is missing.
			if !strings.Contains(cmd, "is not installed") || !strings.Contains(cmd, PluginRepo) || p["async"] != nil {
				t.Errorf("SessionStart should print the install hint and not run in the background: %v", p)
			}
			continue
		}
		if strings.Contains(cmd, "echo") {
			t.Errorf("%s: only SessionStart may print when the program is missing: %q", k, cmd)
		}
		for _, f := range []string{"timeout", "async", "statusMessage"} {
			if p[f] != hs[0][f] {
				t.Errorf("%s: %s is %v in the plugin and %v in setup", k, f, p[f], hs[0][f])
			}
		}
	}
}

func TestPluginAndMarketplaceFiles(t *testing.T) {
	var plugin struct {
		Name, Version, Description string
		Author                     struct{ Name string }
	}
	if err := json.Unmarshal([]byte(repoFile(t, "plugin/.claude-plugin/plugin.json")), &plugin); err != nil {
		t.Fatal(err)
	}
	if plugin.Name != brand.Name || plugin.Version != brand.Version || plugin.Description == "" || plugin.Author.Name == "" {
		t.Errorf("plugin.json: %+v (name and version must match the program: %s %s)", plugin, brand.Name, brand.Version)
	}
	for _, bad := range []string{"claude-", "anthropic-", "anthropics-", "cc-plugin-"} {
		if strings.HasPrefix(plugin.Name, bad) {
			t.Errorf("plugin name %q starts with the reserved prefix %q", plugin.Name, bad)
		}
	}
	var market struct {
		Name    string
		Owner   struct{ Name string }
		Plugins []struct{ Name, Source, Description string }
	}
	if err := json.Unmarshal([]byte(repoFile(t, ".claude-plugin/marketplace.json")), &market); err != nil {
		t.Fatal(err)
	}
	if market.Name == "" || market.Owner.Name == "" || len(market.Plugins) != 1 || market.Plugins[0].Name != plugin.Name || market.Plugins[0].Source != "./plugin" {
		t.Errorf("marketplace.json: %+v", market)
	}
	if cmd := repoFile(t, "plugin/commands/status.md"); !strings.HasPrefix(cmd, "---\ndescription: ") || !strings.Contains(cmd, brand.Name+" top --once --plain") {
		t.Errorf("the status command file is not in the expected shape")
	}
}

func TestSkillIsTheSameInBothPlacesAndSaysTheThreeRules(t *testing.T) {
	skill := repoFile(t, "skills/swarm-safely/SKILL.md")
	if skill != repoFile(t, "plugin/skills/swarm-safely/SKILL.md") {
		t.Errorf("skills/swarm-safely/SKILL.md and the copy inside the plugin differ")
	}
	if !strings.HasPrefix(skill, "---\nname: swarm-safely\ndescription: ") {
		t.Errorf("the skill must start with its name and description")
	}
	for _, want := range []string{brand.Name + " run -- <command>", brand.Name + " capacity --json", "dev server", brand.Env("DISABLE")} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill does not mention %q", want)
		}
	}
	// The short rules text printed by setup says the same three things.
	for _, want := range []string{brand.Name + " run -- <command>", brand.Name + " capacity --json", "dev server"} {
		if !strings.Contains(Rules(), want) {
			t.Errorf("the rules text does not mention %q", want)
		}
	}
}
