package daemon_test

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon"
	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

// `chat off` is what an agent runs when its user answers "no" to "use
// swarmtamer for this?". That chat is then left alone for real: what waited
// goes ahead, nothing more of it is queued, and a subagent is never held
// back. Every other chat is governed as before, and `chat on` puts it back.
func TestAChatThatIsTurnedOffIsLeftAloneAndTheOthersAreNot(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Table.Add(200, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a2", 50)
	r.Eventually(2*time.Second, "two agents", func(s *state.Snapshot) bool { return len(s.Agents) == 2 })
	from := func(agent uint32, session, tool string) ipc.AcquireReq {
		req := heavy(session, tool)
		req.PID, req.Ancestors = agent+10, []uint32{agent}
		return req
	}
	chat := func(agent uint32, set string) ipc.ChatResp {
		t.Helper()
		var resp ipc.ChatResp
		if err := r.Client.Post("/v1/chat", ipc.ChatReq{Caller: ipc.Caller{PID: agent + 11, Ancestors: []uint32{agent + 10, agent}}, Set: set}, &resp, 2*time.Second); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	row := func(s *state.Snapshot, pid uint32) state.Agent {
		for _, a := range s.Agents {
			if a.RootPID == pid {
				return a
			}
		}
		t.Fatalf("no agent with root %d in %+v", pid, s.Agents)
		return state.Agent{}
	}

	// The second agent holds the only slot; the first one waits.
	if _, l := r.Acquire(from(200, "s2", "t1")); l.State != ipc.Admitted {
		t.Fatalf("the first command: %+v", l)
	}
	waiting, l := r.Acquire(from(100, "s1", "t1"))
	if l.State != ipc.Queued {
		t.Fatalf("the second command should wait: %+v", l)
	}
	if resp := chat(100, ""); !resp.Found || resp.Off {
		t.Fatalf("asking only: %+v, want the agent found and its chat on", resp)
	}

	// Off: what waited goes ahead at once and holds no slot.
	resp := chat(100, "off")
	if !resp.Found || !resp.Off || resp.Agent != row(r.State(), 100).N {
		t.Fatalf("chat off: %+v", resp)
	}
	if got := waiting.Wait(t, 3*time.Second); got.State == ipc.Queued {
		t.Fatalf("the waiting command of the chat that was turned off still waits: %+v", got)
	}
	if _, l := r.Acquire(from(100, "s1", "t2")); l.State != ipc.Admitted || !l.Observe {
		t.Errorf("a new heavy command of the off chat: %+v, want let through without a slot", l)
	}
	s := r.State()
	if !row(s, 100).Off || row(s, 200).Off {
		t.Errorf("the views: a1 off %v, a2 off %v; want only a1 marked", row(s, 100).Off, row(s, 200).Off)
	}
	if s.Running != 1 || s.Queued != 0 {
		t.Errorf("running %d, queued %d; want only the other chat's one job", s.Running, s.Queued)
	}
	if _, err := os.Stat(r.Paths.File(daemon.OffFile)); err != nil {
		t.Errorf("the off chat is not written down for a governor that starts again: %v", err)
	}

	// The other chat is governed as before.
	if _, l := r.Acquire(from(200, "s2", "t2")); l.State != ipc.Queued {
		t.Errorf("the other chat's second command: %+v, want queued", l)
	}
	// A subagent: blocked at RED for the chat that is on, never for the off one.
	r.Table.SetAvail(500)
	r.D.Tick()
	spawn := func(agent uint32) ipc.SpawnResp {
		var resp ipc.SpawnResp
		if err := r.Client.Post("/v1/spawn", ipc.SpawnReq{Caller: ipc.Caller{PID: agent + 10, Ancestors: []uint32{agent}}}, &resp, 2*time.Second); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp := spawn(200); !resp.Block {
		t.Errorf("RED, the chat that is on: %+v, want blocked", resp)
	}
	if resp := spawn(100); !resp.Allow {
		t.Errorf("RED, the chat that is off: %+v, want allowed", resp)
	}
	r.Table.SetAvail(9000)
	r.D.Tick()

	// On again: it takes its turn like everyone else.
	if resp := chat(100, "on"); !resp.Found || resp.Off {
		t.Fatalf("chat on: %+v", resp)
	}
	if _, l := r.Acquire(from(100, "s1", "t3")); l.State != ipc.Queued {
		t.Errorf("after chat on, a heavy command: %+v, want queued behind the others", l)
	}
	if row(r.State(), 100).Off {
		t.Error("the views still mark the chat as off")
	}
	if _, err := os.Stat(r.Paths.File(daemon.OffFile)); !os.IsNotExist(err) {
		t.Errorf("the list of off chats should be gone when none is off: %v", err)
	}
	kinds := map[string]int{}
	var ev []ipc.Event
	if err := r.Client.Post("/v1/events", ipc.EventsReq{N: 50}, &ev, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, e := range ev {
		kinds[e.Kind]++
	}
	if kinds["chat-off"] != 1 || kinds["chat-on"] != 1 {
		t.Errorf("the log: %v, want one chat-off and one chat-on", kinds)
	}
}

// A command that no agent is around has no chat to switch.
func TestChatFromOutsideAnyAgentFindsNothing(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	var resp ipc.ChatResp
	if err := r.Client.Post("/v1/chat", ipc.ChatReq{Caller: ipc.Caller{PID: 4242, Ancestors: []uint32{4241}}, Set: "off"}, &resp, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if resp.Found || resp.Off {
		t.Errorf("%+v, want nothing found", resp)
	}
}

// A governor that starts again (an update) still leaves an off chat alone,
// and forgets it once its agent has ended.
func TestAnOffChatSurvivesAGovernorThatStartsAgain(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Table.Add(100, 1, "swarmtamer-sim", "swarmtamer-sim agent --name a1", 50)
	r.Eventually(2*time.Second, "the agent", func(s *state.Snapshot) bool { return len(s.Agents) == 1 })
	var resp ipc.ChatResp
	if err := r.Client.Post("/v1/chat", ipc.ChatReq{Caller: ipc.Caller{PID: 110, Ancestors: []uint32{100}}, Set: "off"}, &resp, 2*time.Second); err != nil || !resp.Off {
		t.Fatalf("chat off: %+v, %v", resp, err)
	}
	r.Stop()

	// The same files, the same process table, a new governor.
	d, err := daemon.New(daemon.Options{Paths: r.Paths, Cfg: cfgSlots(1), Sampler: r.Table, Stay: true, Backend: r.Fake})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Serve() }()
	defer func() {
		d.Stop("test ended")
		<-done
	}()
	c, err := ipc.Dial(r.Paths)
	if err != nil {
		t.Fatal(err)
	}
	off := func() (found, off bool) {
		d.Tick()
		var resp ipc.ChatResp
		if err := c.Post("/v1/chat", ipc.ChatReq{Caller: ipc.Caller{PID: 110, Ancestors: []uint32{100}}}, &resp, 2*time.Second); err != nil {
			t.Fatal(err)
		}
		return resp.Found, resp.Off
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if found, isOff := off(); found && isOff {
			break
		} else if found && !isOff {
			t.Fatal("the governor that started again governs the chat that was turned off")
		}
		if time.Now().After(deadline) {
			t.Fatal("the governor that started again never saw the agent")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// On Windows `setup` moves this program's files out of AppData once. A
// governor that is still running in the old folder then stops by itself:
// every new command looks in the new folder, and two governors would each
// hand out the same slots.
func TestAGovernorWhoseFilesHaveMovedStops(t *testing.T) {
	r := daemontest.Start(t, cfgSlots(1), nil)
	r.Stop()
	var moved atomic.Bool
	d, err := daemon.New(daemon.Options{Paths: r.Paths, Cfg: cfgSlots(1), Sampler: r.Table, Stay: true, Backend: r.Fake,
		Moved: moved.Load})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Serve() }()
	select {
	case err := <-done:
		t.Fatalf("the governor stopped though nothing has moved: %v", err)
	case <-time.After(3 * time.Second):
	}
	moved.Store(true)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		d.Stop("test ended")
		<-done
		t.Fatal("the governor is still running in the folder its files have left")
	}
	if _, err := ipc.Dial(r.Paths); err == nil {
		t.Errorf("the governor that stopped left its address behind")
	}
}
