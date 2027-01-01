package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/cmdline"
	"github.com/Abdullahzg/swarmtamer/internal/config"
)

// HookOptions says how the Claude Code hooks are written.
type HookOptions struct {
	// Exe is the program the hooks run: the absolute path of our binary, so no
	// shell is started and PATH does not matter.
	Exe string
	// MaxWaitSecs and SpawnWaitSecs are the governor's own limits; the hook
	// timeouts are set a little above them so the hook always answers first.
	MaxWaitSecs   int
	SpawnWaitSecs int
	// EveryChat adds the hook that tells every chat this program is here, so
	// the agent asks before a swarm whether to use it (setup --every-chat).
	EveryChat bool
}

// EveryChatEvent is the hook event name of that note.
const EveryChatEvent = "every-chat"

// ShellTools and SubagentTools are the tool names the gate hooks match.
const (
	ShellTools    = "Bash|PowerShell"
	SubagentTools = "Agent|Task"
)

type hookGroup struct {
	event string
	group ov
}

// hookGroups lists what we add to a Claude Code settings file (spec 5.7).
// Only shell tools and the subagent tool are hooked, so reads and edits pay
// nothing. Each handler runs our program directly (the exec form): no shell
// is started and PATH does not matter.
//
// UserPromptSubmit and Stop say when a turn begins and ends, so the views can
// tell an agent that waits for the model (working) from one that waits for
// its user (idle). Both run in the background and print nothing.
func hookGroups(o HookOptions) []hookGroup {
	return hookGroupsWith(o, func(event string, more ...kv) ov {
		h := ov{{"type", "command"}, {"command", o.Exe}, {"args", []any{"hook", event}}}
		return append(h, more...)
	})
}

func hookGroupsWith(o HookOptions, handler func(event string, more ...kv) ov) []hookGroup {
	group := func(matcher string, h ov) ov {
		g := ov{}
		if matcher != "" {
			g = append(g, kv{"matcher", matcher})
		}
		return append(g, kv{"hooks", []any{h}})
	}
	async := kv{"async", true}
	groups := []hookGroup{{"SessionStart", group("", handler("session-start", async))}}
	if o.EveryChat {
		// Not in the background: what it prints is what the chat is told.
		groups = append(groups, hookGroup{"SessionStart", group("", handler(EveryChatEvent, kv{"timeout", 10}))})
	}
	return append(groups, []hookGroup{
		{"UserPromptSubmit", group("", handler("user-prompt-submit", async))},
		{"PreToolUse", group(ShellTools, handler("pre-tool-use",
			kv{"timeout", o.MaxWaitSecs + 60}, kv{"statusMessage", brand.Name + ": waiting for a free slot"}))},
		{"PreToolUse", group(SubagentTools, handler("pre-tool-use",
			kv{"timeout", o.SpawnWaitSecs + 30}, kv{"statusMessage", brand.Name + ": checking memory before a subagent"}))},
		{"PostToolUse", group(ShellTools, handler("post-tool-use", async))},
		{"PostToolUseFailure", group(ShellTools, handler("post-tool-use-failure", async))},
		{"SubagentStart", group("", handler("subagent-start", async))},
		{"SubagentStop", group("", handler("subagent-stop", async))},
		{"Stop", group("", handler("stop", async))},
		{"SessionEnd", group("", handler("session-end", async))},
	}...)
}

// HasEveryChat reports whether a settings document holds the every-chat hook.
func HasEveryChat(src []byte) bool {
	top, err := parseJSON(bytes.TrimPrefix(src, bom))
	if err != nil || top.kind != 'o' {
		return false
	}
	hooks, _ := top.member("hooks")
	if hooks == nil || hooks.kind != 'o' {
		return false
	}
	for _, ev := range hooks.elems {
		if ev.kind != 'a' {
			continue
		}
		for _, g := range ev.elems {
			hs, _ := g.member("hooks")
			if hs == nil || hs.kind != 'a' {
				continue
			}
			for _, h := range hs.elems {
				if !ours(h) {
					continue
				}
				if args, _ := h.member("args"); args != nil && args.kind == 'a' {
					if len(args.elems) > 1 && args.elems[1].kind == 's' && args.elems[1].str == EveryChatEvent {
						return true
					}
					continue
				}
				cmd, _ := h.member("command")
				if words := cmdline.Split(cmd.str); len(words) > 2 && words[2] == EveryChatEvent {
					return true
				}
			}
		}
	}
	return false
}

var bom = []byte{0xEF, 0xBB, 0xBF}

// ours reports whether a hook handler is one of ours, whatever path or form
// it was written with: the exec form (program plus an "args" list starting
// with "hook") or a shell command line.
func ours(h *node) bool {
	if h == nil || h.kind != 'o' {
		return false
	}
	cmd, _ := h.member("command")
	if cmd == nil || cmd.kind != 's' {
		return false
	}
	if args, _ := h.member("args"); args != nil && args.kind == 'a' {
		return len(args.elems) > 0 && args.elems[0].kind == 's' && args.elems[0].str == "hook" && isOurProgram(cmd.str)
	}
	words := cmdline.Split(cmd.str)
	return len(words) >= 2 && words[1] == "hook" && isOurProgram(words[0])
}

func isOurProgram(path string) bool {
	name := strings.ToLower(strings.Trim(path, `"'`))
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(name, ".exe")
	return name == brand.Name || name == brand.Alias
}

// Remove takes our hooks out of a Claude Code settings document and leaves
// every other byte as it was. A group, an event or the "hooks" object itself
// goes too when nothing but our entries was in it.
func Remove(src []byte) (out []byte, changed bool, err error) {
	body := bytes.TrimPrefix(src, bom)
	if len(bytes.TrimSpace(body)) == 0 {
		return src, false, nil
	}
	top, err := parseJSON(body)
	if err != nil {
		return nil, false, err
	}
	if top.kind != 'o' {
		return nil, false, errors.New("the file does not hold a JSON object")
	}
	hooks, hooksAt := top.member("hooks")
	if hooks == nil || hooks.kind != 'o' {
		return src, false, nil
	}
	var edits []edit
	dropEvents := map[int]bool{}
	for ei, ev := range hooks.elems {
		if ev.kind != 'a' {
			continue
		}
		dropGroups := map[int]bool{}
		var inner []edit
		for gi, g := range ev.elems {
			hs, _ := g.member("hooks")
			if hs == nil || hs.kind != 'a' {
				continue
			}
			mine := map[int]bool{}
			for hi, h := range hs.elems {
				if ours(h) {
					mine[hi] = true
				}
			}
			switch {
			case len(mine) == 0:
			case len(mine) == len(hs.elems):
				dropGroups[gi] = true
			default:
				inner = append(inner, removeElems(hs, mine)...)
			}
		}
		if len(dropGroups) > 0 && len(dropGroups) == len(ev.elems) {
			dropEvents[ei] = true
			continue
		}
		edits = append(edits, inner...)
		edits = append(edits, removeElems(ev, dropGroups)...)
	}
	if len(dropEvents) > 0 && len(dropEvents) == len(hooks.elems) {
		edits = removeElems(top, map[int]bool{hooksAt: true})
	} else {
		edits = append(edits, removeElems(hooks, dropEvents)...)
	}
	if len(edits) == 0 {
		return src, false, nil
	}
	res := apply(body, edits)
	if !json.Valid(res) {
		return nil, false, errors.New("internal error: removing our hooks would damage the file; nothing was changed")
	}
	if len(body) != len(src) {
		res = append(append([]byte{}, bom...), res...)
	}
	return res, true, nil
}

// Merge adds our hooks to a Claude Code settings document. It first takes out
// any earlier copy of them (another path, older options), so running it twice
// gives the same bytes as running it once. Everything else in the file keeps
// its place and its exact text.
func Merge(src []byte, o HookOptions) (out []byte, changed bool, err error) {
	if o.Exe == "" {
		return nil, false, errors.New("no program path for the hooks")
	}
	if Installed(src, o) {
		return src, false, nil // wherever the user has moved them since
	}
	clean, _, err := Remove(src)
	if err != nil {
		return nil, false, err
	}
	body := bytes.TrimPrefix(clean, bom)
	hadBOM := len(body) != len(clean)
	groups := hookGroups(o)

	// The whole "hooks" object, for files that have none.
	whole := func(st style, depth int) string {
		obj := ov{}
		for _, g := range groups {
			found := false
			for i := range obj {
				if obj[i].k == g.event {
					obj[i].v = append(obj[i].v.([]any), g.group)
					found = true
				}
			}
			if !found {
				obj = append(obj, kv{g.event, []any{g.group}})
			}
		}
		return render(obj, depth, st)
	}

	var res []byte
	if len(bytes.TrimSpace(body)) == 0 {
		st := style{nl: "\n", unit: "  "}
		res = []byte("{" + st.nl + st.unit + `"hooks": ` + whole(st, 1) + st.nl + "}" + st.nl)
	} else {
		top, err := parseJSON(body)
		if err != nil {
			return nil, false, err
		}
		if top.kind != 'o' {
			return nil, false, errors.New("the file does not hold a JSON object")
		}
		st := styleOf(body, top)
		var edits []edit
		hooks, _ := top.member("hooks")
		switch {
		case hooks == nil:
			edits = append(edits, appendElems(top, 0, []string{`"hooks": ` + whole(st, 1)}, st))
		case hooks.kind == 'v' && string(body[hooks.start:hooks.end]) == "null":
			edits = append(edits, edit{hooks.start, hooks.end, whole(st, 1)})
		case hooks.kind != 'o':
			return nil, false, errors.New(`"hooks" in this file is not an object`)
		default:
			var newEvents []string
			seen := map[string]bool{}
			for _, g := range groups {
				if seen[g.event] {
					continue
				}
				seen[g.event] = true
				var mine []any
				for _, x := range groups {
					if x.event == g.event {
						mine = append(mine, x.group)
					}
				}
				ev, _ := hooks.member(g.event)
				switch {
				case ev == nil:
					newEvents = append(newEvents, quote(g.event)+": "+render(mine, 2, st))
				case ev.kind == 'a':
					texts := make([]string, len(mine))
					for i, m := range mine {
						texts[i] = render(m, 3, st)
					}
					edits = append(edits, appendElems(ev, 2, texts, st))
				default:
					return nil, false, fmt.Errorf(`"hooks.%s" in this file is not a list`, g.event)
				}
			}
			if len(newEvents) > 0 {
				edits = append(edits, appendElems(hooks, 1, newEvents, st))
			}
		}
		res = apply(body, edits)
	}
	if !json.Valid(res) {
		return nil, false, errors.New("internal error: adding our hooks would damage the file; nothing was changed")
	}
	if hadBOM {
		res = append(append([]byte{}, bom...), res...)
	}
	return res, !bytes.Equal(res, src), nil
}

// Installed reports whether a settings document already holds our hooks with
// the same meaning Merge would give them now, wherever they sit in the file:
// every group we want is there, and no other handler of ours is.
func Installed(src []byte, o HookOptions) bool {
	body := bytes.TrimPrefix(src, bom)
	top, err := parseJSON(body)
	if err != nil || top.kind != 'o' {
		return false
	}
	hooks, _ := top.member("hooks")
	if hooks == nil || hooks.kind != 'o' {
		return false
	}
	var doc struct {
		Hooks map[string][]any `json:"hooks"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return false
	}
	groups := hookGroups(o)
	st := style{nl: "\n", unit: " "}
	for _, g := range groups {
		var want any
		if json.Unmarshal([]byte(render(g.group, 0, st)), &want) != nil {
			return false
		}
		found := false
		for _, have := range doc.Hooks[g.event] {
			if reflect.DeepEqual(have, want) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	n := 0
	for _, ev := range hooks.elems {
		for _, g := range ev.elems {
			hs, _ := g.member("hooks")
			if hs == nil {
				continue
			}
			for _, h := range hs.elems {
				if ours(h) {
					n++
				}
			}
		}
	}
	return n == len(groups)
}

// PluginRepo is where the plugin's install hint points.
const PluginRepo = "https://github.com/Abdullahzg/" + brand.Name

// PluginHooks is hooks/hooks.json of the Claude Code plugin: the same events,
// matchers and limits as setup writes, but the program is found on PATH. If
// it is not installed every hook does nothing, silently; the session-start
// hook says so once, with where to get it.
func PluginHooks() string {
	n := brand.Name
	guard := "command -v " + n + " >/dev/null 2>&1 || exit 0; exec " + n + " hook "
	o := HookOptions{MaxWaitSecs: config.Default().MaxWaitSecs, SpawnWaitSecs: config.Default().SpawnWaitSecs}
	groups := hookGroupsWith(o, func(event string, more ...kv) ov {
		h := ov{{"type", "command"}, {"command", guard + event}, {"shell", "bash"}}
		if event == "session-start" {
			// Not in the background: its one line has to reach the session.
			h[1].v = "command -v " + n + " >/dev/null 2>&1 && exec " + n + " hook session-start; echo 'The " + n +
				" plugin is on, but the " + n + " program is not installed, so nothing is being governed. Install it: " + PluginRepo + "#install'"
			return append(h, kv{"timeout", 15})
		}
		return append(h, more...)
	})
	events := ov{}
	for _, g := range groups {
		found := false
		for i := range events {
			if events[i].k == g.event {
				events[i].v = append(events[i].v.([]any), g.group)
				found = true
			}
		}
		if !found {
			events = append(events, kv{g.event, []any{g.group}})
		}
	}
	doc := ov{
		{"description", n + ": heavy shell commands and subagent starts wait their turn. Does nothing if the " + n + " program is not installed."},
		{"hooks", events},
	}
	return render(doc, 0, style{nl: "\n", unit: "  "}) + "\n"
}

// HasStatusLine reports whether the settings already define a status line.
// One that exists is never replaced.
func HasStatusLine(src []byte) bool {
	top, err := parseJSON(bytes.TrimPrefix(src, bom))
	if err != nil {
		return false
	}
	n, _ := top.member("statusLine")
	return n != nil
}

// StatusLineSnippet is the settings entry that shows our one-line summary in
// Claude Code's status bar.
func StatusLineSnippet(exe string) string {
	cmd := exe
	if strings.ContainsAny(cmd, " \t") {
		cmd = `"` + cmd + `"`
	}
	return `"statusLine": {"type": "command", "command": ` + quote(cmd+" statusline") + `}`
}

// HasOurs reports whether any hook of ours is in the document at all.
func HasOurs(src []byte) bool {
	_, changed, err := Remove(src)
	return err == nil && changed
}
