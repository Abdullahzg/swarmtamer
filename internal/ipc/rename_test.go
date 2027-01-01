package ipc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A virus scanner opens what was just written. On Windows that makes the
// rename of the file, or of the folder it is in, fail until it lets go.
// (Elsewhere an open file is no obstacle and the rename works at once.)
func TestRenameWaitsForAnotherProgramToLetGo(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "new.moving"), filepath.Join(dir, "new")
	if err := os.Mkdir(from, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "config.toml"), []byte("slots = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(from, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { f.Close() })
	if err := RenameFS(from, to); err != nil {
		t.Fatalf("the folder was not renamed although the file was let go: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "config.toml")); string(b) != "slots = 2\n" {
		t.Errorf("the file did not come along: %q", b)
	}
}

// A file that is not there is an error, and one that is found at once.
func TestRenameOfAMissingFileFailsAtOnce(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Now()
	if err := RenameFS(filepath.Join(dir, "none"), filepath.Join(dir, "x")); !os.IsNotExist(err) {
		t.Errorf("err %v", err)
	}
	if took := time.Since(t0); took > 2*time.Second {
		t.Errorf("it took %v", took)
	}
}
