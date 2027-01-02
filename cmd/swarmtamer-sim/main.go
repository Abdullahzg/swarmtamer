// Command swarmtamer-sim is the test harness: fake agents, the memory cage,
// the watchdog and the stress ladder. It is never shipped in releases.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/bench"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: swarmtamer-sim hog|agent|swarm|cage|watchdog|triptest|clean|mem|bench [options]")
		return rig.ExitUsage
	}
	switch args[0] {
	case "hog", "agent", "swarm", "nop":
		return sim.Main(args, stdout, stderr)
	case "boxview":
		return rig.BoxViewMain(args[1:], os.Stdout, os.Stderr)
	case "cage":
		return rig.CageMain(args[1:], stdout, stderr)
	case "bench":
		return bench.Main(args[1:], stdout, stderr)
	case "watchdog":
		return watchdogMain(args[1:], stderr)
	case "triptest":
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return rig.ExitFail
		}
		code := rig.TripTest(self, stdout, stderr)
		if left := rig.WaitClean(3 * time.Second); len(left) > 0 {
			fmt.Fprintf(stderr, "triptest: %d of our processes survived (safety rule S8)\n", len(left))
			return rig.ExitFail
		}
		return code
	case "interrupt":
		// Press Ctrl+C on another process group (used by the `run` test).
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: interrupt <pid>")
			return rig.ExitUsage
		}
		pid, err := strconv.Atoi(args[1])
		if err == nil {
			err = rig.InterruptGroup(pid)
		}
		if err != nil {
			fmt.Fprintln(stderr, "interrupt:", err)
			return rig.ExitFail
		}
		return rig.ExitOK
	case "probe-hook":
		return probeHook(args[1:])
	case "clean":
		return cleanMain(args[1:], stdout, stderr)
	case "mem":
		return memMain(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	return rig.ExitUsage
}

func watchdogMain(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("watchdog", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o rig.WatchdogOptions
	fs.StringVar(&o.Run, "run", "", "run id whose marked processes to end on a trip")
	fs.StringVar(&o.Dir, "dir", "", "run directory")
	fs.StringVar(&o.Cage, "cage", "", "cage to close on a trip")
	fs.StringVar(&o.Heartbeat, "heartbeat", "", "heartbeat file of the test runner")
	fs.IntVar(&o.MinAvailMB, "min-avail-mb", 0, "trip below this much host available memory (default: the safety line)")
	fs.DurationVar(&o.MaxLife, "max-life", 0, "time limit (default and maximum 10m)")
	if fs.Parse(args) != nil {
		return rig.ExitUsage
	}
	return rig.Watchdog(o, stderr)
}

func cleanMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(stderr)
	kill := fs.Bool("kill", false, "end what is found (only our own test processes)")
	wait := fs.Duration("wait", 2*time.Second, "how long to wait for processes to exit by themselves")
	if fs.Parse(args) != nil {
		return rig.ExitUsage
	}
	left := rig.WaitClean(*wait)
	if len(left) == 0 {
		fmt.Fprintln(stdout, "clean: nothing of ours is running")
		return rig.ExitOK
	}
	for _, p := range left {
		fmt.Fprintf(stdout, "survivor: pid %d  %s  %s\n", p.PID, p.Name, p.Cmdline)
		if *kill {
			rig.KillProc(p.ID())
		}
	}
	if *kill {
		if left = rig.WaitClean(2 * time.Second); len(left) == 0 {
			fmt.Fprintln(stdout, "clean: ended them")
			return rig.ExitOK
		}
	}
	return rig.ExitFail
}

func memMain(args []string, stdout, stderr io.Writer) int {
	m, err := sample.ReadMem()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return rig.ExitFail
	}
	avail := int(m.Avail >> 20)
	if len(args) > 0 && args[0] == "--json" {
		b, _ := json.Marshal(rig.HostReading{AvailMB: avail, TotalMB: int(m.Total >> 20), CommitPct: m.CommitPct()})
		fmt.Fprintln(stdout, string(b))
		return rig.ExitOK
	}
	fmt.Fprintf(stdout, "total %d MB  available %d MB  commit %.0f%%  watchdog line %d MB\n",
		m.Total>>20, avail, m.CommitPct(), rig.DefaultTripMB(m))
	h, err := rig.ReadHeadroom()
	if err != nil {
		fmt.Fprintln(stdout, "preflight: NOT allowed:", err)
		return rig.ExitUnsafe
	}
	if h.Host != nil {
		fmt.Fprintf(stdout, "windows host: total %d MB  available %d MB  commit %.0f%%  watchdog line %d MB\n",
			h.Host.TotalMB, h.Host.AvailMB, h.Host.CommitPct, h.Host.LineMB())
	}
	if mb, why := rig.StressCageMB(h, 0); mb == 0 {
		fmt.Fprintln(stdout, "stress run: NOT allowed:", why)
	} else {
		fmt.Fprintf(stdout, "stress run: allowed, cage up to %d MB\n", mb)
	}
	if mb, why := rig.SmallCageMB(h, 1024); mb == 0 {
		fmt.Fprintln(stdout, "small test cage: NOT allowed:", why)
	} else {
		fmt.Fprintf(stdout, "small test cage: up to %d MB\n", mb)
	}
	fmt.Fprintf(stdout, "watchdog trip test passed this boot: %v\n", rig.TripTestPassed())
	return rig.ExitOK
}

// probeHook is a stand-in hook for the real-agent probes. It records when it
// started and ended, who its parents are and exactly what the agent sent on
// stdin, and optionally holds the tool call for a while: two records that
// overlap in time prove that hooks of parallel tool calls run side by side.
// Like the real hook it always exits 0 with nothing on stdout.
func probeHook(args []string) int {
	fs := flag.NewFlagSet("probe-hook", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	logPath := fs.String("log", "", "file to append one JSON line per phase to")
	hold := fs.Duration("sleep", 0, "time to hold the hook")
	label := fs.String("label", "", "which hook entry this is")
	if fs.Parse(args) != nil || *logPath == "" {
		return 0
	}
	start := time.Now()
	in, _ := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	record := func(phase string, extra map[string]any) {
		rec := map[string]any{"phase": phase, "label": *label, "pid": os.Getpid(), "t_ms": time.Now().UnixMilli(), "start_ms": start.UnixMilli()}
		for k, v := range extra {
			rec[k] = v
		}
		b, err := json.Marshal(rec)
		if err != nil {
			return
		}
		if f, err := os.OpenFile(*logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			f.Write(append(b, '\n'))
			f.Close()
		}
	}
	first := map[string]any{"project_dir": os.Getenv("CLAUDE_PROJECT_DIR")}
	if json.Valid(in) {
		first["stdin"] = json.RawMessage(in)
	} else {
		first["stdin_raw"] = string(in)
	}
	// The parent chain by name: it shows what the agent puts between itself
	// and a hook (nothing, in exec form; a shell otherwise).
	chain := ipc.Ancestors(8)
	if snap, err := sample.New().Sample(); err == nil {
		names := map[uint32]string{}
		for _, p := range snap.Procs {
			names[p.PID] = p.Name
		}
		var parents []string
		for _, pid := range chain {
			parents = append(parents, names[pid])
		}
		first["parents"] = parents
	}
	record("start", first)
	time.Sleep(*hold)
	record("end", nil)
	return 0
}
