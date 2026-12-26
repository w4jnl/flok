// Package bar is the presentation logic of flok-bar, kept free of cgo so it can be tested:
// what the menu bar title says and which rows the dropdown lists.
package bar

import (
	"fmt"
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/snapshot"
)

var Frames = []string{"◐", "◓", "◑", "◒"}

// Options mirror the [bar] config keys that affect rendering.
type Options struct {
	Animate bool
	Badge   bool
	MaxRows int
}

type Row struct {
	PaneID    string // "%12" here, "beta:%12" on a remote host: what `flok goto` takes
	Label     string // "project · kind", "project · kind @beta" on a remote host
	Detail    string // state detail as in the sidebar
	Attention bool   // blocked or done-unseen
	State     agent.State
}

// HostRow is one server in the dropdown's servers block: local first, then the remote hosts
// (the block is absent without any host).
type HostRow struct {
	Name      string // what `flok host front` takes: "local" or the host's name
	Label     string // "local · 2 agents", "beta · 3 agents · 1 waiting", "beta · needs auth", "beta · off"
	Front     bool   // its work pane is next to the sidebar
	Attention bool   // agents waiting there
}

// Working reports whether any agent is in a turn.
func Working(s snapshot.Snapshot) bool {
	for _, a := range s.Agents {
		if a.State == agent.Working {
			return true
		}
	}
	return false
}

// Pending counts agents that want the user: blocked, or done with unseen notifications.
func Pending(s snapshot.Snapshot) int {
	n := 0
	for _, a := range s.Agents {
		if attention(a) {
			n++
		}
	}
	return n
}

func attention(a snapshot.Agent) bool {
	return a.State == agent.Blocked || (a.State == agent.Done && a.Unseen > 0) || a.Unseen > 0
}

// KeepAwakeSign follows the state glyph while `flok keep-awake` keeps the Mac awake.
const KeepAwakeSign = "⚡"

// Header is the disabled first line of the dropdown.
func Header(s snapshot.Snapshot, f snapshot.Freshness) string {
	switch f {
	case snapshot.Gone:
		return "flok not running"
	case snapshot.Stale:
		return "flok · sidebar not responding"
	}
	n := len(s.Agents)
	line := fmt.Sprintf("flok · %d agent", n)
	if n != 1 {
		line += "s"
	}
	if p := Pending(s); p > 0 {
		line += fmt.Sprintf(" · %d waiting", p)
	}
	if n := len(s.Hosts); n > 0 {
		line += fmt.Sprintf(" · %d host", n)
		if n != 1 {
			line += "s"
		}
		if down := hostsDown(s); down > 0 {
			line += fmt.Sprintf(" (%d down)", down)
		}
	}
	return line
}

// hostsDown counts enabled hosts that are not delivering agents right now.
func hostsDown(s snapshot.Snapshot) int {
	n := 0
	for _, h := range s.Hosts {
		switch h.State {
		case "connected", "stale", "disabled":
		default:
			n++
		}
	}
	return n
}

// HostRows lists the servers for the block under the agents: local, then the remote hosts in
// registry order. Nothing without a host: a single-server flok has no front to switch.
func HostRows(s snapshot.Snapshot) []HostRow {
	if len(s.Hosts) == 0 {
		return nil
	}
	n, waiting := 0, 0
	for _, a := range s.Agents {
		if a.Host == "" {
			n++
			if attention(a) {
				waiting++
			}
		}
	}
	label := fmt.Sprintf("local · %d agent", n)
	if n != 1 {
		label += "s"
	}
	if waiting > 0 {
		label += fmt.Sprintf(" · %d waiting", waiting)
	}
	rows := []HostRow{{Name: "local", Label: label, Front: s.FrontHost == "", Attention: waiting > 0}}
	for _, h := range s.Hosts {
		label := h.Name + " · "
		if h.Mode != "" {
			label += h.Mode + " · "
		}
		switch h.State {
		case "connected", "stale":
			label += fmt.Sprintf("%d agent", h.Agents)
			if h.Agents != 1 {
				label += "s"
			}
			if h.Pending > 0 {
				label += fmt.Sprintf(" · %d waiting", h.Pending)
			}
			if h.State == "stale" {
				label += " · stale"
			}
		case "disabled":
			label += "off"
		case "auth":
			label += "needs auth"
		case "hostkey":
			label += "host key"
		case "noflok":
			label += "no flok"
		case "oldflok":
			label += "old flok"
		case "noserver":
			label += "no tmux server"
		default:
			label += h.State
		}
		rows = append(rows, HostRow{Name: h.Name, Label: label, Front: h.Front, Attention: h.Pending > 0})
	}
	return rows
}

// Rows lists agents in the snapshot's order, which is the sidebar's, so a number or a place means
// the same agent everywhere; at most max (0 = all), and More says what was left out.
func Rows(s snapshot.Snapshot, now time.Time, max int) []Row {
	var rows []Row
	for _, a := range s.Agents {
		if max > 0 && len(rows) >= max {
			break
		}
		label := a.Name
		if label == "" {
			label = a.SessionName
		}
		if a.Kind != "" {
			label += " · " + a.Kind
		}
		if a.Host != "" {
			label += " @" + a.Host
		}
		d := detail(a, now)
		if lost(s, a.Host) {
			d += " · lost"
		}
		rows = append(rows, Row{PaneID: agent.PaneRef{Host: a.Host, ID: a.PaneID}.String(), Label: label, Detail: d, Attention: attention(a), State: a.State})
	}
	return rows
}

// lost says whether an agent's host is not reachable right now: what the snapshot still holds of
// it is the last that was heard.
func lost(s snapshot.Snapshot, host string) bool {
	if host == "" {
		return false
	}
	for _, h := range s.Hosts {
		if h.Name == host {
			return h.State != "connected" && h.State != "stale"
		}
	}
	return false
}

// MoreAgents is the line under a list that shows only the first shown agents, with how many of
// the hidden ones wait on the user; "" when all are shown.
func MoreAgents(s snapshot.Snapshot, shown int) string {
	if len(s.Agents) <= shown {
		return ""
	}
	waiting := 0
	for _, a := range s.Agents[shown:] {
		if attention(a) {
			waiting++
		}
	}
	return more(len(s.Agents)-shown, waiting)
}

// MoreHosts is the same for the servers block.
func MoreHosts(rows []HostRow, shown int) string {
	if len(rows) <= shown {
		return ""
	}
	waiting := 0
	for _, r := range rows[shown:] {
		if r.Attention {
			waiting++
		}
	}
	return more(len(rows)-shown, waiting)
}

func more(n, waiting int) string {
	line := fmt.Sprintf("+%d more", n)
	if waiting > 0 {
		line += fmt.Sprintf(" · %d waiting", waiting)
	}
	return line
}

// Failure is the header's line after a click whose command failed: the first line it wrote to
// stderr without the leading "flok:", or its exit when it said nothing.
func Failure(stderr string, err error) string {
	msg := ""
	for _, l := range strings.Split(stderr, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			msg = strings.TrimPrefix(l, "flok: ")
			break
		}
	}
	if msg == "" {
		msg = err.Error()
	}
	if r := []rune(msg); len(r) > 80 { // the menu grows as wide as its widest row
		msg = string(r[:79]) + "…"
	}
	return "⚠ " + msg
}

// Spoken is what a screen reader says for the status item, whose title is only glyphs.
func Spoken(s snapshot.Snapshot, f snapshot.Freshness) string {
	if f != snapshot.Fresh {
		return Header(s, f)
	}
	line := "flok, "
	switch p := Pending(s); {
	case p == 1:
		line += "1 agent waiting for you"
	case p > 1:
		line += fmt.Sprintf("%d agents waiting for you", p)
	case Working(s):
		line += "agents working"
	default:
		line += "all agents idle"
	}
	if s.KeepAwake {
		line += ", keeping the Mac awake"
	}
	return line
}

func detail(a snapshot.Agent, now time.Time) string {
	switch a.State {
	case agent.Working:
		el := elapsed(a.StateSince, now)
		if a.Tool != "" {
			return strings.TrimSpace(a.Tool + " " + el)
		}
		return strings.TrimSpace("working " + el)
	case agent.Blocked:
		r := a.Reason
		if r == "" {
			r = "input"
		}
		return strings.Replace(r, "permission:", "perm:", 1)
	case agent.Done:
		if a.Unseen > 0 {
			return fmt.Sprintf("done · %d", a.Unseen)
		}
		return "done"
	case agent.Idle:
		if a.Unseen > 0 {
			return fmt.Sprintf("idle · %d", a.Unseen)
		}
		return "idle"
	case agent.Paused:
		return "bg " + a.Tool
	}
	return "?"
}

func elapsed(since, now time.Time) string {
	if since.IsZero() {
		return ""
	}
	d := now.Sub(since).Round(time.Second)
	if d < 0 {
		d = 0
	}
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// LinkRow is the "Relay link" row: shown while a live sidebar runs a relay link ([link] url),
// checked unless it is switched off (flok link off), with what is wrong in the title
// (connecting, out of reach, refused) and the detail in the tooltip.
func LinkRow(s snapshot.Snapshot, f snapshot.Freshness) (title, tip string, checked, shown bool) {
	l := s.Link
	if f != snapshot.Fresh || l == nil {
		return "Relay link", "", false, false
	}
	title, tip, checked = "Relay link", "this flok's connection to your relay, for the phone app (flok link)", l.State != "off"
	switch l.State {
	case "off":
		tip = "switched off: the phone shows this flok as off (flok link on)"
	case "connected":
		tip = "connected to your relay"
		if l.Encrypted {
			tip += ", encrypted"
		}
		if l.Compressed {
			tip += ", compressed"
		}
	case "connecting":
		title += " · connecting"
	case "unreachable":
		title += " · out of reach"
	case "refused":
		title += " · refused"
	}
	if l.Detail != "" {
		tip = l.Detail
	}
	return title, tip, checked, true
}
