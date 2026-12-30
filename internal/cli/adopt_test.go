package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

// adoptGovernor stands in for the governor inside the sandbox. answer gets
// each adopt request and its number, starting at 1. It returns the requests
// received so far and a function that stops the stand-in.
func adoptGovernor(t *testing.T, answer func(q ipc.AdoptReq, n int) ipc.AdoptResp) (reqs func() []ipc.AdoptReq, stop func()) {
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
	var got []ipc.AdoptReq
	srv := ipc.NewServer(l, ep)
	srv.Handle("/v1/ping", func(r *ipc.Req) { r.Send(ipc.Pong{Version: ipc.Version(), PID: os.Getpid()}) })
	srv.Handle("/v1/adopt", func(r *ipc.Req) {
		var q ipc.AdoptReq
		if r.Decode(&q) != nil {
			r.Fail("bad request")
			return
		}
		mu.Lock()
		got = append(got, q)
		n := len(got)
		mu.Unlock()
		r.Send(answer(q, n))
	})
	if err := ipc.WriteEndpoint(p, ep); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			srv.Close(time.Second)
			os.Remove(p.File(ipc.EndpointFile))
		})
	}
	t.Cleanup(stop)
	return func() []ipc.AdoptReq {
		mu.Lock()
		defer mu.Unlock()
		return append([]ipc.AdoptReq(nil), got...)
	}, stop
}

// yes answers every request the way the governor does for a new tree.
func yes(q ipc.AdoptReq, _ int) ipc.AdoptResp {
	name := q.Label
	if name == "" {
		name = strings.ToLower(q.Exe)
	}
	pid := q.PID
	if pid == 0 {
		pid = 500
	}
	return ipc.AdoptResp{Agents: []ipc.Adopted{{N: 3, PID: pid, Name: name}}}
}

// noGovernor makes starting a governor fail, the way it does when the
// program cannot be started; no test may ever start a real one.
func noGovernor(t *testing.T) {
	t.Helper()
	old := ipc.Spawn
	ipc.Spawn = func(config.Paths, []string) error { return os.ErrNotExist }
	t.Cleanup(func() { ipc.Spawn = old })
}

func quickAdopt(t *testing.T, wait time.Duration) {
	t.Helper()
	old := adoptWait
	adoptWait = wait
	t.Cleanup(func() { adoptWait = old })
}

func TestAdoptByPIDAndByName(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want ipc.AdoptReq
		says string
	}{
		{"pid then name", []string{"adopt", "4242", "--name", "nightly"}, ipc.AdoptReq{PID: 4242, Label: "nightly"}, `Tracking pid 4242 as agent #3, "nightly".`},
		{"name then pid", []string{"adopt", "--name", "nightly", "4242"}, ipc.AdoptReq{PID: 4242, Label: "nightly"}, `Tracking pid 4242 as agent #3, "nightly".`},
		{"a program name", []string{"adopt", "MyTool.exe"}, ipc.AdoptReq{Exe: "MyTool.exe"}, `Tracking pid 500 as agent #3, "mytool.exe".`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSandbox(t)
			noGovernor(t)
			reqs, _ := adoptGovernor(t, yes)
			code, out, errOut := s.run("", c.args...)
			if code != 0 || errOut != "" || !strings.Contains(out, c.says) {
				t.Errorf("exit %d, stderr %q\n%s", code, errOut, out)
			}
			if !strings.Contains(out, "until it exits or the governor restarts") {
				t.Errorf("output does not say how long it stays tracked:\n%s", out)
			}
			if got := reqs(); !reflect.DeepEqual(got, []ipc.AdoptReq{c.want}) {
				t.Errorf("requests: %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestAdoptJSON(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	adoptGovernor(t, yes)
	code, out, errOut := s.run("", "adopt", "--json", "4242")
	var resp ipc.AdoptResp
	if err := json.Unmarshal([]byte(out), &resp); code != 0 || errOut != "" || err != nil {
		t.Fatalf("exit %d, stderr %q, %v\n%s", code, errOut, err, out)
	}
	if len(resp.Agents) != 1 || resp.Agents[0].PID != 4242 || resp.Agents[0].N != 3 {
		t.Errorf("answer: %+v", resp)
	}
}

// The governor looks at the machine once a second, so a program started a
// moment ago is unknown to it at first. The command asks again.
func TestAdoptWaitsForAProcessThatJustStarted(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	reqs, _ := adoptGovernor(t, func(q ipc.AdoptReq, n int) ipc.AdoptResp {
		if n < 3 {
			return ipc.AdoptResp{Unknown: true}
		}
		return yes(q, n)
	})
	code, out, errOut := s.run("", "adopt", "4242")
	if code != 0 || errOut != "" || !strings.Contains(out, "agent #3") {
		t.Errorf("exit %d, stderr %q\n%s", code, errOut, out)
	}
	if n := len(reqs()); n != 3 {
		t.Errorf("%d requests, want 3", n)
	}
}

func TestAdoptSaysWhenThereIsNoSuchProcess(t *testing.T) {
	for _, c := range []struct{ target, want string }{
		{"4242", "No running process has pid 4242"},
		{"mytool", "No running program is named mytool"},
	} {
		t.Run(c.target, func(t *testing.T) {
			s := newSandbox(t)
			noGovernor(t)
			quickAdopt(t, 300*time.Millisecond)
			reqs, _ := adoptGovernor(t, func(ipc.AdoptReq, int) ipc.AdoptResp { return ipc.AdoptResp{Unknown: true} })
			code, out, errOut := s.run("", "adopt", c.target)
			if code != 1 || out != "" || !strings.Contains(errOut, c.want) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
			}
			if n := len(reqs()); n < 2 {
				t.Errorf("%d requests: it must ask again before giving up", n)
			}
		})
	}
}

func TestAdoptPassesOnARefusalAndARename(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		s := newSandbox(t)
		noGovernor(t)
		adoptGovernor(t, func(ipc.AdoptReq, int) ipc.AdoptResp {
			return ipc.AdoptResp{Refused: []string{"pid 300 (explorer.exe): it is a system process or a terminal"}}
		})
		code, out, errOut := s.run("", "adopt", "300")
		if code != 1 || out != "" || !strings.Contains(errOut, "pid 300 (explorer.exe): it is a system process") {
			t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
		}
	})
	t.Run("renamed", func(t *testing.T) {
		s := newSandbox(t)
		noGovernor(t)
		adoptGovernor(t, func(q ipc.AdoptReq, _ int) ipc.AdoptResp {
			return ipc.AdoptResp{Agents: []ipc.Adopted{{N: 2, PID: 110, Name: q.Label, Renamed: true}}}
		})
		code, out, errOut := s.run("", "adopt", "100", "--name", "frontend")
		if code != 0 || errOut != "" || !strings.Contains(out, `Agent #2 (pid 110) is now shown as "frontend".`) {
			t.Errorf("exit %d, stderr %q\n%s", code, errOut, out)
		}
		if strings.Contains(out, "Tracking") {
			t.Errorf("a rename is reported as a new agent:\n%s", out)
		}
	})
}

func TestAdoptUsageAndOffSwitch(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	reqs, _ := adoptGovernor(t, yes)
	for _, args := range [][]string{{"adopt"}, {"adopt", "1", "2"}, {"adopt", "0"}, {"adopt", "--name"}} {
		if code, _, errOut := s.run("", args...); code != 2 || errOut == "" {
			t.Errorf("%v: exit %d, stderr %q; want a usage error", args, code, errOut)
		}
	}
	t.Setenv(brand.Env("DISABLE"), "1")
	code, out, errOut := s.run("", "adopt", "4242")
	if code != 1 || out != "" || !strings.Contains(errOut, brand.Env("DISABLE")) {
		t.Errorf("switched off: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if n := len(reqs()); n != 0 {
		t.Errorf("%d requests reached the governor", n)
	}
}

func TestAdoptWithoutAGovernor(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	code, out, errOut := s.run("", "adopt", "4242")
	if code != 1 || out != "" || !strings.Contains(errOut, "governor") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// TestLaunchChild is not a test: it is the program `launch` starts in the
// tests below. It lives for the number of milliseconds in the variable and
// exits with code 7.
func TestLaunchChild(t *testing.T) {
	ms, err := strconv.Atoi(os.Getenv("SWT_TEST_LAUNCH_CHILD"))
	if err != nil {
		return
	}
	fmt.Println("child ran")
	time.Sleep(time.Duration(ms) * time.Millisecond)
	os.Exit(7)
}

// child is the command line of that program.
func child(t *testing.T, ms int) []string {
	t.Helper()
	t.Setenv("SWT_TEST_LAUNCH_CHILD", strconv.Itoa(ms))
	return []string{os.Args[0], "-test.run=^TestLaunchChild$"}
}

func quickLaunch(t *testing.T) {
	t.Helper()
	old := launchRecheck
	launchRecheck = 50 * time.Millisecond
	t.Cleanup(func() { launchRecheck = old })
}

func eventuallyReqs(t *testing.T, reqs func() []ipc.AdoptReq, n int) []ipc.AdoptReq {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got := reqs(); len(got) >= n || time.Now().After(deadline) {
			return got
		}
	}
}

// `launch` runs the command with the terminal it was given, passes its exit
// code on, and tells the governor to track it under the given name.
func TestLaunchRunsTheCommandAndRegistersIt(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	reqs, _ := adoptGovernor(t, yes)
	args := append([]string{"launch", "--name", "api", "--"}, child(t, 700)...)
	code, out, errOut := s.run("", args...)
	if code != 7 || !strings.Contains(out, "child ran") || errOut != "" {
		t.Errorf("exit %d, stdout %q, stderr %q; want the command's own exit code 7 and output", code, out, errOut)
	}
	got := reqs()
	if len(got) != 1 || got[0].Label != "api" || got[0].PID == 0 || got[0].PID == uint32(os.Getpid()) || got[0].Exe != "" {
		t.Errorf("requests: %+v, want one for the command's pid under the name api", got)
	}
}

func TestLaunchNamesItAfterTheProgram(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	reqs, _ := adoptGovernor(t, yes)
	args := append([]string{"launch"}, child(t, 500)...)
	if code, _, errOut := s.run("", args...); code != 7 || errOut != "" {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	want := strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0]))
	if got := reqs(); len(got) != 1 || got[0].Label != want {
		t.Errorf("requests: %+v, want the label %q", got, want)
	}
}

// The governor only looks once a second: the launcher asks until the
// governor has seen the new process.
func TestLaunchAsksUntilTheGovernorHasSeenIt(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	quickLaunch(t)
	reqs, _ := adoptGovernor(t, func(q ipc.AdoptReq, n int) ipc.AdoptResp {
		if n < 3 {
			return ipc.AdoptResp{Unknown: true}
		}
		return yes(q, n)
	})
	args := append([]string{"launch", "--name", "api", "--"}, child(t, 1200)...)
	if code, _, errOut := s.run("", args...); code != 7 || errOut != "" {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	if n := len(reqs()); n != 3 {
		t.Errorf("%d requests, want 3: two before the governor saw it, none after it said yes", n)
	}
}

// A governor that was restarted has forgotten the tree. The launcher tells
// the new one; it never starts one that was stopped on purpose.
func TestLaunchTellsANewGovernorAgain(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	quickLaunch(t)
	first, stop := adoptGovernor(t, yes)
	done := make(chan int, 1)
	args := append([]string{"launch", "--name", "api", "--"}, child(t, 4000)...)
	go func() {
		code, _, _ := s.run("", args...)
		done <- code
	}()
	if got := eventuallyReqs(t, first, 1); len(got) != 1 {
		t.Fatalf("the first governor got %d requests", len(got))
	}
	stop()
	time.Sleep(1100 * time.Millisecond) // a governor's start time is in whole seconds
	if n := len(first()); n != 1 {
		t.Fatalf("the stopped governor got %d requests", n)
	}
	second, _ := adoptGovernor(t, yes)
	got := eventuallyReqs(t, second, 1)
	if len(got) < 1 || got[0].Label != "api" || got[0].PID != first()[0].PID {
		t.Errorf("the new governor got %+v, want the same tree again", got)
	}
	if code := <-done; code != 7 {
		t.Errorf("exit %d", code)
	}
	if n := len(second()); n != 1 {
		t.Errorf("the new governor was told %d times, want once", n)
	}
}

// Whatever is wrong with the governor, the command runs.
func TestLaunchRunsWithoutAGovernor(t *testing.T) {
	t.Run("none can be started", func(t *testing.T) {
		s := newSandbox(t)
		noGovernor(t)
		args := append([]string{"launch", "--name", "api", "--"}, child(t, 100)...)
		if code, out, errOut := s.run("", args...); code != 7 || !strings.Contains(out, "child ran") || errOut != "" {
			t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
		}
	})
	t.Run("switched off", func(t *testing.T) {
		s := newSandbox(t)
		noGovernor(t)
		reqs, _ := adoptGovernor(t, yes)
		t.Setenv(brand.Env("DISABLE"), "1")
		args := append([]string{"launch", "--name", "api", "--"}, child(t, 300)...)
		if code, out, errOut := s.run("", args...); code != 7 || !strings.Contains(out, "child ran") || errOut != "" {
			t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
		}
		if n := len(reqs()); n != 0 {
			t.Errorf("%d requests reached the governor while switched off", n)
		}
	})
	t.Run("refused", func(t *testing.T) {
		s := newSandbox(t)
		noGovernor(t)
		quickLaunch(t)
		reqs, _ := adoptGovernor(t, func(ipc.AdoptReq, int) ipc.AdoptResp {
			return ipc.AdoptResp{Refused: []string{"pid 1 (x): it is a system process or a terminal"}}
		})
		args := append([]string{"launch", "--name", "api", "--"}, child(t, 600)...)
		if code, _, errOut := s.run("", args...); code != 7 || errOut != "" {
			t.Errorf("exit %d, stderr %q", code, errOut)
		}
		if n := len(reqs()); n != 1 {
			t.Errorf("%d requests: a refusal is final, asking again is noise", n)
		}
	})
}

func TestLaunchUsageAndMissingCommand(t *testing.T) {
	s := newSandbox(t)
	noGovernor(t)
	if code, _, errOut := s.run("", "launch"); code != 2 || !strings.Contains(errOut, "usage") {
		t.Errorf("no command: exit %d, stderr %q", code, errOut)
	}
	if code, _, errOut := s.run("", "launch", "--name", "x", "--", "no-such-program-anywhere"); code != 127 || !strings.Contains(errOut, "not found") {
		t.Errorf("missing program: exit %d, stderr %q", code, errOut)
	}
}
