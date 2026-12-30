package cli

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

func init() {
	register(command{name: "adopt", short: "track a running program as an agent: adopt <pid|name> [--name LABEL]", run: cmdAdopt})
	register(command{name: "launch", short: "start a program and track it as an agent: launch [--name LABEL] -- <command>", run: cmdLaunch})
}

var (
	// adoptWait is how long `adopt` keeps asking about a process the governor
	// has not seen yet. The governor looks at the machine once a second.
	adoptWait = 3 * time.Second
	// launchRecheck is how often a launcher looks whether the governor it
	// told is still the one that is running.
	launchRecheck = 15 * time.Second
)

func cmdAdopt(e *Env, args []string) int {
	fs := newFlags(e, "adopt")
	name := fs.String("name", "", "the name to show it under (default: the program's name)")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	usage := func() int {
		fmt.Fprintf(e.Stderr, "usage: %s adopt <pid|program name> [--name LABEL] [--json]\n", brand.Name)
		return 2
	}
	// The pid or name may come before or after the flags.
	target := ""
	for rest := args; ; {
		if fs.Parse(rest) != nil {
			return 2
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		if target != "" {
			return usage()
		}
		target, rest = rest[0], rest[1:]
	}
	req := ipc.AdoptReq{Label: *name}
	if pid, err := strconv.ParseUint(target, 10, 32); err == nil {
		req.PID = uint32(pid)
	} else {
		req.Exe = strings.TrimSpace(target)
	}
	if req.PID == 0 && req.Exe == "" {
		return usage()
	}
	if config.Disabled() {
		fmt.Fprintf(e.Stderr, "%s is turned off by %s; nothing is tracked.\n", brand.Name, brand.Env("DISABLE"))
		return 1
	}
	paths := config.Locate()
	c, err := ipc.Ensure(paths, 5*time.Second)
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: the governor is not running and did not start. See %s\n", brand.Name, paths.File("daemon.log"))
		return 1
	}
	var resp ipc.AdoptResp
	for deadline := time.Now().Add(adoptWait); ; time.Sleep(200 * time.Millisecond) {
		resp = ipc.AdoptResp{}
		if err := c.Post("/v1/adopt", req, &resp, 5*time.Second); err != nil {
			fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
			return 1
		}
		if !resp.Unknown || time.Now().After(deadline) {
			break
		}
	}
	code := 0
	if len(resp.Agents) == 0 || len(resp.Refused) > 0 {
		code = 1
	}
	if *asJSON {
		if c := writeJSON(e, resp); c != 0 {
			return c
		}
		return code
	}
	fresh := false
	for _, a := range resp.Agents {
		if a.Renamed {
			fmt.Fprintf(e.Stdout, "Agent #%d (pid %d) is now shown as %q.\n", a.N, a.PID, a.Name)
			continue
		}
		fresh = true
		fmt.Fprintf(e.Stdout, "Tracking pid %d as agent #%d, %q.\n", a.PID, a.N, a.Name)
	}
	if fresh {
		fmt.Fprintf(e.Stdout, "What it starts is treated as agent work from now on: it runs at lower priority, and a command\n"+
			"that grows heavy can be paused while memory is short. It stays tracked until it exits or the governor restarts.\n")
	}
	for _, why := range resp.Refused {
		fmt.Fprintf(e.Stderr, "%s: not adopted: %s\n", brand.Name, why)
	}
	switch {
	case !resp.Unknown:
	case req.PID != 0:
		fmt.Fprintf(e.Stderr, "%s: No running process has pid %d.\n", brand.Name, req.PID)
	default:
		fmt.Fprintf(e.Stderr, "%s: No running program is named %s. A tool that runs inside node or python goes by that name:\n"+
			"use its pid instead (the task manager shows it).\n", brand.Name, req.Exe)
	}
	return code
}

func cmdLaunch(e *Env, args []string) int {
	fs := newFlags(e, "launch")
	name := fs.String("name", "", "the name to show it under (default: the program's name)")
	if fs.Parse(args) != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintf(e.Stderr, "usage: %s launch [--name LABEL] -- <command> [arguments]\n", brand.Name)
		return 2
	}
	label := *name
	if label == "" {
		label = strings.TrimSuffix(filepath.Base(rest[0]), filepath.Ext(rest[0]))
	}
	cmd, err := childCommand(rest)
	if err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 127
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = e.Stdin, e.Stdout, e.Stderr
	// Ctrl+C goes to the command (it shares our console or process group);
	// we stay alive to pass its exit code on.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 126
	}
	done := make(chan struct{})
	gone := make(chan struct{})
	if config.Disabled() {
		close(gone)
	} else {
		go func() {
			defer close(gone)
			keepAdopted(config.Locate(), uint32(cmd.Process.Pid), label, done)
		}()
	}
	code := waitCode(cmd.Wait())
	close(done)
	<-gone
	return code
}

// keepAdopted tells the governor to track the launched program, starting a
// governor once if none runs. A governor that was restarted has forgotten
// the tree, so whenever a different one is found running it is told again;
// one that was stopped is never started again from here. Every failure is
// silent: the program runs either way.
func keepAdopted(paths config.Paths, pid uint32, label string, done <-chan struct{}) {
	type who struct {
		pid     int
		started int64
		addr    string
	}
	var told who // the governor that has answered for good
	quick := 20  // quick retries left while the governor has not seen the process
	for first := true; ; first = false {
		wait := launchRecheck
		var c *ipc.Client
		if first {
			c, _ = ipc.Ensure(paths, 5*time.Second)
		} else if ep, err := ipc.ReadEndpoint(paths); err == nil && (who{ep.PID, ep.Started, ep.Addr}) != told {
			c, _ = ipc.Dial(paths)
		}
		if c != nil {
			var resp ipc.AdoptResp
			err := c.Post("/v1/adopt", ipc.AdoptReq{PID: pid, Label: label}, &resp, 2*time.Second)
			switch {
			case err != nil:
			case resp.Unknown:
				// The governor looks once a second: ask again soon.
				if quick > 0 {
					quick--
					wait = min(launchRecheck, 300*time.Millisecond)
				}
			default:
				// Tracked, or refused: either way this governor has answered.
				told = who{c.Endpoint.PID, c.Endpoint.Started, c.Endpoint.Addr}
			}
		}
		select {
		case <-done:
			return
		case <-time.After(wait):
		}
	}
}
