package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// The note for every chat goes into a rules file at the end, after an empty
// line, and comes out again leaving every byte of the user's own text as it
// was, whatever the file looked like.
func TestTheNoteGoesIntoARulesFileAndComesOutByteForByte(t *testing.T) {
	for name, original := range map[string]string{
		"an empty file":             "",
		"a file of mine":            "# My rules\n\nAlways write tests.\n",
		"no line ending at the end": "# My rules\n\nAlways write tests.",
		"Windows line endings":      "# My rules\r\n\r\nAlways write tests.\r\n",
		"ends with an empty line":   "# My rules\n\n",
	} {
		with, changed := MergeRules([]byte(original))
		if !changed || !HasRules(with) {
			t.Fatalf("%s: the note was not put in:\n%q", name, with)
		}
		if !strings.HasPrefix(string(with), original) {
			t.Errorf("%s: the user's own text was changed:\n%q", name, with)
		}
		if n := strings.Count(string(with), "<!-- "+brand.Name+":begin"); n != 1 {
			t.Errorf("%s: %d blocks", name, n)
		}
		if strings.Contains(original, "\r\n") != strings.Contains(strings.ReplaceAll(string(with), original, ""), "\r\n") {
			t.Errorf("%s: the note does not use the file's own line endings:\n%q", name, with)
		}
		if strings.Contains(original, "\r\n") && strings.Contains(strings.ReplaceAll(string(with), "\r\n", ""), "\n") {
			t.Errorf("%s: mixed line endings:\n%q", name, with)
		}
		for _, want := range []string{"## " + brand.Name, "Use " + brand.Name + " for this?", brand.Name + " chat off", "<!-- " + brand.Name + ":end -->"} {
			if !strings.Contains(string(with), want) {
				t.Errorf("%s: the block does not hold %q", name, want)
			}
		}
		// Twice is the same as once.
		if again, changed := MergeRules(with); changed || string(again) != string(with) {
			t.Errorf("%s: a second time changed the file", name)
		}
		// Taken out by hand the original comes back, except that a last line
		// without a line ending has one now. (Uninstall does not take it out by
		// hand when the file is as setup left it: it puts the backup back.)
		want := original
		if original != "" && !strings.HasSuffix(original, "\n") {
			want += "\n"
		}
		back, changed := RemoveRules(with)
		if !changed || string(back) != want {
			t.Errorf("%s: taking it out did not give the original back:\n%q\nwant\n%q", name, back, want)
		}
		if HasRules(back) {
			t.Errorf("%s: still there after it was taken out", name)
		}
	}
	if out, changed := RemoveRules([]byte("# mine\n")); changed || string(out) != "# mine\n" {
		t.Error("a file without the note was changed")
	}
}

// An earlier copy of the note (an older version's wording, or one the user
// moved up the file) is replaced where it stands, not added a second time.
func TestAnEarlierCopyOfTheNoteIsReplacedWhereItStands(t *testing.T) {
	old := "# top\n\n<!-- " + brand.Name + ":begin (an older wording) -->\nold text\n<!-- " + brand.Name + ":end -->\n\n# bottom\n"
	out, changed := MergeRules([]byte(old))
	if !changed {
		t.Fatal("the older copy was left as it was")
	}
	s := string(out)
	if strings.Contains(s, "old text") || strings.Count(s, brand.Name+":begin") != 1 {
		t.Errorf("the older copy is still there:\n%s", s)
	}
	if !strings.HasPrefix(s, "# top\n\n<!-- ") || !strings.HasSuffix(s, "-->\n\n# bottom\n") {
		t.Errorf("the text around it moved:\n%s", s)
	}
	// A line that only mentions the marker in the middle of a sentence is not a block.
	if HasRules([]byte("I once saw <!-- " + brand.Name + ":begin --> in a file.\n")) {
		t.Error("a mention in the middle of a line counts as a block")
	}
}

// A rules file is written only where the tool's own folder already is, and a
// tool's variable that moves its folder is followed.
func TestRulesFilesAreOnlyWhereTheToolsFolderIs(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"CODEX_HOME", "GEMINI_CLI_HOME", "COPILOT_HOME", "QWEN_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(v, "")
	}
	if got := RulesFiles(home); len(got) != 0 {
		t.Fatalf("an empty home: %+v", got)
	}
	for _, d := range []string{".codex", ".gemini", ".config/opencode", ".kiro"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]string{}
	for _, rf := range RulesFiles(home) {
		got[rf.Tool] = rf.Path
	}
	want := map[string]string{
		"Codex CLI":  filepath.Join(home, ".codex", "AGENTS.md"),
		"Gemini CLI": filepath.Join(home, ".gemini", "GEMINI.md"),
		"OpenCode":   filepath.Join(home, ".config", "opencode", "AGENTS.md"),
		"Kiro":       filepath.Join(home, ".kiro", "steering", "AGENTS.md"),
	}
	if len(got) != len(want) {
		t.Errorf("found %+v, want %+v", got, want)
	}
	for tool, path := range want {
		if got[tool] != path {
			t.Errorf("%s: %q, want %q", tool, got[tool], path)
		}
	}
	// The tool's own variable names the folder.
	moved := filepath.Join(home, "elsewhere")
	if err := os.MkdirAll(moved, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", moved)
	for _, rf := range RulesFiles(home) {
		if rf.Tool == "Codex CLI" && rf.Path != filepath.Join(moved, "AGENTS.md") {
			t.Errorf("with CODEX_HOME set: %q", rf.Path)
		}
	}
	t.Setenv("CODEX_HOME", filepath.Join(home, "not-there"))
	for _, rf := range RulesFiles(home) {
		if rf.Tool == "Codex CLI" {
			t.Errorf("CODEX_HOME names a folder that is not there, and a file is still planned: %q", rf.Path)
		}
	}
}

// Through setup's own record: a rules file that was there gets a backup and
// comes back byte for byte; one that setup created is deleted again, with the
// folder it had to make; one the user edited since keeps the edit.
func TestARulesFileGoesThroughSetupAndUninstallLikeTheSettings(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "state", ManifestName)
	there := filepath.Join(root, "gemini", "GEMINI.md")
	fresh := filepath.Join(root, "kiro", "steering", "AGENTS.md")
	const mine = "# Mine\n\nUse tabs.\n"
	for _, d := range []string{filepath.Dir(there), filepath.Join(root, "kiro")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(there, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	put := func(tool, path string) string {
		t.Helper()
		c := PlanRules(tool, path)
		if c.Err != nil || !c.Changed() {
			t.Fatalf("%s: plan %+v", tool, c)
		}
		backup, err := Install(c, manifest, t0)
		if err != nil {
			t.Fatal(err)
		}
		return backup
	}
	backup := put("Gemini CLI", there)
	if backup == "" || read(backup) != mine {
		t.Fatalf("no backup of the file that was there (%q)", backup)
	}
	if put("Kiro", fresh) != "" {
		t.Error("a backup was made of a file that did not exist")
	}
	if !HasRules([]byte(read(there))) || !HasRules([]byte(read(fresh))) || !strings.HasPrefix(read(there), mine) {
		t.Fatal("the note is not in both files")
	}
	// Again: nothing to write.
	if c := PlanRules("Gemini CLI", there); c.Changed() {
		t.Error("a second setup wants to write the file again")
	}

	m, damaged := LoadManifest(manifest)
	if damaged || len(m.Files) != 2 {
		t.Fatalf("the record: %+v", m)
	}
	r := PlanUninstall(there, m)
	if !r.Exact || r.Delete || string(r.After) != mine || r.Tool != "Gemini CLI" {
		t.Errorf("the file that was there: %+v, want the original back byte for byte", r)
	}
	if err := Uninstall(r, manifest); err != nil {
		t.Fatal(err)
	}
	if read(there) != mine || exists(backup) {
		t.Errorf("after uninstall: %q, backup still there %v", read(there), exists(backup))
	}
	r = PlanUninstall(fresh, m)
	if !r.Exact || !r.Delete {
		t.Errorf("the file setup created: %+v, want it deleted", r)
	}
	if err := Uninstall(r, manifest); err != nil {
		t.Fatal(err)
	}
	if exists(fresh) || exists(filepath.Dir(fresh)) || !exists(filepath.Join(root, "kiro")) {
		t.Errorf("after uninstall: the created file or its folder is still there, or the tool's own folder went")
	}
	if exists(manifest) {
		t.Error("the record still lists files")
	}

	// Edited since setup: only our block goes.
	put("Gemini CLI", there)
	edited := read(there) + "\nAnd one more rule of mine.\n"
	if err := os.WriteFile(there, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _ = LoadManifest(manifest)
	r = PlanUninstall(there, m)
	if r.Exact || r.Nothing || r.Err != nil {
		t.Fatalf("an edited file: %+v", r)
	}
	if err := Uninstall(r, manifest); err != nil {
		t.Fatal(err)
	}
	if got := read(there); got != mine+"\nAnd one more rule of mine.\n" {
		t.Errorf("after uninstall of an edited file:\n%q", got)
	}
	// Without any record the block is still found and taken out.
	put("Gemini CLI", there)
	r = PlanUninstall(there, Manifest{Version: 1})
	if r.Nothing || r.Err != nil || HasRules(r.After) {
		t.Errorf("without a record: %+v", r)
	}
}

// The hook that tells every chat is one more handler of ours: it is added
// only when asked for, a setup without it takes it out again, and removing
// our hooks removes it too.
func TestEveryChatIsOneMoreHookAndGoesWithTheRest(t *testing.T) {
	plain := mustMerge(t, userSettings, opts)
	every := opts
	every.EveryChat = true
	with := mustMerge(t, userSettings, every)
	if HasEveryChat([]byte(plain)) || !HasEveryChat([]byte(with)) {
		t.Fatalf("HasEveryChat: without %v, with %v", HasEveryChat([]byte(plain)), HasEveryChat([]byte(with)))
	}
	if !Installed([]byte(with), every) || Installed([]byte(with), opts) || Installed([]byte(plain), every) {
		t.Error("Installed does not tell the two apart")
	}
	starts := handlers(t, decode(t, with))["SessionStart|"]
	if len(starts) != 2 {
		t.Fatalf("SessionStart handlers: %+v", starts)
	}
	var note map[string]any
	for _, h := range starts {
		if args, _ := h["args"].([]any); len(args) == 2 && args[1] == EveryChatEvent {
			note = h
		}
	}
	if note == nil || note["async"] != nil || note["timeout"] == nil {
		t.Errorf("the every-chat handler must not run in the background and must have a time limit: %+v", note)
	}
	// On top of a plain setup, and back again: the same bytes either way.
	if got := mustMerge(t, plain, every); got != with {
		t.Errorf("adding it to a plain setup differs from a fresh setup with it:\n%s", got)
	}
	if got := mustMerge(t, with, opts); got != plain {
		t.Errorf("a setup without it did not take it out:\n%s", got)
	}
	if got := mustRemove(t, with); got != userSettings {
		t.Errorf("removing our hooks left something behind:\n%s", got)
	}
	// The same handler written as one command line counts too.
	shell := `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "/opt/x/` + brand.Name + ` hook every-chat"}]}]}}`
	if !HasEveryChat([]byte(shell)) {
		t.Error("the one-line form of the handler is not recognised")
	}
	if HasEveryChat([]byte(`{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "/opt/x/other hook every-chat"}]}]}}`)) {
		t.Error("another program's handler is taken for ours")
	}
}
