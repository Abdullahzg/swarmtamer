package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/actuate"
	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"golang.org/x/term"
)

func init() {
	register(command{name: "thaw", short: "resume everything the governor froze: thaw --all", run: cmdThaw})
	register(command{name: "reap", short: "list processes that outlived their agent, ask, then end them", run: cmdReap})
}

// recovered is what recoverFrozen found on the way into this command.
var recovered struct {
	n    int
	errs []error
}

// recoverFrozen runs before every command, whatever it is: if a governor died
// while processes were frozen, they are resumed now (safety rule S12). When
// nothing is frozen this costs one file lookup. It never prints: a hook must
// stay silent.
func recoverFrozen() {
	paths := config.Locate()
	n, errs, note := actuate.Recover(paths.File(actuate.JournalFile), paths.File(ipc.LockFile))
	recovered.n, recovered.errs = n, errs
	if note != "" {
		// The governor's log is where damaged files are reported.
		if f, err := os.OpenFile(paths.File("daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			fmt.Fprintf(f, "%s %s (found by the next command)\n", time.Now().Format("2006-01-02 15:04:05"), note)
			f.Close()
		}
	}
	if n == 0 && len(errs) == 0 {
		return
	}
	// Leave a line in the event log so `log` can tell the story.
	ev := ipc.Event{T: time.Now(), Kind: "thaw-all",
		Note: fmt.Sprintf("the governor had stopped: %s resumed by the next command, %d could not be", frozenProcs(n), len(errs))}
	if b, err := json.Marshal(ev); err == nil {
		if f, err := os.OpenFile(paths.File("events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			f.Write(append(b, '\n'))
			f.Close()
		}
	}
}

// frozenProcs is "1 frozen process" or "3 frozen processes".
func frozenProcs(n int) string {
	if n == 1 {
		return "1 frozen process"
	}
	return fmt.Sprintf("%d frozen processes", n)
}

// procsAre is "1 process is" or "3 processes are".
func procsAre(n int) string {
	if n == 1 {
		return "1 process is"
	}
	return fmt.Sprintf("%d processes are", n)
}

func cmdThaw(e *Env, args []string) int {
	fs := newFlags(e, "thaw")
	fs.Bool("all", false, "resume every process the governor froze")
	if fs.Parse(args) != nil {
		return 2
	}
	code := 0
	problems := func(errs []string) {
		for _, s := range errs {
			fmt.Fprintf(e.Stderr, "%s: could not resume %s\n", brand.Name, s)
			code = 1
		}
	}
	c, err := ipc.Dial(config.Locate())
	if err != nil {
		// No governor. Whatever a dead one left frozen was resumed on the way
		// into this command.
		var errs []string
		for _, x := range recovered.errs {
			errs = append(errs, x.Error())
		}
		problems(errs)
		if recovered.n > 0 {
			fmt.Fprintf(e.Stdout, "The governor is not running. %s running again that it had left frozen.\n", procsAre(recovered.n))
		} else if code == 0 {
			fmt.Fprintln(e.Stdout, "Nothing is frozen. (The governor is not running.)")
		}
		return code
	}
	var resp ipc.ThawResp
	if err := c.Post("/v1/thaw", struct{}{}, &resp, 5*time.Second); err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	problems(resp.Errors)
	if resp.Thawed == 0 && code == 0 {
		fmt.Fprintf(e.Stdout, "Nothing was frozen. Nothing will be frozen for the next %d seconds.\n", resp.HoldSecs)
		return 0
	}
	fmt.Fprintf(e.Stdout, "%s running again. Nothing will be frozen for the next %d seconds.\n", procsAre(resp.Thawed), resp.HoldSecs)
	return code
}

func cmdReap(e *Env, args []string) int {
	fs := newFlags(e, "reap")
	yes := fs.Bool("yes", false, "end the listed processes")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	if fs.Parse(args) != nil {
		return 2
	}
	c, err := ipc.Dial(config.Locate())
	if err != nil {
		fmt.Fprintf(e.Stdout, "The governor is not running, so it knows of no leftovers. `%s doctor` looks for them without it.\n", brand.Name)
		return 0
	}
	var resp ipc.ReapResp
	if err := c.Post("/v1/reap", ipc.ReapReq{Yes: *yes}, &resp, 10*time.Second); err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	if *asJSON {
		return writeJSON(e, resp)
	}
	n := len(resp.Procs)
	if n == 0 {
		fmt.Fprintln(e.Stdout, "No leftovers: nothing has outlived its agent.")
		return 0
	}
	total := 0
	fmt.Fprintf(e.Stdout, "%-8s %-8s %-18s %-14s %s\n", "PID", "MEMORY", "FROM", "", "COMMAND")
	for _, p := range resp.Procs {
		total += p.MB
		what := ""
		switch {
		case p.Ended:
			what = "ended"
		case p.Reason != "":
			what = "left alone"
		}
		fmt.Fprintf(e.Stdout, "%-8d %-8s %-18s %-14s %s\n", p.PID, fmt.Sprintf("%d MB", p.MB), p.Agent, what, p.Cmd)
		if p.Reason != "" {
			fmt.Fprintf(e.Stdout, "         %s\n", p.Reason)
		}
	}
	if *yes {
		fmt.Fprintf(e.Stdout, "\nEnded %d of %d leftover processes.\n", resp.Ended, n)
		if resp.Ended < n {
			return 1
		}
		return 0
	}
	fmt.Fprintf(e.Stdout, "\n%s (%d MB) outlived the agent that started them.\n", procs(n), total)
	question := "End this process?"
	if n > 1 {
		question = fmt.Sprintf("End these %d processes?", n)
	}
	if !canAsk(e) || !confirm(e, question) {
		fmt.Fprintf(e.Stdout, "Nothing was ended. To end them without the question: %s reap --yes\n", brand.Name)
		return 0
	}

	// The yes covers the list above and nothing that turned up since.
	shown := make(map[ipc.ReapID]bool, n)
	only := make([]ipc.ReapID, 0, n)
	for _, p := range resp.Procs {
		id := ipc.ReapID{PID: p.PID, Create: p.Create}
		shown[id] = true
		only = append(only, id)
	}
	var done ipc.ReapResp
	if err := c.Post("/v1/reap", ipc.ReapReq{Yes: true, Only: only}, &done, 10*time.Second); err != nil {
		fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
		return 1
	}
	var stuck []ipc.ReapProc
	ended, newer := 0, 0
	for _, p := range done.Procs {
		switch {
		case !shown[ipc.ReapID{PID: p.PID, Create: p.Create}]:
			newer++
		case p.Ended:
			ended++
		default:
			stuck = append(stuck, p)
		}
	}
	fmt.Fprintf(e.Stdout, "Ended %d of %d leftover processes.", ended, n)
	if gone := n - ended - len(stuck); gone > 0 {
		fmt.Fprintf(e.Stdout, " %d had already exited.", gone)
	}
	fmt.Fprintln(e.Stdout)
	for _, p := range stuck {
		fmt.Fprintf(e.Stdout, "Left alone: %d %s\n            %s\n", p.PID, p.Cmd, p.Reason)
	}
	if newer > 0 {
		fmt.Fprintf(e.Stdout, "%d more %s turned up after the list and %s left alone. To see: %s reap\n",
			newer, plural(newer, "process", "processes"), plural(newer, "was", "were"), brand.Name)
	}
	if len(stuck) > 0 {
		return 1
	}
	return 0
}

// plural picks the word that goes with n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// procs is "1 process" or "3 processes".
func procs(n int) string {
	return fmt.Sprintf("%d %s", n, plural(n, "process", "processes"))
}

// canAsk reports whether there is a person to ask: the input and the output
// are both a terminal. A stream that is not a file at all is one a test or a
// wrapping program put there on purpose, and it is asked.
func canAsk(e *Env) bool {
	if e.Stdin == nil {
		return false
	}
	for _, s := range []any{e.Stdin, e.Stdout} {
		if f, ok := s.(*os.File); ok && !term.IsTerminal(int(f.Fd())) {
			return false
		}
	}
	return true
}
