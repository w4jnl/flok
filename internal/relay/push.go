package relay

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/link/wire"
	"github.com/w4jnl/flok/internal/relay/apns"
	"github.com/w4jnl/flok/internal/snapshot"
)

// The pushes an instance's events and snapshots become; the Live Activities are in live.go.

// badgeLocked is a tenant's badge on the app: what waits unseen over every instance of it not
// switched off. The caller holds s.mu.
func (s *Server) badgeLocked(t *tenant) int {
	n := 0
	for _, in := range t.instances {
		if in.snap != nil && !in.off {
			n += in.snap.Unseen
		}
	}
	return n
}

// waitingIn is the set of agents in a snapshot that wait on the user: unseen, or blocked.
func waitingIn(snap *snapshot.Snapshot) map[string]bool {
	out := map[string]bool{}
	if snap == nil {
		return out
	}
	for _, a := range snap.Agents {
		if a.Unseen > 0 || a.State == agent.Blocked {
			ref := a.PaneID
			if a.Host != "" {
				ref = a.Host + ":" + a.PaneID
			}
			out[ref] = true
		}
	}
	return out
}

// syncSoonLocked schedules one silent sync push to every phone of a tenant (a run of changes is
// one push; iOS throttles background pushes anyway, and each sync carries the whole state). The
// caller holds s.mu.
func (s *Server) syncSoonLocked(t *tenant) {
	if s.cfg.Push == nil || t.syncDue != nil {
		return
	}
	t.syncDue = time.AfterFunc(s.cfg.SyncDelay, func() { s.sync(t) })
}

// sync tells a tenant's phones which agents still wait on the user and the badge: the app
// removes the notifications of the others and sets the badge, without showing anything.
func (s *Server) sync(t *tenant) {
	s.mu.Lock()
	t.syncDue = nil
	badge, waiting := s.badgeLocked(t), []string{}
	for _, in := range t.instances {
		for pane := range in.waiting {
			waiting = append(waiting, in.name+":"+pane)
		}
	}
	devices := s.devices.listTenant(t.id)
	s.mu.Unlock()
	sort.Strings(waiting)
	if len(waiting) > 200 { // the payload stays far below APNs' 4 KB; the app keeps what it cannot match
		waiting = waiting[:200]
	}
	n := apns.Notification{Background: true, Data: map[string]any{"flok_sync": 1, "waiting": waiting, "badge": badge}}
	for _, d := range devices {
		go func(d device) {
			ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
			defer cancel()
			switch err := s.cfg.Push.Send(ctx, apns.Device{Token: d.Token, Sandbox: d.Sandbox}, n); {
			case errors.Is(err, apns.ErrUnregistered):
				s.cfg.Logf("push: %s is gone, forgotten", d.label())
				_, _ = s.dropDevice(d.Token)
			case err != nil:
				s.cfg.Logf("push: sync → %s: %v", d.label(), err)
			default:
				s.cfg.Logf("push: sync → %s (%d waiting, badge %d)", d.label(), len(waiting), badge)
			}
		}(d)
	}
}

// event turns an instance's transition into pushes and tells the apps.
func (s *Server) event(in *instance, gen uint64, ev wire.Event) {
	s.mu.Lock()
	if in.gen != gen { // a replaced link's last words
		s.mu.Unlock()
		return
	}
	s.fanout(in.tenant, wire.Frame{Type: wire.TypeEvent, Instance: in.name, Event: &ev})
	badge := s.badgeLocked(in.tenant)
	devices := s.devices.listTenant(in.tenant.id)
	session := sessionOf(in.snap, ev.Pane)
	s.mu.Unlock()
	if s.cfg.Push == nil || len(devices) == 0 {
		return
	}
	n := Alert(in.name, ev, badge, session)
	kind, now := PushKind(ev), time.Now()
	for _, d := range devices {
		if why := d.Prefs.filtered(in.name, ev, now); why != "" {
			s.cfg.Logf("push: %s · %s → %s: not sent, %s", in.name, ev.Agent, d.label(), why)
			continue
		}
		n := n // the phone's own sound and interruption level
		n.Sound, n.TimeSensitive = d.Prefs.Sound(kind), d.Prefs.TimeSensitive(kind)
		what := fmt.Sprintf("%s · %s → %s", in.name, ev.Agent, d.label())
		if d.Prefs.finishedInIsland(kind, d.hasOverview()) {
			// the overview's next update carries it as an alert (live); a badge-only push, which
			// shows nothing, keeps the badge where the notification would have put it
			s.mu.Lock()
			s.liveAlert[d.Token] = append(s.liveAlert[d.Token], pendingAlert{n: n, what: what, kind: ev.Kind})
			s.liveSoonLocked(in.tenant)
			s.mu.Unlock()
			go s.sendAlert(d, apns.Notification{Badge: n.Badge}, what+": badge", "")
			continue
		}
		go s.sendAlert(d, n, what, ev.Kind)
	}
}

// pushTimeout bounds one push with its retry: a connection a firewall dropped in silence takes the
// client 25 s to notice (apns.New), and the retry needs a new one.
const pushTimeout = 60 * time.Second

// pendingAlert is a finished agent's push waiting for the overview's next update to carry it.
type pendingAlert struct {
	n    apns.Notification
	what string
	kind string
}

// sendAlert sends one notification and logs how it went; a device Apple no longer knows is
// forgotten.
func (s *Server) sendAlert(d device, n apns.Notification, what, kind string) {
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()
	err := s.cfg.Push.Send(ctx, apns.Device{Token: d.Token, Sandbox: d.Sandbox}, n)
	switch {
	case errors.Is(err, apns.ErrUnregistered):
		s.cfg.Logf("push: %s is gone, forgotten", d.label())
		_, _ = s.dropDevice(d.Token)
	case err != nil:
		s.cfg.Logf("push: %s: %v", what, err)
	case kind != "":
		s.cfg.Logf("push: %s (%s)", what, kind)
	}
}

// sessionOf is the session name of the agent in a pane ("beta:%3" for a host's), from the
// instance's last snapshot; "" when it is not there.
func sessionOf(snap *snapshot.Snapshot, pane string) string {
	if snap == nil {
		return ""
	}
	for _, a := range snap.Agents {
		ref := a.PaneID
		if a.Host != "" {
			ref = a.Host + ":" + a.PaneID
		}
		if ref == pane {
			return a.SessionName
		}
	}
	return ""
}

// Notification categories the app registers actions for.
const (
	CategoryPermission = "FLOK_PERMISSION" // a permission prompt: Approve / Deny act from the lock screen
	CategoryQuestion   = "FLOK_QUESTION"   // a question or another kind of wait: Open
	CategoryDone       = "FLOK_DONE"       // finished or failed: Open
)

// Alert is the push for an event, worded like the sidebar: the agent as the title, where it runs
// as the subtitle (instance, host, session), its state with the sidebar's glyph as the body. The
// data carries what the app and its extensions act on (instance, pane, kind, reason, push_kind,
// session); the category picks the actions. Sound and interruption level are the defaults
// here; event sets each phone's own (Prefs).
func Alert(instance string, ev wire.Event, badge int, session string) apns.Notification {
	where := instance
	if ev.Host != "" {
		where += " / " + ev.Host
	}
	if session != "" {
		where += " · " + session
	}
	title := ev.Agent
	if title == "" {
		title = ev.Pane
	}
	kind := PushKind(ev)
	var defaults *Prefs
	n := apns.Notification{Title: title, Subtitle: where, ThreadID: instance, CollapseID: instance + ":" + ev.Pane, Badge: &badge, Mutable: true,
		Sound: defaults.Sound(kind), TimeSensitive: defaults.TimeSensitive(kind),
		Data: map[string]any{"instance": instance, "pane": ev.Pane, "kind": ev.Kind, "reason": ev.Reason, "agent": ev.Agent, "host": ev.Host,
			"session": session, "push_kind": kind}}
	if !ev.Since.IsZero() {
		n.Data["since"] = ev.Since
	}
	if ev.Question != "" {
		n.Data["question"] = ev.Question
	}
	switch kind {
	case KindPermission:
		n.Body, n.Category = "● "+needsYou(ev.Reason), CategoryPermission
	case KindQuestion:
		n.Body, n.Category = "● needs you", CategoryQuestion
		switch {
		case ev.Question != "": // the question itself, as the form's first tab asks it
			n.Body += ": " + ev.Question
		case ev.Reason != "":
			n.Body += ": " + ev.Reason
		}
	case KindError:
		n.Body, n.Category = "✗ failed", CategoryDone
	default:
		n.Body, n.Category = "✓ done", CategoryDone
	}
	return n
}
