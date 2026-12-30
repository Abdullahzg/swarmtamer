package rig

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
)

// CageMain runs a command under a hard memory limit: the test harness's
// `cage` command and the demo's hidden one.
func CageMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "cage name (so the watchdog can close it)")
	mb := fs.Int("mb", 1024, "hard memory limit in MB")
	procs := fs.Int("procs", 64, "process count limit")
	info := fs.String("info", "", "write cage details to this file")
	soft := fs.Bool("soft", false, "force the fallback cage (this process polices memory itself)")
	fs.String("run", "", "run id (a label on the command line, so the cleanup check can find this process)")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	if *name == "" || fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: cage --name N --mb M [--procs P] [--info F] -- command...")
		return ExitUsage
	}
	if *mb > CageHardMaxMB {
		fmt.Fprintf(stderr, "cage: %d MB is above the %d MB hard maximum (safety rule S1)\n", *mb, CageHardMaxMB)
		return ExitUnsafe
	}
	// A governor started inside the cage governs the cage and nothing else:
	// it only looks under this process, and its memory budget is the cage
	// with some room to act before the hard limit.
	if os.Getenv(brand.Env("SCOPE_ROOT")) == "" {
		os.Setenv(brand.Env("SCOPE_ROOT"), strconv.Itoa(os.Getpid()))
	}
	if os.Getenv(brand.Env("BUDGET_MB")) == "" {
		os.Setenv(brand.Env("BUDGET_MB"), strconv.Itoa(*mb*85/100))
	}
	return RunCage(*name, *mb, *procs, *info, *soft, fs.Args(), stdout, stderr)
}
