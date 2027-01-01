package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// On Windows the files live in one folder in the home directory, never under
// AppData: a packaged app (the Claude desktop app is one) gets a private copy
// of an AppData folder it creates, so an agent inside it and a terminal
// outside it would not see each other's governor.
func TestWindowsFilesAreInTheHomeDirectoryNotInAppData(t *testing.T) {
	home := filepath.Join("C:", "Users", "u")
	now, old := windowsPaths(home, "", "")
	dir := filepath.Join(home, "."+brand.Name)
	if now.State != dir || now.Config != filepath.Join(dir, "config.toml") {
		t.Errorf("paths in use: %+v, want everything in %s", now, dir)
	}
	if strings.Contains(now.State, "AppData") || strings.Contains(now.Config, "AppData") {
		t.Errorf("the paths in use are under AppData: %+v", now)
	}
	if old.State != filepath.Join(home, "AppData", "Local", brand.Name) ||
		old.Config != filepath.Join(home, "AppData", "Roaming", brand.Name, "config.toml") {
		t.Errorf("paths of an older install: %+v", old)
	}
	// The variables win over the guess, as they did before.
	_, old = windowsPaths(home, filepath.Join("D:", "r"), filepath.Join("D:", "l"))
	if old.State != filepath.Join("D:", "l", brand.Name) || old.Config != filepath.Join("D:", "r", brand.Name, "config.toml") {
		t.Errorf("paths of an older install with the variables set: %+v", old)
	}
}

// An install from before 0.1.2 keeps working where it is until setup has
// moved its files; from then on, and on a fresh install, the new folder is
// used.
func TestAnOlderWindowsInstallIsUsedWhereItIsUntilItIsMoved(t *testing.T) {
	now, old := windowsPaths(filepath.Join("C:", "Users", "u"), "", "")
	there := func(dirs ...string) func(string) bool {
		return func(p string) bool {
			for _, d := range dirs {
				if d == p {
					return true
				}
			}
			return false
		}
	}
	for _, c := range []struct {
		name string
		dirs []string
		want Paths
	}{
		{"a fresh install", nil, now},
		{"an older install, not moved yet", []string{old.State}, old},
		{"only the settings of an older install are left", []string{old.Config}, old},
		{"after the move", []string{now.State}, now},
		{"both folders there", []string{now.State, old.State}, now},
	} {
		if got := pickWindows(now, old, there(c.dirs...), there(c.dirs...)); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// The installer puts the program into the new folder before setup has run.
// That alone does not make the folder the one in use: the settings and the
// history of an older install must not be lost from sight behind it.
func TestTheProgramAloneDoesNotMakeTheNewFolderTheOneInUse(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "."+brand.Name)
	if inUse(dir) {
		t.Error("a folder that is not there is in use")
	}
	if err := os.MkdirAll(filepath.Join(dir, ProgramDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if inUse(dir) {
		t.Error("a folder with only the program in it counts as in use")
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !inUse(dir) {
		t.Error("a folder with the settings file in it does not count as in use")
	}
}
