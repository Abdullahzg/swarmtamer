package sim

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WarmGovernor asks up to start the governor, again and again until it says
// the governor answers or limit has passed, and reports which.
//
// A hook does not wait for a governor that is not there: it lets the command
// run (fail open). Each agent's first hook starts the governor, but on a
// machine that is busy with something else the governor can need seconds to
// come up, and the first heavy jobs of every agent then run unguarded, all at
// once. A swarm whose point is to show the governor at work (the demo) waits
// here first. A real agent session is in the same position and is covered the
// same way: its session-start hook starts the governor long before its first
// heavy command. (Decision D-070.)
func WarmGovernor(up func() bool, limit, pause time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		if up() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(pause)
	}
}

// SwarmMain starts N fake agents and waits for them. It is the command a
// cage runs, so every agent and job is inside the cage, and so is a governor
// it starts with --warm.
func SwarmMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("swarm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	n := fs.Int("n", 2, "number of agents")
	stagger := fs.Duration("stagger", 300*time.Millisecond, "delay between agent starts")
	prefix := fs.String("prefix", "a", "agent name prefix")
	// Everything else is passed through to each agent.
	pass := map[string]*string{}
	for _, k := range []string{"idle-mb", "jobs", "job-mb", "job-work", "job-cpu", "think-min", "think-max", "gate",
		"class", "seed", "run", "heartbeat", "max-life", "results", "governor", "linger", "rate", "start-delay", "prompt-delay",
		"orphan-mb", "orphan-work", "orphan-delay", "wrap"} {
		pass[k] = fs.String(k, "", "passed to each agent")
	}
	extraFirst := fs.String("extra-first", "", "more options for the first agent only (they win over the shared ones)")
	warm := fs.Duration("warm", 0, "with --gate hook: start the governor first and wait up to this long for it to answer; if it does not, start no agent")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return ExitFail
	}
	if *warm > 0 && *pass["gate"] == "hook" {
		if !WarmGovernor(func() bool { return exec.Command(governorPath(*pass["governor"]), "up").Run() == nil }, *warm, 250*time.Millisecond) {
			fmt.Fprintf(stderr, "swarm: the governor did not answer within %s, so no agent was started. A very busy machine can do this; try again in a minute.\n", *warm)
			return ExitNoGovernor
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	failed := 0
	for i := 1; i <= *n; i++ {
		a := append(append([]string{}, SelfPrefix...), "agent", "--name", fmt.Sprintf("%s%02d", *prefix, i))
		for k, v := range pass {
			if *v != "" {
				a = append(a, "--"+k, *v)
			}
		}
		if i == 1 {
			a = append(a, strings.Fields(*extraFirst)...)
		}
		c := exec.Command(self, a...)
		c.Stderr = stderr
		if err := c.Start(); err != nil {
			fmt.Fprintln(stderr, "swarm: agent", i, "did not start:", err)
			failed++
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.Wait() != nil {
				mu.Lock()
				failed++
				mu.Unlock()
			}
		}()
		time.Sleep(*stagger)
	}
	wg.Wait()
	fmt.Fprintln(stdout, "swarm: "+strconv.Itoa(*n)+" agents done, "+strconv.Itoa(failed)+" with failures")
	if failed > 0 {
		return ExitFail
	}
	return ExitOK
}
