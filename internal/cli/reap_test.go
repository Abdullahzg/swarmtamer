package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

// reapStory is what the stand-in governor knows about leftovers.
type reapStory struct {
	left  []ipc.ReapProc    // what a listing shows
	later []ipc.ReapProc    // what has turned up by the time the answer comes
	gone  map[uint32]bool   // what has exited by itself by then
	stuck map[uint32]string // what cannot be ended, and why
}

// reapGovernor stands in for the governor inside the sandbox. It answers
// ping and reap the way the governor does and returns the reap requests it
// received.
func reapGovernor(t *testing.T, story reapStory) func() []ipc.ReapReq {
	t.Helper()
	p := config.Locate()
	if err := p.EnsureState(); err != nil {
		t.Fatal(err)
	}
	l, ep, err := ipc.Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []ipc.ReapReq
	srv := ipc.NewServer(l, ep)
	srv.Handle("/v1/ping", func(r *ipc.Req) { r.Send(ipc.Pong{Version: ipc.Version(), PID: os.Getpid()}) })
	srv.Handle("/v1/reap", func(r *ipc.Req) {
		var q ipc.ReapReq
		if r.Decode(&q) != nil {
			r.Fail("bad request")
			return
		}
		mu.Lock()
		got = append(got, q)
		mu.Unlock()
		resp := ipc.ReapResp{Procs: []ipc.ReapProc{}}
		if !q.Yes {
			resp.Procs = append(resp.Procs, story.left...)
			r.Send(resp)
			return
		}
		only := map[ipc.ReapID]bool{}
		for _, id := range q.Only {
			only[id] = true
		}
		for _, p := range append(append([]ipc.ReapProc(nil), story.left...), story.later...) {
			switch {
			case story.gone[p.PID]:
				continue
			case len(only) > 0 && !only[ipc.ReapID{PID: p.PID, Create: p.Create}]:
				p.Reason = "not in the list that was confirmed"
			case story.stuck[p.PID] != "":
				p.Reason = story.stuck[p.PID]
			default:
				p.Ended = true
				resp.Ended++
			}
			resp.Procs = append(resp.Procs, p)
		}
		r.Send(resp)
	})
	if err := ipc.WriteEndpoint(p, ep); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() { srv.Close(time.Second) })
	return func() []ipc.ReapReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]ipc.ReapReq(nil), got...)
	}
}

func twoLeft() []ipc.ReapProc {
	return []ipc.ReapProc{
		{PID: 120, Create: 7001, Name: "bash", Cmd: "bash -c npm run dev", Agent: "claude-code", MB: 4},
		{PID: 121, Create: 7002, Name: "node", Cmd: "node dev-server.js", Agent: "claude-code", MB: 80},
	}
}

var bothConfirmed = []ipc.ReapID{{PID: 120, Create: 7001}, {PID: 121, Create: 7002}}

// `reap` lists the leftovers, asks, and on a yes ends exactly the list it
// showed.
func TestReapAsksAndEndsWhatItShowed(t *testing.T) {
	s := newSandbox(t)
	reqs := reapGovernor(t, reapStory{left: twoLeft()})
	code, out, errOut := s.run("y\n", "reap")
	if code != 0 || errOut != "" {
		t.Fatalf("reap, answered y: exit %d, stderr %q\n%s", code, errOut, out)
	}
	for _, want := range []string{"node dev-server.js", "bash -c npm run dev", "claude-code",
		"2 processes (84 MB) outlived the agent that started them.", "End these 2 processes? [y/N]", "Ended 2 of 2 leftover processes."} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Nothing was ended") {
		t.Errorf("output says nothing was ended after a yes:\n%s", out)
	}
	want := []ipc.ReapReq{{}, {Yes: true, Only: bothConfirmed}}
	if got := reqs(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests to the governor:\n got %+v\nwant %+v", got, want)
	}
}

// Anything but a clear yes ends nothing, and the governor is only asked for
// the list.
func TestReapEndsNothingWithoutAClearYes(t *testing.T) {
	for _, input := range []string{"", "\n", "n\n", "no\n", "maybe\n", "yes please\n"} {
		t.Run(strings.TrimSpace(input)+"_", func(t *testing.T) {
			s := newSandbox(t)
			reqs := reapGovernor(t, reapStory{left: twoLeft()})
			code, out, errOut := s.run(input, "reap")
			if code != 0 || errOut != "" || !strings.Contains(out, "[y/N]") || !strings.Contains(out, "Nothing was ended.") {
				t.Errorf("exit %d, stderr %q\n%s", code, errOut, out)
			}
			if !strings.Contains(out, brand.Name+" reap --yes") {
				t.Errorf("output does not say how to end them without the question:\n%s", out)
			}
			if got := reqs(); !reflect.DeepEqual(got, []ipc.ReapReq{{}}) {
				t.Errorf("requests to the governor: %+v, want the listing alone", got)
			}
		})
	}
}

// --yes and --json are for scripts and agents: no question is asked.
func TestReapFlagsDoNotAsk(t *testing.T) {
	t.Run("yes", func(t *testing.T) {
		s := newSandbox(t)
		reqs := reapGovernor(t, reapStory{left: twoLeft()})
		code, out, errOut := s.run("n\n", "reap", "--yes")
		if code != 0 || errOut != "" || strings.Contains(out, "[y/N]") || !strings.Contains(out, "Ended 2 of 2 leftover processes.") {
			t.Errorf("exit %d, stderr %q\n%s", code, errOut, out)
		}
		if got := reqs(); !reflect.DeepEqual(got, []ipc.ReapReq{{Yes: true}}) {
			t.Errorf("requests to the governor: %+v", got)
		}
	})
	t.Run("json", func(t *testing.T) {
		s := newSandbox(t)
		reqs := reapGovernor(t, reapStory{left: twoLeft()})
		code, out, errOut := s.run("y\n", "reap", "--json")
		var resp ipc.ReapResp
		if err := json.Unmarshal([]byte(out), &resp); code != 0 || errOut != "" || err != nil {
			t.Fatalf("exit %d, stderr %q, %v\n%s", code, errOut, err, out)
		}
		if len(resp.Procs) != 2 || resp.Ended != 0 || resp.Procs[1].Create != 7002 {
			t.Errorf("answer: %+v", resp)
		}
		if got := reqs(); !reflect.DeepEqual(got, []ipc.ReapReq{{}}) {
			t.Errorf("requests to the governor: %+v, want the listing alone", got)
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		s := newSandbox(t)
		reapGovernor(t, reapStory{})
		code, out, errOut := s.run("y\n", "reap")
		if code != 0 || errOut != "" || strings.Contains(out, "[y/N]") || !strings.Contains(out, "No leftovers") {
			t.Errorf("exit %d, stderr %q\n%s", code, errOut, out)
		}
	})
}

// A program on the other end of a pipe or a file is not asked: it would
// either never answer or answer without having read the list.
func TestReapDoesNotAskAProgram(t *testing.T) {
	s := newSandbox(t)
	reqs := reapGovernor(t, reapStory{left: twoLeft()})
	name := filepath.Join(t.TempDir(), "answers.txt")
	if err := os.WriteFile(name, []byte("y\ny\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var o, e bytes.Buffer
	code := RunEnv(&Env{Stdin: f, Stdout: &o, Stderr: &e}, []string{"reap"})
	out := o.String()
	if code != 0 || e.Len() != 0 || strings.Contains(out, "[y/N]") {
		t.Errorf("exit %d, stderr %q\n%s", code, e.String(), out)
	}
	if !strings.Contains(out, "Nothing was ended.") || !strings.Contains(out, brand.Name+" reap --yes") {
		t.Errorf("output must say nothing was ended and how to end them:\n%s", out)
	}
	if got := reqs(); !reflect.DeepEqual(got, []ipc.ReapReq{{}}) {
		t.Errorf("requests to the governor: %+v, want the listing alone", got)
	}
	_ = s
}

// Between the list and the yes the world can move: one leftover has exited,
// another has turned up. Only what was shown is ended, and the person is
// told about the rest.
func TestReapTellsWhatChangedSinceTheList(t *testing.T) {
	s := newSandbox(t)
	reqs := reapGovernor(t, reapStory{
		left:  twoLeft(),
		later: []ipc.ReapProc{{PID: 300, Create: 7100, Name: "node", Cmd: "node watch.js", Agent: "codex", MB: 30}},
		gone:  map[uint32]bool{120: true},
	})
	code, out, errOut := s.run("yes\n", "reap")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q\n%s", code, errOut, out)
	}
	for _, want := range []string{"Ended 1 of 2 leftover processes.", "1 had already exited", "1 more process turned up after the list", brand.Name + " reap"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := reqs(); len(got) != 2 || !reflect.DeepEqual(got[1].Only, bothConfirmed) {
		t.Errorf("requests to the governor: %+v", got)
	}
}

// A leftover that could not be ended is named with the reason, and the
// command fails.
func TestReapSaysWhatItCouldNotEnd(t *testing.T) {
	s := newSandbox(t)
	reapGovernor(t, reapStory{left: twoLeft(), stuck: map[uint32]string{121: "it belongs to another user"}})
	code, out, errOut := s.run("y\n", "reap")
	if code != 1 || errOut != "" {
		t.Fatalf("exit %d, stderr %q\n%s", code, errOut, out)
	}
	for _, want := range []string{"Ended 1 of 2 leftover processes.", "121", "node dev-server.js", "it belongs to another user"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	after := out[strings.Index(out, "[y/N]"):]
	if strings.Contains(after, "bash -c npm run dev") {
		t.Errorf("the one that was ended is listed again as a problem:\n%s", after)
	}
}
