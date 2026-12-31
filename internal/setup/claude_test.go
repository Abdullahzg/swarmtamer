package setup

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// T-SET-01, the merge half: adding our hooks to a settings file is
// idempotent, keeps every unknown key and every existing hook, and taking
// them out again gives back the same bytes.

var opts = HookOptions{Exe: "C:/Users/someone/AppData/Local/swarmtamer/swarmtamer.exe", MaxWaitSecs: 480, SpawnWaitSecs: 120}

// A settings file the way a person keeps one: their own hooks, a status
// line, odd numbers, text in another script, keys we know nothing about.
const userSettings = `{
  "model": "opus",
  "permissions": {
    "allow": ["Bash(npm run test:*)", "Read(~/.zshrc)"],
    "deny": [],
    "defaultMode": "acceptEdits"
  },
  "env": {"FOO": "bar", "RATIO": 1.50, "BIG": 1e3},
  "statusLine": {"type": "command", "command": "~/.claude/statusline.sh", "padding": 0},
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "~/bin/check-style.sh \"$CLAUDE_PROJECT_DIR\""}
        ]
      }
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "afplay /System/Library/Sounds/Glass.aiff"}]}
    ]
  },
  "greeting": "سلام، دنیا <b>&</b> \u00e9",
  "futureKey": {"nested": [1, 2, {"deep": null}], "flag": false}
}
`

func mustMerge(t *testing.T, src string, o HookOptions) string {
	t.Helper()
	out, _, err := Merge([]byte(src), o)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !json.Valid(bytes.TrimPrefix(out, bom)) {
		t.Fatalf("Merge wrote something that is not JSON:\n%s", out)
	}
	return string(out)
}

func mustRemove(t *testing.T, src string) string {
	t.Helper()
	out, _, err := Remove([]byte(src))
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	return string(out)
}

func decode(t *testing.T, src string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(bytes.TrimPrefix([]byte(src), bom), &v); err != nil {
		t.Fatalf("decode: %v\n%s", err, src)
	}
	return v
}

// handlers returns every hook handler in a decoded settings document as
// "Event|matcher" -> handlers.
func handlers(t *testing.T, doc map[string]any) map[string][]map[string]any {
	t.Helper()
	out := map[string][]map[string]any{}
	hooks, _ := doc["hooks"].(map[string]any)
	for event, v := range hooks {
		groups, _ := v.([]any)
		for _, g := range groups {
			gm := g.(map[string]any)
			matcher, _ := gm["matcher"].(string)
			hs, _ := gm["hooks"].([]any)
			for _, h := range hs {
				out[event+"|"+matcher] = append(out[event+"|"+matcher], h.(map[string]any))
			}
		}
	}
	return out
}

func TestMergeWritesTheHooksTheSpecLists(t *testing.T) {
	out := mustMerge(t, "", opts)
	got := handlers(t, decode(t, out))
	want := map[string]struct {
		arg     string
		async   bool
		timeout float64
	}{
		"SessionStart|":                      {"session-start", true, 0},
		"UserPromptSubmit|":                  {"user-prompt-submit", true, 0},
		"Stop|":                              {"stop", true, 0},
		"PreToolUse|Bash|PowerShell":         {"pre-tool-use", false, 540},
		"PreToolUse|Agent|Task":              {"pre-tool-use", false, 150},
		"PostToolUse|Bash|PowerShell":        {"post-tool-use", true, 0},
		"PostToolUseFailure|Bash|PowerShell": {"post-tool-use-failure", true, 0},
		"SubagentStart|":                     {"subagent-start", true, 0},
		"SubagentStop|":                      {"subagent-stop", true, 0},
		"SessionEnd|":                        {"session-end", true, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d hook groups, want %d:\n%s", len(got), len(want), out)
	}
	for key, w := range want {
		hs := got[key]
		if len(hs) != 1 {
			t.Errorf("%s: %d handlers, want 1", key, len(hs))
			continue
		}
		h := hs[0]
		if h["type"] != "command" || h["command"] != opts.Exe {
			t.Errorf("%s: type %v command %v, want the exec form with our program", key, h["type"], h["command"])
		}
		if !reflect.DeepEqual(h["args"], []any{"hook", w.arg}) {
			t.Errorf("%s: args %v, want [hook %s]", key, h["args"], w.arg)
		}
		async, _ := h["async"].(bool)
		if async != w.async {
			t.Errorf("%s: async %v, want %v", key, async, w.async)
		}
		timeout, _ := h["timeout"].(float64)
		if timeout != w.timeout {
			t.Errorf("%s: timeout %v, want %v", key, timeout, w.timeout)
		}
		if _, has := h["statusMessage"]; has == w.async {
			t.Errorf("%s: a status message belongs on the waiting hooks only", key)
		}
	}
	if !strings.HasSuffix(out, "}\n") {
		t.Errorf("a new file should end with one newline, got %q", out[len(out)-4:])
	}
}

func TestMergeIsIdempotent(t *testing.T) {
	for name, src := range map[string]string{"empty": "", "object": "{}", "user": userSettings} {
		once := mustMerge(t, src, opts)
		twice, changed, err := Merge([]byte(once), opts)
		if err != nil {
			t.Fatalf("%s: second Merge: %v", name, err)
		}
		if changed || string(twice) != once {
			t.Errorf("%s: a second Merge changed the file (changed=%v)", name, changed)
		}
		if !Installed([]byte(once), opts) {
			t.Errorf("%s: Installed is false right after Merge", name)
		}
		if Installed([]byte(src), opts) {
			t.Errorf("%s: Installed is true before Merge", name)
		}
	}
}

func TestMergeKeepsEverythingElse(t *testing.T) {
	out := mustMerge(t, userSettings, opts)

	// Every line the user had is still there, in the same order, untouched.
	rest := out
	for _, line := range strings.Split(strings.TrimRight(userSettings, "\n"), "\n") {
		probe := strings.TrimRight(line, ",")
		i := strings.Index(rest, probe)
		if i < 0 {
			t.Fatalf("line lost or reordered: %q\n%s", line, out)
		}
		rest = rest[i+len(probe):]
	}

	// The same thing, by meaning: without our handlers the document is the
	// one the user wrote.
	before, after := decode(t, userSettings), decode(t, out)
	userHooks := before["hooks"].(map[string]any)
	afterHooks := after["hooks"].(map[string]any)
	for event, v := range afterHooks {
		var kept []any
		for _, g := range v.([]any) {
			h := g.(map[string]any)["hooks"].([]any)[0].(map[string]any)
			if h["command"] != opts.Exe {
				kept = append(kept, g)
			}
		}
		if kept == nil {
			delete(afterHooks, event)
		} else {
			afterHooks[event] = kept
		}
	}
	if !reflect.DeepEqual(userHooks, afterHooks) {
		t.Errorf("the user's own hooks changed:\n before %v\n after  %v", userHooks, afterHooks)
	}
	delete(before, "hooks")
	delete(after, "hooks")
	if !reflect.DeepEqual(before, after) {
		t.Errorf("keys outside hooks changed:\n before %v\n after  %v", before, after)
	}

	// The user's hook runs first: ours go after it in the same event.
	pre := decode(t, out)["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(pre) != 3 || pre[0].(map[string]any)["matcher"] != "Bash" {
		t.Errorf("PreToolUse should hold the user's group first, then our two: %v", pre)
	}
	if !HasOurs([]byte(out)) || HasOurs([]byte(userSettings)) {
		t.Errorf("HasOurs: want true after Merge and false before")
	}
}

// layouts are the same settings written the ways people and tools write them.
func layouts() map[string]string {
	four := strings.ReplaceAll(userSettings, "  ", "    ")
	tabs := strings.ReplaceAll(userSettings, "  ", "\t")
	var min bytes.Buffer
	json.Compact(&min, []byte(userSettings))
	return map[string]string{
		"two spaces":      userSettings,
		"four spaces":     four,
		"tabs":            tabs,
		"windows lines":   strings.ReplaceAll(userSettings, "\n", "\r\n"),
		"byte order mark": string(bom) + userSettings,
		"one line":        min.String(),
		"no last newline": strings.TrimRight(userSettings, "\n"),
		"no hooks yet":    "{\n  \"model\": \"opus\",\n  \"env\": {\"A\": \"1\"}\n}\n",

		"empty object":             "{}",
		"empty object and newline": "{}\n",
		"hooks first":              "{\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\": [{\"type\": \"command\", \"command\": \"say done\"}]}\n    ]\n  },\n  \"model\": \"opus\"\n}\n",
	}
}

func TestRemoveGivesBackTheSameBytes(t *testing.T) {
	for name, src := range layouts() {
		merged := mustMerge(t, src, opts)
		if merged == src {
			t.Errorf("%s: Merge changed nothing", name)
			continue
		}
		back, changed, err := Remove([]byte(merged))
		if err != nil {
			t.Errorf("%s: Remove: %v", name, err)
			continue
		}
		if !changed || string(back) != src {
			t.Errorf("%s: Remove(Merge(x)) is not x\n--- want\n%q\n--- got\n%q", name, src, back)
		}
		// And the round trip can be repeated.
		if again := mustMerge(t, string(back), opts); again != merged {
			t.Errorf("%s: merging a second time after a removal gave different bytes", name)
		}
	}
}

func TestMergeFollowsTheFilesOwnLayout(t *testing.T) {
	l := layouts()

	out := mustMerge(t, l["windows lines"], opts)
	if strings.Contains(strings.ReplaceAll(out, "\r\n", ""), "\n") {
		t.Errorf("a file with Windows line endings got a bare newline")
	}

	out = mustMerge(t, l["tabs"], opts)
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "swarmtamer") && !strings.HasPrefix(line, "\t\t\t\t\t\t") {
			t.Errorf("a tab-indented file got a line that is not tab-indented: %q", line)
		}
		if strings.HasPrefix(strings.TrimLeft(line, "\t"), " ") {
			t.Errorf("a tab-indented file got a space-indented line: %q", line)
		}
	}

	out = mustMerge(t, l["four spaces"], opts)
	for _, line := range strings.Split(out, "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent%4 != 0 {
			t.Errorf("a four-space file got a line indented by %d: %q", indent, line)
		}
	}

	out = mustMerge(t, l["byte order mark"], opts)
	if !strings.HasPrefix(out, string(bom)) || strings.Count(out, string(bom)) != 1 {
		t.Errorf("the byte order mark was lost or doubled")
	}
}

func TestMergeReplacesAnOlderCopyOfOurHooks(t *testing.T) {
	old := HookOptions{Exe: "D:/old place/swarmtamer.exe", MaxWaitSecs: 300, SpawnWaitSecs: 60}
	first := mustMerge(t, userSettings, old)
	second, changed, err := Merge([]byte(first), opts)
	if err != nil || !changed {
		t.Fatalf("Merge over an older install: changed=%v err=%v", changed, err)
	}
	if string(second) != mustMerge(t, userSettings, opts) {
		t.Errorf("upgrading gave a different file than a fresh install")
	}
	if strings.Contains(string(second), "old place") {
		t.Errorf("the old program path is still in the file")
	}
	n := 0
	for _, hs := range handlers(t, decode(t, string(second))) {
		for _, h := range hs {
			if h["command"] == opts.Exe {
				n++
			}
		}
	}
	if n != 10 {
		t.Errorf("%d handlers of ours after an upgrade, want 10", n)
	}
}

func TestMergeLeavesAnUpToDateFileAloneEvenAfterUserEdits(t *testing.T) {
	merged := mustMerge(t, userSettings, opts)
	// The user adds a hook of their own after ours, and a new key.
	edited := strings.Replace(merged, "\n  },\n  \"greeting\"", `,
    "Notification": [
      {"hooks": [{"type": "command", "command": "notify-send hi"}]}
    ]
  },
  "added": true,
  "greeting"`, 1)
	if edited == merged {
		t.Fatal("the test did not edit the file")
	}
	out, changed, err := Merge([]byte(edited), opts)
	if err != nil || changed || string(out) != edited {
		t.Errorf("Merge rewrote a file that already had our hooks (changed=%v err=%v)", changed, err)
	}
	// Removing ours keeps the user's later edits.
	back := mustRemove(t, edited)
	if HasOurs([]byte(back)) || !strings.Contains(back, `"added": true`) || !strings.Contains(back, "notify-send hi") {
		t.Errorf("Remove after user edits lost something or left ours behind:\n%s", back)
	}
	want := decode(t, userSettings)
	want["added"] = true
	want["hooks"].(map[string]any)["Notification"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "notify-send hi"}}}}
	if !reflect.DeepEqual(decode(t, back), want) {
		t.Errorf("after removal the document is not the user's:\n%s", back)
	}
}

func TestRemoveTakesOnlyOurHandlerOutOfASharedGroup(t *testing.T) {
	src := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "first.sh"},
          {"type": "command", "command": "swarmtamer hook pre-tool-use"},
          {"type": "command", "command": "last.sh"}
        ]
      },
      {
        "matcher": "Bash|PowerShell",
        "hooks": [
          {"type": "command", "command": "\"C:/Program Files/Swarm Tamer/swarmtamer.exe\" hook pre-tool-use", "timeout": 540}
        ]
      }
    ],
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "/usr/local/bin/swt", "args": ["hook", "session-start"], "async": true}]}
    ]
  }
}
`
	want := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "first.sh"},
          {"type": "command", "command": "last.sh"}
        ]
      }
    ]
  }
}
`
	if got := mustRemove(t, src); got != want {
		t.Errorf("Remove:\n--- want\n%s--- got\n%s", want, got)
	}
}

func TestOnlyOurOwnCommandsCountAsOurs(t *testing.T) {
	yes := []string{
		`{"type":"command","command":"swarmtamer hook pre-tool-use"}`,
		`{"type":"command","command":"swt hook session-end"}`,
		`{"type":"command","command":"C:\\Users\\me\\bin\\SwarmTamer.EXE hook pre-tool-use"}`,
		`{"type":"command","command":"/opt/x/swarmtamer","args":["hook","post-tool-use"]}`,
		`{"type":"command","command":"C:/x y/swarmtamer.exe","args":["hook","post-tool-use"],"async":true}`,
	}
	no := []string{
		`{"type":"command","command":"echo swarmtamer hook pre-tool-use"}`,
		`{"type":"command","command":"swarmtamer status"}`,
		`{"type":"command","command":"swarmtamer-sim hook pre-tool-use"}`,
		`{"type":"command","command":"C:/tools/other.exe","args":["hook","pre-tool-use"]}`,
		`{"type":"command","command":"/opt/x/swarmtamer","args":["status"]}`,
		`{"type":"command","command":"/opt/x/swarmtamer","args":[]}`,
		`{"type":"prompt","prompt":"swarmtamer hook pre-tool-use"}`,
		`{"type":"command"}`,
		`"swarmtamer hook pre-tool-use"`,
	}
	for _, s := range yes {
		n, err := parseJSON([]byte(s))
		if err != nil || !ours(n) {
			t.Errorf("not recognised as ours: %s", s)
		}
	}
	for _, s := range no {
		n, err := parseJSON([]byte(s))
		if err != nil || ours(n) {
			t.Errorf("wrongly taken for ours: %s", s)
		}
	}
}

func TestFilesWeCannotEditSafelyAreRefused(t *testing.T) {
	bad := map[string]string{
		"not json":              `{"model": "opus",}`,
		"comments":              "{\n  // my settings\n  \"model\": \"opus\"\n}\n",
		"a list on top":         `[1, 2]`,
		"hooks is text":         `{"hooks": "none"}`,
		"hooks is a list":       `{"hooks": []}`,
		"an event is an object": `{"hooks": {"PreToolUse": {"matcher": "Bash"}}}`,
		"cut short":             `{"hooks": {"PreToolUse": [`,
	}
	for name, src := range bad {
		out, changed, err := Merge([]byte(src), opts)
		if err == nil || changed || out != nil {
			t.Errorf("%s: Merge should refuse and return nothing (changed=%v err=%v out=%q)", name, changed, err, out)
		}
	}
	// Remove never needs to touch a file that has none of ours in it, but it
	// must not invent a result for a broken one either.
	for _, name := range []string{"not json", "comments", "a list on top", "cut short"} {
		if out, changed, err := Remove([]byte(bad[name])); err == nil || changed || out != nil {
			t.Errorf("%s: Remove should refuse (changed=%v err=%v)", name, changed, err)
		}
	}
	for _, name := range []string{"hooks is text", "hooks is a list", "an event is an object"} {
		out, changed, err := Remove([]byte(bad[name]))
		if err != nil || changed || string(out) != bad[name] {
			t.Errorf("%s: Remove should leave the file as it is (changed=%v err=%v)", name, changed, err)
		}
	}
	if _, _, err := Merge([]byte("{}"), HookOptions{}); err == nil {
		t.Errorf("Merge without a program path should fail")
	}
}

// An empty "hooks" object or an empty event list means the same as none, and
// that is all Remove can promise for them: it cannot know they were there.
// (Uninstall still gives the exact bytes back, from the backup.)
func TestEmptyContainersComeBackByMeaning(t *testing.T) {
	for _, src := range []string{
		"{\n  \"model\": \"opus\",\n  \"hooks\": {}\n}\n",
		"{\n  \"model\": \"opus\",\n  \"hooks\": {\"PreToolUse\": []}\n}\n",
		"{ }",
	} {
		merged := mustMerge(t, src, opts)
		if len(handlers(t, decode(t, merged))) != 10 {
			t.Errorf("Merge into %q did not add the hooks:\n%s", src, merged)
		}
		back := decode(t, mustRemove(t, merged))
		if len(handlers(t, back)) != 0 {
			t.Errorf("Remove left hooks behind for %q", src)
		}
		delete(back, "hooks")
		want := decode(t, src)
		delete(want, "hooks")
		if !reflect.DeepEqual(back, want) {
			t.Errorf("Remove changed other keys for %q: %v", src, back)
		}
	}
}

func TestANullHooksValueIsFilledIn(t *testing.T) {
	out := mustMerge(t, "{\n  \"hooks\": null,\n  \"model\": \"opus\"\n}\n", opts)
	if len(handlers(t, decode(t, out))) != 10 || decode(t, out)["model"] != "opus" {
		t.Errorf("unexpected result:\n%s", out)
	}
}

// Odd but legal documents must come through with every byte in place.
func TestRoundTripOnAwkwardDocuments(t *testing.T) {
	docs := []string{
		`{"a":"} ] , \" \\","hooks":{"X":[{"hooks":[{"type":"command","command":"a \"quoted\" } thing"}]}]},"z":[[],{},[{}]]}`,
		"{\r\n\t\"a\": 1\r\n}",
		"  \n{\"a\": {\"b\": {\"c\": [1,2,3]}}}\n\n",
		`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"x"}]}]}}`,
		"{\n  \"emoji\": \"\U0001F600\",\n  \"esc\": \"\\ud83d\\ude00\\u0000\",\n  \"n\": -0.0e-7\n}",
	}
	for _, src := range docs {
		merged := mustMerge(t, src, opts)
		if got := mustRemove(t, merged); got != src {
			t.Errorf("round trip changed the document\n--- want\n%q\n--- got\n%q", src, got)
		}
		if twice := mustMerge(t, merged, opts); twice != merged {
			t.Errorf("not idempotent on %q", src)
		}
	}
}
