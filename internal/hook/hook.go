// Package hook handles the events an agent tool sends us (Claude Code hooks).
//
// The contract is fail-open (safety rule S13): whatever goes wrong, the hook
// exits 0 and prints nothing, so a broken governor can never break an agent.
// It writes to stdout in two cases only: a note after a command that the
// governor paused or ended, so the agent knows why and does not pile on; and,
// when the user chose that at setup, the note at the start of a chat that
// says this program is here (every-chat).
// The only deliberate "no" is exit 2 with a short reason on stderr: a new
// subagent while memory is critically low, and, in gate mode B, "busy, try
// again shortly".
package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/classify"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/redact"
	"github.com/Abdullahzg/swarmtamer/internal/setup"
)

// ModeBWait is how long the hook itself waits in gate mode B before it tells
// the agent to come back later.
var ModeBWait = 20 * time.Second

// Exit codes a hook may return.
const (
	Allow = 0
	Block = 2
)

// Input is the part of the hook JSON we read. Unknown fields are ignored.
type Input struct {
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	Event     string `json:"hook_event_name"`
	ToolName  string `json:"tool_name"`
	ToolUseID string `json:"tool_use_id"`
	ToolInput struct {
		Command      string `json:"command"`
		SubagentType string `json:"subagent_type"`
	} `json:"tool_input"`
	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`
	Source    string `json:"source"`
}

// shellTools are the tool names that run a command line.
var shellTools = map[string]bool{"bash": true, "powershell": true, "shell": true, "run_terminal_cmd": true, "run_shell_command": true, "execute_command": true}

// spawnTools are the tool names that start a subagent.
var spawnTools = map[string]bool{"agent": true, "task": true}

// Env is what a hook runs with; tests replace the pieces.
type Env struct {
	Stdin io.Reader
	// Stdout is where a hook answers the agent tool in JSON. Only the
	// post-tool events use it, and only when there is something to tell.
	Stdout io.Writer
	Stderr io.Writer
	Paths  config.Paths
	// Exit ends the process when the hard deadline passes.
	Exit func(code int)
}

// Main runs one hook event and returns the exit code. It never panics and
// never returns anything but Allow or Block.
func Main(event string, e Env) (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = Allow
		}
	}()
	if config.Disabled() {
		return Allow
	}
	if e.Exit == nil {
		e.Exit = os.Exit
	}
	// Nothing below may outlive this, whatever it is waiting on.
	guard := time.AfterFunc(5*time.Second, func() { e.Exit(Allow) })
	defer guard.Stop()

	if strings.EqualFold(event, setup.EveryChatEvent) {
		everyChat(e)
		return Allow
	}
	in, ok := readInput(e.Stdin)
	if !ok {
		return Allow
	}
	switch strings.ToLower(strings.ReplaceAll(event, "_", "-")) {
	case "pre-tool-use", "pretooluse":
		return preToolUse(in, e, guard)
	case "post-tool-use", "posttooluse":
		return postToolUse(in, e, false)
	case "post-tool-use-failure", "posttoolusefailure":
		return postToolUse(in, e, true)
	case "session-start", "sessionstart":
		if c, err := ipc.Ensure(e.Paths, 1500*time.Millisecond); err == nil {
			c.Post("/v1/session", ipc.SessionReq{Caller: caller(in), Event: "start", Source: in.Source}, nil, time.Second)
		}
	case "session-end", "sessionend":
		if c, err := ipc.Dial(e.Paths); err == nil {
			c.Post("/v1/session", ipc.SessionReq{Caller: caller(in), Event: "end"}, nil, 700*time.Millisecond)
		}
	case "subagent-start", "subagentstart":
		subagent(in, e, "start")
	case "subagent-stop", "subagentstop":
		subagent(in, e, "stop")
	case "user-prompt-submit", "userpromptsubmit":
		turn(in, e, "turn-start")
	case "stop":
		turn(in, e, "turn-end")
	}
	return Allow
}

// everyChat prints the note a chat is given when it starts (setup
// --every-chat): the agent tool adds it to what the agent reads. It is the
// same text every time and needs no governor, so it cannot wait on anything.
// What the session sent is not read.
func everyChat(e Env) {
	if e.Stdout == nil {
		return
	}
	out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": setup.EveryChat()}})
	if err == nil {
		e.Stdout.Write(append(out, '\n'))
	}
}

// turn tells a running governor that a turn of the session began (the user
// sent a prompt) or ended (the agent finished its answer). That is how the
// views tell an agent that waits for the model from one that waits for its
// user. A governor that is not running is not started for it: a prompt is
// nothing to govern. Of the input only the session's id and folder are read;
// the prompt and the answer are never looked at, kept or sent anywhere. And
// nothing is printed: whatever a prompt hook prints is added to what the
// model reads.
func turn(in Input, e Env, event string) {
	if in.SessionID == "" {
		return
	}
	if c, err := ipc.Dial(e.Paths); err == nil {
		c.Post("/v1/session", ipc.SessionReq{Caller: caller(in), Event: event}, nil, 700*time.Millisecond)
	}
}

// readInput reads the hook JSON without ever blocking for long.
func readInput(r io.Reader) (Input, bool) {
	var in Input
	if r == nil {
		return in, false
	}
	type res struct {
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(r, 8<<20))
		ch <- res{b, err}
	}()
	select {
	case x := <-ch:
		if x.err != nil || json.Unmarshal(x.b, &in) != nil {
			return in, false
		}
		return in, true
	case <-time.After(2 * time.Second):
		return in, false
	}
}

func caller(in Input) ipc.Caller {
	return ipc.Caller{PID: uint32(os.Getpid()), Ancestors: ipc.Ancestors(8), Session: in.SessionID, Cwd: in.Cwd}
}

func subagent(in Input, e Env, event string) {
	if in.AgentID == "" {
		return
	}
	if c, err := ipc.Dial(e.Paths); err == nil {
		c.Post("/v1/subagent", ipc.SubagentReq{Caller: caller(in), Event: event, ID: in.AgentID, Type: in.AgentType}, nil, time.Second)
	}
}

func preToolUse(in Input, e Env, guard *time.Timer) int {
	tool := strings.ToLower(in.ToolName)
	switch {
	case spawnTools[tool]:
		return spawnGate(in, e, guard)
	case !shellTools[tool] || in.ToolInput.Command == "":
		return Allow
	}
	cfg, _ := config.Load(e.Paths.Config)
	cls, _ := classify.New(cfg.CustomClasses())
	res, words := cls.Heaviest(in.ToolInput.Command)
	if !res.Heavy() {
		return Allow // the fast path: no daemon, no waiting
	}
	if cfg.Mode == config.ModeObserve {
		return Allow
	}
	// A daemon that is not there is started; one that cannot be reached or
	// does not come up in time is not waited for (T-HOOK-01: inside 2 s).
	c, err := ipc.Ensure(e.Paths, 1200*time.Millisecond)
	if err != nil {
		return Allow
	}
	modeB := cfg.GateMode == "B"
	limit := time.Duration(cfg.MaxWaitSecs)*time.Second + 20*time.Second
	if modeB {
		limit = ModeBWait
	}
	guard.Reset(limit + 10*time.Second)

	req := ipc.AcquireReq{Caller: caller(in), Source: "hook", ToolUseID: in.ToolUseID, Subagent: in.AgentID,
		Class: res.Class, Cmd: label(words, in.ToolInput.Command, res.Sig), Sig: res.Sig, EstMB: res.EstMB,
		Exclusive: res.Exclusive, Server: res.Server, Tokens: classify.Tokens(words), Park: modeB}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	var last ipc.AcquireLine
	admitted := false
	noted := time.Now()
	err = c.Stream(ctx, "/v1/acquire", req, 1200*time.Millisecond, 6*time.Second, func(b []byte) bool {
		var l ipc.AcquireLine
		if json.Unmarshal(b, &l) != nil {
			return true
		}
		last = l
		if l.State != ipc.Queued {
			admitted = true
			return false
		}
		if time.Since(noted) >= 20*time.Second {
			noted = time.Now()
			fmt.Fprintf(e.Stderr, "%s: waiting for a free slot (number %d in the queue, %s)\n", brand.Name, l.Pos, l.Reason)
		}
		return true
	})
	if admitted || !modeB {
		return Allow // admitted, or something broke: either way the command runs
	}
	if errors.Is(err, context.DeadlineExceeded) && last.State == ipc.Queued {
		fmt.Fprintf(e.Stderr, "This machine is busy with other heavy jobs, so this command is queued (number %d in line; %s). "+
			"Your place is kept. Run `%s wait %d`, and when it says it is your turn, run the same command again.\n",
			last.Pos, last.Reason, brand.Name, last.Ticket)
		return Block
	}
	return Allow
}

// label is the redacted short form shown in views and logs. A heavy job is
// named by the command that makes it heavy (words), not by whatever stands
// first in the command line: `git status; go test ./...` is a `go test`.
func label(words []string, cmd, sig string) string {
	if s := redact.ShortWords(words); s != "" {
		return s
	}
	if s := redact.Short(cmd); s != "" {
		return s
	}
	return sig
}

// spawnGate decides whether a new subagent may start. Below ORANGE it says
// yes without waiting. At ORANGE it waits for the pressure to ease. At RED it
// says no, with a reason the agent can act on (unless that is turned off).
func spawnGate(in Input, e Env, guard *time.Timer) int {
	c, err := ipc.Dial(e.Paths)
	if err != nil {
		return Allow
	}
	cfg, _ := config.Load(e.Paths.Config)
	limit := time.Duration(cfg.SpawnWaitSecs) * time.Second
	guard.Reset(limit + 10*time.Second)
	deadline := time.Now().Add(limit)
	req := ipc.SpawnReq{Caller: caller(in), Type: in.ToolInput.SubagentType}
	noted := false
	for {
		var resp ipc.SpawnResp
		if err := c.Post("/v1/spawn", req, &resp, 2*time.Second); err != nil || resp.Allow {
			return Allow
		}
		if resp.Block {
			fmt.Fprintf(e.Stderr, "Memory on this machine is critically low (RED), so starting another subagent is blocked for now. "+
				"Do this piece of work yourself in the current agent, or wait a minute and try again. (%s; block_spawn_at_red = false turns this off.)\n", brand.Name)
			return Block
		}
		if time.Now().After(deadline) {
			return Allow
		}
		if !noted {
			noted = true
			fmt.Fprintf(e.Stderr, "%s: %s; holding the new subagent until it eases\n", brand.Name, resp.Reason)
		}
		time.Sleep(2 * time.Second)
	}
}

func postToolUse(in Input, e Env, failed bool) int {
	if !shellTools[strings.ToLower(in.ToolName)] || in.ToolInput.Command == "" {
		return Allow
	}
	cfg, _ := config.Load(e.Paths.Config)
	cls, _ := classify.New(cfg.CustomClasses())
	if !cls.Classify(in.ToolInput.Command).Heavy() {
		return Allow
	}
	c, err := ipc.Dial(e.Paths)
	if err != nil {
		return Allow
	}
	var resp ipc.ReleaseResp
	if c.Post("/v1/release", ipc.ReleaseReq{Session: in.SessionID, ToolUseID: in.ToolUseID, Failed: failed}, &resp, 1500*time.Millisecond) != nil {
		return Allow
	}
	if note := Outcome(resp, failed); note != "" && e.Stdout != nil {
		event := "PostToolUse"
		if failed {
			event = "PostToolUseFailure"
		}
		// The agent tool adds this to what the agent reads next to the result.
		out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": note}})
		if err == nil {
			e.Stdout.Write(append(out, '\n'))
		}
	}
	return Allow
}

// toldFrom is the shortest pause worth an agent's attention.
const toldFrom = 1.0 // seconds

// Outcome is the note for the agent about what the governor did to the
// command that just ended, or "" when there is nothing worth telling. The
// point of it: an agent that sees a slow or failed command tends to run it
// again, or to run more at once, which is the opposite of what helps.
func Outcome(r ipc.ReleaseResp, failed bool) string {
	switch {
	case r.Killed:
		return fmt.Sprintf("Note from %s, the tool that manages this machine's memory: this command was ended on purpose because memory was critically low "+
			"(the owner has turned on kill_on_red). The command itself is not at fault. Wait about a minute, then run it again by itself. "+
			"Do not run it in parallel with other heavy commands, and do not start more subagents until it has finished.", brand.Name)
	case r.FrozenSecs >= toldFrom:
		how := "It then continued and finished normally, so its result is complete: do not run it again."
		if failed {
			how = "It then continued. The pause did not change what it did, but a time limit may have run out because of it: " +
				"if the failure looks like a timeout, run it once more by itself."
		}
		return fmt.Sprintf("Note from %s, the tool that manages this machine's memory: this command was paused for %s while it ran, because memory was low. %s "+
			"Run heavy commands one after another rather than in parallel for now.", brand.Name, pause(r.FrozenSecs), how)
	}
	return ""
}

// pause says a number of seconds the way a person would.
func pause(secs float64) string {
	s := int(secs + 0.5)
	switch {
	case s < 90:
		return fmt.Sprintf("about %d seconds", s)
	default:
		return fmt.Sprintf("about %d minutes", (s+30)/60)
	}
}
