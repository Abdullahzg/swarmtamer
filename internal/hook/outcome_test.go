package hook_test

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/hook"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

// fakeGovernor answers ping and release the way the governor does, with a
// fixed story about the job. It returns the release requests it received.
func fakeGovernor(t *testing.T, story ipc.ReleaseResp) (config.Paths, func() []ipc.ReleaseReq) {
	t.Helper()
	p := noDaemon(t)
	if err := p.EnsureState(); err != nil {
		t.Fatal(err)
	}
	l, ep, err := ipc.Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []ipc.ReleaseReq
	srv := ipc.NewServer(l, ep)
	srv.Handle("/v1/ping", func(r *ipc.Req) { r.Send(ipc.Pong{Version: ipc.Version(), PID: os.Getpid()}) })
	srv.Handle("/v1/release", func(r *ipc.Req) {
		var q ipc.ReleaseReq
		if r.Decode(&q) != nil {
			r.Fail("bad request")
			return
		}
		mu.Lock()
		got = append(got, q)
		mu.Unlock()
		r.Send(story)
	})
	if err := ipc.WriteEndpoint(p, ep); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() { srv.Close(time.Second) })
	return p, func() []ipc.ReleaseReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]ipc.ReleaseReq(nil), got...)
	}
}

// answer is the JSON a hook may print for the post-tool events.
type answer struct {
	Specific struct {
		Event   string `json:"hookEventName"`
		Context string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// After a command the governor paused or ended, the agent is told what
// happened and what to do about it; after any other command the hook says
// nothing at all.
func TestPostToolNoteForTheAgent(t *testing.T) {
	post := fixture(t, "post-bash-heavy.json")
	fail := fixture(t, "post-bash-failure.json")
	cases := []struct {
		name   string
		story  ipc.ReleaseResp
		event  string
		input  []byte
		event2 string // hookEventName expected; "" means no output at all
		want   []string
		not    []string
	}{
		{name: "paused, then finished", story: ipc.ReleaseResp{OK: true, Note: "finished", FrozenSecs: 41.7}, event: "post-tool-use", input: post,
			event2: "PostToolUse", want: []string{"paused for about 42 seconds", "memory was low", "do not run it again", "one after another"}, not: []string{"kill_on_red", "timeout"}},
		{name: "paused, then failed", story: ipc.ReleaseResp{OK: true, FrozenSecs: 200}, event: "post-tool-use-failure", input: fail,
			event2: "PostToolUseFailure", want: []string{"paused for about 3 minutes", "timeout", "once more by itself"}, not: []string{"do not run it again"}},
		{name: "ended by kill_on_red", story: ipc.ReleaseResp{OK: true, Note: "no such job", Killed: true, FrozenSecs: 9}, event: "post-tool-use-failure", input: fail,
			event2: "PostToolUseFailure", want: []string{"ended on purpose", "kill_on_red", "not at fault", "by itself"}, not: []string{"paused"}},
		{name: "a pause too short to matter", story: ipc.ReleaseResp{OK: true, FrozenSecs: 0.4}, event: "post-tool-use", input: post},
		{name: "nothing happened to it", story: ipc.ReleaseResp{OK: true, Note: "finished"}, event: "post-tool-use", input: post},
		{name: "nothing happened and it failed", story: ipc.ReleaseResp{OK: true}, event: "post-tool-use-failure", input: fail},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, got := fakeGovernor(t, c.story)
			r := run(t, p, c.event, bytes.NewReader(c.input))
			if r.code != hook.Allow || r.stderr != "" {
				t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
			}
			if reqs := got(); len(reqs) != 1 || reqs[0].ToolUseID == "" || reqs[0].Session == "" || reqs[0].Failed != (c.event == "post-tool-use-failure") {
				t.Fatalf("release requests: %+v", reqs)
			}
			if c.event2 == "" {
				if r.stdout != "" {
					t.Fatalf("the hook spoke although there was nothing to tell: %q", r.stdout)
				}
				return
			}
			// One line, one JSON object, only the documented keys.
			if strings.Count(r.stdout, "\n") != 1 || !strings.HasSuffix(r.stdout, "\n") {
				t.Fatalf("stdout is not one line: %q", r.stdout)
			}
			var raw map[string]map[string]any
			if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
				t.Fatalf("stdout is not the expected JSON: %v\n%s", err, r.stdout)
			}
			if len(raw) != 1 || len(raw["hookSpecificOutput"]) != 2 {
				t.Errorf("unexpected keys (the agent tool silently drops what it does not know): %s", r.stdout)
			}
			var a answer
			json.Unmarshal([]byte(r.stdout), &a)
			if a.Specific.Event != c.event2 {
				t.Errorf("hookEventName %q, want %q", a.Specific.Event, c.event2)
			}
			text := a.Specific.Context
			if !strings.HasPrefix(text, "Note from "+brand.Name) || len(text) > 800 {
				t.Errorf("the note should say who it is from and stay short (%d characters): %s", len(text), text)
			}
			for _, w := range c.want {
				if !strings.Contains(text, w) {
					t.Errorf("the note does not say %q:\n%s", w, text)
				}
			}
			for _, w := range c.not {
				if strings.Contains(text, w) {
					t.Errorf("the note should not say %q:\n%s", w, text)
				}
			}
		})
	}
}

// A command that is not heavy never reaches the governor after it ran, and
// the kill switch silences everything.
func TestPostToolNoteStaysOutOfTheWay(t *testing.T) {
	p, got := fakeGovernor(t, ipc.ReleaseResp{OK: true, FrozenSecs: 60, Killed: true})
	light := with(t, fixture(t, "post-bash-heavy.json"), map[string]any{"command": "git status"})
	if r := run(t, p, "post-tool-use", bytes.NewReader(light)); r.code != hook.Allow || r.stdout != "" || len(got()) != 0 {
		t.Errorf("light command: exit %d, stdout %q, %d release calls", r.code, r.stdout, len(got()))
	}
	t.Setenv(brand.Env("DISABLE"), "1")
	if r := run(t, p, "post-tool-use", bytes.NewReader(fixture(t, "post-bash-heavy.json"))); r.code != hook.Allow || r.stdout != "" || len(got()) != 0 {
		t.Errorf("kill switch: exit %d, stdout %q, %d release calls", r.code, r.stdout, len(got()))
	}
}

func TestOutcomeWording(t *testing.T) {
	for secs, want := range map[float64]string{1: "about 1 seconds", 59.4: "about 59 seconds", 89.4: "about 89 seconds", 89.6: "about 2 minutes", 600: "about 10 minutes"} {
		if got := hook.Outcome(ipc.ReleaseResp{FrozenSecs: secs}, false); !strings.Contains(got, "paused for "+want+" ") {
			t.Errorf("%v s: %q does not say %q", secs, got, want)
		}
	}
	if got := hook.Outcome(ipc.ReleaseResp{FrozenSecs: 0.99}, false); got != "" {
		t.Errorf("under a second is not worth a note: %q", got)
	}
	if got := hook.Outcome(ipc.ReleaseResp{}, true); got != "" {
		t.Errorf("nothing happened, yet: %q", got)
	}
}
