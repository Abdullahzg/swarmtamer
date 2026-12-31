package daemon_test

import (
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// sessionEvent tells the daemon what a session hook would: start, end, or the
// start and end of a turn.
func sessionEvent(t *testing.T, r *daemontest.Rig, session string, pid uint32, event string) {
	t.Helper()
	var ok ipc.OK
	if err := r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: session, PID: pid}, Event: event}, &ok, time.Second); err != nil {
		t.Fatalf("session %s %s: %v", session, event, err)
	}
}

// bySession reads every agent's state and NOW column, keyed by its session.
func bySession(s *state.Snapshot) (states, now map[string]string) {
	states, now = map[string]string{}, map[string]string{}
	for _, a := range s.Agents {
		key := a.Session
		if key == "" {
			key = "none"
		}
		states[key], now[key] = a.State, a.Now
	}
	return states, now
}

// An agent that is in the middle of a turn is working, even while its own
// processes burn nothing: the model thinks on a server, and the agent's
// program only waits for the words. Before this, a swarm of real agents read
// "idle" for most of the time it was hard at work, and the one agent that
// truly waited for its user looked the same as all the others.
func TestAnAgentInTheMiddleOfATurnIsWorking(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	sessionEvent(t, r, "sess-1", 100, "start")
	sessionEvent(t, r, "sess-2", 200, "start")

	// Nobody has asked either of them for anything yet.
	st, _ := bySession(r.State())
	if st["sess-1"] != state.StateIdle || st["sess-2"] != state.StateIdle {
		t.Fatalf("before any prompt: %v, want both idle", st)
	}

	// The user of the first one sends a prompt.
	sessionEvent(t, r, "sess-1", 100, "turn-start")
	st, now := bySession(r.State())
	if st["sess-1"] != state.StateWorking || now["sess-1"] != "thinking" {
		t.Errorf("in the middle of a turn: state %q, now %q; want %q, %q", st["sess-1"], now["sess-1"], state.StateWorking, "thinking")
	}
	if st["sess-2"] != state.StateIdle || now["sess-2"] != "-" {
		t.Errorf("the agent nobody asked anything: state %q, now %q; want idle and -", st["sess-2"], now["sess-2"])
	}

	// The agent finishes its answer: it waits for its user again.
	sessionEvent(t, r, "sess-1", 100, "turn-end")
	st, now = bySession(r.State())
	if st["sess-1"] != state.StateIdle || now["sess-1"] != "-" {
		t.Errorf("after the turn: state %q, now %q; want idle and -", st["sess-1"], now["sess-1"])
	}
}

// An agent in a turn whose own program is busy (it starts up, it draws a long
// answer) was already "working" by its processor use, with nothing to name in
// the NOW column: a real Claude Code session read "working  -" in a rehearsal
// (2027-01-01). What it does is think, and the column says so. The same busy
// program outside a turn names nothing.
func TestABusyAgentInATurnSaysThinking(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	sessionEvent(t, r, "in-turn", 100, "start")
	sessionEvent(t, r, "no-turn", 200, "start")
	sessionEvent(t, r, "in-turn", 100, "turn-start")

	// Both programs burn half a core.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var used time.Duration
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				used += 10 * time.Millisecond
				r.Table.SetCPU(100, used)
				r.Table.SetCPU(200, used)
			}
		}
	}()
	defer func() { close(stop); <-done }()

	s := r.Eventually(3*time.Second, "both read working by their processor use", func(s *state.Snapshot) bool {
		st, _ := bySession(s)
		return st["in-turn"] == state.StateWorking && st["no-turn"] == state.StateWorking
	})
	if _, now := bySession(s); now["in-turn"] != state.NowThinking || now["no-turn"] != "-" {
		t.Errorf("NOW reads %q in a turn and %q outside one; want %q and -", now["in-turn"], now["no-turn"], state.NowThinking)
	}
}

// A heavy command or a subagent can only come from a turn. A governor that
// was started after the prompt was sent learns from the first of them that
// the turn is open, and the agent keeps reading "working" between its
// commands, not only while one of them holds a slot.
func TestAToolCallMeansATurnIsOpen(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	sessionEvent(t, r, "sess-1", 100, "start")
	sessionEvent(t, r, "sess-2", 200, "start")

	_, line := r.Acquire(heavy("sess-1", "t1"))
	if line.State != ipc.Admitted {
		t.Fatalf("the heavy command: %+v", line)
	}
	release(t, r, ipc.ReleaseReq{Session: "sess-1", ToolUseID: "t1"})
	st, now := bySession(r.State())
	if st["sess-1"] != state.StateWorking || now["sess-1"] != "thinking" {
		t.Errorf("between two commands of one turn: state %q, now %q; want %q, %q", st["sess-1"], now["sess-1"], state.StateWorking, "thinking")
	}

	var ok ipc.OK
	if err := r.Client.Post("/v1/subagent", ipc.SubagentReq{Caller: ipc.Caller{Session: "sess-2"}, Event: "start", ID: "sub-1", Type: "Explore"}, &ok, time.Second); err != nil {
		t.Fatal(err)
	}
	if st, _ := bySession(r.State()); st["sess-2"] != state.StateWorking {
		t.Errorf("an agent with a subagent at work reads %q, want %q", st["sess-2"], state.StateWorking)
	}

	sessionEvent(t, r, "sess-1", 100, "turn-end")
	if st, _ := bySession(r.State()); st["sess-1"] != state.StateIdle {
		t.Errorf("after the turn: %q, want idle", st["sess-1"])
	}
}

// A turn we only inferred from a command, in a session that has never told us
// about a turn itself (an older set of our hooks is installed, or the agent
// tool has no such events), has no end we can count on. It is forgotten much
// sooner than a turn the session reported, so that such an agent does not
// read "working" for long after it has in fact finished.
func TestAnInferredTurnIsForgottenSooner(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(2), func(o *daemon.Options) { o.TurnQuiet = 3 * time.Second })
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	sessionEvent(t, r, "told", 100, "start")
	sessionEvent(t, r, "inferred", 200, "start")
	sessionEvent(t, r, "told", 100, "turn-start")
	for _, sess := range []string{"told", "inferred"} {
		if _, line := r.Acquire(heavy(sess, "t-"+sess)); line.State != ipc.Admitted {
			t.Fatalf("%s: the heavy command: %+v", sess, line)
		}
		release(t, r, ipc.ReleaseReq{Session: sess, ToolUseID: "t-" + sess})
	}
	if st, _ := bySession(r.State()); st["told"] != state.StateWorking || st["inferred"] != state.StateWorking {
		t.Fatalf("right after their commands: %v, want both working", st)
	}
	// A sixth of the quiet time is half a second.
	last := r.Eventually(2*time.Second, "the inferred turn is forgotten", func(s *state.Snapshot) bool {
		st, _ := bySession(s)
		return st["inferred"] == state.StateIdle
	})
	if st, _ := bySession(last); st["told"] != state.StateWorking {
		t.Errorf("the turn the session reported was forgotten as early as the inferred one: %v", st)
	}
}

// The end of a turn does not always reach us: the user pressed Esc, the
// connection to the model broke, the agent tool is an older one. A turn that
// nobody closed is forgotten once the session has been silent and its
// processes still for a while, so an agent cannot read "working" for hours
// after its user walked away. An agent whose processes are busy keeps it.
func TestAnOpenTurnNobodyClosesIsForgotten(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), func(o *daemon.Options) { o.TurnQuiet = 300 * time.Millisecond })
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	sessionEvent(t, r, "quiet", 100, "start")
	sessionEvent(t, r, "busy", 200, "start")
	sessionEvent(t, r, "quiet", 100, "turn-start")
	sessionEvent(t, r, "busy", 200, "turn-start")
	if st, _ := bySession(r.State()); st["quiet"] != state.StateWorking || st["busy"] != state.StateWorking {
		t.Fatalf("right after the prompts: %v, want both working", st)
	}

	// The second agent's own program keeps burning a little processor time
	// (it draws the words as they arrive); the first one's is still.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var used time.Duration
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				used += 2 * time.Millisecond // 10% of one core
				r.Table.SetCPU(200, used)
			}
		}
	}()
	defer func() { close(stop); <-done }()

	r.Eventually(3*time.Second, "the silent turn is forgotten", func(s *state.Snapshot) bool {
		st, _ := bySession(s)
		return st["quiet"] == state.StateIdle
	})
	time.Sleep(400 * time.Millisecond) // longer than the quiet time again
	if st, _ := bySession(r.State()); st["busy"] != state.StateWorking {
		t.Errorf("the agent whose program is busy reads %q, want %q: its turn was forgotten too", st["busy"], state.StateWorking)
	}
}

// An agent that handed its work to subagents has nothing of its own to name:
// it waits for them. The main view says how many are at work for it, so that a
// swarm in which agents fan out is told apart from one in which each agent
// thinks alone. Once the last of them has finished, the agent thinks again.
func TestAnAgentWaitingForItsSubagentsSaysHowMany(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	sessionEvent(t, r, "lead", 100, "start")
	sessionEvent(t, r, "solo", 200, "start")
	sessionEvent(t, r, "lead", 100, "turn-start")
	sessionEvent(t, r, "solo", 200, "turn-start")
	sub := func(event, id string) {
		t.Helper()
		var ok ipc.OK
		if err := r.Client.Post("/v1/subagent", ipc.SubagentReq{Caller: ipc.Caller{Session: "lead"}, Event: event, ID: id, Type: "general-purpose"}, &ok, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	sub("start", "sub-1")
	if _, now := bySession(r.State()); now["lead"] != "1 subagent at work" {
		t.Errorf("with one subagent: NOW reads %q, want %q", now["lead"], "1 subagent at work")
	}
	sub("start", "sub-2")
	st, now := bySession(r.State())
	if st["lead"] != state.StateWorking || now["lead"] != "2 subagents at work" {
		t.Errorf("with two subagents: state %q, now %q; want %q, %q", st["lead"], now["lead"], state.StateWorking, "2 subagents at work")
	}
	if now["solo"] != state.NowThinking {
		t.Errorf("the agent without subagents reads %q, want %q", now["solo"], state.NowThinking)
	}
	sub("stop", "sub-1")
	sub("stop", "sub-2")
	if _, now := bySession(r.State()); now["lead"] != state.NowThinking {
		t.Errorf("after its subagents finished: NOW reads %q, want %q", now["lead"], state.NowThinking)
	}
}
