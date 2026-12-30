package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
)

// serve starts a tiny daemon stand-in on the given transport.
func serve(t *testing.T, forceTCP bool) (config.Paths, Endpoint) {
	t.Helper()
	dir, err := os.MkdirTemp("", "swt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := config.Paths{State: dir, Config: dir + "/config.toml"}
	if forceTCP {
		t.Setenv(brand.Env("TCP"), "1")
	} else {
		t.Setenv(brand.Env("TCP"), "")
	}
	l, ep, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(l, ep)
	srv.Handle("/v1/ping", func(r *Req) { r.Send(Pong{Version: "9.9.9", PID: 42}) })
	srv.Handle("/v1/echo", func(r *Req) {
		var in OK
		if r.Decode(&in) != nil {
			r.Fail("bad request")
			return
		}
		in.Note += "!"
		r.Send(in)
	})
	srv.Handle("/v1/lines", func(r *Req) {
		for i := 1; i <= 3; i++ {
			r.Send(AcquireLine{Ticket: i, State: Queued})
			time.Sleep(20 * time.Millisecond)
		}
		r.Send(AcquireLine{Ticket: 4, State: Admitted})
	})
	srv.Handle("/v1/stall", func(r *Req) {
		r.Send(AcquireLine{Ticket: 1, State: Queued})
		<-r.Gone()
	})
	srv.Handle("/v1/big", func(r *Req) { r.Send(OK{OK: true, Note: strings.Repeat("x", 3<<20)}) })
	srv.Handle("/v1/quiet", func(r *Req) {})
	srv.Handle("/v1/one", func(r *Req) { r.Send(AcquireLine{Ticket: 1, State: Queued}) })
	go srv.Serve()
	t.Cleanup(func() { srv.Close(0) })
	if err := WriteEndpoint(p, ep); err != nil {
		t.Fatal(err)
	}
	return p, ep
}

func roundTrip(t *testing.T, p config.Paths) {
	t.Helper()
	c, err := Dial(p)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if c.Endpoint.Version != "9.9.9" {
		t.Errorf("version from ping: %q", c.Endpoint.Version)
	}
	var out OK
	if err := c.Post("/v1/echo", OK{OK: true, Note: "hi"}, &out, time.Second); err != nil || !out.OK || out.Note != "hi!" {
		t.Errorf("echo: %+v, %v", out, err)
	}
	// An answer far bigger than any buffer arrives whole.
	out = OK{}
	if err := c.Post("/v1/big", nil, &out, 3*time.Second); err != nil || len(out.Note) != 3<<20 {
		t.Errorf("big answer: %d bytes, %v", len(out.Note), err)
	}
	// Mistakes come back as errors, not as silence.
	if err := c.Post("/v1/nope", nil, nil, time.Second); err == nil || !strings.Contains(err.Error(), "unknown request") {
		t.Errorf("unknown operation: %v", err)
	}
	if err := c.Post("/v1/echo", "not an object", &out, time.Second); err == nil || !strings.Contains(err.Error(), "bad request") {
		t.Errorf("bad argument: %v", err)
	}
	// A handler that answers nothing ends the call with an error at once.
	t0 := time.Now()
	if err := c.Post("/v1/quiet", nil, nil, 2*time.Second); err == nil || time.Since(t0) > time.Second {
		t.Errorf("silent handler: err %v after %s", err, time.Since(t0))
	}
	var got []int
	err = c.Stream(context.Background(), "/v1/lines", OK{}, time.Second, time.Second, func(b []byte) bool {
		var l AcquireLine
		json.Unmarshal(b, &l)
		got = append(got, l.Ticket)
		return l.State == Queued
	})
	if err != nil || len(got) != 4 || got[3] != 4 {
		t.Errorf("stream: lines %v, err %v", got, err)
	}
	// A stream that ends while the caller still wants more says so.
	err = c.Stream(context.Background(), "/v1/lines", OK{}, time.Second, time.Second, func([]byte) bool { return true })
	if !errors.Is(err, io.EOF) {
		t.Errorf("stream that ended: %v, want io.EOF", err)
	}
	// A stream that goes quiet is noticed.
	t0 = time.Now()
	err = c.Stream(context.Background(), "/v1/stall", OK{}, time.Second, 300*time.Millisecond, func([]byte) bool { return true })
	if !errors.Is(err, ErrStalled) || time.Since(t0) > 2*time.Second {
		t.Errorf("stalled stream: err %v after %s, want ErrStalled quickly", err, time.Since(t0))
	}
	// A caller that gives up is released at once.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	t0 = time.Now()
	err = c.Stream(ctx, "/v1/stall", OK{}, time.Second, 5*time.Second, func([]byte) bool { return true })
	if !errors.Is(err, context.Canceled) || time.Since(t0) > time.Second {
		t.Errorf("cancelled stream: err %v after %s", err, time.Since(t0))
	}
}

// Regression: on Windows, over a socket file, the end of an answer sometimes
// did not reach the caller. The daemon had hung up, yet the caller sat until
// its own time limit (about 1 call in 40 on a quiet machine, 1 in 6 on a busy
// one). Windows now uses loopback, and an answer ends with a line of its own
// on every system. Every call that ends must be seen to end at once.
func TestTheEndOfAnAnswerReachesTheCallerAtOnce(t *testing.T) {
	for _, tcp := range []bool{false, true} {
		p, ep := serve(t, tcp)
		c, err := Dial(p)
		if err != nil {
			t.Fatal(err)
		}
		rounds := 400
		if testing.Short() {
			rounds = 60
		}
		for i := 0; i < rounds; i++ {
			// A stream whose handler is done: the caller wants more and must be
			// told there is no more.
			t0 := time.Now()
			err := c.Stream(context.Background(), "/v1/one", OK{}, time.Second, 700*time.Millisecond, func([]byte) bool { return true })
			if !errors.Is(err, io.EOF) || time.Since(t0) > 500*time.Millisecond {
				t.Fatalf("%s, call %d: the stream ended with %v after %s, want io.EOF at once", ep.Network, i, err, time.Since(t0).Round(time.Millisecond))
			}
			// A handler that says nothing at all.
			t0 = time.Now()
			if err := c.Post("/v1/quiet", nil, nil, 700*time.Millisecond); err == nil || !strings.Contains(err.Error(), "no answer") || time.Since(t0) > 500*time.Millisecond {
				t.Fatalf("%s, call %d: the silent call ended with %v after %s, want \"no answer\" at once", ep.Network, i, err, time.Since(t0).Round(time.Millisecond))
			}
		}
	}
}

// Windows never uses a socket file (see socketFiles); everything else does
// unless told otherwise.
func TestWhichTransportIsUsed(t *testing.T) {
	_, ep := serve(t, false)
	want := "unix"
	if runtime.GOOS == "windows" {
		want = "tcp"
	}
	if ep.Network != want {
		t.Errorf("this system listens on %q, want %q", ep.Network, want)
	}
	if ep.Network == "tcp" && (!strings.HasPrefix(ep.Addr, "127.0.0.1:") || len(ep.Token) != 32) {
		t.Errorf("endpoint %+v: want loopback only, with a 128-bit token", ep)
	}
}

func TestUnixSocketTransport(t *testing.T) {
	p, ep := serve(t, false)
	if ep.Network != "unix" {
		t.Skipf("this system uses %s (socket path %q)", ep.Network, p.File(SocketFile))
	}
	if ep.Token != "" {
		t.Error("a socket in a private directory needs no token")
	}
	roundTrip(t, p)
}

func TestLoopbackTransport(t *testing.T) {
	p, ep := serve(t, true)
	if ep.Network != "tcp" || !strings.HasPrefix(ep.Addr, "127.0.0.1:") || len(ep.Token) != 32 {
		t.Fatalf("endpoint %+v: want loopback with a 128-bit token", ep)
	}
	roundTrip(t, p)
}

// Two daemons never share a token, and a token is not a constant.
func TestTokensAreRandom(t *testing.T) {
	_, a := serve(t, true)
	_, b := serve(t, true)
	if a.Token == b.Token || a.Token == strings.Repeat("0", 32) || len(a.Token) != 32 {
		t.Errorf("tokens %q and %q", a.Token, b.Token)
	}
}

// The loopback port is reachable by any local program (and by web pages via
// the browser), so it must give nothing to anyone who does not carry the
// token, and nothing at all to anything that does not speak our protocol.
func TestLoopbackRefusesStrangers(t *testing.T) {
	_, ep := serve(t, true)
	// send writes raw bytes to the port and returns everything that comes
	// back before the daemon hangs up.
	send := func(raw string) string {
		t.Helper()
		c, err := net.DialTimeout("tcp", ep.Addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err := c.Write([]byte(raw)); err != nil {
			return ""
		}
		b, _ := io.ReadAll(bufio.NewReader(c))
		return string(b)
	}
	line := func(q wireReq) string {
		b, _ := json.Marshal(q)
		return string(b) + "\n"
	}
	good := wireReq{V: 1, Client: brand.Name, Token: ep.Token, Op: "/v1/ping"}
	if got := send(line(good)); !strings.Contains(got, `"ok":true`) || !strings.Contains(got, "9.9.9") {
		t.Fatalf("a correct request was refused: %q", got)
	}

	refused := map[string]wireReq{
		"no token":     {V: 1, Client: brand.Name, Op: "/v1/ping"},
		"wrong token":  {V: 1, Client: brand.Name, Token: strings.Repeat("0", 32), Op: "/v1/ping"},
		"token prefix": {V: 1, Client: brand.Name, Token: ep.Token[:16], Op: "/v1/ping"},
		"token suffix": {V: 1, Client: brand.Name, Token: ep.Token + "0", Op: "/v1/ping"},
	}
	for name, q := range refused {
		got := send(line(q))
		if !strings.Contains(got, `"ok":false`) || strings.Contains(got, "9.9.9") {
			t.Errorf("%s: answer %q, want a refusal", name, got)
		}
	}

	body := line(good)
	silent := map[string]string{
		"a web page (POST)": "POST /v1/shutdown HTTP/1.1\r\nHost: 127.0.0.1\r\nOrigin: https://evil.example\r\nContent-Type: text/plain\r\n" +
			"Content-Length: " + itoa(len(body)) + "\r\n\r\n" + body,
		"a web page (GET)":       "GET /v1/ping HTTP/1.1\r\nHost: " + ep.Addr + "\r\n\r\n",
		"no client mark":         line(wireReq{V: 1, Token: ep.Token, Op: "/v1/ping"}),
		"someone else's client":  line(wireReq{V: 1, Client: "curl", Token: ep.Token, Op: "/v1/ping"}),
		"not JSON":               "hello\n",
		"an empty line":          "\n",
		"a line that never ends": strings.Repeat("x", maxRequest+8192),
	}
	for name, raw := range silent {
		if got := send(raw); got != "" {
			t.Errorf("%s: the daemon answered %q, want nothing", name, got)
		}
	}

	// Someone who connects and says nothing is dropped, not kept forever.
	t0 := time.Now()
	c, err := net.DialTimeout("tcp", ep.Addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	c.Write([]byte(`{"v":1,`))
	if b, _ := io.ReadAll(c); len(b) != 0 || time.Since(t0) > 4*time.Second {
		t.Errorf("a silent connection: got %q after %s, want a hang-up within a few seconds", b, time.Since(t0))
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// A handler that panics must not be swallowed: the daemon decides what a
// crash means (it logs and exits), and the caller sees the call fail.
func TestHandlerPanicReachesOnPanic(t *testing.T) {
	dir := t.TempDir()
	p := config.Paths{State: dir}
	t.Setenv(brand.Env("TCP"), "1")
	l, ep, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(l, ep)
	got := make(chan any, 1)
	srv.OnPanic = func(v any) { got <- v }
	srv.Handle("/v1/boom", func(r *Req) { panic("boom") })
	go srv.Serve()
	defer srv.Close(0)
	c := &Client{Endpoint: ep}
	if err := c.Post("/v1/boom", nil, nil, time.Second); err == nil {
		t.Error("a call whose handler panicked reported success")
	}
	select {
	case v := <-got:
		if v != "boom" {
			t.Errorf("OnPanic got %v", v)
		}
	case <-time.After(time.Second):
		t.Error("OnPanic was not called")
	}
}

// Close lets handlers that are answering finish, then hangs up on the rest.
func TestServerClose(t *testing.T) {
	p := config.Paths{State: t.TempDir()}
	t.Setenv(brand.Env("TCP"), "1")
	l, ep, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(l, ep)
	release := make(chan struct{})
	srv.Handle("/v1/slow", func(r *Req) {
		<-release
		r.Send(OK{OK: true, Note: "finished"})
	})
	srv.Handle("/v1/stuck", func(r *Req) { <-r.Gone() })
	go srv.Serve()
	c := &Client{Endpoint: ep}
	slow := make(chan error, 1)
	var out OK
	go func() { slow <- c.Post("/v1/slow", nil, &out, 5*time.Second) }()
	stuck := make(chan error, 1)
	go func() { stuck <- c.Post("/v1/stuck", nil, nil, 5*time.Second) }()
	time.Sleep(100 * time.Millisecond)
	time.AfterFunc(100*time.Millisecond, func() { close(release) })
	t0 := time.Now()
	srv.Close(400 * time.Millisecond)
	if d := time.Since(t0); d > 2*time.Second {
		t.Errorf("Close took %s", d)
	}
	if err := <-slow; err != nil || out.Note != "finished" {
		t.Errorf("a handler that was answering was cut off: %v, %+v", err, out)
	}
	if err := <-stuck; err == nil {
		t.Error("a handler that never answers kept its caller")
	}
	if err := c.Post("/v1/slow", nil, nil, time.Second); err == nil {
		t.Error("the server still accepts after Close")
	}
}

func TestListenerIsLoopbackOnly(t *testing.T) {
	_, ep := serve(t, true)
	host, _, err := net.SplitHostPort(ep.Addr)
	if err != nil || host != "127.0.0.1" {
		t.Errorf("listening on %q: must be 127.0.0.1 only", ep.Addr)
	}
}

func TestDialWithoutADaemon(t *testing.T) {
	p := config.Paths{State: t.TempDir()}
	if _, err := Dial(p); !errors.Is(err, ErrNoDaemon) {
		t.Errorf("no endpoint file: %v", err)
	}
	os.WriteFile(p.File(EndpointFile), []byte("not json"), 0o600)
	if _, err := Dial(p); !errors.Is(err, ErrNoDaemon) {
		t.Errorf("broken endpoint file: %v", err)
	}
	// A stale endpoint: nothing listens there any more.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	WriteEndpoint(p, Endpoint{Network: "tcp", Addr: addr, Token: "x", PID: 1})
	t0 := time.Now()
	if _, err := Dial(p); !errors.Is(err, ErrNoDaemon) || time.Since(t0) > time.Second {
		t.Errorf("stale endpoint: %v after %s", err, time.Since(t0))
	}
}

func TestDialToAHungDaemon(t *testing.T) {
	p := config.Paths{State: t.TempDir()}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	WriteEndpoint(p, Endpoint{Network: "tcp", Addr: l.Addr().String(), Token: "x", PID: 1})
	t0 := time.Now()
	_, err = Dial(p)
	if !errors.Is(err, ErrHung) {
		t.Errorf("err %v, want ErrHung", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Errorf("took %s to give up on a hung daemon", d)
	}
	// Ensure must not try to start a second daemon next to a hung one.
	spawned := false
	old := Spawn
	Spawn = func(config.Paths, []string) error { spawned = true; return nil }
	defer func() { Spawn = old }()
	if _, err := Ensure(p, time.Second); !errors.Is(err, ErrHung) || spawned {
		t.Errorf("Ensure next to a hung daemon: err %v, spawned %v", err, spawned)
	}
}

func TestEnsureStartsTheDaemonOnce(t *testing.T) {
	dir, _ := os.MkdirTemp("", "swt")
	defer os.RemoveAll(dir)
	p := config.Paths{State: dir}
	spawns := 0
	old := Spawn
	defer func() { Spawn = old }()
	Spawn = func(config.Paths, []string) error {
		spawns++
		t.Setenv(brand.Env("TCP"), "1")
		l, ep, err := Listen(p)
		if err != nil {
			return err
		}
		srv := NewServer(l, ep)
		srv.Handle("/v1/ping", func(r *Req) { r.Send(Pong{Version: Version()}) })
		go srv.Serve()
		t.Cleanup(func() { srv.Close(0) })
		return WriteEndpoint(p, ep)
	}
	for i := 0; i < 3; i++ {
		if _, err := Ensure(p, 2*time.Second); err != nil {
			t.Fatalf("ensure %d: %v", i, err)
		}
	}
	if spawns != 1 {
		t.Errorf("started the daemon %d times, want once", spawns)
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.9", true}, {"0.1.10", "0.1.9", true}, {"1.0.0", "0.99.99", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"v0.3.0", "0.2.0", true},
		{"0.2.0-rc1", "0.2.0", false}, {"", "0.1.0", false}, {"0.1.0", "", true}, {"rubbish", "0.0.1", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestLockIsExclusive(t *testing.T) {
	path := t.TempDir() + "/daemon.lock"
	a, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(path); err == nil {
		t.Error("a second lock on the same file succeeded")
	}
	a.Close()
	b, err := Lock(path)
	if err != nil {
		t.Errorf("the lock was not released on close: %v", err)
	} else {
		b.Close()
	}
}

func TestAncestorsStartWithTheParent(t *testing.T) {
	got := Ancestors(8)
	if len(got) == 0 || got[0] != uint32(os.Getppid()) {
		t.Errorf("ancestors %v: want the parent pid %d first", got, os.Getppid())
	}
	if len(got) > 8 {
		t.Errorf("limit ignored: %d ancestors", len(got))
	}
}

// On Windows a file that another process holds open cannot be deleted or
// replaced. Our own commands read endpoint.json all the time, so the daemon
// must keep trying for a moment instead of leaving a stale file behind
// (seen in the first integration run: `down` read the file at the very
// moment the daemon tried to delete it).
func TestEndpointFileSurvivesAReader(t *testing.T) {
	p := config.Paths{State: t.TempDir()}
	me := Endpoint{Network: "tcp", Addr: "127.0.0.1:1", Token: "t", PID: os.Getpid()}
	if err := WriteEndpoint(p, me); err != nil {
		t.Fatal(err)
	}
	hold := func() {
		f, err := os.Open(p.File(EndpointFile))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(120 * time.Millisecond)
			f.Close()
		}()
	}

	hold()
	me.Addr = "127.0.0.1:2"
	if err := WriteEndpoint(p, me); err != nil {
		t.Fatalf("replacing the endpoint file while it is being read: %v", err)
	}
	if got, err := ReadEndpoint(p); err != nil || got.Addr != "127.0.0.1:2" {
		t.Fatalf("after the replace: %+v, %v", got, err)
	}

	hold()
	RemoveEndpoint(p)
	if _, err := os.Stat(p.File(EndpointFile)); !os.IsNotExist(err) {
		t.Fatalf("the endpoint file is still there after RemoveEndpoint (%v)", err)
	}
	time.Sleep(150 * time.Millisecond)
	if left, _ := filepath.Glob(filepath.Join(p.State, "*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}
