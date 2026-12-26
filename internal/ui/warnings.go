package ui

import (
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/keys"
	"github.com/w4jnl/flok/internal/link"
	"github.com/w4jnl/flok/internal/remote"
	"github.com/w4jnl/flok/internal/remote/proto"
	"github.com/w4jnl/flok/internal/snapshot"
)

// The footer has room for one warning; the most severe comes first and the help lists them all.
const (
	sevFix  = iota // it stays broken until the user does something: a key, a password, a token
	sevDown        // something is away and may come back
	sevView        // what the merge found odd about the view
	sevHint        // an upgrade to make, a notice from the start
)

type warning struct {
	sev  int
	text string
}

// warnings is everything the sidebar has to say, most severe first; within a severity the
// order is the hosts', then the link, then the notices of the start.
func (m Model) warnings() []string {
	var ws []warning
	add := func(sev int, text string) { ws = append(ws, warning{sev, text}) }
	for _, w := range m.fed.Warnings {
		add(sevView, w)
	}
	// a host that cannot deliver says why (the row only has room for the state); one without
	// flok, or with one too old, says how to fix that from here
	for _, h := range m.hostList {
		v, ok := m.remotes[h.Name]
		if !ok || !h.Enabled {
			continue
		}
		switch v.state {
		case remote.Connected, remote.Stale, remote.Connecting, remote.Disabled, "":
		case remote.NoFlok:
			add(sevFix, h.Name+": no flok there · I installs it (flok host install "+h.Name+")")
		case remote.OldFlok, remote.Incompatible:
			d := v.detail
			if d == "" {
				d = v.state.Label()
			}
			add(sevFix, h.Name+": "+d+" · I installs this flok")
		case remote.Auth, remote.HostKey:
			if v.detail != "" {
				add(sevFix, h.Name+": "+v.detail)
			}
		default:
			if v.detail != "" {
				add(sevDown, h.Name+": "+v.detail)
			}
		}
		if v.notesHolder != "" { // another machine imports its session reports
			add(sevHint, h.Name+": session reports go through "+v.notesHolder+" (flok host notes "+h.Name+" on --take)")
		}
		// a host whose flok cannot relay keys says so too: nothing else would
		if m.d.Cfg.Hosts.Keys && v.state == remote.Connected && v.hello != nil {
			ver := strings.TrimSpace(versionWord(v.hello.Version))
			if !v.hello.Has(proto.FeatureKeys) {
				add(sevHint, h.Name+": upgrade flok there, no key relay ("+ver+") · I")
			} else if len(m.d.Cfg.Keys.Map) > 0 && !v.hello.Has(proto.FeatureKeyMap) {
				add(sevHint, h.Name+": upgrade flok there for [keys] map ("+ver+") · I")
			}
		}
	}
	if w := m.linkWarning(); w != "" { // the relay link is down
		sev := sevDown
		if m.linkStatus.State == link.Refused {
			sev = sevFix
		}
		add(sev, w)
	}
	for _, n := range m.d.Notices {
		add(sevHint, n)
	}
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].sev < ws[j].sev })
	var out []string
	for _, w := range ws {
		out = append(out, w.text)
	}
	return out
}

// withMessages puts what the footer has to say on top of a help, in full.
func withMessages(secs []keys.Section, msgs []string) []keys.Section {
	if len(msgs) == 0 {
		return secs
	}
	s := keys.Section{Name: "messages"}
	for _, w := range msgs {
		s.Bindings = append(s.Bindings, keys.Binding{Key: "!", Label: w})
	}
	return append([]keys.Section{s}, secs...)
}

// helpMessagesMsg brings the running sidebar's warnings to a help in a process of its own.
type helpMessagesMsg []string

func loadMessages() tea.Msg {
	s, f := snapshot.Load(config.StateDir(), time.Now())
	if f == snapshot.Gone || !s.SidebarAlive() {
		return nil
	}
	return helpMessagesMsg(s.Messages)
}
