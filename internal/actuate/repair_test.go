package actuate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

// T-CHA-04 for the journal, second half: a damaged file does not stay damaged.
// What could be recovered is written afresh, the original is kept beside it
// for the record, and the next start finds nothing wrong.
func TestDamagedJournalIsRepaired(t *testing.T) {
	whole := `{"v":1,"frozen":[{"pid":100,"create":100000,"name":"cargo","at":5},{"pid":101,"create":101000,"name":"rustc","at":5}]}`
	for name, c := range map[string]struct {
		text string
		keep int
	}{
		"cut short":     {whole[:len(whole)-30], 1},
		"junk appended": {whole + "\x00\x00garbage{{{", 2},
		"not json":      {"\x00\xff\xfe{ not json \x1b[31m", 0},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), JournalFile)
			if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			a := New(Options{Journal: path, Backend: &Fake{}, Self: selfPID})
			note := a.Repair()
			if !strings.Contains(note, JournalFile) || !strings.Contains(note, "damaged") {
				t.Errorf("the repair says %q; it must name the file and say it was damaged", note)
			}
			if got := a.FrozenCount(); got != c.keep {
				t.Errorf("%d entries recovered, want %d", got, c.keep)
			}
			// The original is kept for the record.
			if b, err := os.ReadFile(path + ".damaged"); err != nil || !bytes.Equal(b, []byte(c.text)) {
				t.Errorf("the damaged original is not kept beside the journal: %v", err)
			}
			// The journal itself is clean: whole JSON with what was recovered, or no file.
			b, err := os.ReadFile(path)
			if c.keep == 0 {
				if !os.IsNotExist(err) {
					t.Errorf("nothing was recovered, so there must be no journal file (err %v, %q)", err, b)
				}
			} else {
				var doc journalDoc
				if err != nil || json.Unmarshal(b, &doc) != nil || len(doc.Frozen) != c.keep {
					t.Errorf("the journal was not written afresh: err %v, %q", err, b)
				}
			}
			// The next start finds nothing wrong and the same entries.
			b2 := New(Options{Journal: path, Backend: &Fake{}, Self: selfPID})
			if note := b2.Repair(); note != "" || b2.FrozenCount() != c.keep {
				t.Errorf("second start: repair says %q, %d entries (want none, %d)", note, b2.FrozenCount(), c.keep)
			}
		})
	}
	// A journal that was fine is left alone.
	path := filepath.Join(t.TempDir(), JournalFile)
	os.WriteFile(path, []byte(whole), 0o600)
	a := New(Options{Journal: path, Backend: &Fake{}, Self: selfPID})
	if note := a.Repair(); note != "" {
		t.Errorf("a sound journal was 'repaired': %q", note)
	}
	if b, _ := os.ReadFile(path); string(b) != whole {
		t.Errorf("a sound journal was rewritten: %q", b)
	}
	if _, err := os.Stat(path + ".damaged"); !os.IsNotExist(err) {
		t.Errorf("a sound journal got a .damaged copy")
	}
}

// Every command looks for a journal left by a dead governor. A journal that
// is nothing but junk must not make every later command do that work again.
func TestRecoverClearsAJournalOfJunk(t *testing.T) {
	dir := t.TempDir()
	journal, lock := filepath.Join(dir, JournalFile), filepath.Join(dir, ipc.LockFile)
	junk := []byte("\x00\xff\xfe{ not json \x1b[31m")
	if err := os.WriteFile(journal, junk, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, errs, note := Recover(journal, lock); n != 0 || len(errs) != 0 || !strings.Contains(note, "damaged") {
		t.Fatalf("recover: %d thawed, %v, note %q", n, errs, note)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Errorf("the junk journal is still there after a recovery (stat: %v)", err)
	}
	if b, _ := os.ReadFile(journal + ".damaged"); !bytes.Equal(b, junk) {
		t.Errorf("the junk was not kept beside the journal")
	}
}
