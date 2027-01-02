package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/link"
	"github.com/w4jnl/flok/internal/link/tunnel"
	"github.com/w4jnl/flok/internal/link/wire"
	"github.com/w4jnl/flok/internal/snapshot"
)

// The instances' side: an instance's link from its token to its end, and the frames it sends.

type instance struct {
	tenant  *tenant      // set once, read without the lock
	rec     *instanceRec // its record when it joined by code; nil for a token from the relay's config
	name    string       // set once, read without the lock
	hello   wire.Hello
	conn    frameConn // the current link, while online
	gen     uint64
	online  bool
	bye     bool // the current link said bye: switched off there (flok link off)
	off     bool // offline because it was switched off: out of the badge, its alerts cleared
	since   time.Time
	snap    *snapshot.Snapshot
	subs    map[string]int         // pane → how many apps look at it
	screens map[string]wire.Screen // pane → its last screen, while someone looks at it
	feeds   map[string]*feed.Feed  // pane → its feed so far (a Reset for the next app that looks), while someone looks at it
	waiting map[string]bool        // pane refs that wait on the user (unseen or blocked), as of the last snapshot
	out     chan wire.Frame
	pending map[string]chan outcome // answer / seen id → how it went
	nextID  uint64
	stalled bool // the current link's queue ran over: its connection is being closed
}

// outcome is how a request to an instance ended: its ack's error ("" = done), or lost when the
// link went before the ack, so nobody knows whether it was carried out.
type outcome struct {
	errText string
	lost    bool
	log     json.RawMessage // the answer to a log frame
}

// send queues a frame for the instance's current link. A full queue is a link that does not keep
// up: a frame dropped in silence would be missing for good (a feed's line, a subscription), so
// the link is closed instead and the reconnect starts from scratch. False when it was not
// queued. The caller holds s.mu.
func (in *instance) send(f wire.Frame) bool {
	select {
	case in.out <- f:
		return true
	default:
	}
	if !in.stalled && in.conn != nil {
		in.stalled = true
		go in.conn.CloseNow()
	}
	return false
}

// losePendingLocked ends the waits of whoever sent a request over a link that is gone. The caller
// holds s.mu.
func (in *instance) losePendingLocked() {
	for id, ch := range in.pending {
		ch <- outcome{lost: true}
		delete(in.pending, id)
	}
}

// label names an instance in the log: its name, with its tenant's when that is not the relay's
// own.
func (in *instance) label() string {
	if in.tenant == nil || in.tenant.id == DefaultTenant {
		return in.name
	}
	return in.tenant.Name() + "/" + in.name
}

// seedInstances puts every flok that joined by code into its tenant, offline, so the name rules
// (one flok per name, another key refused) and the phone's list are the same after a restart as
// before it. An older relay could keep an old key beside the one that replaced it: the flok that
// joined last has the name, the others go.
func (s *Server) seedInstances() {
	newest, extra := map[[2]string]instanceRec{}, map[[2]string]bool{}
	for _, r := range s.istore.list("") { // in the order they joined
		key := [2]string{r.Tenant, r.Name}
		if _, ok := newest[key]; ok {
			extra[key] = true
		}
		newest[key] = r
	}
	for key, r := range newest {
		if extra[key] {
			if err := s.istore.put(r); err != nil {
				s.cfg.Logf("instance %s: an older key of that name is still in the file: %v", r.Name, err)
			} else {
				s.cfg.Logf("instance %s: an older key of that name removed, it was replaced by the join of %s", r.Name, r.Joined.Local().Format("2006-01-02"))
			}
		}
		if t := s.tenantLocked(r.Tenant); t != nil {
			s.seedLocked(t, r)
		}
	}
}

// seedLocked makes a joined flok's instance before its link: offline since it was last seen. The
// caller holds s.mu (or is New).
func (s *Server) seedLocked(t *tenant, r instanceRec) *instance {
	in := &instance{tenant: t, rec: &r, name: r.Name, since: r.LastSeen, subs: map[string]int{}}
	if in.since.IsZero() {
		in.since = r.Joined
	}
	t.instances[r.Name] = in
	return in
}

// linkIdentity is what a link's token says: the tenant it links into, the flok's record when it
// joined by code, and whether it may manage tenants.
type linkIdentity struct {
	tenant string
	rec    *instanceRec
	admin  bool
}

// linkAuth tells a link's token: a static instance token or an admin token from the config,
// both of the relay's own tenant, or a flok's own key from a join. An admin token presented
// besides it ([link] admin) gives the link tenant powers whichever way it linked, and links a
// flok that has nothing else (the first flok on a fresh relay, before it joins a tenant).
func (s *Server) linkAuth(tok, admin string) (linkIdentity, bool) {
	var who linkIdentity
	switch rec, ok := s.istore.byKey(tok); {
	case tokenIn(tok, s.cfg.AdminTokens):
		who = linkIdentity{tenant: DefaultTenant, admin: true}
	case tokenIn(tok, s.cfg.InstanceTokens):
		who = linkIdentity{tenant: DefaultTenant}
	case ok:
		who = linkIdentity{tenant: rec.Tenant, rec: &rec}
	case tok == "" && tokenIn(admin, s.cfg.AdminTokens): // [link] admin alone: it links like an instance token, with the powers
		who = linkIdentity{tenant: DefaultTenant, admin: true}
	default:
		return linkIdentity{}, false
	}
	if tokenIn(admin, s.cfg.AdminTokens) {
		who.admin = true
	}
	return who, true
}

// linkRefused is what an instance hears when its token opens nothing.
const linkRefused = "an instance token is needed: one of the relay's, or this flok's own from flok link join"

func (s *Server) handleLink(w http.ResponseWriter, r *http.Request) {
	if s.cfg.TunnelOnly {
		http.Error(w, "this relay takes encrypted links only: set [link] pin (flok-relay pin prints it)", http.StatusForbidden)
		return
	}
	who, ok := s.linkAuth(bearer(r), r.Header.Get(link.AdminHeader))
	if !ok {
		http.Error(w, linkRefused, http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	conn.SetReadLimit(wire.MaxFrame) // counts what the frames inflate to
	how := ""
	if deflated(w.Header()) {
		how = ", compressed"
	}
	s.serveLink(r.Context(), wsConn{conn}, r.RemoteAddr, how, who)
}

// deflated reports that an accepted upgrade agreed to permessage-deflate, offered by the other
// end: one deflate window per connection and direction (CompressionContextTakeover), which
// takes a snapshot that changed by a line from a few KB to a few dozen bytes.
func deflated(h http.Header) bool {
	return strings.Contains(h.Get("Sec-WebSocket-Extensions"), "permessage-deflate")
}

// handleLinkTunnel is the encrypted link: the WebSocket carries TLS to the relay's own key, and
// everything, the token included, travels inside it. The upgrade itself needs no token, so a
// proxy that reads the outer HTTPS sees none.
func (s *Server) handleLinkTunnel(w http.ResponseWriter, r *http.Request) {
	if s.cfg.LinkKey == nil {
		http.Error(w, "this relay has no encrypted link (no data dir for its key)", http.StatusNotFound)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ctx := r.Context()
	t, err := tunnel.Server(ctx, conn, *s.cfg.LinkKey, wire.MaxFrame)
	if err != nil {
		conn.CloseNow()
		s.cfg.Logf("link: encrypted handshake from %s failed: %v", r.RemoteAddr, err)
		return
	}
	tc := tunnelConn{conn, t}
	actx, cancel := context.WithTimeout(ctx, 10*time.Second)
	data, err := t.Read(actx)
	cancel()
	var auth wire.Frame
	var who linkIdentity
	ok := false
	if err == nil && json.Unmarshal(data, &auth) == nil && auth.Type == wire.TypeAuth {
		who, ok = s.linkAuth(auth.Token, auth.Admin)
	}
	if !ok {
		tc.Close(websocket.StatusPolicyViolation, linkRefused)
		return
	}
	okFrame, _ := json.Marshal(wire.Frame{Type: wire.TypeAuth})
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = t.Write(wctx, okFrame)
	cancel()
	if err != nil {
		conn.CloseNow()
		return
	}
	t.Compress() // flok-link/2: deflated from here, after the token
	how := ", encrypted"
	if t.Compressed() {
		how += ", compressed"
	}
	s.serveLink(ctx, tc, r.RemoteAddr, how, who)
}

// serveLink runs an instance's link once it is authenticated: the hello, then its frames until
// the connection ends.
func (s *Server) serveLink(ctx context.Context, conn frameConn, remote, how string, who linkIdentity) {
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	var hello wire.Frame
	data, err := conn.Read(hctx)
	cancel()
	if err != nil || json.Unmarshal(data, &hello) != nil || hello.Type != wire.TypeHello || hello.Hello == nil || hello.Hello.Name == "" {
		conn.Close(websocket.StatusPolicyViolation, "a hello frame with a name comes first")
		return
	}
	if hello.Hello.Proto != wire.Proto {
		conn.Close(websocket.StatusPolicyViolation, fmt.Sprintf("protocol %d, this relay speaks %d", hello.Hello.Proto, wire.Proto))
		return
	}
	in, gen, out, replaced, why := s.register(who, *hello.Hello, conn, remote+how)
	if why != "" {
		s.cfg.Logf("instance %s from %s refused: %s", hello.Hello.Name, remote, why)
		conn.Close(websocket.StatusPolicyViolation, why)
		return
	}
	for _, old := range replaced { // the same name again: the earlier link is stale (a drop the relay had not noticed yet)
		go old.Close(websocket.StatusGoingAway, "replaced by a newer link from "+in.name) // a dead one takes seconds to shake hands
	}
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	go s.writer(wctx, conn, out, gen, in)
	defer func() {
		conn.CloseNow()
		switch gone, off := s.offline(in, gen); {
		case off:
			s.cfg.Logf("instance %s switched off (flok link off there)", in.label())
		case gone:
			s.cfg.Logf("instance %s offline", in.label())
		}
	}()
	for {
		data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var f wire.Frame
		if json.Unmarshal(data, &f) != nil || !s.current(in, gen) { // a link replaced or forgotten has no say while it closes
			continue
		}
		switch f.Type {
		case wire.TypeSnap:
			if f.Snap != nil {
				s.setSnap(in, gen, f.Snap)
			}
		case wire.TypeEvent:
			if f.Event != nil {
				s.event(in, gen, *f.Event)
			}
		case wire.TypeScreen:
			if f.Screen != nil {
				s.screen(in, gen, *f.Screen)
			}
		case wire.TypeFeed:
			if f.Feed != nil {
				s.feed(in, gen, *f.Feed)
			}
		case wire.TypeAck:
			s.ack(in, f.ID, outcome{errText: f.Error})
		case wire.TypeLog:
			s.ack(in, f.ID, outcome{log: f.LogPage})
		case wire.TypePhone:
			if f.Phone != nil && hasFeature(hello.Hello.Features, wire.FeaturePhone) {
				s.phoneOp(in, gen, f.ID, *f.Phone)
			}
		case wire.TypeEnroll:
			if f.Enroll != nil && hasFeature(hello.Hello.Features, wire.FeatureEnroll) {
				s.enrollOp(in, gen, f.ID, *f.Enroll)
			}
		case wire.TypeTenant:
			if f.Tenant != nil && hasFeature(hello.Hello.Features, wire.FeatureEnroll) {
				s.tenantOp(in, gen, f.ID, *f.Tenant, who.admin)
			}
		case wire.TypeBye:
			if f.Reason == wire.ByeOff {
				s.mu.Lock()
				if in.gen == gen {
					in.bye = true
				}
				s.mu.Unlock()
			}
		}
	}
}

// current reports whether a link is still its instance's.
func (s *Server) current(in *instance, gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return in.gen == gen
}

// writer drains an instance's or an app's outgoing queue onto its connection; a queue that
// stays full (a stalled consumer) ends the connection.
func (s *Server) writer(ctx context.Context, conn frameConn, out <-chan wire.Frame, gen uint64, in *instance) {
	for {
		select {
		case f := <-out:
			data, err := json.Marshal(f)
			if err != nil {
				continue
			}
			wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err = conn.Write(wctx, data)
			cancel()
			if err != nil {
				conn.CloseNow()
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// register makes an instance current under its name in its tenant; a link already up under that
// name is replaced (the same instance reconnecting after a drop the relay has not noticed yet)
// and returned for closing. The link's frame channel is returned too: a later link swaps in.out.
// Within a tenant the name is what phones address, so a flok that joined by code owns its name:
// another key, or a token from the config, presenting it is refused with the reason. An
// instance's name and tenant never change once made (label reads them without the lock): a
// flok that comes back under a new name is a new instance, the old one goes.
func (s *Server) register(who linkIdentity, h wire.Hello, conn frameConn, from string) (in *instance, gen uint64, out chan wire.Frame, replaced []frameConn, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tenantLocked(who.tenant)
	if t == nil {
		return nil, 0, nil, nil, "this flok's tenant is gone from the relay: flok link join joins another"
	}
	if who.rec != nil { // the key may have been forgotten since the link signed in with it
		if _, ok := s.istore.get(who.rec.ID); !ok {
			return nil, 0, nil, nil, linkRefused
		}
	}
	in = t.instances[h.Name]
	switch {
	case in != nil && in.rec != nil && who.rec != nil && in.rec.ID != who.rec.ID:
		return nil, 0, nil, nil, fmt.Sprintf("%s is another flok of yours (joined %s from %s): set [link] name, or flok link forget %s", h.Name, in.rec.Joined.Local().Format("2006-01-02"), in.rec.Hostname, h.Name)
	case in != nil && in.rec != nil && who.rec == nil:
		return nil, 0, nil, nil, fmt.Sprintf("%s is a flok that joined by code: set [link] name, or flok link forget %s", h.Name, h.Name)
	}
	if who.rec != nil { // the record may sit under an older name ([link] name changed): that instance goes
		for name, other := range t.instances {
			if other.rec != nil && other.rec.ID == who.rec.ID && name != h.Name {
				if conn := s.dropInstanceLocked(other); conn != nil { // one link per key
					replaced = append(replaced, conn)
				}
				break
			}
		}
	}
	if in == nil {
		in = &instance{tenant: t, name: h.Name, subs: map[string]int{}}
		t.instances[h.Name] = in
	}
	as := ""
	if who.rec != nil {
		rec := *who.rec
		rec.Name, rec.Hostname, rec.Version = h.Name, h.Hostname, h.Version
		in.rec = &rec
		s.istore.linked(rec.ID, h.Name, h.Hostname, h.Version, time.Now())
		as = ", joined by code"
	}
	if who.admin {
		as = ", admin"
	}
	s.cfg.Logf("instance %s online (flok %s on %s, %s%s)", in.label(), h.Version, h.Hostname, from, as)
	if in.online {
		replaced = append(replaced, in.conn)
	}
	in.gen++
	in.conn = conn
	h.Features = knownFeatures(h.Features) // never promise the app what this relay cannot forward
	in.hello, in.online, in.since = h, true, time.Now()
	in.bye, in.off, in.stalled = false, false, false
	in.out = make(chan wire.Frame, 256+len(in.subs)) // room for the subscriptions below: nobody reads yet, and this holds the lock
	in.losePendingLocked()                           // whoever waited on the previous connection
	in.pending = map[string]chan outcome{}
	for pane, n := range in.subs { // the phone is still looking: subscribe again on the new link
		if n > 0 {
			in.out <- wire.Frame{Type: wire.TypeSubscribe, Pane: pane, On: true}
		}
	}
	s.liveSoonLocked(t) // its agents join the overview
	s.fanout(t, wire.Frame{Type: wire.TypeInstance, Instance: in.name, Inst: s.view(in)})
	return in, in.gen, in.out, replaced, ""
}

// dropInstanceLocked takes an instance out of its tenant: what its link still says is void, the
// answers under way are unconfirmed, the apps drop it and look at none of its panes any more
// (they would count against, or miss, the next flok of that name). Its connection is returned
// for closing when it was online. The caller holds s.mu.
func (s *Server) dropInstanceLocked(in *instance) frameConn {
	t := in.tenant
	var conn frameConn
	if in.online {
		conn = in.conn
	}
	in.gen++
	in.online, in.conn = false, nil
	in.losePendingLocked()
	delete(t.instances, in.name)
	delete(t.codes, in.name)
	for a := range s.apps {
		if a.tenant != t {
			continue
		}
		for key := range a.subs {
			if key[0] == in.name {
				delete(a.subs, key)
			}
		}
	}
	s.fanout(t, wire.Frame{Type: wire.TypeInstance, Instance: in.name, Inst: &wire.Instance{Name: in.name, Since: time.Now(), Gone: true}})
	s.liveSoonLocked(t)
	s.syncSoonLocked(t)
	return conn
}

// offline marks an instance gone when the connection that ends is still its current one; off
// when it said bye first. Switched off, its agents stop counting on the phone: they leave the
// badge, and a sync push clears the notifications of those that waited.
func (s *Server) offline(in *instance, gen uint64) (gone, off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.gen != gen {
		return false, false
	}
	in.online, in.since, in.conn, in.off = false, time.Now(), nil, in.bye
	in.losePendingLocked()
	if in.off && len(in.waiting) > 0 {
		in.waiting = nil
		s.syncSoonLocked(in.tenant)
	}
	s.liveSoonLocked(in.tenant) // its agents leave the overview
	s.fanout(in.tenant, wire.Frame{Type: wire.TypeInstance, Instance: in.name, Inst: s.view(in)})
	return true, in.off
}

func (s *Server) view(in *instance) *wire.Instance {
	v := &wire.Instance{Name: in.name, Online: in.online, Off: in.off, Since: in.since, Version: in.hello.Version, Hostname: in.hello.Hostname,
		Features: in.hello.Features, Snap: in.snap}
	if in.hello.Name == "" && in.rec != nil { // not linked since the relay started: what its record says
		v.Version, v.Hostname = in.rec.Version, in.rec.Hostname
	}
	return v
}

// info is an instance as flok link list shows it; the caller holds s.mu.
func (in *instance) info() wire.InstanceInfo {
	var i wire.InstanceInfo
	if in.rec != nil {
		i = in.rec.info()
	} else {
		i = wire.InstanceInfo{Name: in.name, Static: true}
	}
	i.Name, i.Online = in.name, in.online
	if in.hello.Hostname != "" {
		i.Hostname, i.Version = in.hello.Hostname, in.hello.Version
	}
	if in.online {
		i.LastSeen = time.Now()
	} else if i.LastSeen.IsZero() && in.hello.Name != "" { // one that never linked was never seen
		i.LastSeen = in.since
	}
	return i
}

// tooOldFor says why an instance's flok cannot take an answer as it is (a long text, a file),
// from the features its hello advertised; "" when it can, or for an instance the relay does
// not know or that is offline (request says so).
func (s *Server) tooOldFor(t *tenant, instance string, a answer.Answer) string {
	s.mu.Lock()
	in := t.instances[instance]
	var version string
	var features []string
	online := in != nil && in.online
	if online {
		version, features = in.hello.Version, in.hello.Features
	}
	s.mu.Unlock()
	if !online {
		return ""
	}
	who := "flok " + version + " on " + instance
	switch {
	case len(a.Files) > 0 && !hasFeature(features, wire.FeatureFiles):
		return who + " cannot take files: update flok there"
	case a.Form != nil && !hasFeature(features, wire.FeatureForm):
		return who + " cannot fill a question form: update flok there, or answer with keys"
	case a.Pick != nil && !hasFeature(features, wire.FeatureMenu):
		return who + " cannot pick from a list: update flok there, or answer with keys"
	case answer.Long(a.Text) && !hasFeature(features, wire.FeatureLongText):
		return fmt.Sprintf("%s takes at most %d characters on one line: update flok there for longer text", who, answer.MaxText)
	}
	return ""
}

// knownFeatures keeps the features of an instance's hello this relay knows (wire.InstanceFeatures
// of its own build). A newer flok behind an older relay then shows the app what works through
// it: the feed of an instance advertised through a relay that drops feed frames left the app
// waiting for one.
func knownFeatures(features []string) []string {
	var out []string
	for _, f := range features {
		if hasFeature(wire.InstanceFeatures, f) {
			out = append(out, f)
		}
	}
	return out
}

// hasFeature reports whether a hello's features name one.
func hasFeature(features []string, want string) bool {
	for _, f := range features {
		if f == want {
			return true
		}
	}
	return false
}

// gone says why an instance cannot take a request; the caller holds s.mu.
func gone(in *instance) string {
	if in.off {
		return in.name + " is switched off (flok link on there)"
	}
	return in.name + " is offline"
}

func (s *Server) setSnap(in *instance, gen uint64, snap *snapshot.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.gen != gen {
		return
	}
	in.snap = snap
	waiting := waitingIn(snap)
	for pane := range in.waiting {
		if !waiting[pane] { // seen or answered, here or on the phone: the phones clear its alert
			s.syncSoonLocked(in.tenant)
			break
		}
	}
	in.waiting = waiting
	s.liveSoonLocked(in.tenant)
	s.fanout(in.tenant, wire.Frame{Type: wire.TypeInstance, Instance: in.name, Inst: s.view(in)})
}

func (s *Server) screen(in *instance, gen uint64, sc wire.Screen) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.gen != gen {
		return
	}
	if in.subs[sc.Pane] > 0 { // kept for the next app that looks: an unchanged screen is not resent
		if in.screens == nil {
			in.screens = map[string]wire.Screen{}
		}
		in.screens[sc.Pane] = sc
	}
	key := [2]string{in.name, sc.Pane}
	for a := range s.apps {
		if a.tenant == in.tenant && a.subs[key] {
			a.send(wire.Frame{Type: wire.TypeScreen, Instance: in.name, Screen: &sc})
		}
	}
}

// feed forwards a pane's feed frame to the apps that look at the pane and keeps the feed so
// far (a Reset replaces it, items are added up to feed.MaxItems, feed.Keep), so the next app that looks
// gets it at once as a Reset.
func (s *Server) feed(in *instance, gen uint64, f feed.Feed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.gen != gen {
		return
	}
	if in.subs[f.Pane] > 0 {
		if in.feeds == nil {
			in.feeds = map[string]*feed.Feed{}
		}
		kept := in.feeds[f.Pane]
		if f.Reset || kept == nil {
			c := f
			c.Reset = true
			c.Items = append([]feed.Item(nil), f.Items...)
			in.feeds[f.Pane] = &c
		} else {
			kept.Items = feed.Keep(append(kept.Items, f.Items...))
			if f.Note != "" {
				kept.Note = f.Note
			}
		}
	}
	key := [2]string{in.name, f.Pane}
	for a := range s.apps {
		if a.tenant == in.tenant && a.subs[key] {
			a.send(wire.Frame{Type: wire.TypeFeed, Instance: in.name, Feed: &f})
		}
	}
}

func (s *Server) ack(in *instance, id string, out outcome) {
	s.mu.Lock()
	ch := in.pending[id]
	delete(in.pending, id)
	s.mu.Unlock()
	if ch != nil {
		ch <- out
	}
}

// replyTo sends a reply frame to an instance on the link the request came in on.
func (s *Server) replyTo(in *instance, gen uint64, reply wire.Frame) {
	s.mu.Lock()
	if in.gen == gen && in.online {
		in.send(reply)
	}
	s.mu.Unlock()
}
