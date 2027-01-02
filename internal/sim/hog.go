// Package sim holds the small capped memory hog and the fake agent. They are
// used by the test harness and by the `demo` command (through a hidden
// subcommand of the main binary).
package sim

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// Exit codes.
const (
	ExitOK        = 0
	ExitFail      = 1
	ExitUsage     = 2
	ExitAllocFail = 77 // memory allocation failed: counts as a crash in the benchmark
	ExitOrphaned  = 78 // heartbeat went stale or lifetime ran out
	// ExitNoGovernor: a swarm told to wait for the governor never got an
	// answer from it and started no agent.
	ExitNoGovernor = 79
)

const (
	chunkBytes     = 8 << 20
	pageBytes      = 4096
	staleAfter     = 15 * time.Second
	defaultMaxLife = 10 * time.Minute
	// Safety rule S6: CPU bursts of at most 60 s, then at least 20 s of rest.
	burnBurst = 60 * time.Second
	burnRest  = 20 * time.Second
)

// Mortal enforces safety rule S7: a hard lifetime and a heartbeat file that
// must stay fresh. Every simulated process runs one.
type Mortal struct {
	Heartbeat string
	MaxLife   time.Duration
	start     time.Time
}

// Watch starts the checks in the background. The process exits with
// ExitOrphaned when one fails.
func (m *Mortal) Watch(stderr io.Writer) {
	m.start = time.Now()
	if m.MaxLife <= 0 {
		m.MaxLife = defaultMaxLife
	}
	go func() {
		for {
			time.Sleep(time.Second)
			if time.Since(m.start) > m.MaxLife {
				fmt.Fprintln(stderr, "sim: lifetime limit reached, exiting")
				os.Exit(ExitOrphaned)
			}
			if m.Heartbeat == "" {
				continue
			}
			st, err := os.Stat(m.Heartbeat)
			if err != nil || time.Since(st.ModTime()) > staleAfter {
				// Give a just-started run a moment to create the file.
				if err != nil && time.Since(m.start) < 5*time.Second {
					continue
				}
				fmt.Fprintln(stderr, "sim: heartbeat is stale, exiting")
				os.Exit(ExitOrphaned)
			}
		}
	}()
}

// Hold is a block of touched memory kept resident.
type Hold struct {
	chunks [][]byte
}

// Grow allocates and touches mb more megabytes at about rateMB per second.
func (h *Hold) Grow(mb int, rateMB int) error {
	if rateMB <= 0 {
		rateMB = 400
	}
	perChunk := time.Duration(float64(time.Second) * float64(chunkBytes>>20) / float64(rateMB))
	left := mb << 20
	for left > 0 {
		n := min(left, chunkBytes)
		t0 := time.Now()
		c, err := allocChunk(n)
		if err != nil {
			return err
		}
		touch(c, byte(len(h.chunks)))
		h.chunks = append(h.chunks, c)
		left -= n
		if d := perChunk - time.Since(t0); d > 0 {
			time.Sleep(d)
		}
	}
	return nil
}

// Retouch writes to every page so the memory stays in the working set, the
// way an active job keeps using what it allocated.
func (h *Hold) Retouch(seed byte) {
	for _, c := range h.chunks {
		touch(c, seed)
	}
}

func touch(c []byte, seed byte) {
	for i := 0; i < len(c); i += pageBytes {
		c[i] = seed + byte(i>>12)
	}
}

// burn keeps n OS threads busy while *on is non-zero, in bursts.
func burn(n int, on *atomic.Bool) {
	for i := 0; i < n; i++ {
		go func() {
			runtime.LockOSThread()
			x := uint64(88172645463325252)
			for {
				if !on.Load() {
					time.Sleep(20 * time.Millisecond)
					continue
				}
				burstEnd := time.Now().Add(burnBurst)
				for on.Load() && time.Now().Before(burstEnd) {
					for k := 0; k < 200000; k++ {
						x ^= x << 13
						x ^= x >> 7
						x ^= x << 17
					}
				}
				if on.Load() {
					time.Sleep(burnRest)
				}
			}
		}()
	}
}

// workFor blocks until the process has been running (not frozen) for d. A
// frozen process makes no progress: a long gap between ticks is not counted.
func workFor(d time.Duration, each func()) {
	const tick = 100 * time.Millisecond
	var done time.Duration
	last := time.Now()
	n := 0
	for done < d {
		time.Sleep(tick)
		now := time.Now()
		gap := now.Sub(last)
		last = now
		if gap > time.Second {
			gap = tick // we were suspended; the gap was not work
		}
		done += gap
		if n++; n%20 == 0 && each != nil {
			each()
		}
	}
}

// HogMain runs the memory and CPU hog.
func HogMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hog", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mb := fs.Int("mb", 100, "megabytes to allocate and touch")
	cpu := fs.Int("cpu", 0, "CPU threads to keep busy")
	work := fs.Duration("work", 10*time.Second, "running time needed to finish (time spent frozen does not count)")
	rate := fs.Int("rate", 400, "allocation speed in MB per second")
	hb := fs.String("heartbeat", "", "heartbeat file; exit when it goes stale")
	maxLife := fs.Duration("max-life", defaultMaxLife, "hard lifetime limit")
	fs.String("run", "", "run id (marker)")
	fs.String("tag", "", "free-form tag so the command line is unique")
	fs.String("class", "", "heavy command class this hog stands for")
	stamp := fs.String("stamp", "", "write the moment this process started (MonoMs) to this file")
	intExit := fs.Int("int-exit", 0, "catch Ctrl+C and exit with this code (0: die the default way)")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	if *cpu > max(2, runtime.NumCPU()-4) {
		*cpu = max(2, runtime.NumCPU()-4) // safety rule S6
	}
	if *stamp != "" {
		os.WriteFile(*stamp, []byte(strconv.FormatInt(MonoMs(), 10)), 0o644)
	}
	(&Mortal{Heartbeat: *hb, MaxLife: *maxLife}).Watch(stderr)
	if *intExit != 0 {
		// A command that cleans up on Ctrl+C and reports its own code, the
		// way build tools do.
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		go func() {
			<-sig
			fmt.Fprintln(stderr, "hog: interrupted")
			os.Exit(*intExit)
		}()
	}

	var h Hold
	if err := h.Grow(*mb, *rate); err != nil {
		fmt.Fprintf(stderr, "hog: allocation failed after %d MB: %v\n", len(h.chunks)*(chunkBytes>>20), err)
		return ExitAllocFail
	}
	var on atomic.Bool
	on.Store(true)
	burn(*cpu, &on)
	seed := byte(0)
	workFor(*work, func() { seed++; h.Retouch(seed) })
	on.Store(false)
	fmt.Fprintf(stdout, "hog: done %d MB\n", *mb)
	return ExitOK
}

// MarkerEnv is the environment variable every simulated process carries.
func MarkerEnv() string { return brand.Env("SIM_RUN") }
