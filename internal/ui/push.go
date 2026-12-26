package ui

import (
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/link/wire"
	"github.com/w4jnl/flok/internal/push"
	"github.com/w4jnl/flok/internal/remote"
)

// pushMinGap drops a repeat of the same kind for the same pane that follows within it.
const pushMinGap = 2 * time.Second

// notePush announces every agent that just turned blocked, done or failed, on any server in
// the federated view: to [notify] url (the kinds it wants) and to the relay (every kind; the
// phone decides). refederate calls it; the first call only primes the previous states, so a
// start does not announce what is already waiting.
func (m *Model) notePush() {
	if m.pusher == nil && m.linker == nil {
		return
	}
	now := time.Now()
	seen := make(map[string]bool, len(m.fed.Agents))
	for _, a := range m.fed.Agents {
		key := agent.PaneRef{Host: a.Host, ID: a.PaneID}.String()
		seen[key] = true
		if a.Stale { // as it was before its host was lost: no news until the host is back
			continue
		}
		prev, had := m.pushPrev[key]
		m.pushPrev[key] = a.State
		if !m.pushPrimed || (had && prev == a.State) || (!had && m.pushPrimed && a.State != agent.Blocked) {
			continue
		}
		kind := ""
		switch a.State {
		case agent.Blocked:
			kind = "blocked"
		case agent.Done:
			kind = "done"
			if a.Reason == "error" {
				kind = "error"
			}
		}
		if kind == "" {
			continue
		}
		if last, ok := m.pushLast[key+" "+kind]; ok && now.Sub(last) < pushMinGap {
			continue
		}
		m.pushLast[key+" "+kind] = now
		m.debugf("push %s %s (%s)", kind, key, a.Reason)
		if m.linker != nil {
			m.linker.Event(wire.Event{Pane: key, Host: a.Host, Agent: a.Name, Kind: kind, Reason: a.Reason, Question: a.Form.Summary(160), Since: a.StateSince, At: now})
		}
		if m.pusher != nil && m.d.Cfg.Notify.Wants(kind) {
			m.pusher.Send(push.Event{Instance: m.d.Cfg.InstanceName(), Host: a.Host, Agent: a.Name, Pane: key, Kind: kind, Reason: a.Reason, At: now})
		}
	}
	for key := range m.pushPrev {
		if !seen[key] && !m.mayReturn(key) {
			delete(m.pushPrev, key)
		}
	}
	m.pushPrimed = true
}

// mayReturn says whether an agent that left the view may come back with its host: the host is
// away, so what was announced about the agent stays known. A reconnect then repeats nothing,
// and an agent that finished meanwhile is announced once.
func (m Model) mayReturn(key string) bool {
	pr, err := agent.ParsePaneRef(key)
	if err != nil || pr.Host == "" {
		return false
	}
	for _, h := range m.hostList {
		if h.Name == pr.Host {
			v := m.remotes[h.Name]
			return h.Enabled && !v.current() && v.state != remote.NoServer
		}
	}
	return false
}
