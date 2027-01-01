//go:build pkg

// Package pkg tests the packaging: the release build and both install
// scripts, against a local folder of release files (the repo is not public
// yet). Run with: go run ./tools/dev pkg
//
// Nothing here touches the real PATH, the real home or any real agent
// settings: every run gets a scratch home, a scratch Claude Code folder, a
// scratch folder for the program's own files and an explicit install folder.
package pkg

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
)

const windows = runtime.GOOS == "windows"

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			t.Fatal("no go.mod above the test")
		}
		dir = up
	}
}

var (
	distOnce sync.Once
	distDir  string
	distErr  string
)

// dist returns a folder of release files. SWARMTAMER_PKG_DIST names one
// built elsewhere (the Linux run uses the folder built on Windows);
// otherwise the release task builds the two platforms the tests need.
func dist(t *testing.T) string {
	t.Helper()
	distOnce.Do(func() {
		if d := os.Getenv("SWARMTAMER_PKG_DIST"); d != "" {
			distDir = d
			return
		}
		root := repoRoot(t)
		distDir = filepath.Join(root, ".tmp", "pkg-dist")
		c := exec.Command("go", "run", "./tools/dev", "release", "--out="+distDir, "--only=windows/amd64,linux/amd64")
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			distErr = string(out) + err.Error()
		}
	})
	if distErr != "" {
		t.Fatalf("release build failed:\n%s", distErr)
	}
	return distDir
}

// scratch is one user's world for one install.
type scratch struct {
	t        *testing.T
	root     string
	home     string
	claude   string
	settings string
	own      string
	inst     string
	env      []string
}

const theirSettings = "{\n  \"model\": \"opus\"\n}\n"

func newScratch(t *testing.T) *scratch {
	t.Helper()
	root := t.TempDir()
	s := &scratch{t: t, root: root, home: filepath.Join(root, "home"), own: filepath.Join(root, "own"), inst: filepath.Join(root, "apps", "st")}
	s.claude = filepath.Join(s.home, ".claude")
	s.settings = filepath.Join(s.claude, "settings.json")
	if err := os.MkdirAll(s.claude, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.settings, []byte(theirSettings), 0o644); err != nil {
		t.Fatal(err)
	}
	// The real environment, minus everything that names a real user folder.
	drop := map[string]bool{"HOME": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true, "CLAUDE_CONFIG_DIR": true,
		"XDG_CONFIG_HOME": true, "XDG_STATE_HOME": true, "SHELL": true,
		strings.ToUpper(brand.Env("HOME")): true, strings.ToUpper(brand.Env("DISABLE")): true}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !drop[strings.ToUpper(k)] {
			s.env = append(s.env, kv)
		}
	}
	s.env = append(s.env, "HOME="+s.home, "USERPROFILE="+s.home,
		"APPDATA="+filepath.Join(s.home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(s.home, "AppData", "Local"),
		"CLAUDE_CONFIG_DIR="+s.claude, brand.Env("HOME")+"="+s.own, "SHELL=/bin/bash")
	return s
}

func (s *scratch) run(extraEnv []string, name string, args ...string) (string, int) {
	s.t.Helper()
	c := exec.Command(name, args...)
	c.Dir = repoRoot(s.t)
	c.Env = append(append([]string{}, s.env...), extraEnv...)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	code := 0
	if err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return out.String(), code
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// tampered returns a copy of the release folder in which one byte of the
// archive for this test has been changed.
func tampered(t *testing.T, suffix string) string {
	t.Helper()
	src, dst := dist(t), filepath.Join(t.TempDir(), "rel")
	os.MkdirAll(dst, 0o755)
	es, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	hit := false
	for _, e := range es {
		if e.IsDir() {
			continue
		}
		data := []byte(read(t, filepath.Join(src, e.Name())))
		if strings.HasSuffix(e.Name(), suffix) {
			data[len(data)/2] ^= 0xFF
			hit = true
		}
		os.WriteFile(filepath.Join(dst, e.Name()), data, 0o644)
	}
	if !hit {
		t.Fatalf("no archive ending in %s in %s", suffix, src)
	}
	return dst
}

// ---- install.ps1 (Windows) ----

func ps(s *scratch, args ...string) (string, int) {
	a := append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass"}, args...)
	return s.run(nil, "powershell.exe", a...)
}

func userPath(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"[Environment]::GetEnvironmentVariable('Path','User')").Output()
	if err != nil {
		t.Fatalf("cannot read the user PATH: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestInstallPs1FromALocalFolder(t *testing.T) {
	if !windows {
		t.Skip("install.ps1 is the Windows installer; install.sh is tested on this system")
	}
	rel := dist(t)
	s := newScratch(t)
	before := userPath(t)

	out, code := ps(s, "-File", "install.ps1", "-FromDir", rel, "-InstallDir", s.inst, "-PathScope", "Process", "-Yes")
	if code != 0 {
		t.Fatalf("install.ps1 exit %d:\n%s", code, out)
	}
	for _, want := range []string{"Checksum OK: swarmtamer_" + brand.Version + "_windows_amd64.zip", "Installed swarmtamer " + brand.Version,
		"Added " + s.inst + " to your PATH", "Wrote " + s.settings, "swarmtamer uninstall"} {
		if !strings.Contains(out, want) {
			t.Errorf("the installer does not say %q:\n%s", want, out)
		}
	}
	exe := filepath.Join(s.inst, "swarmtamer.exe")
	for _, p := range []string{exe, filepath.Join(s.inst, "swt.exe")} {
		if v, code := s.run(nil, p, "version"); code != 0 || strings.TrimSpace(v) != "swarmtamer "+brand.Version {
			t.Errorf("%s version: exit %d, %q", filepath.Base(p), code, v)
		}
	}
	// Setup ran against the scratch settings and wired the installed program.
	o := setup.HookOptions{Exe: setup.HookExe(exe), MaxWaitSecs: 480, SpawnWaitSecs: 120}
	if !setup.Installed([]byte(read(t, s.settings)), o) {
		t.Errorf("the hooks for %s are not in the settings file:\n%s", o.Exe, read(t, s.settings))
	}
	if !exists(filepath.Join(s.own, "config.toml")) {
		t.Errorf("setup did not write the program's own settings into the scratch folder")
	}

	// Installing again over a copy that exists (an upgrade) works and leaves
	// no stray files.
	out, code = ps(s, "-File", "install.ps1", "-FromDir", rel, "-InstallDir", s.inst, "-NoPath", "-NoSetup")
	if code != 0 || !strings.Contains(out, "PATH was not changed") || !strings.Contains(out, "Next: swarmtamer setup") {
		t.Fatalf("second install exit %d:\n%s", code, out)
	}
	es, _ := os.ReadDir(s.inst)
	if len(es) != 2 {
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		t.Errorf("the install folder should hold the program and its short name, has %v", names)
	}

	// And it all comes out again.
	if out, code := s.run(nil, exe, "uninstall", "--yes", "--purge"); code != 0 {
		t.Errorf("uninstall exit %d:\n%s", code, out)
	}
	if got := read(t, s.settings); got != theirSettings {
		t.Errorf("after uninstall the settings are not the original:\n%s", got)
	}
	if exists(s.own) {
		t.Errorf("uninstall --purge left the program's own folder behind")
	}
	if after := userPath(t); after != before {
		t.Fatalf("THE REAL USER PATH CHANGED during the test.\nbefore: %s\nafter:  %s", before, after)
	}
}

// without returns the environment with one variable taken out.
func without(env []string, key string) []string {
	var out []string
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, key) {
			out = append(out, kv)
		}
	}
	return out
}

// With nothing said about where it goes, the program and its own files are
// in one folder in the home directory and not under AppData: Windows gives a
// packaged app (one from the Microsoft Store) a private copy of an AppData
// folder that it creates, and an agent inside such an app may be what runs
// the installer. -EveryChat reaches setup: Claude Code gets the call that
// tells each chat, and a tool whose folder is there gets the note in its
// rules file. All of it comes out again.
func TestInstallPs1GoesToTheHomeFolderAndCanPutItInEveryChat(t *testing.T) {
	if !windows {
		t.Skip("install.ps1 is the Windows installer; install.sh is tested on this system")
	}
	rel := dist(t)
	s := newScratch(t)
	// As on a real PC: nothing names the program's own folder.
	s.env = without(s.env, brand.Env("HOME"))
	before := userPath(t)
	codex := filepath.Join(s.home, ".codex")
	if err := os.MkdirAll(codex, 0o755); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(s.home, ".swarmtamer")
	inst := filepath.Join(own, "bin")
	exe := filepath.Join(inst, "swarmtamer.exe")
	t.Cleanup(func() { s.run(nil, exe, "down") })

	out, code := ps(s, "-File", "install.ps1", "-FromDir", rel, "-PathScope", "Process", "-Yes", "-EveryChat")
	if code != 0 {
		t.Fatalf("install.ps1 exit %d:\n%s", code, out)
	}
	for _, want := range []string{"Installed swarmtamer " + brand.Version + " in " + inst, "Added " + inst + " to your PATH",
		"Wrote " + s.settings, "In every chat"} {
		if !strings.Contains(out, want) {
			t.Errorf("the installer does not say %q:\n%s", want, out)
		}
	}
	if !exists(exe) || !exists(filepath.Join(inst, "swt.exe")) {
		t.Fatalf("the program or its short name is not in %s:\n%s", inst, out)
	}
	if !exists(filepath.Join(own, "config.toml")) {
		t.Errorf("the program's own settings are not in %s", own)
	}
	for _, p := range []string{filepath.Join(s.home, "AppData", "Roaming", "swarmtamer"), filepath.Join(s.home, "AppData", "Local", "swarmtamer"),
		filepath.Join(s.home, "AppData", "Local", "Programs", "swarmtamer")} {
		if exists(p) {
			t.Errorf("a fresh install must put nothing under AppData, but %s is there", p)
		}
	}
	if !setup.HasEveryChat([]byte(read(t, s.settings))) {
		t.Errorf("-EveryChat did not reach setup: the call that tells each chat is not in the settings:\n%s", read(t, s.settings))
	}
	rules := filepath.Join(codex, "AGENTS.md")
	if !exists(rules) || !setup.HasRules([]byte(read(t, rules))) {
		t.Errorf("the note is not in the rules file of the tool whose folder is there (%s)", rules)
	}

	if out, code := s.run(nil, exe, "uninstall", "--yes", "--purge"); code != 0 {
		t.Errorf("uninstall exit %d:\n%s", code, out)
	}
	if got := read(t, s.settings); got != theirSettings {
		t.Errorf("after uninstall the settings are not the original:\n%s", got)
	}
	if exists(rules) {
		t.Errorf("uninstall left the rules file that setup created: %s", rules)
	}
	if exists(filepath.Join(own, "config.toml")) {
		t.Errorf("uninstall --purge left the program's own settings behind")
	}
	if !exists(exe) {
		t.Errorf("uninstall --purge must leave the program itself where it is (it is running)")
	}
	if after := userPath(t); after != before {
		t.Fatalf("THE REAL USER PATH CHANGED during the test.\nbefore: %s\nafter:  %s", before, after)
	}
}

// An install from before 0.1.2 is in AppData\Local\Programs. The hooks in the
// person's settings point at that copy, so a newer installer updates it where
// it is and does not start a second one.
func TestInstallPs1UpdatesAnOlderInstallWhereItIs(t *testing.T) {
	if !windows {
		t.Skip("install.ps1 is the Windows installer; install.sh is tested on this system")
	}
	rel := dist(t)
	s := newScratch(t)
	older := filepath.Join(s.home, "AppData", "Local", "Programs", "swarmtamer")
	if out, code := ps(s, "-File", "install.ps1", "-FromDir", rel, "-InstallDir", older, "-NoPath", "-NoSetup"); code != 0 {
		t.Fatalf("placing the older install: exit %d:\n%s", code, out)
	}
	out, code := ps(s, "-File", "install.ps1", "-FromDir", rel, "-NoPath", "-NoSetup")
	if code != 0 || !strings.Contains(out, "Installed swarmtamer "+brand.Version+" in "+older) {
		t.Fatalf("the older install was not updated where it is: exit %d:\n%s", code, out)
	}
	if exists(filepath.Join(s.home, ".swarmtamer")) {
		t.Errorf("a second copy was started in the home folder beside the older install")
	}
	if es, _ := os.ReadDir(older); len(es) != 2 {
		t.Errorf("the older folder should hold the program and its short name, has %d files", len(es))
	}
}

// Windows PowerShell that is started by a program which itself runs under
// PowerShell 7 inherits PowerShell 7's module folders. Their copy of the
// Utility module hides Windows PowerShell's own, and with it Get-FileHash,
// which there is a script function of that module: "The term 'Get-FileHash'
// is not recognized". An agent tool started from a PowerShell 7 terminal is
// such a program, and so is the test job on GitHub, where this was found.
// The installer must not need anything those folders can hide.
func TestInstallPs1WhenStartedFromInsidePowerShell7(t *testing.T) {
	if !windows {
		t.Skip("install.ps1 is the Windows installer")
	}
	rel := dist(t)
	s := newScratch(t)

	// A stand-in for PowerShell 7's module folder: the same module names,
	// marked for the newer edition, as that folder has them.
	newer := filepath.Join(t.TempDir(), "PowerShell", "7", "Modules")
	for name, body := range map[string]string{
		"Microsoft.PowerShell.Utility": `@{
GUID = "1DA87E53-152B-403E-98DC-74D7B4D63D59"
ModuleVersion = "7.0.0.0"
CompatiblePSEditions = @("Core")
PowerShellVersion = "3.0"
CmdletsToExport = @("Get-FileHash", "Write-Host", "Invoke-WebRequest", "Add-Type")
FunctionsToExport = @()
NestedModules = @("Microsoft.PowerShell.Commands.Utility.dll")
}
`,
		"Microsoft.PowerShell.Archive": `@{
GUID = "eb74e8da-9ae2-482a-a648-e96550fb8733"
ModuleVersion = "7.0.0.0"
CompatiblePSEditions = @("Core")
PowerShellVersion = "7.0"
FunctionsToExport = @("Expand-Archive", "Compress-Archive")
RootModule = "Microsoft.PowerShell.Archive.psm1"
}
`,
	} {
		dir := filepath.Join(newer, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".psd1"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"PSModulePath=" + newer + ";" + os.Getenv("PSModulePath")}

	// The stand-in must do what the real folder does, or this proves nothing.
	out, _ := s.run(env, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"[bool](Get-Command Get-FileHash -ErrorAction SilentlyContinue)")
	if strings.TrimSpace(out) != "False" {
		t.Fatalf("Get-FileHash is still there with the newer module folder first (%q): the stand-in does not hide it", strings.TrimSpace(out))
	}

	// The installer's own checksum is the checksum everyone else computes.
	zip := filepath.Join(rel, "swarmtamer_"+brand.Version+"_windows_amd64.zip")
	want := sha256.Sum256([]byte(read(t, zip)))
	out, code := s.run(env, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
		"$env:SWARMTAMER_INSTALL_LIB = '1'; . .\\install.ps1; Get-Sha256 '"+zip+"'")
	if code != 0 || strings.TrimSpace(out) != hex.EncodeToString(want[:]) {
		t.Errorf("Get-Sha256: exit %d, got %q, want %s", code, strings.TrimSpace(out), hex.EncodeToString(want[:]))
	}

	a := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "install.ps1"}
	out, code = s.run(env, "powershell.exe", append(a, "-FromDir", rel, "-InstallDir", s.inst, "-NoPath", "-NoSetup")...)
	if code != 0 || !strings.Contains(out, "Checksum OK: swarmtamer_"+brand.Version+"_windows_amd64.zip") || !strings.Contains(out, "Installed swarmtamer "+brand.Version) {
		t.Fatalf("install.ps1 started the way a program under PowerShell 7 starts it: exit %d\n%s", code, out)
	}
	if v, code := s.run(nil, filepath.Join(s.inst, "swarmtamer.exe"), "version"); code != 0 || strings.TrimSpace(v) != "swarmtamer "+brand.Version {
		t.Errorf("the installed program: exit %d, %q", code, v)
	}

	// The checksum is still a real check there: a changed archive is refused.
	other := filepath.Join(t.TempDir(), "inst2")
	out, code = s.run(env, "powershell.exe", append(a, "-FromDir", tampered(t, "_windows_amd64.zip"), "-InstallDir", other, "-NoPath", "-NoSetup")...)
	if code == 0 || !strings.Contains(out, "does not match its published checksum. Nothing was installed.") || exists(other) {
		t.Errorf("a changed archive must be refused there too: exit %d\n%s", code, out)
	}
}

func TestInstallPs1RefusesWhatDoesNotMatchItsChecksum(t *testing.T) {
	if !windows {
		t.Skip("install.ps1 is the Windows installer")
	}
	s := newScratch(t)
	out, code := ps(s, "-File", "install.ps1", "-FromDir", tampered(t, "_windows_amd64.zip"), "-InstallDir", s.inst, "-PathScope", "Process", "-Yes")
	if code == 0 || !strings.Contains(out, "does not match its published checksum. Nothing was installed.") {
		t.Errorf("a changed archive must be refused: exit %d\n%s", code, out)
	}
	if exists(s.inst) || read(t, s.settings) != theirSettings {
		t.Errorf("something was installed or changed after a failed checksum")
	}

	// A release with no build for this machine is refused before anything is read.
	empty := filepath.Join(t.TempDir(), "rel")
	os.MkdirAll(empty, 0o755)
	os.WriteFile(filepath.Join(empty, "checksums.txt"), []byte(strings.Repeat("0", 64)+"  swarmtamer_9.9.9_linux_amd64.tar.gz\n"), 0o644)
	out, code = ps(s, "-File", "install.ps1", "-FromDir", empty, "-InstallDir", s.inst)
	if code == 0 || !strings.Contains(out, "no Windows amd64 build") {
		t.Errorf("a release without a Windows build: exit %d\n%s", code, out)
	}
	out, code = ps(s, "-File", "install.ps1", "-FromDir", t.TempDir(), "-InstallDir", s.inst)
	if code == 0 || !strings.Contains(out, "No checksums.txt") {
		t.Errorf("a folder without checksums: exit %d\n%s", code, out)
	}
	if exists(s.inst) {
		t.Errorf("a refused install created the install folder")
	}
}

func TestInstallPs1PathRule(t *testing.T) {
	if !windows {
		t.Skip("install.ps1 is the Windows installer")
	}
	s := newScratch(t)
	script := `$env:SWARMTAMER_INSTALL_LIB = '1'; . .\install.ps1
Get-PathWith 'C:\a;C:\b' 'C:\B\'
Get-PathWith 'C:\a' 'C:\new\'
Get-PathWith '' 'C:\new'
Get-PathWith 'C:\a;;C:\b;' 'C:\c'
Get-PathWith 'C:\Program Files\x;C:\a' 'C:\program files\X'`
	out, code := ps(s, "-Command", script)
	want := "C:\\a;C:\\b\nC:\\a;C:\\new\nC:\\new\nC:\\a;C:\\b;C:\\c\nC:\\Program Files\\x;C:\\a\n"
	if got := strings.ReplaceAll(out, "\r\n", "\n"); code != 0 || got != want {
		t.Errorf("PATH rule: exit %d\n--- want\n%s--- got\n%s", code, want, got)
	}
	if exists(s.inst) {
		t.Errorf("loading the functions installed something")
	}
}

// ---- install.sh (Linux and macOS; its logic also under Git Bash) ----

// shell returns the shell to run install.sh with, and whether the installed
// program can be executed here.
func shell(t *testing.T) (sh string, native bool) {
	t.Helper()
	if !windows {
		return "sh", true
	}
	// Not "bash" from PATH: on Windows that can be the WSL launcher.
	gitBash := `C:\Program Files\Git\bin\bash.exe`
	if !exists(gitBash) {
		t.Skip("Git Bash is not installed; install.sh is tested on Linux")
	}
	return gitBash, false
}

func TestInstallShFromALocalFolder(t *testing.T) {
	sh, native := shell(t)
	rel := dist(t)
	s := newScratch(t)
	var env []string
	args := []string{"install.sh", "--from-dir", rel, "--install-dir", s.inst}
	if native {
		args = append(args, "--yes")
	} else {
		// Git Bash on Windows: the script's own steps are checked with the
		// Linux build; the installed program is not run.
		env = []string{"SWARMTAMER_INSTALL_OS=Linux", "SWARMTAMER_INSTALL_ARCH=x86_64"}
		args = append(args, "--no-setup")
	}
	out, code := s.run(env, sh, args...)
	if code != 0 {
		t.Fatalf("install.sh exit %d:\n%s", code, out)
	}
	prog := filepath.Join(s.inst, "swarmtamer")
	profile := filepath.Join(s.home, ".bashrc")
	for _, want := range []string{"Checksum OK: swarmtamer_" + brand.Version + "_linux_amd64.tar.gz", "Installed swarmtamer", "to your PATH in "} {
		if !strings.Contains(out, want) {
			t.Errorf("the installer does not say %q:\n%s", want, out)
		}
	}
	if !exists(prog) || !exists(filepath.Join(s.inst, "swt")) {
		t.Fatalf("the program or its short name is not in %s", s.inst)
	}
	line := "# added by swarmtamer install"
	if got := read(t, profile); strings.Count(got, line) != 1 || !strings.Contains(got, "export PATH=") {
		t.Errorf("the profile should gain one marked PATH line:\n%s", got)
	}
	if native {
		if v, code := s.run(nil, prog, "version"); code != 0 || strings.TrimSpace(v) != "swarmtamer "+brand.Version {
			t.Errorf("version: exit %d, %q", code, v)
		}
		o := setup.HookOptions{Exe: setup.HookExe(prog), MaxWaitSecs: 480, SpawnWaitSecs: 120}
		if !setup.Installed([]byte(read(t, s.settings)), o) {
			t.Errorf("the hooks for %s are not in the settings file:\n%s", o.Exe, read(t, s.settings))
		}
	} else if read(t, s.settings) != theirSettings {
		t.Errorf("--no-setup changed the settings")
	}

	// Again: the profile is not given a second line.
	out, code = s.run(env, sh, append(args, "--no-setup")...)
	if code != 0 {
		t.Fatalf("second install exit %d:\n%s", code, out)
	}
	if got := read(t, profile); strings.Count(got, line) != 1 {
		t.Errorf("a second install added a second PATH line:\n%s", got)
	}
	// --no-path leaves every profile alone.
	s2 := newScratch(t)
	out, code = s2.run(env, sh, "install.sh", "--from-dir", rel, "--install-dir", s2.inst, "--no-path", "--no-setup")
	if code != 0 || !strings.Contains(out, "PATH was not changed") {
		t.Fatalf("--no-path exit %d:\n%s", code, out)
	}
	for _, p := range []string{".bashrc", ".zshrc", ".profile"} {
		if exists(filepath.Join(s2.home, p)) {
			t.Errorf("--no-path wrote %s", p)
		}
	}
	if native {
		if out, code := s.run(nil, prog, "uninstall", "--yes", "--purge"); code != 0 {
			t.Errorf("uninstall exit %d:\n%s", code, out)
		}
		if got := read(t, s.settings); got != theirSettings {
			t.Errorf("after uninstall the settings are not the original:\n%s", got)
		}
	}
}

// --every-chat reaches setup, here on the system the program runs on.
func TestInstallShCanPutItInEveryChat(t *testing.T) {
	sh, native := shell(t)
	if !native {
		t.Skip("the installed Linux program cannot run here; install.ps1 is tested with -EveryChat on this system")
	}
	rel := dist(t)
	s := newScratch(t)
	gemini := filepath.Join(s.home, ".gemini")
	if err := os.MkdirAll(gemini, 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := s.run(nil, sh, "install.sh", "--from-dir", rel, "--install-dir", s.inst, "--no-path", "--yes", "--every-chat")
	if code != 0 || !strings.Contains(out, "In every chat") {
		t.Fatalf("install.sh --every-chat exit %d:\n%s", code, out)
	}
	if !setup.HasEveryChat([]byte(read(t, s.settings))) {
		t.Errorf("--every-chat did not reach setup:\n%s", read(t, s.settings))
	}
	rules := filepath.Join(gemini, "GEMINI.md")
	if !exists(rules) || !setup.HasRules([]byte(read(t, rules))) {
		t.Errorf("the note is not in %s", rules)
	}
	prog := filepath.Join(s.inst, "swarmtamer")
	if out, code := s.run(nil, prog, "uninstall", "--yes", "--purge"); code != 0 {
		t.Errorf("uninstall exit %d:\n%s", code, out)
	}
	if got := read(t, s.settings); got != theirSettings {
		t.Errorf("after uninstall the settings are not the original:\n%s", got)
	}
	if exists(rules) {
		t.Errorf("uninstall left the rules file that setup created: %s", rules)
	}
}

func TestInstallShRefusesWhatDoesNotMatchItsChecksum(t *testing.T) {
	sh, native := shell(t)
	s := newScratch(t)
	var env []string
	if !native {
		env = []string{"SWARMTAMER_INSTALL_OS=Linux", "SWARMTAMER_INSTALL_ARCH=x86_64"}
	}
	out, code := s.run(env, sh, "install.sh", "--from-dir", tampered(t, "_linux_amd64.tar.gz"), "--install-dir", s.inst, "--yes")
	if code == 0 || !strings.Contains(out, "does not match its published checksum. Nothing was installed.") {
		t.Errorf("a changed archive must be refused: exit %d\n%s", code, out)
	}
	if exists(s.inst) || exists(filepath.Join(s.home, ".bashrc")) || read(t, s.settings) != theirSettings {
		t.Errorf("something was installed or changed after a failed checksum")
	}

	for name, tc := range map[string]struct {
		env  []string
		args []string
		say  string
	}{
		"no build for this processor": {[]string{"SWARMTAMER_INSTALL_OS=Linux", "SWARMTAMER_INSTALL_ARCH=riscv64"}, []string{"--from-dir", dist(t)}, "no build for this processor"},
		"windows":                     {[]string{"SWARMTAMER_INSTALL_OS=MINGW64_NT-10.0", "SWARMTAMER_INSTALL_ARCH=x86_64"}, []string{"--from-dir", dist(t)}, "On Windows use install.ps1"},
		"release without this build":  {[]string{"SWARMTAMER_INSTALL_OS=Darwin", "SWARMTAMER_INSTALL_ARCH=arm64"}, []string{"--from-dir", dist(t)}, "no darwin arm64 build"},
		"no checksums":                {env, []string{"--from-dir", t.TempDir()}, "no checksums.txt"},
		"unknown option":              {env, []string{"--frobnicate"}, "unknown option --frobnicate"},
	} {
		out, code := s.run(tc.env, sh, append([]string{"install.sh", "--install-dir", s.inst}, tc.args...)...)
		if code == 0 || !strings.Contains(out, tc.say) {
			t.Errorf("%s: exit %d, want a refusal saying %q:\n%s", name, code, tc.say, out)
		}
	}
	if exists(s.inst) {
		t.Errorf("a refused install created the install folder")
	}
}
