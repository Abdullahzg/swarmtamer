//go:build linux

package sample

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Regression (DECISIONS.md D-021): a process started now must carry a start
// stamp of now on the sampler's clock, give or take one tick. Before the fix
// the stamp was up to a second early, by an amount that changed with every
// boot, and nothing that compared it with "now" could be trusted.
func TestStartStampIsOnTheSamplerClock(t *testing.T) {
	s := New()
	before, step := s.Clock()
	if step != tickNs {
		t.Fatalf("step %d, want one tick (%d)", step, tickNs)
	}
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("cannot start a child process: %v", err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	after, _ := s.Clock()

	snap, err := s.Sample()
	if err != nil {
		t.Fatal(err)
	}
	if snap.Clock < after {
		t.Errorf("the sample's clock reading %d is before a reading taken earlier (%d)", snap.Clock, after)
	}
	for i := range snap.Procs {
		p := &snap.Procs[i]
		if int(p.PID) != cmd.Process.Pid {
			continue
		}
		if p.Create < before-step || p.Create > after {
			t.Errorf("start stamp %d is outside [%d, %d]: %d ms from the moment the process was started",
				p.Create, before-step, after, (p.Create-before)/1e6)
		}
		if age := snap.Age(p.Create); age < 0 || age > 5*time.Second {
			t.Errorf("a process started just now is shown as %s old", age)
		}
		if st := snap.StartTime(p.Create); time.Since(st) < 0 || time.Since(st) > 5*time.Second {
			t.Errorf("a process started just now is dated %s", st)
		}
		// The identity must not change between two samplers (two observers).
		other, err := New().Sample()
		if err != nil {
			t.Fatal(err)
		}
		for j := range other.Procs {
			if other.Procs[j].PID == p.PID && other.Procs[j].Create != p.Create {
				t.Errorf("two samplers disagree on the identity of pid %d: %d and %d", p.PID, p.Create, other.Procs[j].Create)
			}
		}
		return
	}
	t.Fatalf("the child process %d is not in the sample", cmd.Process.Pid)
}

// TestGrowHelper is not a test: it is the child process of the test below.
// It takes a little memory, says so, takes 64 MB more when told to, says so,
// and then waits until its input is closed.
func TestGrowHelper(t *testing.T) {
	if os.Getenv("SWT_SAMPLE_GROW") != "1" {
		return
	}
	touch := func(mb int) []byte {
		b := make([]byte, mb<<20)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		return b
	}
	in := bufio.NewReader(os.Stdin)
	small := touch(8)
	fmt.Println("ready")
	in.ReadString('\n')
	big := touch(64)
	fmt.Println("grown")
	in.ReadString('\n')
	_, _ = small[0], big[0]
	os.Exit(0)
}

// Found on real processes (DECISIONS.md D-062): a tracked process's memory
// was read once and the figure reused for 5 seconds, so a job that was still
// growing was measured at whatever it had at the first look (73 MB for a job
// of 150 MB). That figure is what the next jobs of its kind are let in on.
// Growth must show in the very next sample.
func TestTrackedProcessMemoryIsFreshOnEverySample(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestGrowHelper$")
	cmd.Env = append(os.Environ(), "SWT_SAMPLE_GROW=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cannot start a child process: %v", err)
	}
	defer func() { stdin.Close(); cmd.Process.Kill(); cmd.Wait() }()
	out := bufio.NewReader(stdout)
	waitFor := func(word string) {
		t.Helper()
		for {
			line, err := out.ReadString('\n')
			if strings.TrimSpace(line) == word {
				return
			}
			if err != nil {
				t.Fatalf("the child ended before it said %q: %v", word, err)
			}
		}
	}
	waitFor("ready")

	s := New()
	find := func() Proc {
		t.Helper()
		snap, err := s.Sample()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range snap.Procs {
			if int(p.PID) == cmd.Process.Pid {
				return p
			}
		}
		t.Fatalf("the child process %d is not in the sample", cmd.Process.Pid)
		return Proc{}
	}
	child := find()
	s.Track([]ProcID{child.ID()})
	before := find().Mem
	fmt.Fprintln(stdin, "grow")
	waitFor("grown")
	after := find().Mem // well inside the 5 seconds between two exact readings
	t.Logf("before %d MB, after 64 MB more: %d MB", before>>20, after>>20)
	if after < before+60<<20 {
		t.Errorf("the process took 64 MB more and the next sample shows %d MB, was %d MB: the growth is not seen", after>>20, before>>20)
	}
	if after > before+80<<20 {
		t.Errorf("the process took 64 MB more and the next sample shows %d MB, was %d MB: more than it took", after>>20, before>>20)
	}
}
