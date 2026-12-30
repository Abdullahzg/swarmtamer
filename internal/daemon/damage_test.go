package daemon_test

import (
	"bytes"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// T-CHA-04 at the level of the governor itself: damaged files do not stop it,
// every one it had to ignore is named in its log, and none of them stays
// damaged for the next start.
func TestStartLogsWhatItIgnoredAndCleansUp(t *testing.T) {
	junk := []byte("\x00\xff\xfe{ not json, not toml \x1b[31m")
	var log lockedBuf
	var est, journal string
	r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) {
		if err := o.Paths.EnsureState(); err != nil {
			t.Fatal(err)
		}
		est, journal = o.Paths.File("estimates.json"), o.Paths.File(actuate.JournalFile)
		for _, f := range []string{est, journal} {
			if err := os.WriteFile(f, junk, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		o.Log = &log
		o.Problems = []string{"config.toml could not be read (line 1: bad); using the defaults"}
	})
	r.State()
	got := log.String()
	for _, want := range []string{"config.toml could not be read", "estimates.json", actuate.JournalFile} {
		if !strings.Contains(got, want) {
			t.Errorf("the log does not mention %q:\n%s", want, got)
		}
	}
	for _, f := range []string{est, journal} {
		if b, err := os.ReadFile(f); err == nil && bytes.Equal(b, junk) {
			t.Errorf("%s still holds the damage after the start", f)
		}
		if b, err := os.ReadFile(f + ".damaged"); err != nil || !bytes.Equal(b, junk) {
			t.Errorf("the damaged %s was not kept beside it for the record (err %v)", f, err)
		}
	}
}
