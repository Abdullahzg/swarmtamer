package daemon_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/daemon/daemontest"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
	"github.com/Abdullahzg/swarmtamer/internal/sample"
	"github.com/Abdullahzg/swarmtamer/internal/state"
)

func releaseStory(t *testing.T, r *daemontest.Rig, req ipc.ReleaseReq) ipc.ReleaseResp {
	t.Helper()
	var resp ipc.ReleaseResp
	if err := r.Client.Post("/v1/release", req, &resp, 2*time.Second); err != nil {
		t.Fatalf("release: %v", err)
	}
	if !resp.OK {
		t.Fatalf("release answered not ok: %+v", resp)
	}
	return resp
}

// gatedJob lets one heavy tool call of agent 100 through the queue and gives
// it a process, the way a hook and the command it guards do.
func gatedJob(t *testing.T, r *daemontest.Rig, session, toolUse string, hookPID, workPID uint32) sample.ProcID {
	t.Helper()
	req := heavy(session, toolUse)
	req.PID, req.Ancestors = hookPID, []uint32{100}
	if _, l := r.Acquire(req); l.State != ipc.Admitted {
		t.Fatalf("%s was not admitted: %+v", toolUse, l)
	}
	gap()
	p := r.Table.Add(workPID, 100, "node", "node npm-cli.js test", 300)
	r.Eventually(3*time.Second, toolUse+" to bind to its process", func(s *state.Snapshot) bool { return jobState(s, session) == "running" })
	return p.ID()
}

func jobState(s *state.Snapshot, session string) string {
	for _, j := range s.Jobs {
		if j.Session == session {
			return j.State
		}
	}
	return ""
}

// The governor tells the tool that started a job what it did to it, once:
// how long it was paused, whether the tool asks while the job's processes
// are still there or after the governor has already seen them exit.
func TestReleaseTellsHowLongTheJobWasPaused(t *testing.T) {
	r := daemontest.Start(t, govCfg(), quick)
	addAgent(r, 100, "a1")
	gatedJob(t, r, "s1", "t1", 110, 120) // the oldest: it keeps running at RED
	p2 := gatedJob(t, r, "s2", "t2", 111, 130)
	p3 := gatedJob(t, r, "s3", "t3", 112, 140)

	r.Table.SetAvail(redMB)
	r.Eventually(3*time.Second, "the two newer jobs to be frozen", func(*state.Snapshot) bool { return suspended(r, p2, p3) == 2 })
	time.Sleep(1300 * time.Millisecond)
	r.Table.SetAvail(calmMB)
	r.Eventually(5*time.Second, "both to run again", func(*state.Snapshot) bool { return suspended(r, p2, p3) == 0 })

	// Job 3: its tool call returns while a process of it is still running.
	got := releaseStory(t, r, ipc.ReleaseReq{Session: "s3", ToolUseID: "t3"})
	if !strings.Contains(got.Note, "still running") || got.FrozenSecs < 1.2 || got.FrozenSecs > 8 || got.Killed {
		t.Errorf("job 3: %+v, want a pause of a bit over 1.3 s reported", got)
	}
	if again := releaseStory(t, r, ipc.ReleaseReq{Session: "s3", ToolUseID: "t3"}); again.FrozenSecs != 0 || again.Killed {
		t.Errorf("job 3 was reported twice: %+v", again)
	}

	// Job 2: the governor sees its process exit before the tool reports.
	r.Table.Remove(130)
	r.Eventually(3*time.Second, "job 2 to leave the list", func(s *state.Snapshot) bool { return jobState(s, "s2") == "" })
	got = releaseStory(t, r, ipc.ReleaseReq{Session: "s2", ToolUseID: "t2"})
	if got.Note != "no such job" || got.FrozenSecs < 1.2 || got.FrozenSecs > 8 || got.Killed {
		t.Errorf("job 2: %+v, want the pause remembered after the job was gone", got)
	}
	if again := releaseStory(t, r, ipc.ReleaseReq{Session: "s2", ToolUseID: "t2"}); again.FrozenSecs != 0 {
		t.Errorf("job 2 was reported twice: %+v", again)
	}

	// Job 1 was never paused: nothing to tell, and nothing kept.
	if got = releaseStory(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"}); got.FrozenSecs != 0 || got.Killed {
		t.Errorf("job 1 was never paused, yet: %+v", got)
	}
	r.Table.Remove(120, 140)
	r.Eventually(3*time.Second, "every job to end", func(s *state.Snapshot) bool { return len(s.Jobs) == 0 })
	if n := r.D.Sizes()["outcomes"]; n != 0 {
		t.Errorf("%d outcomes are still remembered after every tool was told", n)
	}
}

// With kill_on_red the tool whose job was ended is told so, which is the
// difference between "the command is broken" and "run it again in a minute".
func TestReleaseTellsThatTheJobWasEnded(t *testing.T) {
	c := govCfg()
	c.KillOnRed = true
	r := daemontest.Start(t, c, quick)
	addAgent(r, 100, "a1")
	gatedJob(t, r, "s1", "t1", 110, 120)
	p2 := gatedJob(t, r, "s2", "t2", 111, 130)

	r.Table.SetAvail(redMB)
	r.Eventually(3*time.Second, "the newest job to be ended", func(*state.Snapshot) bool { return r.Fake.Killed(p2) })
	r.Table.Remove(130)
	r.Eventually(3*time.Second, "the ended job to leave the list", func(s *state.Snapshot) bool { return jobState(s, "s2") == "" })
	r.Table.SetAvail(calmMB)

	got := releaseStory(t, r, ipc.ReleaseReq{Session: "s2", ToolUseID: "t2", Failed: true})
	if !got.Killed {
		t.Errorf("the tool was not told its job was ended: %+v", got)
	}
	if again := releaseStory(t, r, ipc.ReleaseReq{Session: "s2", ToolUseID: "t2", Failed: true}); again.Killed {
		t.Errorf("told twice: %+v", again)
	}
	if got = releaseStory(t, r, ipc.ReleaseReq{Session: "s1", ToolUseID: "t1"}); got.Killed {
		t.Errorf("the older job was not ended, yet: %+v", got)
	}
	// A different tool call of the same session is told nothing.
	if got = releaseStory(t, r, ipc.ReleaseReq{Session: "s2", ToolUseID: "t-other"}); got.Killed || got.FrozenSecs != 0 {
		t.Errorf("another tool call got someone else's story: %+v", got)
	}
}
