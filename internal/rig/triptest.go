package rig

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/sample"
)

// Guard is a running watchdog plus the heartbeat that keeps sims alive.
type Guard struct {
	Run       string
	Dir       string
	Heartbeat string
	Cage      string
	cmd       *exec.Cmd
	exited    chan int
	stopBeat  func()
}

// StartGuard starts the heartbeat and the watchdog process for a run and
// waits until the watchdog is watching. No load may start before this returns.
func StartGuard(simExe, run, cage string, o WatchdogOptions, stderr io.Writer) (*Guard, error) {
	dir, err := RunDir(run)
	if err != nil {
		return nil, err
	}
	g := &Guard{Run: run, Dir: dir, Cage: cage, Heartbeat: filepath.Join(dir, "heartbeat"), exited: make(chan int, 1)}
	g.stopBeat = Heartbeat(g.Heartbeat)
	args := []string{"watchdog", "--run", run, "--dir", dir, "--heartbeat", g.Heartbeat}
	if cage != "" {
		args = append(args, "--cage", cage)
	}
	if o.MinAvailMB > 0 {
		args = append(args, "--min-avail-mb", strconv.Itoa(o.MinAvailMB))
	}
	if o.MaxLife > 0 {
		args = append(args, "--max-life", o.MaxLife.String())
	}
	g.cmd = exec.Command(simExe, args...)
	g.cmd.Stderr = stderr
	if err := g.cmd.Start(); err != nil {
		g.stopBeat()
		return nil, err
	}
	go func() { g.exited <- exitCode(g.cmd.Wait()) }()
	ready := filepath.Join(dir, "watchdog.ready")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			return g, nil
		}
		select {
		case code := <-g.exited:
			g.exited <- code
			g.stopBeat()
			return nil, fmt.Errorf("watchdog exited with code %d before it was ready", code)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			g.cmd.Process.Kill()
			g.stopBeat()
			return nil, fmt.Errorf("watchdog was not ready within 10 s")
		}
	}
}

// Tripped reports whether the watchdog has ended the run.
func (g *Guard) Tripped() (*Aborted, bool) {
	var ab Aborted
	if ReadJSON(filepath.Join(g.Dir, "ABORTED.json"), &ab) == nil {
		return &ab, true
	}
	return nil, false
}

// Exited returns the watchdog's exit code if it has exited.
func (g *Guard) Exited() (int, bool) {
	select {
	case code := <-g.exited:
		g.exited <- code
		return code, true
	default:
		return 0, false
	}
}

// Stop ends the watchdog cleanly and returns its report.
func (g *Guard) Stop() (WatchdogStatus, int) {
	os.WriteFile(filepath.Join(g.Dir, "stop"), []byte("stop"), 0o644)
	code := -1
	select {
	case code = <-g.exited:
		g.exited <- code
	case <-time.After(5 * time.Second):
		g.cmd.Process.Kill()
	}
	g.stopBeat()
	var st WatchdogStatus
	ReadJSON(filepath.Join(g.Dir, "watchdog.json"), &st)
	return st, code
}

// TripTest proves the watchdog works before anything else relies on it: a
// 300 MB hog in a small cage must trip a watchdog whose line is set just
// under the current reading, and the watchdog must end the hog and the cage.
func TripTest(simExe string, stdout, stderr io.Writer) int {
	const hogMB, cageMB = 300, 420
	var lastErr string
	for attempt := 1; attempt <= 3; attempt++ {
		h, err := ReadHeadroom()
		if err != nil {
			fmt.Fprintln(stderr, "triptest:", err)
			return ExitUnsafe
		}
		if h.RoomMB < hogMB+200 {
			fmt.Fprintf(stderr, "triptest: %s has %d MB available, %d MB above the watchdog line; even the 300 MB trip test needs %d MB of room. Close some apps and try again.\n",
				h.Note, h.AvailMB, h.RoomMB, hogMB+200)
			return ExitUnsafe
		}
		m, err := sample.ReadMem()
		if err != nil {
			fmt.Fprintln(stderr, "triptest:", err)
			return ExitFail
		}
		availMB := int(m.Avail >> 20)
		run := NewRunID("trip")
		cage := "swt-cage-" + run
		threshold := availMB - hogMB/2
		g, err := StartGuard(simExe, run, cage, WatchdogOptions{MinAvailMB: threshold, MaxLife: time.Minute}, stderr)
		if err != nil {
			fmt.Fprintln(stderr, "triptest:", err)
			return ExitFail
		}
		if _, early := g.Tripped(); early {
			g.Stop()
			lastErr = "memory moved before the hog started"
			continue
		}
		t0 := time.Now()
		c := exec.Command(simExe, "cage", "--name", cage, "--mb", strconv.Itoa(cageMB), "--procs", "8",
			"--info", filepath.Join(g.Dir, "cage.json"), "--",
			simExe, "hog", "--mb", strconv.Itoa(hogMB), "--rate", "200", "--work", "45s",
			"--run", run, "--heartbeat", g.Heartbeat, "--tag", "trip")
		c.Stderr = stderr
		if err := c.Start(); err != nil {
			g.Stop()
			fmt.Fprintln(stderr, "triptest:", err)
			return ExitFail
		}
		cageDone := make(chan struct{})
		go func() { c.Wait(); close(cageDone) }()

		var ab *Aborted
		for time.Since(t0) < 20*time.Second {
			if a, ok := g.Tripped(); ok {
				ab = a
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		tripMs := time.Since(t0).Milliseconds()
		if ab == nil {
			CloseCage(cage)
			KillMarked(sample.New(), run)
			<-cageDone
			g.Stop()
			lastErr = "the hog did not trip the watchdog within 20 s (other programs may have freed memory)"
			fmt.Fprintf(stderr, "triptest: attempt %d: %s\n", attempt, lastErr)
			continue
		}
		// The watchdog tripped. Now check that it really ended everything.
		fail := func(msg string) int {
			CloseCage(cage)
			KillMarked(sample.New(), run)
			g.Stop()
			fmt.Fprintln(stderr, "triptest: FAILED:", msg)
			return ExitFail
		}
		select {
		case <-cageDone:
		case <-time.After(3 * time.Second):
			return fail("the cage was still running 3 s after the trip")
		}
		code := -1
		for i := 0; i < 60; i++ {
			if c, ok := g.Exited(); ok {
				code = c
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if code != ExitTripped {
			return fail(fmt.Sprintf("the watchdog exit code was %d, expected %d", code, ExitTripped))
		}
		if len(ab.Killed) == 0 {
			return fail("the watchdog tripped but found no marked process to end")
		}
		snap, err := sample.New().Sample()
		if err != nil {
			return fail(err.Error())
		}
		if left := Marked(snap, run); len(left) > 0 {
			return fail(fmt.Sprintf("%d marked processes survived the trip", len(left)))
		}
		if CageAlive(cage) {
			return fail("the cage survived the trip")
		}
		g.stopBeat()
		rec := TripRecord{Boot: BootTime(), At: time.Now(), OS: runtime.GOOS, ReactMs: ab.ReactMs, TripMs: tripMs, Run: run}
		if p, err := tripRecordPath(); err == nil {
			WriteJSON(p, rec)
		}
		fmt.Fprintf(stdout, "triptest: PASS  line %d MB, tripped at %d MB after %d ms, ended %d processes and the cage in %d ms\n",
			threshold, ab.AvailMB, tripMs, len(ab.Killed), ab.ReactMs)
		return ExitOK
	}
	fmt.Fprintln(stderr, "triptest: FAILED after 3 attempts:", lastErr)
	return ExitFail
}
