package actuate

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/detect"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// These tests use the real operating system on one harmless child: this test
// binary started again as a "ticker" that prints a number every 10 ms. It
// exits when its input closes or after a minute, whichever is first.

const tickerEnv = "SWARMTAMER_ACTUATE_TICKER"

func TestMain(m *testing.M) {
	if os.Getenv(tickerEnv) == "1" {
		go func() {
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}()
		for end, i := time.Now().Add(time.Minute), 0; time.Now().Before(end); i++ {
			fmt.Println(i)
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type ticker struct {
	cmd   *exec.Cmd
	id    sample.ProcID
	ticks atomic.Int64
	done  chan struct{}
}

func startTicker(t *testing.T) *ticker {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), tickerEnv+"=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	tk := &ticker{cmd: cmd, done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			tk.ticks.Add(1)
		}
		cmd.Wait()
		close(tk.done)
	}()
	t.Cleanup(func() {
		cmd.Process.Kill() // works on a frozen process too
		in.Close()
		select {
		case <-tk.done:
		case <-time.After(5 * time.Second):
			t.Errorf("the ticker (pid %d) did not exit", cmd.Process.Pid)
		}
	})

	// Its identity, as the governor would learn it: from the sampler.
	s := sample.New()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && tk.id.PID == 0 {
		snap, err := s.Sample()
		if err != nil {
			t.Fatal(err)
		}
		for i := range snap.Procs {
			if snap.Procs[i].PID == uint32(cmd.Process.Pid) {
				tk.id = snap.Procs[i].ID()
			}
		}
		if tk.id.PID == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if tk.id.PID == 0 {
		t.Fatal("the sampler never saw the ticker")
	}
	tk.waitTicking(t, "after start")
	return tk
}

// memOf is the memory the sampler reports for a process: what the views show.
func memOf(t *testing.T, id sample.ProcID) uint64 {
	t.Helper()
	snap, err := sample.New().Sample()
	if err != nil {
		t.Fatal(err)
	}
	for i := range snap.Procs {
		if snap.Procs[i].ID() == id {
			return snap.Procs[i].Mem
		}
	}
	t.Fatalf("pid %d is not in the process list", id.PID)
	return 0
}

// ticking reports whether the ticker printed anything in the next 300 ms.
func (tk *ticker) ticking() bool {
	before := tk.ticks.Load()
	time.Sleep(300 * time.Millisecond)
	return tk.ticks.Load() > before
}

func (tk *ticker) waitTicking(t *testing.T, when string) {
	t.Helper()
	before := tk.ticks.Load()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if tk.ticks.Load() > before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s: the ticker is not running", when)
}

func TestRealProcess(t *testing.T) {
	tk := startTicker(t)
	m := members{tk.id: Info{ID: tk.id, Name: filepath.Base(os.Args[0]), Cat: detect.CatWork}}
	journal := filepath.Join(t.TempDir(), JournalFile)
	a := New(Options{Members: m, Journal: journal})

	// The governor never acts on itself or its ancestors, for real.
	self := sample.ProcID{PID: uint32(os.Getpid())}
	if err := a.Check(Freeze, self, 0); !errors.Is(err, ErrSelf) {
		t.Fatalf("freezing ourselves: got %v", err)
	}
	if err := a.Check(Freeze, sample.ProcID{PID: uint32(os.Getppid())}, 0); !errors.Is(err, ErrSelf) {
		t.Fatalf("freezing our parent: got %v", err)
	}

	// A pid that now belongs to a different process: same pid, wrong stamp.
	wrong := sample.ProcID{PID: tk.id.PID, Create: tk.id.Create + 1_000_000_000}
	m[wrong] = Info{ID: wrong, Name: "worker", Cat: detect.CatWork}
	if res := a.FreezeTree([]sample.ProcID{wrong}); !errors.Is(res[0].Err, ErrStale) {
		t.Fatalf("wrong start stamp: got %v, want ErrStale", res[0].Err)
	}
	if !tk.ticking() {
		t.Fatal("a refused freeze stopped the process")
	}
	if a.Frozen(wrong) {
		t.Fatal("the refused freeze is in the journal")
	}

	// Priority: brought down to below normal, and never raised. The test's
	// own priority is what the ticker starts with, and that is not always
	// normal: GitHub's Windows machines run everything at below normal.
	want := "below normal"
	switch before := priority(t, tk.id.PID); before {
	case "normal", "below normal":
	case "idle":
		want = "idle"
	default:
		t.Fatalf("priority before: %s", before)
	}
	if err := a.Lower(tk.id); err != nil {
		t.Fatalf("lower: %v", err)
	}
	if p := priority(t, tk.id.PID); p != want {
		t.Fatalf("priority after lowering: %s, want %s", p, want)
	}

	// Freeze: journal on disk, and the process stops.
	if res := a.FreezeTree([]sample.ProcID{tk.id}); res[0].Err != nil {
		t.Fatalf("freeze: %v", res[0].Err)
	}
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("no journal on disk while frozen: %v", err)
	}
	time.Sleep(100 * time.Millisecond) // lines already in the pipe
	if tk.ticking() {
		t.Fatal("the process kept running after the freeze")
	}
	before := memOf(t, tk.id)
	err := a.Trim(tk.id)
	if err != nil && !errors.Is(err, ErrUnsupported) {
		t.Fatalf("trim: %v", err)
	}
	if tk.ticking() {
		t.Fatal("the process ran while frozen")
	}
	// Where trimming exists (Windows), a frozen process gives its memory
	// back: that is the point of it (spec 5.5, P1).
	if err == nil {
		if after := memOf(t, tk.id); after*2 > before {
			t.Errorf("trim left the frozen process with %d KB of %d KB", after>>10, before>>10)
		} else {
			t.Logf("trim: %d KB before, %d KB after", before>>10, after>>10)
		}
	}

	// Thaw: it runs again and the journal is gone.
	if res := a.ThawTree([]sample.ProcID{tk.id}); res[0].Err != nil {
		t.Fatalf("thaw: %v", res[0].Err)
	}
	tk.waitTicking(t, "after thaw")
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("journal still on disk after thaw (stat: %v)", err)
	}

	// Freeze again, then thaw the way a later command would: by the journal.
	a.FreezeTree([]sample.ProcID{tk.id})
	time.Sleep(100 * time.Millisecond)
	if tk.ticking() {
		t.Fatal("second freeze did not stop the process")
	}
	b := New(Options{Journal: journal}) // knows no members at all
	if n, errs := b.ThawAll(); n != 1 || len(errs) != 0 {
		t.Fatalf("thaw by journal: %d, %v", n, errs)
	}
	tk.waitTicking(t, "after thaw by journal")

	// Ending it needs a reason.
	if err := a.Kill(tk.id, 0); !errors.Is(err, ErrKill) {
		t.Fatalf("kill without a reason: got %v", err)
	}
	if !tk.ticking() {
		t.Fatal("a refused kill ended the process")
	}
	if err := a.Kill(tk.id, KillReap); err != nil {
		t.Fatalf("reap: %v", err)
	}
	select {
	case <-tk.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the process did not end")
	}
	if err := a.Kill(tk.id, KillReap); !errors.Is(err, ErrGone) && !errors.Is(err, ErrStale) {
		t.Fatalf("acting on a process that has exited: got %v, want gone", err)
	}
}

// Another user's process is refused by the real system check, even when the
// tracker (wrongly) says it is a work process of an agent.
func TestRealOtherUser(t *testing.T) {
	snap, err := sample.New().Sample()
	if err != nil {
		t.Fatal(err)
	}
	target, why := otherUsersProcess(snap)
	if target == nil {
		t.Skip(why)
	}
	id := target.ID()
	m := members{id: Info{ID: id, Name: "worker", Cat: detect.CatWork}}
	a := New(Options{Members: m, Journal: filepath.Join(t.TempDir(), JournalFile)})
	for _, act := range []Action{Lower, Freeze, Kill} {
		var err error
		switch act {
		case Lower:
			err = a.Lower(id)
		case Freeze:
			err = a.FreezeTree([]sample.ProcID{id})[0].Err
		case Kill:
			err = a.Kill(id, KillReap)
		}
		if !errors.Is(err, ErrOtherUser) {
			t.Fatalf("%s on %s (pid %d), which is not ours: got %v, want ErrOtherUser", act, target.Name, id.PID, err)
		}
	}
	if a.Frozen(id) {
		t.Fatal("the refused freeze is in the journal")
	}
}
