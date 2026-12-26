package ui

// Which work pane sits next to the sidebar: swapping a server's pane in, following a swap that
// happened outside flok, and bringing the local pane back when the sidebar is left alone.

import (
	"errors"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/w4jnl/flok/internal/launcher"
	"github.com/w4jnl/flok/internal/tmux"
)

// swapMu serializes swaps: two in flight (a key and a request, say) must not both act on the
// same idea of which pane is in front.
var swapMu sync.Mutex

// siblingPane picks the other pane of the sidebar's window from list-panes output.
func siblingPane(out, sidebar string) string {
	for _, id := range strings.Fields(out) {
		if id != sidebar {
			return id
		}
	}
	return ""
}

// observedRight asks tmux which pane sits next to the sidebar; fallback when it cannot say.
func observedRight(outer tmux.Client, sidebar, fallback string) string {
	if outer == nil || sidebar == "" {
		return fallback
	}
	out, err := outer.Run("list-panes", "-t", sidebar, "-F", "#{pane_id}")
	if err != nil {
		return fallback
	}
	if sib := siblingPane(out, sidebar); sib != "" {
		return sib
	}
	return fallback
}

// swapCmd brings host's work pane next to the sidebar. swap-pane moves only the two work
// panes, so the sidebar never resizes or re-pins; a zoomed window (flok hide) is un-zoomed
// around the swap and zoomed again on the new pane. The pane it swaps out is the one tmux
// reports next to the sidebar at that moment, and which host owns it comes from runtime.json,
// so a stale idea of the front never swaps the wrong pane. then runs afterwards with the new
// front pane (a goto on that host, focusing it) and its error is reported.
func (m Model) swapCmd(host string, then func(pane string) error) tea.Cmd {
	outer, right, sess, bin, sidebar, cur := m.d.Outer, m.d.RightPane, m.d.Cfg.Outer.Session, m.d.Bin, m.d.SidebarPane, m.front
	if host == cur {
		if then == nil {
			return nil
		}
		return func() tea.Msg { return switchedMsg{then(right)} }
	}
	if outer == nil || right == "" {
		return nil
	}
	return func() tea.Msg {
		swapMu.Lock()
		defer swapMu.Unlock()
		wp, err := launcher.ScanWorkPanes(outer) // panes by what they run, not by where they sit
		if err != nil {
			return frontMsg{host, "", err}
		}
		right = observedRight(outer, sidebar, right)
		cur = ""
		for name, p := range wp.Hosts {
			if p == right {
				cur = name
			}
		}
		target := wp.Local
		if host != "" {
			target = wp.Hosts[host]
			if target == "" {
				hp, err := launcher.EnsureHostPane(outer, sess, bin, host)
				if err != nil {
					return frontMsg{host, "", err}
				}
				target = hp.Pane
			}
		}
		if target == "" {
			return frontMsg{host, "", errors.New("no work pane for " + hostLabel(host))}
		}
		if target != right {
			zoomed, _ := tmux.Display(outer, right, "#{window_zoomed_flag}")
			var args []string
			if zoomed == "1" {
				args = append(args, "resize-pane", "-Z", "-t", right, ";")
			}
			args = append(args, "swap-pane", "-d", "-s", target, "-t", right)
			if zoomed == "1" {
				args = append(args, ";", "resize-pane", "-Z", "-t", target)
			}
			if _, err := outer.Run(args...); err != nil {
				return frontMsg{host, "", err}
			}
		}
		_ = launcher.UpdateRuntime(func(r *launcher.Runtime) {
			if wp.Local != "" {
				r.LocalPane = wp.Local
			}
			if r.FrontHost != host {
				r.PreviousFront = hostLabel(r.FrontHost)
			}
			r.RightPane, r.FrontHost = target, host
		})
		if then != nil {
			err = then(target)
		}
		return frontMsg{host, target, err}
	}
}

// resyncFront follows the pane tmux really shows next to the sidebar when it is not the one the
// sidebar believes (a raced swap, a stray swap-pane, a work pane that died): the front host and
// runtime.json are corrected, or the local pane is brought back when the sidebar is alone.
func (m *Model) resyncFront(actual string) tea.Cmd {
	if actual == m.d.RightPane || !m.hostsApplied {
		return nil
	}
	var wp launcher.WorkPanes
	err := errors.New("no outer")
	if m.d.Outer != nil {
		wp, err = launcher.ScanWorkPanes(m.d.Outer)
	}
	if err != nil {
		rt, rerr := launcher.ReadRuntime()
		if rerr != nil {
			return nil
		}
		wp = launcher.WorkPanes{Local: rt.LocalPane, Hosts: map[string]string{}}
		for name, hp := range rt.Hosts {
			wp.Hosts[name] = hp.Pane
		}
	}
	if actual == "" { // nothing next to the sidebar: the work pane went away
		return m.recoverCmd(wp.Local)
	}
	host, known := "", actual == wp.Local
	for name, p := range wp.Hosts {
		if p == actual {
			host, known = name, true
		}
	}
	if !known {
		return nil // not one of ours: leave it alone
	}
	m.debugf("front resync: %s (%s) was %s (%s)", hostLabel(host), actual, hostLabel(m.front), m.d.RightPane)
	m.front, m.d.RightPane = host, actual
	_ = launcher.UpdateRuntime(func(r *launcher.Runtime) { r.RightPane, r.FrontHost = actual, host })
	m.syncVisible()
	m.refederate()
	m.publish()
	m.clamp()
	return nil
}

// recoverCmd puts the local work pane back next to a sidebar left alone in its window. When the
// local attach loop is gone altogether (its pane was killed), a new one is started there and
// the sidebar respawns itself on it: the inner client's tty it watches went with the old pane.
func (m Model) recoverCmd(local string) tea.Cmd {
	outer, sidebar, bin := m.d.Outer, m.d.SidebarPane, m.d.Bin
	if outer == nil || sidebar == "" {
		return nil
	}
	return func() tea.Msg {
		swapMu.Lock()
		defer swapMu.Unlock()
		if observedRight(outer, sidebar, "") != "" {
			return nil // something arrived meanwhile
		}
		if local == "" { // only on tmux's word that no loop runs: a failed scan fell back to runtime.json
			wp, err := launcher.ScanWorkPanes(outer)
			if err != nil {
				return nil
			}
			local = wp.Local
		}
		if local == "" {
			if bin == "" {
				return nil
			}
			pane, err := launcher.RestoreLocalPane(outer, sidebar, bin)
			if err == nil {
				_, err = outer.Run("respawn-pane", "-k", "-t", sidebar, launcher.SidebarCommand(bin, pane))
			}
			return frontMsg{"", pane, err}
		}
		if _, err := outer.Run("join-pane", "-d", "-h", "-s", local, "-t", sidebar, ";", "select-layout", "-t", sidebar, "main-vertical"); err != nil {
			return frontMsg{"", "", err}
		}
		_ = launcher.UpdateRuntime(func(r *launcher.Runtime) { r.RightPane, r.FrontHost = local, "" })
		return frontMsg{"", local, nil}
	}
}
