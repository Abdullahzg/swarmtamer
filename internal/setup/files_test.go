package setup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// T-SET-01, the file half: setup backs the file up, a second setup makes no
// second backup, and uninstall gives the original back byte for byte and
// leaves nothing of ours behind.

var t0 = time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)

type box struct {
	t        *testing.T
	dir      string // where the settings file lives
	file     string
	manifest string
}

func newBox(t *testing.T, content string) *box {
	t.Helper()
	root := t.TempDir()
	b := &box{t: t, dir: filepath.Join(root, "claude"), manifest: filepath.Join(root, "state", ManifestName)}
	b.file = filepath.Join(b.dir, "settings.json")
	if err := os.MkdirAll(b.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if content != "\x00" {
		if err := os.WriteFile(b.file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func (b *box) read() string {
	b.t.Helper()
	data, err := os.ReadFile(b.file)
	if err != nil {
		b.t.Fatalf("read settings: %v", err)
	}
	return string(data)
}

func (b *box) names() []string {
	b.t.Helper()
	es, err := os.ReadDir(b.dir)
	if err != nil {
		b.t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func (b *box) install(o HookOptions, at time.Time) string {
	b.t.Helper()
	c := PlanInstall(b.file, o)
	if c.Err != nil {
		b.t.Fatalf("PlanInstall: %v", c.Err)
	}
	backup, err := Install(c, b.manifest, at)
	if err != nil {
		b.t.Fatalf("Install: %v", err)
	}
	return backup
}

func (b *box) uninstall() Removal {
	b.t.Helper()
	m, _ := LoadManifest(b.manifest)
	r := PlanUninstall(b.file, m)
	if err := Uninstall(r, b.manifest); err != nil {
		b.t.Fatalf("Uninstall: %v", err)
	}
	return r
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestSetupThenUninstallGivesBackEveryByte(t *testing.T) {
	for name, src := range layouts() {
		b := newBox(t, src)
		backup := b.install(opts, t0)
		if backup == "" || !strings.HasPrefix(filepath.Base(backup), "settings.json.swarmtamer-backup-20261229-080000") {
			t.Errorf("%s: backup name %q should sit next to the file and carry the time", name, backup)
		}
		if got, _ := os.ReadFile(backup); string(got) != src {
			t.Errorf("%s: the backup is not the original file", name)
		}
		if !Installed([]byte(b.read()), opts) {
			t.Errorf("%s: the hooks are not in the file after setup", name)
		}
		if !exists(b.manifest) {
			t.Errorf("%s: no record of the change was written", name)
		}
		if got := b.names(); len(got) != 2 {
			t.Errorf("%s: after setup the folder should hold the file and one backup, has %v", name, got)
		}

		r := b.uninstall()
		if !r.Exact || r.Delete {
			t.Errorf("%s: an untouched file should be restored exactly (%+v)", name, r)
		}
		if got := b.read(); got != src {
			t.Errorf("%s: uninstall did not give back the original bytes\n--- want\n%q\n--- got\n%q", name, src, got)
		}
		if got := b.names(); len(got) != 1 || got[0] != "settings.json" {
			t.Errorf("%s: uninstall left files behind: %v", name, got)
		}
		if exists(b.manifest) {
			t.Errorf("%s: the record is still there after uninstall", name)
		}
	}
}

// The cases where taking the hooks out by hand cannot know the original
// text: the backup still gives it back exactly.
func TestExactRestoreDoesNotDependOnRemove(t *testing.T) {
	for _, src := range []string{
		"{\n  \"model\": \"opus\",\n  \"hooks\": {}\n}\n",
		"{ \"hooks\": {\"PreToolUse\": [ ]} }",
		"{ }",
		"",
		"\n",
	} {
		b := newBox(t, src)
		b.install(opts, t0)
		b.uninstall()
		if got := b.read(); got != src {
			t.Errorf("want %q back, got %q", src, got)
		}
	}
}

func TestANewFileIsCreatedAndUninstallDeletesIt(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	b := &box{t: t, dir: filepath.Join(project, ".claude"), manifest: filepath.Join(root, "state", ManifestName)}
	b.file = ProjectSettings(project)
	if backup := b.install(opts, t0); backup != "" {
		t.Errorf("no backup is needed for a file that did not exist, got %q", backup)
	}
	if !Installed([]byte(b.read()), opts) {
		t.Fatalf("the new file does not hold the hooks:\n%s", b.read())
	}
	r := b.uninstall()
	if !r.Delete || !r.Exact {
		t.Errorf("uninstall should delete a file setup created: %+v", r)
	}
	if exists(b.file) || exists(b.dir) {
		t.Errorf("the file or the folder setup created is still there")
	}
	if !exists(project) {
		t.Errorf("uninstall deleted a folder setup did not create")
	}
}

func TestAFolderWithOtherFilesIsKept(t *testing.T) {
	root := t.TempDir()
	b := &box{t: t, dir: filepath.Join(root, "p", ".claude"), manifest: filepath.Join(root, "state", ManifestName)}
	b.file = filepath.Join(b.dir, "settings.local.json")
	b.install(opts, t0)
	other := filepath.Join(b.dir, "notes.md")
	if err := os.WriteFile(other, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.uninstall()
	if exists(b.file) || !exists(other) {
		t.Errorf("want our file gone and the user's file kept")
	}
}

func TestASecondSetupMakesNoSecondBackup(t *testing.T) {
	b := newBox(t, userSettings)
	b.install(opts, t0)
	first := b.read()

	// Nothing to do: nothing is written.
	c := PlanInstall(b.file, opts)
	if c.Changed() {
		t.Fatalf("a second setup wants to change the file")
	}
	if backup := b.install(opts, t0.Add(time.Hour)); backup != "" || b.read() != first || len(b.names()) != 2 {
		t.Errorf("a second setup wrote something: backup %q, files %v", backup, b.names())
	}

	// An upgrade (the program moved) rewrites the hooks but the first backup
	// is still the original, so it stands.
	moved := HookOptions{Exe: "D:/new/swarmtamer.exe", MaxWaitSecs: 480, SpawnWaitSecs: 120}
	if backup := b.install(moved, t0.Add(2*time.Hour)); backup != "" {
		t.Errorf("an upgrade of an untouched file made a second backup: %s", backup)
	}
	if !Installed([]byte(b.read()), moved) || strings.Contains(b.read(), opts.Exe) {
		t.Errorf("the upgrade did not replace the hooks")
	}
	b.uninstall()
	if b.read() != userSettings || len(b.names()) != 1 {
		t.Errorf("uninstall after an upgrade did not restore the original (files %v)", b.names())
	}
}

func TestUninstallKeepsWhatTheUserChangedSinceSetup(t *testing.T) {
	b := newBox(t, userSettings)
	backup := b.install(opts, t0)
	edited := strings.Replace(b.read(), `"model": "opus"`, `"model": "sonnet"`, 1)
	if err := os.WriteFile(b.file, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	r := b.uninstall()
	if r.Exact || r.Delete || r.Nothing {
		t.Errorf("an edited file must be cleaned by hand, not restored: %+v", r)
	}
	want := strings.Replace(userSettings, `"model": "opus"`, `"model": "sonnet"`, 1)
	if got := b.read(); got != want {
		t.Errorf("uninstall should keep the user's edit and take only our hooks out\n--- want\n%s--- got\n%s", want, got)
	}
	if !exists(backup) {
		t.Errorf("the backup should be kept when the file was not restored from it")
	}
	if exists(b.manifest) {
		t.Errorf("the record is still there after uninstall")
	}
}

func TestSetupAgainAfterUserEditsBacksUpAgain(t *testing.T) {
	b := newBox(t, userSettings)
	first := b.install(opts, t0)
	edited := strings.Replace(b.read(), `"model": "opus"`, `"model": "sonnet"`, 1)
	os.WriteFile(b.file, []byte(edited), 0o644)

	moved := HookOptions{Exe: "D:/new/swarmtamer.exe", MaxWaitSecs: 480, SpawnWaitSecs: 120}
	second := b.install(moved, t0.Add(time.Hour))
	if second == "" || second == first {
		t.Fatalf("a file the user edited must be backed up again before it is rewritten (got %q)", second)
	}
	if got, _ := os.ReadFile(second); string(got) != edited {
		t.Errorf("the second backup is not the file as the user left it")
	}
	// Same second, same name: the backup must not overwrite an older one.
	os.WriteFile(b.file, []byte(strings.Replace(b.read(), "sonnet", "haiku", 1)), 0o644)
	third := b.install(opts, t0.Add(time.Hour))
	if third == "" || third == second || !exists(second) {
		t.Errorf("two backups in the same second must get different names (%q, %q)", second, third)
	}

	r := b.uninstall()
	if r.Exact {
		t.Errorf("after user edits there is no exact original to restore")
	}
	want := strings.Replace(userSettings, `"model": "opus"`, `"model": "haiku"`, 1)
	if got := b.read(); got != want {
		t.Errorf("uninstall:\n--- want\n%s--- got\n%s", want, got)
	}
	for _, p := range []string{first, second, third} {
		if !exists(p) {
			t.Errorf("backup %s was deleted although the file was not restored from it", filepath.Base(p))
		}
	}
}

func TestAFileThatChangesBeforeTheWriteIsNotOverwritten(t *testing.T) {
	b := newBox(t, userSettings)
	c := PlanInstall(b.file, opts)
	changed := userSettings + "\n"
	os.WriteFile(b.file, []byte(changed), 0o644)
	if _, err := Install(c, b.manifest, t0); err == nil {
		t.Errorf("Install wrote over a file that changed after it was read")
	}
	if b.read() != changed || len(b.names()) != 1 || exists(b.manifest) {
		t.Errorf("a refused setup left something behind: files %v", b.names())
	}

	b.install(opts, t0)
	m, _ := LoadManifest(b.manifest)
	r := PlanUninstall(b.file, m)
	later := b.read() + "\n"
	os.WriteFile(b.file, []byte(later), 0o644)
	if err := Uninstall(r, b.manifest); err == nil {
		t.Errorf("Uninstall wrote over a file that changed after it was read")
	}
	if b.read() != later {
		t.Errorf("a refused uninstall changed the file")
	}
}

func TestABrokenSettingsFileIsLeftAlone(t *testing.T) {
	broken := "{\n  // comments are not JSON\n  \"model\": \"opus\"\n}\n"
	b := newBox(t, broken)
	c := PlanInstall(b.file, opts)
	if c.Err == nil || c.Changed() {
		t.Fatalf("a file that is not JSON must be refused")
	}
	if _, err := Install(c, b.manifest, t0); err == nil {
		t.Errorf("Install should refuse too")
	}
	m, _ := LoadManifest(b.manifest)
	r := PlanUninstall(b.file, m)
	if r.Err == nil {
		t.Errorf("uninstall should say it cannot read the file")
	}
	if err := Uninstall(r, b.manifest); err == nil {
		t.Errorf("Uninstall should refuse too")
	}
	if b.read() != broken || len(b.names()) != 1 || exists(b.manifest) {
		t.Errorf("a refused file was touched: %v", b.names())
	}
}

func TestALostOrDamagedRecordStillUninstalls(t *testing.T) {
	for _, damage := range []string{"", "{not json", `{"version": 99, "files": []}`} {
		b := newBox(t, userSettings)
		backup := b.install(opts, t0)
		if damage == "" {
			os.Remove(b.manifest)
		} else {
			os.WriteFile(b.manifest, []byte(damage), 0o600)
		}
		m, damaged := LoadManifest(b.manifest)
		if damaged != (damage != "") || len(m.Files) != 0 {
			t.Errorf("LoadManifest(%q): damaged=%v files=%d", damage, damaged, len(m.Files))
		}
		r := b.uninstall()
		if r.Exact || r.Nothing {
			t.Errorf("without the record the hooks are taken out by hand: %+v", r)
		}
		if b.read() != userSettings {
			t.Errorf("the hooks were not taken out cleanly")
		}
		if !exists(backup) {
			t.Errorf("a backup we no longer have a record of must not be deleted")
		}
	}
}

func TestUninstallWithNothingInstalledChangesNothing(t *testing.T) {
	b := newBox(t, userSettings)
	r := b.uninstall()
	if !r.Nothing || b.read() != userSettings || len(b.names()) != 1 {
		t.Errorf("uninstall touched a file that has none of our hooks: %+v", r)
	}
	missing := newBox(t, "\x00")
	if r := missing.uninstall(); !r.Nothing || exists(missing.file) {
		t.Errorf("uninstall of a file that does not exist: %+v", r)
	}
}

func TestALinkedSettingsFileStaysALink(t *testing.T) {
	root := t.TempDir()
	dot := filepath.Join(root, "dotfiles")
	os.MkdirAll(dot, 0o755)
	real := filepath.Join(dot, "claude-settings.json")
	os.WriteFile(real, []byte(userSettings), 0o644)
	b := newBox(t, "\x00")
	if err := os.Symlink(real, b.file); err != nil {
		if isWindows {
			t.Skipf("this Windows account may not create links (%v); the test runs on Linux", err)
		}
		t.Fatal(err)
	}
	b.install(opts, t0)
	if fi, err := os.Lstat(b.file); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("setup replaced the link with a plain file")
	}
	if got, _ := os.ReadFile(real); !Installed(got, opts) {
		t.Errorf("the hooks did not reach the file the link points to")
	}
	b.uninstall()
	if fi, err := os.Lstat(b.file); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("uninstall replaced the link with a plain file")
	}
	if got, _ := os.ReadFile(real); string(got) != userSettings {
		t.Errorf("the linked file was not restored")
	}
	es, _ := os.ReadDir(dot)
	if len(es) != 1 {
		t.Errorf("backups were left next to the linked file")
	}
}

func TestDiffShowsTheChangeAndItsSurroundings(t *testing.T) {
	merged, _, err := Merge([]byte(userSettings), opts)
	if err != nil {
		t.Fatal(err)
	}
	d := Diff([]byte(userSettings), merged, 3)
	added, removed := Count(d)
	if removed != 0 || added < 60 {
		t.Errorf("adding the hooks should only add lines: +%d -%d", added, removed)
	}
	text := strings.Join(d, "\n")
	for _, want := range []string{"@@ line ", "+ " + strings.Repeat(" ", 8) + `"matcher": "Bash|PowerShell",`,
		"+ " + strings.Repeat(" ", 4) + `"SessionEnd": [`, "\n  " + strings.Repeat(" ", 2) + `"greeting"`} {
		if !strings.Contains(text, want) {
			t.Errorf("the diff does not show %q:\n%s", want, text)
		}
	}
	for _, l := range d {
		if strings.Contains(l, `"model": "opus"`) {
			t.Errorf("the diff shows a far-away unchanged line: %q", l)
		}
	}
	// Taking them out is the mirror image.
	back, _, _ := Remove(merged)
	a2, r2 := Count(Diff(merged, back, 0))
	if a2 != 0 || r2 != added {
		t.Errorf("removal diff: +%d -%d, want +0 -%d", a2, r2, added)
	}
	if got := Diff([]byte(userSettings), []byte(userSettings), 3); len(got) != 0 {
		t.Errorf("no change, but a diff: %v", got)
	}
	if got := Diff(nil, []byte("{\n}\n"), 3); len(got) != 3 || got[1] != "+ {" {
		t.Errorf("a new file should show every line as added: %v", got)
	}
	// Windows line endings are not a difference to show.
	crlf := bytes.ReplaceAll([]byte(userSettings), []byte("\n"), []byte("\r\n"))
	if got := Diff([]byte(userSettings), crlf, 3); len(got) != 0 {
		t.Errorf("line endings alone gave a diff of %d lines", len(got))
	}
}

func TestDiscoverFindsToolsByProgramOrFolder(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	os.MkdirAll(filepath.Join(home, ".config", "opencode"), 0o755)
	os.WriteFile(filepath.Join(home, ".gemini"), []byte("a file, not a folder"), 0o644)
	look := func(name string) (string, error) {
		if name == "codex" {
			return "/usr/local/bin/codex", nil
		}
		return "", errors.New("not found")
	}
	got := Discover(home, look)
	var names []string
	for _, g := range got {
		names = append(names, g.Name)
		if g.Hooks != (g.Name == "Claude Code") {
			t.Errorf("%s: hooks=%v", g.Name, g.Hooks)
		}
	}
	if strings.Join(names, ",") != "Claude Code,Codex CLI,OpenCode" {
		t.Errorf("found %v", names)
	}
	if got[1].Found != "/usr/local/bin/codex" || !strings.HasSuffix(got[0].Found, ".claude") {
		t.Errorf("where they were found: %+v", got)
	}
	if n := len(Discover(t.TempDir(), look)); n != 1 {
		t.Errorf("an empty home should give only the program on PATH, got %d", n)
	}
}

func TestRulesNameTheThreeHabits(t *testing.T) {
	r := Rules()
	for _, want := range []string{"swarmtamer run -- <command>", "swarmtamer capacity --json", "dev server"} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules text does not mention %q", want)
		}
	}
}

func TestStatusLineIsOfferedNeverForced(t *testing.T) {
	if !HasStatusLine([]byte(userSettings)) || HasStatusLine([]byte(`{"model": "opus"}`)) || HasStatusLine([]byte("not json")) {
		t.Errorf("HasStatusLine is wrong")
	}
	merged, _, _ := Merge([]byte(`{"model": "opus"}`), opts)
	if HasStatusLine(merged) {
		t.Errorf("setup must not add a status line by itself")
	}
	if got, want := StatusLineSnippet("C:/Program Files/st/swarmtamer.exe"), `"statusLine": {"type": "command", "command": "\"C:/Program Files/st/swarmtamer.exe\" statusline"}`; got != want {
		t.Errorf("snippet for a path with a space:\n got %s\nwant %s", got, want)
	}
	if got := "{" + StatusLineSnippet("/usr/local/bin/swarmtamer") + "}"; !strings.Contains(got, `"/usr/local/bin/swarmtamer statusline"`) || !HasStatusLine([]byte(got)) {
		t.Errorf("snippet is not valid settings JSON: %s", got)
	}
}
