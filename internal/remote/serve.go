package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/w4jnl/flok/internal/feed"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/merge"
	"github.com/w4jnl/flok/internal/nav"
	"github.com/w4jnl/flok/internal/notes"
	"github.com/w4jnl/flok/internal/poller"
	"github.com/w4jnl/flok/internal/remote/proto"
	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/tmux"
)

// ServeDeps is what `flok serve --stdio` hands Serve.
type ServeDeps struct {
	Hello proto.Hello
	// NewPoller builds the host's pipeline with the given sound callback (which Serve turns
	// into event frames) and store-event hook (which drains the request mailbox); Serve closes
	// the poller when it returns.
	NewPoller func(sound func(pane, kind string), onStore, onRestart func()) *poller.Poller
	Inner     tmux.Client  // for goto, and for flok's keys
	Store     *state.Store // visible → terminal-focus marker; requests/ from `flok relay`
	Keys      bool         // bind flok's keys in this tmux while served
	Flok      string       // this executable, what the bindings run
	In        io.Reader
	Out       io.Writer
	Heartbeat time.Duration // resend the last snapshot after this much silence; 0 = 5 s
	// SilentAfter ends the session when a local side that pings (every pingEvery) sends nothing
	// for this long: its network went away and the ssh here has not noticed; 0 = 45 s.
	SilentAfter time.Duration
	Debugf      func(string, ...any)
}

// errSilent ends a session whose local side went quiet, so its lock is free for the next one.
var errSilent = errors.New("the local side went silent")

const silentAfter = 45 * time.Second

// stampReader notes when bytes last arrived: a big frame on a slow link is not silence.
type stampReader struct {
	r    io.Reader
	last atomic.Int64 // since start, monotonic: a clock change is not silence either
	t0   time.Time
}

func (s *stampReader) Read(b []byte) (int, error) {
	n, err := s.r.Read(b)
	if n > 0 {
		s.last.Store(int64(time.Since(s.t0)))
	}
	return n, err
}

func (s *stampReader) quiet() time.Duration { return time.Since(s.t0) - time.Duration(s.last.Load()) }

// Serve is the remote end of a full-mode connection: hello, then the merged view whenever
// it changes (or every Heartbeat), sound events, and answers to goto/seen/visible/ping.
// It returns when In ends (the local side went away), when a local side that pings goes silent,
// or when ctx is cancelled, also while a write to a dead connection blocks.
func Serve(parent context.Context, d ServeDeps) (err error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	defer func() { // a write given up on is not the reason, what cancelled it is
		switch {
		case errors.Is(context.Cause(ctx), errSilent):
			err = errSilent
		case parent.Err() != nil:
			err = nil
		}
	}()
	debugf := func(string, ...any) {}
	if d.Debugf != nil {
		debugf = d.Debugf
	}
	// one goroutine writes, so that a caller can give up on a pipe nobody empties any more
	type outFrame struct {
		f   proto.Frame
		res chan error
	}
	out := make(chan outFrame)
	go func() {
		for {
			select {
			case o := <-out:
				o.res <- proto.Write(d.Out, o.f)
			case <-ctx.Done():
				return
			}
		}
	}()
	write := func(f proto.Frame) error {
		o := outFrame{f, make(chan error, 1)}
		select {
		case out <- o:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case err := <-o.res:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := write(proto.Frame{Type: proto.TypeHello, Hello: &d.Hello}); err != nil {
		return err
	}
	var keys *Keys
	if d.Keys && d.Inner != nil && d.Flok != "" {
		keys = InstallKeys(d.Inner, RelayBinder(d.Flok), "", nil)
		defer keys.Restore()
	}
	p := d.NewPoller(func(pane, kind string) {
		_ = write(proto.Frame{Type: proto.TypeEvent, Event: &proto.Event{Pane: pane, Kind: kind}})
	}, func() { // a flok key pressed here: `flok relay <cmd>` filed it
		if d.Store == nil {
			return
		}
		for _, r := range d.Store.DrainRequests(time.Now(), 10*time.Second) {
			if IsKeyCommand(r.Cmd) {
				_ = write(proto.Frame{Type: proto.TypeRequest, Cmd: r.Cmd})
			}
		}
	}, func() { // the tmux server restarted: bind flok's keys in the new one
		if keys != nil {
			keys.Rebind()
		}
	})
	defer p.Close()

	snaps := make(chan merge.Snapshot, 1)
	onChange := func(s merge.Snapshot) { // keep the latest, never block the poller
		for {
			select {
			case snaps <- s:
				return
			default:
				select {
				case <-snaps:
				default:
				}
			}
		}
	}
	cmds := make(chan func(), 16)
	pollErr := make(chan error, 1)
	go func() { pollErr <- poller.RunLoop(ctx, p, onChange, cmds) }()

	frames := make(chan proto.Frame, 16)
	inDone := make(chan error, 1)
	in := &stampReader{r: d.In, t0: time.Now()}
	silent := d.SilentAfter
	if silent <= 0 {
		silent = silentAfter
	}
	watch := func() { // apart from the loop below, which may hang in a write
		t := time.NewTicker(silent / 10)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if in.quiet() > silent {
					debugf("nothing from the local side for %s: leaving", silent)
					cancel(errSilent)
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}
	go func() {
		pings := false
		r := proto.NewReader(in)
		r.Max = proto.MaxAnswerLine // an answer's files come as one frame (FeatureBigFrames)
		r.Noise = func(l string) { debugf("noise: %s", l) }
		for {
			f, err := r.Next()
			if err != nil {
				inDone <- err
				return
			}
			if f.Type == proto.TypePing && !pings { // only a side that pings can be missed
				pings = true
				go watch()
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	enqueue := func(f func()) bool {
		select {
		case cmds <- f:
			return true
		default:
			debugf("command dropped: poller busy")
			return false
		}
	}

	sv := newServer(d, p, keys, write, enqueue, debugf)
	hb := d.Heartbeat
	if hb <= 0 {
		hb = 5 * time.Second
	}
	tick := time.NewTicker(hb)
	defer tick.Stop()
	capTick := time.NewTicker(time.Second)
	defer capTick.Stop()
	notesTick := time.NewTicker(2 * time.Second)
	defer notesTick.Stop()
	var lastBody []byte
	var last proto.Snapshot
	var lastSent time.Time
	lastPollErr := ""
	sendSnap := func(s proto.Snapshot) error {
		last = s
		lastSent = time.Now()
		return write(proto.Frame{Type: proto.TypeSnap, Snap: &s})
	}
	for {
		select {
		case s := <-snaps:
			ps := proto.FromMerge(s)
			cmp := ps
			cmp.TakenAt = time.Time{}
			body, _ := json.Marshal(cmp)
			if bytes.Equal(body, lastBody) && lastPollErr == "" {
				last = ps
				continue
			}
			lastBody, lastPollErr = body, "" // after a poll error the same view is news: the tmux is back
			if err := sendSnap(ps); err != nil {
				return err
			}
		case <-capTick.C:
			sv.captureTick()
		case <-notesTick.C:
			sv.sendReports()
		case <-tick.C:
			// a tmux that is not running (yet) for this user: tell the local side why there is
			// nothing to show, once per change, and send no heartbeat: it would repeat a view
			// that is over and take the error back
			if e := p.PollError(); e != nil {
				if e.Error() != lastPollErr {
					lastPollErr = e.Error()
					_ = write(proto.Frame{Type: proto.TypeError, Error: "poll: " + lastPollErr})
				}
				continue
			}
			if lastBody != nil && (lastPollErr != "" || time.Since(lastSent) >= hb) {
				if err := sendSnap(last); err != nil {
					return err
				}
			}
			lastPollErr = ""
		case f := <-frames:
			if err := sv.handle(f); err != nil {
				return err
			}
		case err := <-inDone:
			if err == io.EOF {
				return nil
			}
			return err
		case err := <-pollErr:
			if ctx.Err() != nil {
				return nil
			}
			return err
		case <-ctx.Done():
			return nil
		}
	}
}

// server is what one connection's frame handlers work on. They run on Serve's goroutine; what
// touches the poller or tmux goes through enqueue to the poller's.
type server struct {
	d       ServeDeps
	p       *poller.Poller
	keys    *Keys // nil without key bindings
	write   func(proto.Frame) error
	enqueue func(func()) bool
	debugf  func(string, ...any)
	// panes whose screen the local side streams to the phone: captured once a second on the
	// poller's goroutine (one tmux call), sent when the text changed; lastScreen lives there too
	captured   map[string]bool
	lastScreen map[string]poller.Shown
	tails      map[string]*feedSub // on the poller's goroutine like lastScreen
	// the sessions' records for the flok that claimed them (notes frame): every 2 s the
	// journals that changed since the claim's cursor and since they were last sent go out
	notesOn    bool
	notesSince time.Time
	notesSent  map[string]time.Time
}

// feedSub is the feed of a captured pane: its transcript's Tail, made from the hook record's
// path (the store's), or the note sent instead until a hook names one (looked for every tick).
type feedSub struct {
	tail *feed.Tail
	note string
}

func newServer(d ServeDeps, p *poller.Poller, keys *Keys, write func(proto.Frame) error, enqueue func(func()) bool, debugf func(string, ...any)) *server {
	return &server{d: d, p: p, keys: keys, write: write, enqueue: enqueue, debugf: debugf,
		captured: map[string]bool{}, lastScreen: map[string]poller.Shown{}, tails: map[string]*feedSub{}, notesSent: map[string]time.Time{}}
}

// handle runs one frame of the local side; an error is a broken connection.
func (s *server) handle(f proto.Frame) error {
	switch f.Type {
	case proto.TypePing:
		return s.write(proto.Frame{Type: proto.TypePong})
	case proto.TypeSeen:
		if pane := f.Pane; pane != "" {
			s.enqueue(func() { s.p.MarkSeen(pane) })
		}
	case proto.TypeVisible:
		s.onVisible(f)
	case proto.TypeNotes:
		return s.onNotes(f)
	case proto.TypePrefix:
		s.onPrefix(f)
	case proto.TypeNotify:
		s.onNotify(f)
	case proto.TypeAnswer:
		s.onAnswer(f)
	case proto.TypeCapture:
		s.onCapture(f)
	case proto.TypeGoto:
		s.onGoto(f)
	}
	return nil
}

// onVisible: whether this host's work pane is on screen there, and which client it is.
func (s *server) onVisible(f proto.Frame) {
	if s.d.Store != nil {
		_ = s.d.Store.SetTerminalFocus(f.On)
	}
	if opt := f.Client; tmux.ValidClientOption(opt) {
		s.enqueue(func() { s.p.SetClientOption(opt) })
	}
}

// onNotes: the local side claims this host's session reports, or lets go.
func (s *server) onNotes(f proto.Frame) error {
	if s.d.Store == nil || f.Name == "" {
		return nil
	}
	if !f.On { // the importer lets go: its claim ends with it
		s.notesOn = false
		notes.Release(s.d.Store.Dir, f.Name)
		return nil
	}
	holder, ok := notes.Claim(s.d.Store.Dir, f.Name, f.Take, time.Now())
	if err := s.write(proto.Frame{Type: proto.TypeNotes, Name: holder, On: ok}); err != nil {
		return err
	}
	if ok {
		s.notesOn, s.notesSince, s.notesSent = true, f.Since, map[string]time.Time{}
		s.sendReports()
	}
	return nil
}

// onPrefix: the local prefix and the mapped keys, this tmux takes them while served.
func (s *server) onPrefix(f proto.Frame) {
	if s.keys != nil {
		var extra []KeyCommand
		for _, b := range f.Keys {
			if b.Key != "" && IsKeyCommand(b.Cmd) {
				extra = append(extra, KeyCommand{b.Key, b.Cmd})
			}
		}
		s.keys.SetKeys(f.Key, extra)
	}
}

// onNotify flashes a text on the status line of the client the local side drives.
func (s *server) onNotify(f proto.Frame) {
	text := f.Text
	if text != "" {
		s.enqueue(func() {
			_ = tmux.Message(s.d.Inner, s.p.Snap().Focus.ClientTTY, text)
		})
	}
}

// onAnswer: the phone types into an agent pane here.
func (s *server) onAnswer(f proto.Frame) {
	if f.Answer == nil {
		return
	}
	a, id := *f.Answer, f.ID
	if !s.enqueue(func() {
		var save answer.Saver
		if s.d.Store != nil {
			save = answer.DirSaver(AttachDir(s.d.Store.Dir))
		}
		err := TypeAnswer(s.d.Inner, s.p.Snap(), a, save)
		ack := proto.Frame{Type: proto.TypeAck, ID: id}
		if err != nil {
			ack.Error = err.Error()
		} else {
			s.p.MarkSeen(a.Pane)
		}
		_ = s.write(ack)
	}) {
		_ = s.write(proto.Frame{Type: proto.TypeAck, ID: id, Error: "not sent: this host is busy, try again"})
	}
}

// onCapture starts or ends the stream of a pane's screen and feed.
func (s *server) onCapture(f proto.Frame) {
	pane := f.Pane
	if pane == "" {
		return
	}
	if f.On {
		s.captured[pane] = true
	} else {
		delete(s.captured, pane)
		s.enqueue(func() { delete(s.lastScreen, pane); delete(s.tails, pane) }) // a later subscription gets the screen and a Reset again
	}
}

// onGoto moves the client the local side drives.
func (s *server) onGoto(f proto.Frame) {
	if f.Goto == nil {
		return
	}
	g := *f.Goto
	s.enqueue(func() {
		tty := s.p.Snap().Focus.ClientTTY
		if err := nav.Go(s.d.Inner, tty, g.Session, g.Window, g.Pane); err != nil {
			_ = s.write(proto.Frame{Type: proto.TypeError, Error: "goto: " + err.Error()})
		} else if g.Pane != "" {
			s.p.MarkSeen(g.Pane)
		}
	})
}

// captureTick sends the watched panes' screens and feeds, what is new in them.
func (s *server) captureTick() {
	if len(s.captured) == 0 {
		return
	}
	panes := make([]string, 0, len(s.captured))
	for pane := range s.captured {
		panes = append(panes, pane)
	}
	s.enqueue(func() {
		for pane, now := range poller.CaptureShown(s.d.Inner, panes) {
			if s.lastScreen[pane] == now {
				continue
			}
			s.lastScreen[pane] = now
			_ = s.write(proto.Frame{Type: proto.TypeScreen, Screen: &proto.Screen{Pane: pane, Text: now.Text, Suggest: now.Suggest, Menu: answer.ParseMenu(now.Text)}})
		}
		if s.d.Store == nil {
			return
		}
		var recs map[string]agent.Agent // the hook records, read once per tick while a pane is watched
		records := func() map[string]agent.Agent {
			if recs == nil {
				recs = s.d.Store.LoadAgents()
			}
			return recs
		}
		for _, pane := range panes {
			s.feedFor(pane, records)
		}
	})
}

// feedFor sends a watched pane's feed, or the note that stands for it; on the poller's goroutine.
func (s *server) feedFor(pane string, records func() map[string]agent.Agent) {
	sub := s.tails[pane]
	if sub == nil {
		sub = &feedSub{}
		s.tails[pane] = sub
	}
	a, hooked := records()[pane]
	path, note := FeedSource(a, hooked)
	switch {
	case path != "" && (sub.tail == nil || sub.tail.Path() != path): // also a /clear: the session goes on in a new file
		sub.tail = feed.NewTail(path)
	case sub.tail == nil:
		if note != sub.note {
			sub.note = note
			_ = s.write(proto.Frame{Type: proto.TypeFeed, Feed: &feed.Feed{Pane: pane, Reset: true, Note: note}})
		}
		return
	}
	f, err := sub.tail.Next()
	if err != nil {
		s.debugf("feed %s: %v", pane, err)
		return
	}
	if f != nil {
		f.Pane = pane
		_ = s.write(proto.Frame{Type: proto.TypeFeed, Feed: f})
	}
}

// sendReports sends the session records that changed since the last ones.
func (s *server) sendReports() {
	if !s.notesOn || s.d.Store == nil {
		return
	}
	for _, j := range notes.All(s.d.Store.Dir) {
		r := j.Record
		if !r.Updated.After(s.notesSince) || !r.Updated.After(s.notesSent[r.Session]) {
			continue
		}
		s.notesSent[r.Session] = r.Updated
		rec := r
		_ = s.write(proto.Frame{Type: proto.TypeReport, Report: &rec})
	}
}

// FeedSource says where an agent's feed for the phone is read from: its transcript's path, or
// the note to send instead of a feed while there is none. hooked is whether a hook record
// exists for the pane. The sidebar asks for its own panes, a serve for the host's.
func FeedSource(a agent.Agent, hooked bool) (path, note string) {
	switch {
	case a.Transcript != "":
		return a.Transcript, ""
	case a.Kind == "copilot":
		return "", "Copilot CLI keeps no transcript flok can read; the screen is shown instead"
	case !hooked:
		return "", "no feed without hooks (flok install); the screen is shown instead"
	}
	return "", "no transcript named yet: the agent's next event names it; the screen is shown instead"
}

// paneLocks serializes the answers into one pane, by server and pane: two phones answering at
// once must not mix their keys, and the second is checked only when the first is typed.
var paneLocks sync.Map

func lockPane(c tmux.Client, pane string) (unlock func()) {
	l, _ := paneLocks.LoadOrStore(c.Label()+" "+pane, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// TypeAnswer types an answer into an agent pane of the server c shows in snap: the answer is
// checked (answer.Normalize) and the pane must be one of the agents', nothing else is ever
// typed. Files are saved through save first (the attach directory of the state dir the agent's
// machine has) and their paths typed after the text; nil refuses files. The sidebar uses it for
// local panes, serve and the plain-mode connection for a host's.
func TypeAnswer(c tmux.Client, snap merge.Snapshot, a answer.Answer, save answer.Saver) error {
	a, err := answer.Normalize(a)
	if err != nil {
		return err
	}
	var ag agent.Agent
	found := false
	for _, x := range snap.Agents {
		if x.PaneID == a.Pane {
			ag, found = x, true
			break
		}
	}
	if !found {
		return errors.New("no agent in pane " + a.Pane)
	}
	defer lockPane(c, a.Pane)()
	if err := answer.Check(a, ag.State, ag.Reason, ag.StateSince); err != nil {
		return err
	}
	if a.Form != nil { // the phone answered the agent's question form: drive it, key by key
		if ag.Form == nil {
			return errors.New("no question form open in pane " + a.Pane)
		}
		return answer.Fill(c.Run, a.Pane, *ag.Form, *a.Form)
	}
	if a.Pick != nil {
		return answer.Choose(c.Run, a.Pane, *a.Pick)
	}
	if len(a.Files) > 0 {
		if save == nil {
			return errors.New("files cannot be saved here")
		}
		var paths []string
		for _, f := range a.Files {
			path, err := save(f)
			if err != nil {
				return fmt.Errorf("saving %s: %w", f.Name, err)
			}
			paths = append(paths, path)
		}
		a = answer.WithPaths(a, paths, ag.Kind)
	}
	return answer.Type(c.Run, a.Pane, a)
}

// AttachDir is where an instance keeps the files the phone sends, under its state dir.
func AttachDir(stateDir string) string { return filepath.Join(stateDir, "attach") }
