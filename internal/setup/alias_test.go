package setup

import (
	"os"
	"path/filepath"
	"testing"
)

// One folder can have two spellings: through a link, or on Windows by a short
// name (C:\Users\RUNNER~1 for C:\Users\runneradmin). Setup recorded a new file
// under the spelling it was given when the file's folder did not exist yet;
// uninstall looked the record up under the resolved spelling, found none, and
// left an empty file and its folder behind. The first run of the tests on
// GitHub's Windows machine found it: the temp folder there is a short name.

func aliasedProject(t *testing.T) (root, project, alias string) {
	t.Helper()
	root = t.TempDir()
	project = filepath.Join(root, "a project with a long name")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	alias = otherSpelling(t, project)
	if samePath(alias, project) {
		t.Fatalf("the other spelling is the same one: %s", alias)
	}
	return root, project, alias
}

func TestAPathIsResolvedAsFarAsItExists(t *testing.T) {
	_, project, alias := aliasedProject(t)
	want := filepath.Join(realPath(project), ".claude", "settings.local.json")
	if got := realPath(ProjectSettings(alias)); !samePath(got, want) {
		t.Errorf("a file that is not there yet, in a folder that is not there yet, resolved to\n  %s\nwant\n  %s", got, want)
	}
	deep := filepath.Join(alias, "a", "b", "c.json")
	if got, want := realPath(deep), filepath.Join(realPath(project), "a", "b", "c.json"); !samePath(got, want) {
		t.Errorf("three levels that are not there yet resolved to\n  %s\nwant\n  %s", got, want)
	}
}

func TestAProjectReachedByAnotherSpellingIsCleanedUp(t *testing.T) {
	root, project, alias := aliasedProject(t)
	b := &box{t: t, dir: filepath.Join(alias, ".claude"), manifest: filepath.Join(root, "state", ManifestName)}
	b.file = ProjectSettings(alias)
	b.install(opts, t0)
	if !Installed([]byte(b.read()), opts) {
		t.Fatalf("the new file does not hold the hooks")
	}
	r := b.uninstall()
	if !r.Delete || !r.Exact {
		t.Errorf("uninstall should delete the file setup created (delete %v, exact %v)", r.Delete, r.Exact)
	}
	if exists(b.file) || exists(b.dir) {
		t.Errorf("the file or the folder setup created is still there")
	}
	if !exists(project) {
		t.Errorf("uninstall deleted a folder setup did not create")
	}
	if exists(b.manifest) {
		t.Errorf("the record is still there after uninstall")
	}
}

// A record that holds the other spelling of the path is still found, and the
// folder above the one setup created stays, empty or not.
func TestARecordUnderAnotherSpellingIsFound(t *testing.T) {
	root, project, alias := aliasedProject(t)
	b := &box{t: t, dir: filepath.Join(project, ".claude"), manifest: filepath.Join(root, "state", ManifestName)}
	b.file = ProjectSettings(project)
	b.install(opts, t0)

	m, damaged := LoadManifest(b.manifest)
	if damaged || len(m.Files) != 1 {
		t.Fatalf("want one record, have %d (damaged %v)", len(m.Files), damaged)
	}
	m.Files[0].Path = ProjectSettings(alias)
	m.Files[0].MadeDir = filepath.Join(alias, ".claude")
	if err := m.save(b.manifest); err != nil {
		t.Fatal(err)
	}

	r := b.uninstall()
	if !r.Delete || !r.Exact {
		t.Errorf("uninstall should delete the file setup created (delete %v, exact %v)", r.Delete, r.Exact)
	}
	if exists(b.file) || exists(b.dir) {
		t.Errorf("the file or the folder setup created is still there")
	}
	if !exists(project) {
		t.Errorf("uninstall deleted the project folder, which setup did not create")
	}
	if exists(b.manifest) {
		t.Errorf("the record is still there after uninstall")
	}
}

// Only the folders setup created are taken away, whatever the record says
// about where they start.
func TestOnlyFoldersInsideTheOneSetupMadeAreRemoved(t *testing.T) {
	sep := string(filepath.Separator)
	top := filepath.Join(sep+"home", "me", "app", ".claude")
	for _, c := range []struct {
		dir  string
		want bool
	}{
		{top, true},
		{filepath.Join(top, "deeper"), true},
		{filepath.Join(sep+"home", "me", "app"), false},
		{filepath.Join(sep+"home", "me", "app", ".claude-other"), false},
		{filepath.Join(sep+"home", "me", "a-much-longer-name-than-the-record"), false},
		{sep, false},
	} {
		if got := within(c.dir, top); got != c.want {
			t.Errorf("within(%q, %q) = %v, want %v", c.dir, top, got, c.want)
		}
	}
	if within(top, "") {
		t.Errorf("no recorded folder means nothing is inside it")
	}
}
