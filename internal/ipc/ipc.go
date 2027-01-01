// Package ipc is the local channel between the commands (hook, run, views)
// and the daemon: a Unix domain socket in the state directory on Linux and
// macOS; on Windows, and wherever a socket file is not possible, loopback TCP
// guarded by a random token kept in a file only this user can read. Nothing
// here ever listens on a routable address and nothing leaves the machine.
//
// The protocol is one request per connection, one JSON object per line:
//
//	caller: {"v":1,"client":"<name>","token":"...","op":"/v1/acquire","arg":{...}}
//	daemon: {"ok":true,"data":{...}}      one line, or many for a stream
//	        {"ok":true,"end":true}        the daemon has nothing more to say
//	        {"ok":false,"err":"..."}
//
// Every exchange ends with a line, never with a bare hang-up: a caller must
// not have to notice that the other side closed the connection to know that
// it is done (see socketFiles for what happens when it has to).
//
// It is hand-rolled on purpose. The main binary starts once per hook call, and
// net/http would link Go's crypto packages into it: those carry a 32 MB static
// buffer that Windows charges to every process at start (see the test in
// cmd/<name>/deps_test.go).
package ipc

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
)

// File names inside the state directory.
const (
	EndpointFile = "endpoint.json"
	SocketFile   = "daemon.sock"
	LockFile     = "daemon.lock"
)

// maxSocketPath keeps the socket path inside sockaddr_un on every platform.
const maxSocketPath = 100

// Endpoint is how to reach the running daemon.
type Endpoint struct {
	Network string `json:"network"` // unix | tcp
	Addr    string `json:"addr"`
	Token   string `json:"token,omitempty"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
	Started int64  `json:"started"`
}

// Version is this build's version, or the fake one a test asked for.
func Version() string {
	if v := os.Getenv(brand.Env("FAKE_VERSION")); v != "" {
		return v
	}
	return brand.Version
}

// socketFiles says whether this system's socket files are used. Not on
// Windows: there a reader is sometimes never told that the other side has
// closed the connection. Measured on Windows 11 build 26200 with two bare Go
// programs, 4,000 calls per pattern: the hang-up went missing in 2 to 76 of
// them over a socket file and in none over loopback; an answer was never
// lost. A daemon that cannot tell that a waiting hook has died, or a hook
// that cannot tell that the daemon has, is not acceptable, so Windows always
// uses loopback.
var socketFiles = runtime.GOOS != "windows"

// Listen opens the daemon's listener. The caller holds the daemon lock.
func Listen(p config.Paths) (net.Listener, Endpoint, error) {
	ep := Endpoint{PID: os.Getpid(), Version: Version(), Started: time.Now().Unix()}
	sock := p.File(SocketFile)
	if socketFiles && len(sock) <= maxSocketPath && os.Getenv(brand.Env("TCP")) == "" {
		os.Remove(sock)
		if l, err := net.Listen("unix", sock); err == nil {
			os.Chmod(sock, 0o600)
			ep.Network, ep.Addr = "unix", sock
			return l, ep, nil
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, ep, err
	}
	// 128 bits straight from the operating system's generator.
	tok := make([]byte, 16)
	if err := osRandom(tok); err != nil {
		l.Close()
		return nil, ep, fmt.Errorf("no random token: %w", err)
	}
	ep.Network, ep.Addr, ep.Token = "tcp", l.Addr().String(), hex.EncodeToString(tok)
	return l, ep, nil
}

// WriteEndpoint publishes the endpoint atomically, readable by this user only.
func WriteEndpoint(p config.Paths, ep Endpoint) error {
	b, err := json.Marshal(ep)
	if err != nil {
		return err
	}
	tmp := p.File(EndpointFile + "." + strconv.Itoa(os.Getpid()) + ".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := RetryFS(func() error { return os.Rename(tmp, p.File(EndpointFile)) }); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// RetryFS runs a file operation again for a short while when it fails. On
// Windows a file cannot be deleted or replaced while another process has it
// open, and our own commands open these files all the time, for a moment
// each. A file that is already gone counts as done.
func RetryFS(op func() error) error {
	var err error
	for i := 0; i < 16; i++ {
		if err = op(); err == nil || os.IsNotExist(err) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

// RenameFS renames a file or a folder that was just written, and tries again
// for up to about three seconds when Windows refuses: it does while another
// program has the file, or anything in the folder, open, and a virus scanner
// opens whatever was just written. Unlike RetryFS it does not take a file
// that is missing for done.
func RenameFS(from, to string) error {
	var err error
	for i := 0; i < 40; i++ {
		if err = os.Rename(from, to); err == nil || os.IsNotExist(err) {
			return err
		}
		time.Sleep(75 * time.Millisecond)
	}
	return err
}

// ReadEndpoint reads the published endpoint.
func ReadEndpoint(p config.Paths) (Endpoint, error) {
	var ep Endpoint
	b, err := os.ReadFile(p.File(EndpointFile))
	if err != nil {
		return ep, err
	}
	if err := json.Unmarshal(b, &ep); err != nil {
		return ep, err
	}
	if ep.Addr == "" || (ep.Network != "unix" && ep.Network != "tcp") {
		return ep, errors.New("endpoint file is incomplete")
	}
	return ep, nil
}

// RemoveEndpoint deletes the endpoint file if it still describes this process.
func RemoveEndpoint(p config.Paths) {
	if ep, err := ReadEndpoint(p); err == nil && ep.PID == os.Getpid() {
		RetryFS(func() error { return os.Remove(p.File(EndpointFile)) })
		if ep.Network == "unix" {
			RetryFS(func() error { return os.Remove(ep.Addr) })
		}
	}
}

// ---- the wire ----

const (
	wireVersion    = 1
	maxRequest     = 1 << 20  // one request line
	maxAnswer      = 64 << 20 // one answer line (a full snapshot with members)
	requestTimeout = 2 * time.Second
	writeTimeout   = 2 * time.Second
	dialTimeout    = 400 * time.Millisecond
)

type wireReq struct {
	V      int             `json:"v"`
	Client string          `json:"client"`
	Token  string          `json:"token,omitempty"`
	Op     string          `json:"op"`
	Arg    json.RawMessage `json:"arg,omitempty"`
}

type wireAns struct {
	OK   bool            `json:"ok"`
	Err  string          `json:"err,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
	End  bool            `json:"end,omitempty"` // the last line of an answer
}

var errTooLong = errors.New("line too long")

// readLine reads one line of at most limit bytes, without its newline.
func readLine(br *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		part, err := br.ReadSlice('\n')
		buf = append(buf, part...)
		switch {
		case err == nil:
			return buf[:len(buf)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			if len(buf) > limit {
				return nil, errTooLong
			}
		default:
			return nil, err
		}
	}
}

// sameToken compares in constant time.
func sameToken(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// ---- the daemon's side ----

// Req is one request as a handler sees it.
type Req struct {
	Op   string
	arg  json.RawMessage
	conn net.Conn
	gone chan struct{}
	said atomic.Int32 // lines written so far
}

// Decode reads the request's argument into v. No argument leaves v alone.
func (r *Req) Decode(v any) error {
	if len(r.arg) == 0 {
		return nil
	}
	return json.Unmarshal(r.arg, v)
}

// Send writes one answer line. It reports false when the caller is gone.
func (r *Req) Send(v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return r.write(wireAns{OK: true, Data: data})
}

// Fail answers with an error.
func (r *Req) Fail(msg string) { r.write(wireAns{Err: msg}) }

func (r *Req) write(a wireAns) bool {
	b, err := json.Marshal(a)
	if err != nil {
		return false
	}
	r.said.Add(1)
	r.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err = r.conn.Write(append(b, '\n'))
	return err == nil
}

// finish writes the line that ends the answer.
func (r *Req) finish() {
	if r.said.Load() == 0 {
		r.Fail("no answer")
		return
	}
	r.write(wireAns{OK: true, End: true})
}

// Gone is closed when the caller hangs up.
func (r *Req) Gone() <-chan struct{} { return r.gone }

// Handler answers one request.
type Handler func(*Req)

// Server is the daemon's listener.
type Server struct {
	// OnPanic is called when a handler panics, with the value and nothing
	// else running on that connection. When nil the panic goes on.
	OnPanic func(v any)

	ep       Endpoint
	l        net.Listener
	handlers map[string]Handler
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	closed   bool
	wg       sync.WaitGroup
}

// NewServer wraps a listener from Listen.
func NewServer(l net.Listener, ep Endpoint) *Server {
	return &Server{ep: ep, l: l, handlers: map[string]Handler{}, conns: map[net.Conn]struct{}{}}
}

// Handle registers the handler of one operation. Call it before Serve.
func (s *Server) Handle(op string, h Handler) { s.handlers[op] = h }

// Serve accepts callers until Close.
func (s *Server) Serve() {
	for {
		c, err := s.l.Accept()
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			if err == nil {
				c.Close()
			}
			return
		}
		if err != nil {
			s.mu.Unlock()
			time.Sleep(50 * time.Millisecond) // out of handles, or the like: try again
			continue
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serve(c)
	}
}

// hangUp closes a connection the orderly way: first say that nothing more
// will be sent, then close.
func hangUp(c net.Conn) {
	if w, ok := c.(interface{ CloseWrite() error }); ok {
		w.CloseWrite()
	}
	c.Close()
}

func (s *Server) serve(c net.Conn) {
	defer func() {
		hangUp(c)
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		s.wg.Done()
		if v := recover(); v != nil {
			if s.OnPanic == nil {
				panic(v)
			}
			s.OnPanic(v)
		}
	}()
	c.SetReadDeadline(time.Now().Add(requestTimeout))
	br := bufio.NewReaderSize(c, 4096)
	line, err := readLine(br, maxRequest)
	if err != nil {
		return
	}
	var q wireReq
	if json.Unmarshal(line, &q) != nil || q.Client != brand.Name {
		// Not one of ours (a web page, a port scanner): it learns nothing.
		return
	}
	r := &Req{Op: q.Op, arg: q.Arg, conn: c, gone: make(chan struct{})}
	if s.ep.Network == "tcp" && !sameToken(q.Token, s.ep.Token) {
		r.Fail("forbidden")
		return
	}
	h := s.handlers[q.Op]
	if h == nil {
		r.Fail("unknown request " + q.Op)
		return
	}
	c.SetReadDeadline(time.Time{})
	go func() {
		// The caller sends nothing more: this read ends when it hangs up (or
		// when the handler is done and the connection is closed).
		var b [64]byte
		for {
			if _, err := br.Read(b[:]); err != nil {
				break
			}
		}
		close(r.gone)
	}()
	h(r)
	r.finish()
}

// Close stops accepting, gives the handlers that are still answering up to
// grace to finish, then hangs up on whoever is left.
func (s *Server) Close(grace time.Duration) {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.l.Close()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
	}
}

// ---- the callers' side ----

// Client talks to the daemon.
type Client struct {
	Endpoint Endpoint
}

// ErrNoDaemon means nothing answered.
var ErrNoDaemon = errors.New("the governor is not running")

// ErrHung means something is listening but does not answer. Callers fail
// open at once instead of waiting for it or starting a second daemon.
var ErrHung = errors.New("the governor is not answering")

// ErrStalled means the daemon stopped sending lines on a stream.
var ErrStalled = errors.New("the governor stopped answering")

// pingTimeout bounds how long any command waits to learn whether the daemon
// is alive.
const pingTimeout = 600 * time.Millisecond

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout())
}

// Dial connects to the running daemon and checks that it answers.
func Dial(p config.Paths) (*Client, error) {
	ep, err := ReadEndpoint(p)
	if err != nil {
		return nil, ErrNoDaemon
	}
	c := &Client{Endpoint: ep}
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()
	var pong Pong
	if err := c.Call(ctx, "/v1/ping", nil, &pong); err != nil {
		if isTimeout(err) {
			return nil, ErrHung
		}
		return nil, ErrNoDaemon
	}
	c.Endpoint.Version = pong.Version
	return c, nil
}

// Spawn starts the daemon. Tests replace it.
var Spawn = func(p config.Paths, extra []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return SpawnDetached(exe, append(daemonArgs(), extra...), p.File("daemon.log"))
}

// open connects and sends the request line.
func (c *Client) open(ctx context.Context, op string, in any) (net.Conn, *bufio.Reader, error) {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, c.Endpoint.Network, c.Endpoint.Addr)
	if err != nil {
		return nil, nil, err
	}
	q := wireReq{V: wireVersion, Client: brand.Name, Token: c.Endpoint.Token, Op: op}
	if in != nil {
		if q.Arg, err = json.Marshal(in); err != nil {
			conn.Close()
			return nil, nil, err
		}
	}
	b, err := json.Marshal(q)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := conn.Write(append(b, '\n')); err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, bufio.NewReaderSize(conn, 16<<10), nil
}

// answer decodes one line from the daemon. The line that ends an answer
// comes back as io.EOF.
func answer(line []byte) (json.RawMessage, error) {
	var a wireAns
	if err := json.Unmarshal(line, &a); err != nil {
		return nil, fmt.Errorf("the governor sent something unreadable: %w", err)
	}
	if !a.OK {
		return nil, fmt.Errorf("the governor said: %s", a.Err)
	}
	if a.End {
		return nil, io.EOF
	}
	return a.Data, nil
}

// Call does one request and decodes the answer into out (when not nil).
func (c *Client) Call(ctx context.Context, op string, in, out any) error {
	conn, br, err := c.open(ctx, op, in)
	if err != nil {
		return err
	}
	// Closing the connection is what ends a read when the context is done.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer func() {
		stop()
		conn.Close()
	}()
	line, err := readLine(br, maxAnswer)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	data, err := answer(line)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// Post is Call with a short timeout, for one-shot notifications.
func (c *Client) Post(op string, in, out any, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return c.Call(ctx, op, in, out)
}

// Stream sends in and calls fn with every answer of the stream until fn
// returns false (nil), the stream ends (io.EOF), the first answer takes
// longer than first or a later one takes longer than stall (ErrStalled).
func (c *Client) Stream(ctx context.Context, op string, in any, first, stall time.Duration, fn func(data []byte) bool) error {
	conn, br, err := c.open(ctx, op, in)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer func() {
		stop()
		conn.Close()
	}()
	wait := first
	for {
		conn.SetReadDeadline(time.Now().Add(wait))
		line, err := readLine(br, maxAnswer)
		if err != nil {
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case isTimeout(err):
				return ErrStalled
			}
			return err
		}
		data, err := answer(line)
		if err != nil {
			return err
		}
		if !fn(data) {
			return nil
		}
		wait = stall
	}
}

// Newer reports whether version a is newer than b ("0.2.0" > "0.1.9").
func Newer(a, b string) bool {
	pa, pb := parts(a), parts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parts(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for i, s := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(s)
	}
	return out
}

// daemonArgs is the command line of an auto-started daemon.
func daemonArgs() []string {
	args := []string{"daemon"}
	if run := os.Getenv(brand.Env("SIM_RUN")); run != "" {
		// Test runs label every process so the cleanup check can find it.
		args = append(args, "--run", run)
	}
	return args
}

// Ensure returns a client for the running daemon, starting one when needed.
// A daemon older than this client is asked to leave first, so an upgrade
// takes effect without the user doing anything.
func Ensure(p config.Paths, wait time.Duration, extra ...string) (*Client, error) {
	deadline := time.Now().Add(wait)
	c, err := Dial(p)
	if errors.Is(err, ErrHung) {
		return nil, err
	}
	if err == nil {
		if !Newer(Version(), c.Endpoint.Version) {
			return c, nil
		}
		old := c.Endpoint.PID
		c.Post("/v1/shutdown", ShutdownReq{Reason: "a newer version is taking over"}, nil, time.Second)
		for time.Now().Before(deadline) {
			if ep, err := ReadEndpoint(p); err != nil || ep.PID != old {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	if err := p.EnsureState(); err != nil {
		return nil, err
	}
	if err := Spawn(p, extra); err != nil {
		return nil, err
	}
	for {
		c, err := Dial(p)
		if err == nil {
			return c, nil
		}
		if errors.Is(err, ErrHung) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(25 * time.Millisecond)
	}
}
