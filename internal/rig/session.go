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

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// Session is one guarded test run: preflight, watchdog, heartbeat, a cage,
// and the "nothing left behind" check at the end. Integration tests, the
// stress ladder and the benchmark all go through it, so none of them can
// forget a safety step.
type Session struct {
	Run       string
	Dir       string
	Heartbeat string
	Cage      string
	CageMB    int
	Scale     float64 // CageMB / wanted size: sims scale their sizes by it
	SimExe    string
	GovExe    string
	Home      string // state directory for a governor under test
	Guard     *Guard
	Log       io.Writer

	cage     *exec.Cmd
	cageDone chan int
	light    bool
}

// LightRoomMB is how far above the watchdog line the machine must be for a
// light session (one with no cage and no memory load).
const LightRoomMB = 150

// Bin returns the path of a built binary in the repository's bin directory.
func Bin(name string) (string, error) {
	tmp, err := RepoTmp()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(filepath.Dir(tmp), "bin", name)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%s is not built (run: go run ./tools/dev build)", p)
	}
	return p, nil
}

// SessionOptions selects the kind of run.
type SessionOptions struct {
	Prefix string
	WantMB int  // wanted cage size
	Stress bool // apply the stress rules S1, S2 and S3 instead of the small-cage rule
	// Capacity: the one capacity test (T-CAP-01). Rules S2 and S3 as for a
	// stress run; the cage is what is available less 2.5 GB (S1). WantMB is
	// not used.
	Capacity bool
	Light    bool          // no cage and no memory load: the run starts only small, short processes
	MaxLife  time.Duration // watchdog time limit (default and maximum 10 minutes)
	Log      io.Writer
}

// NewSession runs the preflight and starts the watchdog. It refuses, with a
// plain reason, when the machine does not have safe room.
func NewSession(o SessionOptions) (*Session, error) {
	if o.Log == nil {
		o.Log = os.Stderr
	}
	sim, err := Bin(brand.SimName)
	if err != nil {
		return nil, err
	}
	gov, err := Bin(brand.Name)
	if err != nil {
		return nil, err
	}
	h, err := ReadHeadroom()
	if err != nil {
		return nil, err
	}
	var mb int
	var why string
	if o.Light {
		// Nothing here fills memory, so no room for a cage is needed. The
		// watchdog still runs (it is what ends leftovers), and it must not
		// start so close to its own line that ordinary noise trips it.
		if h.RoomMB < LightRoomMB {
			return nil, fmt.Errorf("preflight refused: %s has %d MB available, %d MB above the watchdog line; even a test with no memory load needs %d MB there. Close some apps and try again.",
				h.Note, h.AvailMB, h.RoomMB, LightRoomMB)
		}
		run := NewRunID(o.Prefix)
		s := &Session{Run: run, Scale: 1, SimExe: sim, GovExe: gov, Log: o.Log, light: true}
		s.Guard, err = StartGuard(sim, run, "", WatchdogOptions{MaxLife: o.MaxLife}, o.Log)
		if err != nil {
			return nil, err
		}
		s.Dir, s.Heartbeat = s.Guard.Dir, s.Guard.Heartbeat
		s.Home = filepath.Join(s.Dir, "home")
		os.MkdirAll(s.Home, 0o755)
		return s, nil
	}
	if o.Stress || o.Capacity {
		if !TripTestPassed() {
			return nil, fmt.Errorf("the watchdog trip test has not passed in this boot session (safety rule S3). Run: go run ./tools/dev triptest")
		}
		if o.Capacity {
			mb, why = CapacityCageMB(h)
			o.WantMB = mb
		} else {
			mb, why = StressCageMB(h, o.WantMB)
		}
	} else {
		mb, why = SmallCageMB(h, o.WantMB)
	}
	if mb == 0 {
		return nil, fmt.Errorf("preflight refused: %s", why)
	}
	run := NewRunID(o.Prefix)
	s := &Session{Run: run, Cage: "swt-cage-" + run, CageMB: mb, Scale: float64(mb) / float64(o.WantMB),
		SimExe: sim, GovExe: gov, Log: o.Log}
	s.Guard, err = StartGuard(sim, run, s.Cage, WatchdogOptions{MaxLife: o.MaxLife}, o.Log)
	if err != nil {
		return nil, err
	}
	s.Dir, s.Heartbeat = s.Guard.Dir, s.Guard.Heartbeat
	s.Home = filepath.Join(s.Dir, "home")
	os.MkdirAll(s.Home, 0o755)
	return s, nil
}

// MB scales a size by the cage scale, with a floor.
func (s *Session) MB(mb int) int { return max(4, int(float64(mb)*s.Scale)) }

// Env is the environment for governor processes of this session.
//
// A governor started with it keeps its state in the run directory, is labelled
// with the run id (so the cleanup check finds it) and exits by itself when
// the run's heartbeat stops.
func (s *Session) Env() []string {
	return append(os.Environ(), brand.Env("HOME")+"="+s.Home, brand.Env("SIM_RUN")+"="+s.Run,
		brand.Env("HEARTBEAT")+"="+s.Heartbeat)
}

// StartCage starts the cage with argv as its command. Sim commands get the
// run marker and heartbeat from the caller.
func (s *Session) StartCage(procs int, argv ...string) error {
	if s.light {
		return fmt.Errorf("a light session has no cage: it must not start memory load")
	}
	if s.cage != nil {
		return fmt.Errorf("the cage is already running")
	}
	args := append([]string{"cage", "--name", s.Cage, "--mb", strconv.Itoa(s.CageMB), "--procs", strconv.Itoa(procs),
		"--info", filepath.Join(s.Dir, "cage.json"), "--"}, argv...)
	c := exec.Command(s.SimExe, args...)
	c.Stdout, c.Stderr = s.Log, s.Log
	c.Env = s.Env()
	if err := c.Start(); err != nil {
		return err
	}
	s.cage = c
	s.cageDone = make(chan int, 1)
	go func() { s.cageDone <- exitCode(c.Wait()) }()
	return nil
}

// CageInfo waits for the cage to report itself.
func (s *Session) CageInfo() (CageInfo, error) {
	var info CageInfo
	p := filepath.Join(s.Dir, "cage.json")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if ReadJSON(p, &info) == nil && info.PID != 0 {
			return info, nil
		}
		if time.Now().After(deadline) {
			return info, fmt.Errorf("the cage did not report within 10 s")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// WaitCage waits for the caged command to finish and returns its exit code.
// It stops early, with an error, when the watchdog trips.
func (s *Session) WaitCage(timeout time.Duration) (int, error) {
	deadline := time.After(timeout)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case code := <-s.cageDone:
			s.cageDone <- code
			return code, nil
		case <-deadline:
			return -1, fmt.Errorf("the caged command was still running after %s", timeout)
		case <-tick.C:
			if ab, ok := s.Guard.Tripped(); ok {
				return -1, fmt.Errorf("watchdog trip: %s", ab.Reason)
			}
		}
	}
}

// Close ends the cage and the watchdog and checks nothing of ours survives
// (safety rule S8). keep lists pids allowed to stay alive.
func (s *Session) Close(keep ...uint32) (WatchdogStatus, error) {
	if s.cage != nil {
		select {
		case code := <-s.cageDone:
			s.cageDone <- code
			// The command ended, but something it started in the background
			// (a governor) may still be inside.
			CloseCage(s.Cage)
		default:
			CloseCage(s.Cage)
			s.cage.Process.Kill()
			select {
			case code := <-s.cageDone:
				s.cageDone <- code
			case <-time.After(5 * time.Second):
			}
		}
	}
	st, _ := s.Guard.Stop()
	var err error
	if ab, ok := s.Guard.Tripped(); ok {
		err = fmt.Errorf("watchdog trip: %s", ab.Reason)
	}
	if left := WaitClean(5*time.Second, keep...); len(left) > 0 {
		names := ""
		for _, p := range left {
			names += fmt.Sprintf(" %d(%s)", p.PID, p.Name)
			KillProc(p.ID())
		}
		if err == nil {
			err = fmt.Errorf("processes survived the run (safety rule S8):%s", names)
		}
	}
	return st, err
}
