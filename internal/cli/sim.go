package cli

import (
	"fmt"

	"github.com/Abdullahzg/swarmtamer/internal/demo"
	"github.com/Abdullahzg/swarmtamer/internal/rig"
	"github.com/Abdullahzg/swarmtamer/internal/sim"
)

func init() {
	register(command{name: "demo", short: "watch the governor work on a small pretend swarm (safe: capped at 1.5 GB) (--quick, --json)", run: cmdDemo})
	// Hidden: the small capped hog, the fake agent and the swarm that `demo`
	// runs, and the memory box it runs them in.
	register(command{name: "__sim", hidden: true, run: func(e *Env, args []string) int {
		sim.SelfPrefix = []string{"__sim"}
		return sim.Main(args, e.Stdout, e.Stderr)
	}})
	register(command{name: "__cage", hidden: true, run: func(e *Env, args []string) int {
		return rig.CageMain(args, e.Stdout, e.Stderr)
	}})
}

func cmdDemo(e *Env, args []string) int {
	fs := newFlags(e, "demo")
	agents := fs.Int("agents", 6, "pretend agents to start (2 to 8)")
	quick := fs.Bool("quick", false, "skip the round without the governor")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	if fs.Parse(args) != nil {
		return 2
	}
	if !*asJSON {
		fmt.Fprint(e.Stdout, banner(e))
	}
	return demo.Run(demo.Options{Agents: *agents, Compare: !*quick, JSON: *asJSON, Stdout: e.Stdout, Stderr: e.Stderr})
}
