package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/notes"
	"github.com/w4jnl/flok/internal/remote/proto"
	"github.com/w4jnl/flok/internal/tmux"
)

// fakeProc is an in-memory ssh: the test writes the remote's stdout and reads what the manager
// sends to its stdin.
type fakeProc struct {
	argv      []string
	inR, outR *io.PipeReader
	inW, outW *io.PipeWriter
	exitc     chan struct{}
	once      sync.Once
	mu        sync.Mutex
	code      int
	stderr    string
	killed    bool
	holdKill  chan struct{}    // when set, Kill blocks on it first: a teardown stuck on the network
	fromLocal chan proto.Frame // what the manager wrote, drained like a kernel pipe buffer
}

func newFakeProc(argv []string) *fakeProc {
	p := &fakeProc{argv: argv, exitc: make(chan struct{}), code: -1, fromLocal: make(chan proto.Frame, 64)}
	p.inR, p.inW = io.Pipe()
	p.outR, p.outW = io.Pipe()
	go func() {
		r := proto.NewReader(p.inR)
		r.Max = proto.MaxAnswerLine
		for {
			f, err := r.Next()
			if err != nil {
				return
			}
			p.fromLocal <- f
		}
	}()
	return p
}

func (p *fakeProc) Stdin() io.Writer  { return p.inW }
func (p *fakeProc) CloseStdin() error { return p.inW.Close() }
func (p *fakeProc) Stdout() io.Reader { return p.outR }
func (p *fakeProc) Wait() (int, string) {
	<-p.exitc
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code, p.stderr
}
func (p *fakeProc) Kill() {
	p.mu.Lock()
	p.killed = true
	hold := p.holdKill
	p.mu.Unlock()
	if hold != nil {
		<-hold
	}
	p.exit(-1, "")
}

func (p *fakeProc) hold() chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.holdKill = make(chan struct{})
	return p.holdKill
}

// logSink collects Debugf lines.
type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) add(f string, a ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(f, a...))
	l.mu.Unlock()
}

func (l *logSink) has(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, x := range l.lines {
		if strings.Contains(x, sub) {
			return true
		}
	}
	return false
}

// exit ends the fake process like ssh would: stdout closes, then Wait returns.
func (p *fakeProc) exit(code int, stderr string) {
	p.once.Do(func() {
		p.mu.Lock()
		if !p.killed || code != -1 {
			p.code, p.stderr = code, stderr
		}
		p.mu.Unlock()
		_ = p.outW.Close()
		_ = p.inR.Close()
		close(p.exitc)
	})
}

// exitClosed ends the fake process the way exec's Wait can under a concurrent reader: the
// stdout read fails with the closed pipe's error instead of EOF, and Wait returns at once.
func (p *fakeProc) exitClosed(code int, stderr string) {
	p.once.Do(func() {
		p.mu.Lock()
		p.code, p.stderr = code, stderr
		p.mu.Unlock()
		_ = p.outW.CloseWithError(errors.New("read |0: file already closed"))
		_ = p.inR.Close()
		close(p.exitc)
	})
}

func (p *fakeProc) send(t *testing.T, f proto.Frame) {
	t.Helper()
	if err := proto.Write(p.outW, f); err != nil {
		t.Fatalf("fake remote write: %v", err)
	}
}

// next reads the next frame the manager sent, with a timeout.
func (p *fakeProc) next(t *testing.T) proto.Frame {
	t.Helper()
	select {
	case f := <-p.fromLocal:
		return f
	case <-time.After(3 * time.Second):
		t.Fatal("manager sent nothing")
	}
	return proto.Frame{}
}

type harness struct {
	t     *testing.T
	sink  chan Msg
	procs chan *fakeProc
	m     *Manager
	dir   string
	slept chan time.Duration
	wait  time.Duration // how long msg waits
}

func newHarness(t *testing.T, mode hosts.Mode) *harness {
	t.Helper()
	h := &harness{t: t, sink: make(chan Msg, 256), procs: make(chan *fakeProc, 16), dir: t.TempDir(), slept: make(chan time.Duration, 64), wait: 3 * time.Second}
	cfg := config.Default()
	cfg.Sounds.Enabled = false
	cfg.Sidebar.PollMs, cfg.Sidebar.ScreenPollMs = 20, 20
	cfg.Hosts.ConnectTimeoutS = 1
	if _, err := hosts.Update(h.dir, func(s *hosts.Set) error {
		return s.Add(hosts.Host{Name: "beta", Target: "beta", Mode: mode, Enabled: true})
	}); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) manager(extra func(*Deps)) *Manager {
	d := Deps{Cfg: config.Default(), StateDir: h.dir, Sink: h.sink,
		Dial: func(ctx context.Context, argv []string) (Proc, error) {
			p := newFakeProc(argv)
			h.procs <- p
			return p, nil
		},
		Sleep: func(ctx context.Context, d time.Duration) bool {
			h.slept <- d
			select {
			case <-ctx.Done():
				return false
			case <-time.After(5 * time.Millisecond):
				return true
			}
		},
		PlainPollFloorMs: 20, PlainScreenFloorMs: 20,
	}
	d.Cfg.Sounds.Enabled = false
	d.Cfg.Sidebar.PollMs, d.Cfg.Sidebar.ScreenPollMs = 20, 20
	d.Cfg.Hosts.ConnectTimeoutS = 1
	if extra != nil {
		extra(&d)
	}
	h.m = New(d)
	set, _ := hosts.Load(h.dir)
	h.m.Apply(set)
	h.t.Cleanup(h.m.Close)
	return h.m
}

func (h *harness) proc() *fakeProc {
	h.t.Helper()
	select {
	case p := <-h.procs:
		return p
	case <-time.After(3 * time.Second):
		h.t.Fatal("manager did not dial")
	}
	return nil
}

// msg waits for a message matching pred.
func (h *harness) msg(pred func(Msg) bool, what string) Msg {
	h.t.Helper()
	deadline := time.After(h.wait)
	for {
		select {
		case m := <-h.sink:
			if pred(m) {
				return m
			}
		case <-deadline:
			h.t.Fatalf("no message: %s", what)
		}
	}
}

func (h *harness) state(st State) Msg {
	h.t.Helper()
	return h.msg(func(m Msg) bool { return m.State == st && m.Snap == nil && m.Event == nil }, string(st))
}

func TestFullModeSession(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	m := h.manager(nil)
	h.state(Connecting)
	p := h.proc()
	if last := p.argv[len(p.argv)-1]; last != `export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin:/opt/local/bin"; flok serve --stdio` || p.argv[len(p.argv)-2] != "beta" {
		t.Fatalf("dial argv %q", p.argv)
	}
	p.send(t, proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version, Version: "0.5.0", Hostname: "beta", TmuxVersion: "3.4"}})
	if msg := h.state(Connected); msg.Hello == nil || msg.Hello.Hostname != "beta" {
		t.Fatalf("connected without hello: %+v", msg)
	}
	if f := p.next(t); f.Type != proto.TypeVisible || f.On {
		t.Fatalf("first frame must be visible=false, got %+v", f)
	}
	set, _ := hosts.Load(h.dir)
	if set.Hosts[0].LastConnected.IsZero() {
		t.Fatal("connect must record last_connected")
	}
	p.send(t, proto.Frame{Type: proto.TypeSnap, Snap: &proto.Snapshot{Unseen: 2}})
	if msg := h.msg(func(m Msg) bool { return m.Snap != nil }, "snap"); msg.Snap.Unseen != 2 || msg.Host != "beta" {
		t.Fatalf("snap %+v", msg)
	}
	p.send(t, proto.Frame{Type: proto.TypeEvent, Event: &proto.Event{Pane: "%3", Kind: "blocked"}})
	if msg := h.msg(func(m Msg) bool { return m.Event != nil }, "event"); msg.Event.Pane != "%3" {
		t.Fatalf("event %+v", msg)
	}
	// serve's tmux goes away: the row says so while the session stays up, a snapshot ends it
	p.send(t, proto.Frame{Type: proto.TypeError, Error: "poll: no server running on /tmp/tmux-501/default"})
	if msg := h.state(NoServer); msg.Detail != "no server running on /tmp/tmux-501/default" {
		t.Fatalf("no server %+v", msg)
	}
	p.send(t, proto.Frame{Type: proto.TypeSnap, Snap: &proto.Snapshot{}})
	h.state(Connected)
	m.SetVisible("beta", true)
	m.SetVisible("beta", true) // deduplicated
	if err := m.Goto("beta", "$1", "@2", "%3"); err != nil {
		t.Fatal(err)
	}
	m.MarkSeen("beta", "%3")
	if f := p.next(t); f.Type != proto.TypeVisible || !f.On {
		t.Fatalf("visible on: %+v", f)
	}
	if f := p.next(t); f.Type != proto.TypeGoto || f.Goto.Pane != "%3" {
		t.Fatalf("goto: %+v", f)
	}
	if f := p.next(t); f.Type != proto.TypeSeen || f.Pane != "%3" {
		t.Fatalf("seen (visible must not repeat): %+v", f)
	}
	if st := m.Status()["beta"]; st.State != Connected || st.Agents != 0 || st.Hello == nil {
		t.Fatalf("status %+v", st)
	}
	// the connection drops: unreachable, backoff 1 s, reconnect with visible=true replayed
	p.exit(255, "client_loop: send disconnect: Broken pipe")
	if msg := h.state(Unreachable); msg.Detail != "client_loop: send disconnect: Broken pipe" || msg.RetryAt.IsZero() {
		t.Fatalf("drop %+v", msg)
	}
	if d := <-h.slept; d != time.Second {
		t.Fatalf("first backoff %v", d)
	}
	p2 := h.proc()
	p2.send(t, proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version}})
	h.state(Connected)
	if f := p2.next(t); f.Type != proto.TypeVisible || !f.On {
		t.Fatalf("reconnect replays visible: %+v", f)
	}
	// the registry disables the host: the status drops at once, the session ends right after
	// (Apply no longer waits for the teardown)
	set.Hosts[0].Enabled = false
	m.Apply(set)
	if m.Status()["beta"].Host != "" {
		t.Fatal("disabling must drop the status")
	}
	killed := false
	for i := 0; i < 100 && !killed; i++ {
		p2.mu.Lock()
		killed = p2.killed
		p2.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if !killed {
		t.Fatal("disabling must kill the session")
	}
}

// A read that fails because Wait closed the pipe under the reader is the process ending, not a
// network error: the exit and stderr classify it (seen on CI as "unreachable: read |0: file
// already closed" for a key ssh refused), before the hello and after it alike.
func TestReadErrorAtExitIsTheExit(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	h.manager(nil)
	h.proc().exitClosed(255, "jaro@beta: Permission denied (publickey).")
	if msg := h.state(Auth); !strings.Contains(msg.Detail, "Permission denied") {
		t.Fatalf("before the hello: %+v", msg)
	}
	<-h.slept
	p := h.proc()
	p.send(t, proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version, Version: "x", Hostname: "beta"}})
	h.state(Connected)
	p.exitClosed(255, "jaro@beta: Permission denied (publickey).")
	if msg := h.state(Auth); !strings.Contains(msg.Detail, "Permission denied") {
		t.Fatalf("after the hello: %+v", msg)
	}
}

func TestFullModeFailures(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	h.manager(nil)
	// auth: retried in a minute
	h.proc().exit(255, "jaro@beta: Permission denied (publickey).")
	if msg := h.state(Auth); !strings.Contains(msg.Detail, "Permission denied") {
		t.Fatalf("auth %+v", msg)
	}
	if d := <-h.slept; d != time.Minute {
		t.Fatalf("auth backoff %v", d)
	}
	// no flok: the probe finds one and the retry uses it
	h.proc().exit(127, "bash: flok: command not found")
	probe := h.proc()
	if !strings.Contains(probe.argv[len(probe.argv)-1], "/opt/homebrew/bin/flok") {
		t.Fatalf("expected the probe script, got %q", probe.argv)
	}
	_, _ = io.WriteString(probe.outW, "/opt/homebrew/bin/flok\n")
	probe.exit(0, "")
	p := h.proc()
	if last := p.argv[len(p.argv)-1]; !strings.HasSuffix(last, "; /opt/homebrew/bin/flok serve --stdio") {
		t.Fatalf("retry must use the probed path, got %q", last)
	}
	if set, _ := hosts.Load(h.dir); set.Hosts[0].Flok != "/opt/homebrew/bin/flok" {
		t.Fatal("the probed path must be persisted")
	}
	// incompatible hello
	p.send(t, proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version + 1, Version: "9.0"}})
	if msg := h.state(Incompatible); !strings.Contains(msg.Detail, "protocol 2") {
		t.Fatalf("incompatible %+v", msg)
	}
	<-h.slept
	// busy: an error frame instead of a hello
	p = h.proc()
	p.send(t, proto.Frame{Type: proto.TypeError, Error: "already served (pid 9)"})
	p.exit(1, "")
	if msg := h.state(Busy); msg.Detail != "already served (pid 9)" {
		t.Fatalf("busy %+v", msg)
	}
	if d := <-h.slept; d != busyRetry {
		t.Fatalf("busy backoff %v", d)
	}
	// a flok from before serve: the version is asked once and named in the detail
	h.proc().exit(2, "flok: unknown command \"serve\"\n\nusage: flok <command>\n")
	vp := h.proc()
	if last := vp.argv[len(vp.argv)-1]; !strings.HasSuffix(last, "; /opt/homebrew/bin/flok version") {
		t.Fatalf("expected a version probe with the probed path, got %q", last)
	}
	_, _ = io.WriteString(vp.outW, "flok 0.4.4\n")
	vp.exit(0, "")
	if msg := h.state(OldFlok); msg.Detail != "flok 0.4.4 there is too old (no serve)" {
		t.Fatalf("old flok %+v", msg)
	}
	if d := <-h.slept; d != time.Minute {
		t.Fatalf("old flok backoff %v", d)
	}
	h.proc().exit(2, "flok: unknown command \"serve\"") // the retry does not ask again
	if msg := h.state(OldFlok); msg.Detail != "flok 0.4.4 there is too old (no serve)" {
		t.Fatalf("old flok again %+v", msg)
	}
	<-h.slept
	// hello timeout: connect timeout (1 s here) plus five seconds of grace
	p = h.proc()
	h.wait = 10 * time.Second
	if msg := h.state(Unreachable); msg.Detail != "no hello from flok serve" {
		t.Fatalf("timeout %+v", msg)
	}
	p.mu.Lock()
	killed := p.killed
	p.mu.Unlock()
	if !killed {
		t.Fatal("a silent process is killed")
	}
}

// fakeTmux answers -V and, while healthy, empty snapshots; when broken every call fails.
type fakeTmux struct {
	mu       sync.Mutex
	broken   bool
	noServer bool
	calls    int
	feat     tmux.Features
}

func (f *fakeTmux) Label() string             { return "fake" }
func (f *fakeTmux) SetVersion(v tmux.Version) { f.feat = tmux.FeaturesFor(v) }
func (f *fakeTmux) Features() tmux.Features   { return f.feat }
func (f *fakeTmux) Run(args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.broken {
		return "", &tmux.ExitError{Code: 255, Stderr: "ssh: connect to host beta port 22: Connection refused", Cmd: "beta: tmux"}
	}
	if len(args) == 1 && args[0] == "-V" {
		return "tmux 3.2a\n", nil
	}
	if f.noServer {
		return "", &tmux.ExitError{Code: 1, Stderr: "no server running on /tmp/tmux-0/default", Cmd: "beta: tmux list-sessions"}
	}
	return "", nil
}

func TestPlainMode(t *testing.T) {
	h := newHarness(t, hosts.ModePlain)
	ft := &fakeTmux{}
	var gotArgv []string
	m := h.manager(func(d *Deps) {
		d.NewClient = func(argv []string, host hosts.Host) PlainClient { gotArgv = argv; return ft }
	})
	if msg := h.state(Connected); msg.Hello == nil || msg.Hello.TmuxVersion != "3.2a" || msg.Hello.Version != "plain" {
		t.Fatalf("connected %+v", msg)
	}
	if gotArgv[len(gotArgv)-1] != "beta" {
		t.Fatalf("plain prefix ends in the target: %q", gotArgv)
	}
	if msg := h.msg(func(m Msg) bool { return m.Snap != nil }, "snap"); msg.Snap.Focus.Found {
		t.Fatalf("empty server snap %+v", msg.Snap)
	}
	if m.Client("beta") == nil {
		t.Fatal("plain mode exposes its client")
	}
	m.SetVisible("beta", false)
	m.MarkSeen("beta", "%1")
	// the host answers but its tmux server is down for that user: a state of its own, normal backoff
	ft.mu.Lock()
	ft.noServer = true
	ft.mu.Unlock()
	if msg := h.state(NoServer); msg.Detail != "no server running on /tmp/tmux-0/default" {
		t.Fatalf("no server %+v", msg)
	}
	if d := <-h.slept; d != time.Second {
		t.Fatalf("no-server backoff %v", d)
	}
	ft.mu.Lock()
	ft.noServer = false
	ft.mu.Unlock()
	h.state(Connected)
	ft.mu.Lock()
	ft.broken = true
	ft.mu.Unlock()
	if msg := h.state(Unreachable); msg.Detail != "Connection refused" {
		t.Fatalf("plain drop %+v", msg)
	}
	if m.Client("beta") != nil {
		t.Fatal("a dropped host has no client")
	}
	<-h.slept
	// the retry probes -V, which now fails too
	if msg := h.state(Unreachable); msg.Detail != "Connection refused" {
		t.Fatalf("retry %+v", msg)
	}
}

func TestExecDialer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := Exec(ctx, []string{"sh", "-c", "read x; echo got $x; echo warn >&2; exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(p.Stdin(), "hi\n")
	out, _ := io.ReadAll(p.Stdout())
	code, stderr := p.Wait()
	if string(out) != "got hi\n" || code != 3 || strings.TrimSpace(stderr) != "warn" {
		t.Fatalf("out=%q code=%d stderr=%q", out, code, stderr)
	}
	if _, err := Exec(ctx, nil); err == nil {
		t.Fatal("empty argv")
	}
	p, _ = Exec(ctx, []string{"sleep", "10"})
	cancel()
	if code, _ := p.Wait(); code != -1 {
		t.Fatalf("cancel must kill: %d", code)
	}
	var ee *tmux.ExitError
	if errors.As(errors.New("x"), &ee) {
		t.Fatal("sanity")
	}
}

var helloFrame = proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version, Version: "0.5.0", Hostname: "beta", TmuxVersion: "3.4", Features: proto.ServeFeatures}}

// connectFull drives the harness's first full-mode connection to Connected and returns its proc.
func connectFull(t *testing.T, h *harness) *fakeProc {
	t.Helper()
	h.state(Connecting)
	p := h.proc()
	p.send(t, helloFrame)
	if msg := h.state(Connected); msg.Gen != 1 {
		t.Fatalf("the first connection is generation 1: %+v", msg)
	}
	return p
}

// A mode change replaces the connection without holding Apply on the old one's teardown:
// the replacement shows up at once, waits for the old one within the bound, then goes ahead;
// the old connection's last words are never delivered.
func TestApplyReplacesWithoutWaiting(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	logs := &logSink{}
	ft := &fakeTmux{}
	m := h.manager(func(d *Deps) {
		d.StopTimeout = 200 * time.Millisecond
		d.Debugf = logs.add
		d.NewClient = func([]string, hosts.Host) PlainClient { return ft }
	})
	p := connectFull(t, h)
	hold := p.hold()
	set, _ := hosts.Load(h.dir)
	set.Hosts[0].Mode = hosts.ModePlain
	t0 := time.Now()
	m.Apply(set)
	if d := time.Since(t0); d > 100*time.Millisecond {
		t.Fatalf("Apply waited %v for the old connection", d)
	}
	if st := m.Status()["beta"]; st.Mode != hosts.ModePlain {
		t.Fatalf("the replacement is in place at once: %+v", st)
	}
	h.msg(func(m Msg) bool { return m.State == Connecting && m.Gen == 2 }, "connecting, generation 2")
	if msg := h.msg(func(m Msg) bool { return m.State == Connected && m.Gen == 2 }, "connected, generation 2"); msg.Hello == nil || msg.Hello.Version != "plain" {
		t.Fatalf("plain connection: %+v", msg)
	}
	if !logs.has("still tearing down after 200ms, starting anyway") {
		t.Fatalf("the bounded wait is logged: %q", logs.lines)
	}
	close(hold)
	deadline := time.After(150 * time.Millisecond)
	for {
		select {
		case msg := <-h.sink:
			if msg.Gen < 2 {
				t.Fatalf("a replaced connection spoke after its successor: %+v", msg)
			}
			continue
		case <-deadline:
		}
		break
	}
}

// When the old teardown ends within the bound, the replacement dials right after it (its keys
// leave the host's tmux before ours arrive).
func TestReplacementWaitsForTheOldTeardown(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	logs := &logSink{}
	m := h.manager(func(d *Deps) {
		d.StopTimeout = time.Second
		d.Debugf = logs.add
		d.NewClient = func([]string, hosts.Host) PlainClient { return &fakeTmux{} }
	})
	p := connectFull(t, h)
	hold := p.hold()
	set, _ := hosts.Load(h.dir)
	set.Hosts[0].Mode = hosts.ModePlain
	m.Apply(set)
	h.msg(func(m Msg) bool { return m.State == Connecting && m.Gen == 2 }, "connecting, generation 2")
	select {
	case msg := <-h.sink:
		if msg.Gen == 2 && msg.State == Connected {
			t.Fatal("the replacement connected while the old teardown was still held")
		}
	case <-time.After(150 * time.Millisecond):
	}
	close(hold)
	h.msg(func(m Msg) bool { return m.State == Connected && m.Gen == 2 }, "connected after the release")
	if !logs.has("previous connection ended in") {
		t.Fatalf("logs %q", logs.lines)
	}
}

func TestReconnectIsBounded(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	m := h.manager(func(d *Deps) { d.StopTimeout = 200 * time.Millisecond })
	p := connectFull(t, h)
	hold := p.hold()
	defer close(hold)
	t0 := time.Now()
	m.Reconnect("beta")
	if d := time.Since(t0); d > 50*time.Millisecond {
		t.Fatalf("Reconnect waited %v", d)
	}
	if _, ok := m.Status()["beta"]; !ok {
		t.Fatal("the host keeps a connection across a reconnect")
	}
	h.msg(func(m Msg) bool { return m.State == Connecting && m.Gen == 2 }, "connecting, generation 2")
	if p2 := h.proc(); p2 == p {
		t.Fatal("a new dial")
	}
}

func TestCloseIsBounded(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	m := h.manager(func(d *Deps) { d.StopTimeout = 200 * time.Millisecond })
	p := connectFull(t, h)
	if _, err := hosts.Update(h.dir, func(s *hosts.Set) error {
		return s.Add(hosts.Host{Name: "gamma", Target: "gamma", Mode: hosts.ModeFull, Enabled: true})
	}); err != nil {
		t.Fatal(err)
	}
	set, _ := hosts.Load(h.dir)
	m.Apply(set)
	p2 := h.proc()
	p2.send(t, helloFrame)
	h.msg(func(m Msg) bool { return m.Host == "gamma" && m.State == Connected }, "gamma connected")
	hold1, hold2 := p.hold(), p2.hold()
	defer close(hold1)
	defer close(hold2)
	t0 := time.Now()
	m.Close()
	if d := time.Since(t0); d < 150*time.Millisecond || d > 400*time.Millisecond {
		t.Fatalf("Close took %v, want one bound of 200ms for both hosts", d)
	}
}

// A file for a plain-mode host is streamed over ssh into the attach directory of the host's
// state dir, which the script makes, and its path comes back; here the script runs through sh.
func TestSaveRemote(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	var gotArgv []string
	m := New(Deps{Cfg: config.Default(), StateDir: t.TempDir(), Sink: make(chan Msg, 8),
		Dial: func(ctx context.Context, argv []string) (Proc, error) {
			gotArgv = argv
			return Exec(ctx, []string{"sh", "-c", argv[len(argv)-1]}) // the remote command, run here
		}})
	defer m.Close()
	c := &conn{m: m, host: hosts.Host{Name: "beta", Target: "beta"}}
	path, err := c.saveRemote(answer.File{Name: "shot.png", Mime: "image/png", Data: []byte{1, 2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "flok", "attach")
	if filepath.Dir(path) != want || !strings.HasSuffix(path, "-shot.png") {
		t.Fatalf("path %q", path)
	}
	if b, _ := os.ReadFile(path); string(b) != "\x01\x02\x03" {
		t.Fatalf("content %q", b)
	}
	if info, _ := os.Stat(want); info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", info.Mode())
	}
	if gotArgv[0] != "ssh" || gotArgv[len(gotArgv)-2] != "beta" || !strings.Contains(gotArgv[len(gotArgv)-1], "sh -c ") {
		t.Fatalf("argv %q", gotArgv)
	}
	// a stale file is swept by the next save
	old := filepath.Join(want, "old.png")
	_ = os.WriteFile(old, []byte{1}, 0o600)
	stale := time.Now().Add(-49 * time.Hour)
	_ = os.Chtimes(old, stale, stale)
	if _, err := c.saveRemote(answer.File{Name: "next.png", Mime: "image/png", Data: []byte{4}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("the old file was not swept")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("today's file was swept")
	}
}

// With NotesName the connection claims the host's session reports after the hello (with the
// cursor), a report frame reaches the sink, a refusal names the holder, and a granted take
// becomes an ordinary claim in the registry.
func TestFullModeNotes(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	if _, err := hosts.Update(h.dir, func(s *hosts.Set) error {
		return s.Set("beta", func(x *hosts.Host) { x.Notes = "take" })
	}); err != nil {
		t.Fatal(err)
	}
	cursor := time.Now().Add(-time.Hour).Round(0)
	notes.SetCursor(hosts.Dir(h.dir, "beta"), cursor)
	h.manager(func(d *Deps) { d.NotesName = "jaromac" })
	p := connectFull(t, h)
	if f := p.next(t); f.Type != proto.TypeVisible {
		t.Fatalf("visible first, got %+v", f)
	}
	if f := p.next(t); f.Type != proto.TypeNotes || f.Name != "jaromac" || !f.On || !f.Take || !f.Since.Equal(cursor) {
		t.Fatalf("claim %+v", f)
	}
	p.send(t, proto.Frame{Type: proto.TypeNotes, Name: "jaromac", On: true})
	if msg := h.msg(func(m Msg) bool { return m.Notes != nil }, "notes answer"); !msg.Notes.On {
		t.Fatalf("granted %+v", msg)
	}
	set, _ := hosts.Load(h.dir)
	if set.Hosts[0].Notes != "" {
		t.Fatalf("a granted take becomes an ordinary claim, got %q", set.Hosts[0].Notes)
	}
	p.send(t, proto.Frame{Type: proto.TypeReport, Report: &notes.Record{Version: 1, Agent: "claude-code", Session: "r1"}})
	if msg := h.msg(func(m Msg) bool { return m.Report != nil }, "report"); msg.Report.Session != "r1" || msg.Host != "beta" {
		t.Fatalf("report %+v", msg)
	}
	p.send(t, proto.Frame{Type: proto.TypeNotes, Name: "work", On: false})
	if msg := h.msg(func(m Msg) bool { return m.Notes != nil && !m.Notes.On }, "refusal"); msg.Notes.Name != "work" {
		t.Fatalf("refusal %+v", msg)
	}
}

// With notes off for a host, the connection lets go of the claim it may hold instead of
// claiming, so another machine can take the host at once.
func TestFullModeNotesOff(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	if _, err := hosts.Update(h.dir, func(s *hosts.Set) error {
		return s.Set("beta", func(x *hosts.Host) { x.Notes = "off" })
	}); err != nil {
		t.Fatal(err)
	}
	h.manager(func(d *Deps) { d.NotesName = "jaromac" })
	p := connectFull(t, h)
	if f := p.next(t); f.Type != proto.TypeVisible {
		t.Fatalf("visible first, got %+v", f)
	}
	if f := p.next(t); f.Type != proto.TypeNotes || f.Name != "jaromac" || f.On {
		t.Fatalf("release %+v", f)
	}
}

// An answer's outcome in full mode: files over the old frame limit need a serve that reads
// them, a timeout or a dropped link leaves the answer unconfirmed, and a jump that fails on the
// host comes back as an error of the action, not of the connection.
func TestFullModeAnswerOutcomes(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	m := h.manager(func(d *Deps) {
		d.AnswerWait = func(answer.Answer) time.Duration { return 150 * time.Millisecond }
	})
	h.state(Connecting)
	p := h.proc()
	p.send(t, proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version, Version: "0.14.3", Features: []string{proto.FeatureAnswer, proto.FeatureFiles}}})
	h.state(Connected)
	if f := p.next(t); f.Type != proto.TypeVisible || f.Client != ClientOption(h.dir) || !tmux.ValidClientOption(f.Client) {
		t.Fatalf("the visible frame names the client option: %+v", f)
	}
	big := answer.Answer{Pane: "%1", Files: []answer.File{{Name: "a.png", Data: make([]byte, 1650<<10)}, {Name: "b.png", Data: make([]byte, 1650<<10)}}}
	if err := m.Answer("beta", big); err == nil || !strings.Contains(err.Error(), "upgrade flok there (flok host install beta)") {
		t.Fatalf("an old serve gets no big frame: %v", err)
	}
	if err := m.Answer("beta", answer.Answer{Pane: "%1", Text: "hi"}); err == nil || err.Error() != "sent, but not confirmed: host beta did not answer in time" {
		t.Fatalf("no ack: %v", err)
	}
	if f := p.next(t); f.Type != proto.TypeAnswer || f.Answer.Text != "hi" {
		t.Fatalf("only the small answer was sent: %+v", f)
	}
	p.send(t, proto.Frame{Type: proto.TypeError, Error: "goto: can't find session: $9"})
	if msg := h.msg(func(m Msg) bool { return m.Err != "" }, "goto error"); msg.State != Connected || msg.Err != "can't find session: $9" {
		t.Fatalf("goto error %+v", msg)
	}
}

func TestFullModeAnswerBigAndDropped(t *testing.T) {
	h := newHarness(t, hosts.ModeFull)
	m := h.manager(nil)
	h.state(Connecting)
	p := h.proc()
	p.send(t, proto.Frame{Type: proto.TypeHello, Hello: &proto.Hello{Proto: proto.Version, Version: "9", Hostname: "beta", Features: proto.ServeFeatures}})
	h.state(Connected)
	p.next(t) // visible
	big := answer.Answer{Pane: "%1", Files: []answer.File{{Name: "a.png", Data: make([]byte, 1650<<10)}, {Name: "b.png", Data: make([]byte, 1650<<10)}}}
	got := make(chan error, 1)
	go func() { got <- m.Answer("beta", big) }()
	var f proto.Frame
	for f.Type != proto.TypeAnswer {
		select {
		case f = <-p.fromLocal:
		case <-time.After(20 * time.Second): // megabytes of JSON under the race detector
			t.Fatal("no answer frame")
		}
	}
	if len(f.Answer.Files) != 2 || len(f.Answer.Files[1].Data) != 1650<<10 {
		t.Fatalf("answer %d files", len(f.Answer.Files))
	}
	p.exit(255, "client_loop: send disconnect: Broken pipe")
	if err := <-got; err == nil || err.Error() != "sent, but not confirmed: host beta went away" {
		t.Fatalf("dropped: %v", err)
	}
	too := answer.Answer{Pane: "%1", Files: []answer.File{{Name: "a.png", Data: make([]byte, 28<<20)}}}
	if err := (&conn{m: m, host: hosts.Host{Name: "beta"}}).checkSize(too, &proto.Hello{Features: proto.ServeFeatures}); err == nil {
		t.Fatal("nothing is sent over the serve's own limit")
	}
}

// slowTmux holds every call but -V until released.
type slowTmux struct {
	*fakeTmux
	hold chan struct{}
}

func (s *slowTmux) Run(args ...string) (string, error) {
	if args[0] != "-V" && args[0] != "list-keys" {
		<-s.hold
	}
	return s.fakeTmux.Run(args...)
}

// A plain-mode answer still in the queue when its wait ends is taken back: it is reported as
// not sent and is never typed afterwards.
func TestPlainModeQueuedAnswerIsCancelled(t *testing.T) {
	h := newHarness(t, hosts.ModePlain)
	st := &slowTmux{fakeTmux: &fakeTmux{}, hold: make(chan struct{})}
	m := h.manager(func(d *Deps) {
		d.Cfg.Hosts.Keys = false
		d.NewClient = func([]string, hosts.Host) PlainClient { return st }
		d.AnswerWait = func(answer.Answer) time.Duration { return 100 * time.Millisecond }
	})
	h.state(Connected)
	if err := m.Answer("beta", answer.Answer{Pane: "%1", Text: "hi"}); err == nil || err.Error() != "not sent: host beta did not answer in time" {
		t.Fatalf("queued: %v", err)
	}
	close(st.hold)
	if err := m.Answer("beta", answer.Answer{Pane: "%1", Text: "again"}); err == nil || err.Error() != "no agent in pane %1" {
		t.Fatalf("the loop goes on: %v", err)
	}
}

func TestAnswerWaitScales(t *testing.T) {
	f := answer.File{Name: "a.png"}
	for want, a := range map[time.Duration]answer.Answer{
		5 * time.Second:  {Text: "x"},
		30 * time.Second: {Form: &answer.FormAnswer{}},
		65 * time.Second: {Files: []answer.File{f, f}},
	} {
		if got := answerWait(a); got != want {
			t.Errorf("%+v: %v, want %v", a, got, want)
		}
	}
}

// Only a dead link or tmux server ends a plain-mode session; a target tmux cannot find is an
// answer like any other.
func TestLinkFailure(t *testing.T) {
	exit := func(code int, stderr string) error { return &tmux.ExitError{Code: code, Stderr: stderr} }
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{exit(1, "can't find pane: %9"), false},
		{exit(1, "unknown command: display-popup"), false},
		{exit(1, "no server running on /tmp/tmux-0/default"), true},
		{exit(1, "error connecting to /tmp/tmux-0/default (No such file or directory)"), true},
		{exit(255, "ssh: connect to host beta port 22: Connection refused"), true},
		{exit(127, "sh: tmux: not found"), true},
		{exit(-1, "timeout"), true},
		{errors.New("fork/exec ssh: resource temporarily unavailable"), true},
	} {
		if got := linkFailure(tc.err); got != tc.want {
			t.Errorf("%v: %v", tc.err, got)
		}
	}
	calls := 0
	cc := &countingClient{PlainClient: &fakeTmux{broken: true}, limit: 3, onFail: func(error) { calls++ }}
	_, _ = cc.Run("x")
	_, _ = cc.Run("x")
	cc.PlainClient = &refusingTmux{}
	_, _ = cc.Run("x") // tmux answered
	cc.PlainClient = &fakeTmux{broken: true}
	_, _ = cc.Run("x")
	_, _ = cc.Run("x")
	if calls != 0 {
		t.Fatal("two failures in a row are not three")
	}
	if _, _ = cc.Run("x"); calls != 1 {
		t.Fatalf("three in a row end the session: %d", calls)
	}
}

type refusingTmux struct{ fakeTmux }

func (*refusingTmux) Run(...string) (string, error) {
	return "", &tmux.ExitError{Code: 1, Stderr: "can't find pane: %9"}
}
