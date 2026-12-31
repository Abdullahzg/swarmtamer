package daemon_test

import (
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// An agent whose heavy command holds a slot is working, however little CPU
// that command burns: a build that waits for the disk, or one that mostly
// holds memory. A real screenshot of the built-in demo (2026-12-30) showed the
// two agents with a running job as "idle" next to four that waited, so the
// view read as if nothing ran at all.
func TestAnAgentWithARunningCommandIsWorking(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Table.Add(300, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a3", 50)
	r.Eventually(2*time.Second, "three agents", func(s *state.Snapshot) bool { return len(s.Agents) == 3 })
	var ok ipc.OK
	if err := r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: "sess-1", PID: 100}, Event: "start"}, &ok, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := r.Client.Post("/v1/session", ipc.SessionReq{Caller: ipc.Caller{Session: "sess-2", PID: 200}, Event: "start"}, &ok, time.Second); err != nil {
		t.Fatal(err)
	}
	one := heavy("sess-1", "t1")
	one.Cmd, one.Sig = "npm test", "npm test"
	two := heavy("sess-2", "t2")
	two.Cmd, two.Sig = "tsc -b", "tsc -b"
	_, first := r.Acquire(one)
	_, second := r.Acquire(two)
	if first.State != ipc.Admitted || second.State != ipc.Queued {
		t.Fatalf("with one slot: first %+v, second %+v", first, second)
	}

	got := map[string]string{}
	for _, a := range r.State().Agents {
		key := a.Session
		if key == "" {
			key = "none"
		}
		got[key] = a.State
	}
	if got["sess-1"] != state.StateWorking {
		t.Errorf("the agent whose command holds the slot reads %q, want %q", got["sess-1"], state.StateWorking)
	}
	if got["sess-2"] != state.StateWaiting {
		t.Errorf("the agent whose command waits reads %q, want %q", got["sess-2"], state.StateWaiting)
	}
	if got["none"] != state.StateIdle {
		t.Errorf("the agent with no command reads %q, want %q", got["none"], state.StateIdle)
	}
}
