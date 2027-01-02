package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/link/wire"
)

// The app's side: its stream, and the calls that read and answer agents.

type app struct {
	tenant *tenant
	out    chan wire.Frame
	subs   map[[2]string]bool // {instance, pane}
	conn   frameConn          // its stream, for a close with a reason; nil for one look (GET /api/screen)
	phone  string             // the paired phone it signed in as; "" = a static device token
	stall  sync.Once          // its queue ran over: its stream is closed, once
}

// maxSubs bounds the panes one app looks at (it shows one or two at a time).
const maxSubs = 32

// maxPaneRef bounds a pane ref: a host's name and a pane id.
const maxPaneRef = 64

// fanout sends a frame to every app of a tenant; the caller holds s.mu.
func (s *Server) fanout(t *tenant, f wire.Frame) {
	for a := range s.apps {
		if a.tenant == t {
			a.send(f)
		}
	}
}

// send queues a frame for the app. A full queue is an app that does not keep up: its stream is
// closed, since a frame dropped in silence would be missing for good and the reconnect brings
// everything again. One look (no stream) only waits for its first screen.
func (a *app) send(f wire.Frame) {
	select {
	case a.out <- f:
	default:
		if a.conn != nil {
			a.stall.Do(func() { go a.conn.CloseNow() })
		}
	}
}

func (s *Server) snapshotFrame(t *tenant) wire.Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotFrameLocked(t)
}

// snapshotFrameLocked is snapshotFrame for a caller that holds s.mu.
func (s *Server) snapshotFrameLocked(t *tenant) wire.Frame {
	info := t.info()
	f := wire.Frame{Type: wire.TypeInstances, Instances: []wire.Instance{}, TenantInfo: &info}
	for _, in := range t.instances {
		f.Instances = append(f.Instances, *s.view(in))
	}
	sortInstances(f.Instances)
	return f
}

func sortInstances(list []wire.Instance) {
	for i := 1; i < len(list); i++ { // a handful: insertion sort by name
		for j := i; j > 0 && list[j].Name < list[j-1].Name; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func (s *Server) handleInstances(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.snapshotFrame(callerOf(r).t))
}

// unconfirmedError is an answer that went out to the instance and never got its ack: it may have been
// typed or not, so the phone must not simply send it again.
type unconfirmedError struct {
	instance string
	text     string // the instance's own words, when it was one of its hosts that did not say
}

func (e unconfirmedError) Error() string {
	if e.text != "" {
		return e.text + ": look at the agent before sending again"
	}
	return "sent, but " + e.instance + " did not confirm it: look at the agent before sending again"
}

// Bounds on the wait for an instance's ack. A file may still travel to a remote host, which gets
// 30 s for it; a form is filled key by key with a look at the screen after each.
const (
	slowAnswerWait = 30 * time.Second
	maxAnswerWait  = 60 * time.Second
	answerBytesPS  = 500_000 // bytes of files a slow uplink passes on in a second
)

// waitFor is how long an answer waits for its ack: AnswerWait, longer with what it carries.
func (s *Server) waitFor(f wire.Frame) time.Duration {
	wait := s.cfg.AnswerWait
	if f.Type == wire.TypeLog {
		return max(wait, logWait)
	}
	a := f.Answer
	if a == nil || a.Form == nil && a.Pick == nil && len(a.Files) == 0 {
		return wait
	}
	size := 0
	for _, file := range a.Files {
		size += len(file.Data)
	}
	wait += time.Duration(size) * time.Second / answerBytesPS
	return min(max(wait, slowAnswerWait), max(maxAnswerWait, s.cfg.AnswerWait))
}

// request forwards an answer or a seen mark to an instance and waits for its outcome: nil, a
// refusal (nothing was done), or an unconfirmedError.
func (s *Server) request(t *tenant, instance string, f wire.Frame) error {
	_, err := s.ask(t, instance, f)
	return err
}

// ask is request with what the instance answered.
func (s *Server) ask(t *tenant, instance string, f wire.Frame) (outcome, error) {
	s.mu.Lock()
	in := t.instances[instance]
	if in == nil || !in.online {
		why := "no instance " + instance
		if in != nil {
			why = gone(in)
		}
		s.mu.Unlock()
		return outcome{}, errors.New(why)
	}
	in.nextID++
	id := fmt.Sprintf("%d-%d", in.gen, in.nextID)
	ch := make(chan outcome, 1)
	f.ID = id
	if !in.send(f) {
		s.mu.Unlock()
		return outcome{}, errors.New("not sent: " + instance + " is not keeping up, try again")
	}
	in.pending[id] = ch
	s.mu.Unlock()
	timeout := time.NewTimer(s.waitFor(f))
	defer timeout.Stop()
	select {
	case out := <-ch:
		switch {
		case out.lost:
			return out, unconfirmedError{instance: instance}
		case strings.HasPrefix(out.errText, answer.Unconfirmed):
			return out, unconfirmedError{instance: instance, text: out.errText}
		case out.errText != "":
			return out, errors.New(out.errText)
		}
		return out, nil
	case <-timeout.C:
		s.mu.Lock()
		delete(in.pending, id)
		s.mu.Unlock()
		return outcome{}, unconfirmedError{instance: instance}
	}
}

// answer sends an answer on, checked against what the instance's flok can take, and logs how it
// went (what and where, never the text), whichever way the app sent it.
func (s *Server) answer(t *tenant, instance string, a answer.Answer) error {
	err := s.request(t, instance, wire.Frame{Type: wire.TypeAnswer, Answer: &a})
	if err != nil {
		s.cfg.Logf("answer: %s %s %s: %v", instance, a.Pane, answer.Describe(a), err)
	} else {
		s.cfg.Logf("answer: %s %s %s", instance, a.Pane, answer.Describe(a))
	}
	return err
}

// writeRequestError answers a request that failed: 502 for a refusal, 504 with unconfirmed when
// it may have been carried out all the same.
func writeRequestError(w http.ResponseWriter, err error) {
	if errors.As(err, new(unconfirmedError)) {
		writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": err.Error(), "unconfirmed": true})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
}

type answerReq struct {
	Instance string             `json:"instance"`
	Pane     string             `json:"pane"`
	Text     string             `json:"text,omitempty"`
	Keys     []string           `json:"keys,omitempty"`
	Files    []answer.File      `json:"files,omitempty"`
	File     *answer.File       `json:"file,omitempty"`   // one file, as the first app build sent it
	Form     *answer.FormAnswer `json:"form,omitempty"`   // the agent's question form, answered
	Pick     *answer.Pick       `json:"pick,omitempty"`   // a line of the list the agent shows
	Expect   *answer.Expect     `json:"expect,omitempty"` // what the phone saw: the instance refuses the answer when the agent moved on
	Force    bool               `json:"force,omitempty"`  // a text into a permission prompt, meant
}

func (s *Server) handleAnswer(w http.ResponseWriter, r *http.Request) {
	var req answerReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, answer.MaxBody)).Decode(&req); err != nil || req.Instance == "" || req.Pane == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "instance, pane and text, keys or a file are needed"})
		return
	}
	a, err := answer.Normalize(answer.Answer{Pane: req.Pane, Text: req.Text, Keys: req.Keys, Files: req.Files, File: req.File, Form: req.Form, Pick: req.Pick, Expect: req.Expect, Force: req.Force})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	t := callerOf(r).t
	if why := s.tooOldFor(t, req.Instance, a); why != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": why})
		return
	}
	if err := s.answer(t, req.Instance, a); err != nil {
		writeRequestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSeen(w http.ResponseWriter, r *http.Request) {
	var req answerReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || req.Instance == "" || req.Pane == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "instance and pane are needed"})
		return
	}
	if err := s.request(callerOf(r).t, req.Instance, wire.Frame{Type: wire.TypeSeen, Pane: req.Pane}); err != nil {
		writeRequestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAppWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	conn.SetReadLimit(wire.MaxAppFrame)
	who := callerOf(r)
	a := &app{tenant: who.t, out: make(chan wire.Frame, 256), subs: map[[2]string]bool{}, conn: wsConn{conn}, phone: who.phone}
	s.mu.Lock()
	s.apps[a] = struct{}{}
	s.mu.Unlock()
	if a.phone != "" {
		s.phones.touch(a.phone, time.Now())
		if _, ok := s.phones.get(a.phone); !ok { // forgotten since it signed in, before forgetPhone could see this stream
			s.mu.Lock()
			delete(s.apps, a)
			s.mu.Unlock()
			conn.Close(websocket.StatusPolicyViolation, wire.CloseForgotten)
			return
		}
	}
	ctx := r.Context()
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	go s.writer(wctx, wsConn{conn}, a.out, 0, nil)
	defer func() {
		conn.CloseNow()
		s.mu.Lock()
		delete(s.apps, a)
		for key := range a.subs {
			s.unsubscribeLocked(a.tenant, key[0], key[1])
		}
		s.mu.Unlock()
	}()
	a.send(s.snapshotFrame(a.tenant))
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var f wire.Frame
		if json.Unmarshal(data, &f) != nil {
			continue
		}
		switch f.Type {
		case wire.TypeSubscribe:
			if f.Instance == "" || len(f.Instance) > 128 || !paneRef(f.Pane) {
				continue
			}
			s.mu.Lock()
			key := [2]string{f.Instance, f.Pane}
			switch {
			case f.On && !a.subs[key] && len(a.subs) < maxSubs:
				a.subs[key] = true
				s.subscribeLocked(a.tenant, f.Instance, f.Pane)
				if sc, ok := a.tenant.instances[f.Instance].screens[f.Pane]; ok { // someone else looks already
					a.send(wire.Frame{Type: wire.TypeScreen, Instance: f.Instance, Screen: &sc})
				}
				if fd, ok := a.tenant.instances[f.Instance].feeds[f.Pane]; ok {
					c := *fd
					c.Items = append([]feed.Item(nil), fd.Items...)
					a.send(wire.Frame{Type: wire.TypeFeed, Instance: f.Instance, Feed: &c})
				}
			case !f.On && a.subs[key]:
				delete(a.subs, key)
				s.unsubscribeLocked(a.tenant, f.Instance, f.Pane)
			}
			s.mu.Unlock()
		case wire.TypeAnswer, wire.TypeSeen:
			id, inst := f.ID, f.Instance
			send := func() error { return s.request(a.tenant, inst, wire.Frame{Type: wire.TypeSeen, Pane: f.Pane}) }
			if f.Type == wire.TypeAnswer {
				if f.Answer == nil {
					a.send(wire.Frame{Type: wire.TypeAck, ID: id, Error: "no answer in the frame"})
					continue
				}
				n, err := answer.Normalize(*f.Answer)
				if err != nil {
					a.send(wire.Frame{Type: wire.TypeAck, ID: id, Error: err.Error()})
					continue
				}
				if why := s.tooOldFor(a.tenant, inst, n); why != "" {
					a.send(wire.Frame{Type: wire.TypeAck, ID: id, Instance: inst, Error: why})
					continue
				}
				send = func() error { return s.answer(a.tenant, inst, n) }
			}
			go func() {
				ack := wire.Frame{Type: wire.TypeAck, ID: id, Instance: inst}
				if err := send(); err != nil {
					ack.Error, ack.Unconfirmed = err.Error(), errors.As(err, new(unconfirmedError))
				}
				a.send(ack)
			}()
		}
	}
}

// paneRef reports whether an app named a pane the way a snapshot does (%12, beta:%12).
func paneRef(s string) bool {
	if len(s) > maxPaneRef {
		return false
	}
	_, err := agent.ParsePaneRef(s)
	return err == nil
}

// subscribeLocked counts one more app looking at a pane; the first one asks the instance for
// the screen. The caller holds s.mu.
func (s *Server) subscribeLocked(t *tenant, name, pane string) {
	in := t.instances[name]
	if in == nil {
		in = &instance{tenant: t, name: name, subs: map[string]int{}} // not seen yet: remembered for when it comes
		t.instances[name] = in
	}
	in.subs[pane]++
	if in.subs[pane] == 1 && in.online {
		in.send(wire.Frame{Type: wire.TypeSubscribe, Pane: pane, On: true})
	}
}

func (s *Server) unsubscribeLocked(t *tenant, name, pane string) {
	in := t.instances[name]
	if in == nil || in.subs[pane] == 0 {
		return
	}
	in.subs[pane]--
	if in.subs[pane] == 0 {
		delete(in.subs, pane)
		delete(in.screens, pane)
		delete(in.feeds, pane)
		if in.online {
			in.send(wire.Frame{Type: wire.TypeSubscribe, Pane: pane, On: false})
		}
	}
	if len(in.subs) == 0 && !in.online && in.rec == nil && in.hello.Name == "" { // it was only remembered for this
		delete(t.instances, name)
	}
}

// logWait bounds how long GET /api/log waits for an instance, which may ask a host of its own;
// maxLogTurns is the most turns a page may be asked for, maxLogWord a cursor's or a tag's length.
const (
	logWait     = 15 * time.Second
	maxLogTurns = 100
	maxLogWord  = 512
)

// handleLog passes a question about an agent's session log on to its instance and the answer
// back, as it is: the relay neither reads nor keeps any of it.
func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	inst := v.Get("instance")
	q := wire.LogQuery{Pane: v.Get("pane"), Before: v.Get("before"), Turn: v.Get("turn"), Tag: v.Get("tag"),
		Item: v.Get("item"), Small: v.Get("size") == "small"}
	n, err := strconv.Atoi(cmp.Or(v.Get("n"), "0"))
	index, ierr := strconv.Atoi(cmp.Or(v.Get("index"), "0"))
	if inst == "" || !paneRef(q.Pane) || err != nil || n < 0 || ierr != nil || index < 0 || max(len(q.Before), len(q.Turn), len(q.Tag), len(q.Item)) > maxLogWord {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "instance and pane (%12, beta:%12) are needed; before, turn, tag, item, index and n as the answers gave them"})
		return
	}
	q.N, q.Index = min(n, maxLogTurns), index
	needs, what := wire.FeatureLog, "the log"
	if q.Item != "" {
		needs, what = wire.FeatureImage, "pictures"
	}
	t := callerOf(r).t
	s.mu.Lock()
	in := t.instances[inst]
	old := in != nil && in.online && !hasFeature(in.hello.Features, needs)
	s.mu.Unlock()
	if old {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "the flok on " + inst + " is too old for " + what + ": update it"})
		return
	}
	out, err := s.ask(t, inst, wire.Frame{Type: wire.TypeLog, Log: &q})
	switch {
	case errors.As(err, new(unconfirmedError)): // only a read: nothing to be in doubt about
		writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "no answer from " + inst + " in time"})
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
	case len(out.log) == 0:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": inst + " sent no log"})
	default:
		w.Header().Set("Cache-Control", "no-store") // not on the phone's disk either
		writeJSON(w, http.StatusOK, out.log)
	}
}

// ScreenWait bounds how long GET /api/screen waits for an instance to send the screen.
var ScreenWait = 4 * time.Second

// handleScreen is one look at a pane, for a caller without a live stream (the notification's
// expanded view): it subscribes like an app, answers with the first screen (or the one another
// app's subscription already holds) and lets go.
func (s *Server) handleScreen(w http.ResponseWriter, r *http.Request) {
	inst, pane := r.URL.Query().Get("instance"), r.URL.Query().Get("pane")
	if inst == "" || !paneRef(pane) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "instance and pane (%12, beta:%12) are needed"})
		return
	}
	key := [2]string{inst, pane}
	t := callerOf(r).t
	a := &app{tenant: t, out: make(chan wire.Frame, 16), subs: map[[2]string]bool{key: true}}
	s.mu.Lock()
	in := t.instances[inst]
	if in == nil || !in.online {
		why := inst + " is offline"
		if in != nil {
			why = gone(in)
		}
		s.mu.Unlock()
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": why})
		return
	}
	s.apps[a] = struct{}{}
	s.subscribeLocked(t, inst, pane)
	cached, ok := in.screens[pane]
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.apps, a)
		if a.subs[key] { // not when the instance was dropped meanwhile
			s.unsubscribeLocked(t, inst, pane)
		}
		s.mu.Unlock()
	}()
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"pane": pane, "text": cached.Text})
		return
	}
	timeout := time.NewTimer(ScreenWait)
	defer timeout.Stop()
	for {
		select {
		case f := <-a.out:
			if f.Type == wire.TypeScreen && f.Screen != nil && f.Instance == inst && f.Screen.Pane == pane {
				writeJSON(w, http.StatusOK, map[string]any{"pane": pane, "text": f.Screen.Text})
				return
			}
		case <-timeout.C:
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "no screen from " + inst + " in time"})
			return
		case <-r.Context().Done():
			return
		}
	}
}
