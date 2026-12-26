package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/keys"
	"github.com/w4jnl/flok/internal/link"
	"github.com/w4jnl/flok/internal/merge"
	"github.com/w4jnl/flok/internal/poller"
	"github.com/w4jnl/flok/internal/remote"
	"github.com/w4jnl/flok/internal/remote/proto"
	"github.com/w4jnl/flok/internal/snapshot"
	"github.com/w4jnl/flok/internal/tmux"
)

func press(m Model, r rune) (Model, tea.Cmd) {
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	return next.(Model), cmd
}

// Why an action failed stays in the footer over the polls, until the next key or for a few
// seconds; a poll's own error goes with the next poll that works.
func TestActionErrorsOutliveThePolls(t *testing.T) {
	m := multiHostModel(t)
	next, _ := m.Update(switchedMsg{errors.New("can't find pane: %9")})
	m = next.(Model)
	poll := func(fp uint64) {
		next, _ := m.Update(snapshotMsg{SnapshotMsg: poller.SnapshotMsg{FP: fp, Snap: tmux.Snapshot{}, Raw: "x"}})
		m = next.(Model)
	}
	poll(1)
	poll(2)
	foot := func() string { return strings.Join(render(m, 40, 30)[24:], "\n") }
	if !strings.Contains(foot(), "can't find pane: %9") {
		t.Fatalf("a poll cleared it:\n%s", foot())
	}
	next, _ = m.Update(tickMsg{})
	if m = next.(Model); m.actionErr == "" {
		t.Fatal("too early")
	}
	m.actionErrAt = m.actionErrAt.Add(-actionErrFor)
	m.vc.valid = true
	next, _ = m.Update(tickMsg{})
	if m = next.(Model); m.actionErr != "" || m.vc.valid {
		t.Fatal("it ends after its time and the frame is drawn again")
	}
	m.onRemote(remote.Msg{Host: "beta", State: remote.Connected, Err: "can't find session: $9"}) // a jump that failed there
	if !strings.Contains(foot(), "beta: can't find session: $9") || m.remotes["beta"].state != remote.Connected || !m.remotes["beta"].current() {
		t.Fatalf("remote failure:\n%s", foot())
	}
	m.focused = true
	if m, _ = press(m, 'j'); m.actionErr != "" {
		t.Fatal("the next key clears it")
	}
}

// On the rail a "!" stands for the message; n and x, whose prompts have no room there, widen the
// sidebar first or say that it has to be.
func TestRailMessagesAndPrompts(t *testing.T) {
	m := multiHostModel(t)
	sep := func() string {
		n := 0
		for _, l := range render(m, 6, 30) {
			if strings.HasPrefix(l, "─────") {
				if n++; n == 3 { // under the mark, the hosts, the sessions
					return l
				}
			}
		}
		return ""
	}
	if sep() != "──────" {
		t.Fatalf("nothing to say: %q", sep())
	}
	m.onRemote(remote.Msg{Host: "beta", State: remote.Auth, Detail: "Permission denied"})
	if sep() != "─────!" {
		t.Fatalf("a warning: %q", sep())
	}
	m.width, m.height, m.focused, m.panel = 6, 30, true, panelAgents
	if m, _ = press(m, 'n'); m.renaming || !strings.Contains(m.actionErr, "widen the sidebar first") {
		t.Fatalf("n without a flok to run: %v %q", m.renaming, m.actionErr)
	}
	m.panel, m.cursor[panelHosts] = panelHosts, 1
	if m, _ = press(m, 'x'); m.confirmRemove != "" || !strings.Contains(m.actionErr, "widen the sidebar first") {
		t.Fatalf("x: %q %q", m.confirmRemove, m.actionErr)
	}
	var ran []string
	old := startDetached
	startDetached = func(bin string, args ...string) error { ran = append(ran, strings.Join(args, " ")); return nil }
	defer func() { startDetached = old }()
	m.d.Bin = "/x/flok"
	m, cmd := press(m, 'x')
	if cmd == nil || m.confirmRemove != "beta" {
		t.Fatalf("x widens and asks: %q", m.confirmRemove)
	}
	cmd()
	m, _ = press(m, 'q') // anything but y keeps it
	m.panel = panelAgents
	if m, cmd = press(m, 'n'); cmd == nil || !m.renaming {
		t.Fatal("n widens and asks")
	}
	cmd()
	if fmt.Sprint(ran) != "[toggle toggle]" {
		t.Fatalf("ran %v", ran)
	}
}

// The rail's sessions carry their state glyph in the column of the agents' ones.
func TestRailSessionGlyphs(t *testing.T) {
	m := brandModel(t)
	lines := render(m, 6, 30)
	if l := strings.TrimRight(lines[2], " "); l != "› ① ◐" {
		t.Fatalf("a working session: %q", l)
	}
	if l := strings.TrimRight(lines[3], " "); l != "  ② ○" {
		t.Fatalf("one without agents: %q", l)
	}
}

// The headers count the rows scrolled out of view, orange when one of them waits.
func TestHeadersCountHiddenRows(t *testing.T) {
	m, _ := newTestModel(t)
	for i := 1; i <= 20; i++ {
		m.local.Agents = append(m.local.Agents, agent.Agent{PaneID: fmt.Sprintf("%%%d", i), Name: "a", Kind: "claude", State: agent.Idle})
	}
	m.width, m.height = 28, 30
	m.panel = panelAgents
	m.refederate()
	header := func() string {
		m.vc = &viewCache{}
		for _, l := range strings.Split(m.View(), "\n") {
			if strings.HasPrefix(ansi.Strip(l), "agents") {
				return l
			}
		}
		return ""
	}
	rows := m.layout().agentsRows
	if h := ansi.Strip(header()); !strings.HasSuffix(h, fmt.Sprintf("+%d ↓", 20-rows)) || strings.Contains(h, "↑") {
		t.Fatalf("top: %q (%d rows)", h, rows)
	}
	quiet := header()
	m.local.Agents[19].State = agent.Blocked
	m.refederate()
	if header() == quiet || !strings.Contains(header(), "38;2;255;184;108m+") { // Dracula's orange
		t.Fatalf("a hidden agent waits: %q", header())
	}
	m.cursor[panelAgents] = 15
	m.clamp()
	if h := ansi.Strip(header()); !strings.Contains(h, "↑") || !strings.Contains(h, "↓") {
		t.Fatalf("middle: %q", h)
	}
	m.cursor[panelAgents] = 19
	m.clamp()
	if h := ansi.Strip(header()); !strings.HasSuffix(h, "↑") {
		t.Fatalf("end: %q", h)
	}
}

// Grey text on the current row's background is readable in both palettes.
func TestCurrentRowContrast(t *testing.T) {
	for name, dark := range map[string]bool{"dark": true, "light": false} {
		th := NewTheme(config.Default().Theme.Resolve(dark))
		fg, _ := parseHex(th.CommentOnLine)
		bg, ok := parseHex(th.CurrentLine)
		if c := contrast(fg, bg); !ok || c < minContrast {
			t.Errorf("%s: %s on %s is %.2f", name, th.CommentOnLine, th.CurrentLine, c)
		}
	}
	m, _ := newTestModel(t)
	m.local = merge.Snapshot{Agents: []agent.Agent{{PaneID: "%1", Name: "one", Kind: "claude", State: agent.Idle}, {PaneID: "%2", Name: "two", Kind: "claude", State: agent.Idle}},
		Focus: merge.Focus{Found: true, PaneID: "%1"}}
	m.refederate()
	comment := "38;2;97;113;163" // #6272a4 as lipgloss rounds it
	if cur := m.agentRow(0, 28, 2)[1]; strings.Contains(cur, comment) {
		t.Errorf("current row: %q", cur)
	}
	if other := m.agentRow(1, 28, 2)[1]; !strings.Contains(other, comment) {
		t.Errorf("the other rows keep the palette: %q", other)
	}
}

// The footer shows the most severe warning; the help lists all of them, the popup's too.
func TestWarningsBySeverity(t *testing.T) {
	m := multiHostModel(t)
	m.hostList[1].Enabled = true
	m.hostSet.Hosts = m.hostList
	m.d.Notices = []string{"older tmux snippet"}
	m.local.Warnings = []string{"driving most recent client /dev/ttys1"}
	m.linker = link.New(link.Config{URL: "ws://127.0.0.1:1/link"})
	m.linkStatus = link.Status{State: link.Unreachable, Detail: "connection refused", Since: time.Now().Add(-time.Hour)}
	m.onRemote(remote.Msg{Host: "beta", State: remote.Unreachable, Detail: "Connection refused"})
	m.onRemote(remote.Msg{Host: "gamma", State: remote.HostKey, Detail: "Host key verification failed"})
	m.linker = nil // its own state is under test elsewhere; publish must not need the network
	want := "gamma: Host key verification failed|beta: Connection refused|driving most recent client /dev/ttys1|older tmux snippet"
	m.refederate()
	if got := strings.Join(m.snap.Warnings, "|"); got != want {
		t.Fatalf("order:\n got %s\nwant %s", got, want)
	}
	secs := withMessages([]keys.Section{{Name: "flok"}}, m.snap.Warnings)
	if len(secs) != 2 || secs[0].Name != "messages" || len(secs[0].Bindings) != 4 {
		t.Fatalf("sections %+v", secs)
	}
	m.publish()
	s, _ := snapshot.Load(m.d.Store.Dir, time.Now())
	if len(s.Messages) != 4 || s.SidebarPID != os.Getpid() {
		data, _ := os.ReadFile(m.d.Store.Dir + "/" + snapshot.FileName)
		t.Fatalf("published messages %v\n%s", s.Messages, data)
	}
	h := NewHelp(m.theme, []keys.Section{{Name: "flok"}}, true)
	h.width, h.height = 60, 20
	hm, _ := h.Update(helpMessagesMsg(s.Messages))
	if view := ansi.Strip(hm.(HelpModel).View()); !strings.Contains(view, "messages") || !strings.Contains(view, "older tmux snippet") {
		t.Fatalf("popup:\n%s", view)
	}
}

// A cursor stays on its agent, session or host while the lists change around it.
func TestCursorFollowsItsRow(t *testing.T) {
	m := multiHostModel(t)
	m.width, m.height, m.panel = 28, 40, panelAgents
	m.cursor = [3]int{0, 2, 1} // Alpha, beta:%2, beta
	m.local.Agents = append([]agent.Agent{{PaneID: "%7", State: agent.Working}}, m.local.Agents...)
	m.local.Spaces = append([]agent.Space{{SessionID: "$9", SessionName: "new"}}, m.local.Spaces...)
	m.refederate()
	if a := m.snap.Agents[m.cursor[panelAgents]]; a.Host != "beta" || a.PaneID != "%2" {
		t.Fatalf("agent cursor on %s:%s", a.Host, a.PaneID)
	}
	if s := m.snap.Spaces[m.cursor[panelSpaces]]; s.SessionName != "Alpha" {
		t.Fatalf("session cursor on %s", s.SessionName)
	}
	set := m.hostSet
	set.Hosts = append([]hosts.Host{{Name: "aaa", Target: "aaa"}}, set.Hosts...)
	m.applyHosts(set)
	if h, _ := m.hostAt(m.cursor[panelHosts]); h != "beta" {
		t.Fatalf("host cursor on %q", h)
	}
	m.onRemote(remote.Msg{Host: "beta", State: remote.Connected, Snap: &proto.Snapshot{}}) // the agent is gone
	if m.cursor[panelAgents] >= len(m.snap.Agents) {
		t.Fatalf("cursor %d of %d", m.cursor[panelAgents], len(m.snap.Agents))
	}
}

// The help scrolls to its last line however the labels wrap, and explains the symbols.
func TestHelpWrapsAndScrollsToItsEnd(t *testing.T) {
	secs := WithSidebarSections([]keys.Section{{Name: "tmux", Bindings: []keys.Binding{{Key: "z", Label: "the very last label of them all"}}}}, true)
	for _, w := range []int{28, 40, 90} {
		h := NewHelp(Theme{}, secs, false)
		h.width, h.height = w, 12
		hm, _ := h.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
		view := ansi.Strip(hm.(HelpModel).View())
		if !strings.Contains(strings.Join(strings.Fields(view), " "), "last label of them all") {
			t.Fatalf("width %d, the end:\n%s", w, view)
		}
		for _, l := range strings.Split(view, "\n") {
			if ansi.StringWidth(l) > w {
				t.Fatalf("width %d overrun: %q", w, l)
			}
		}
	}
	if d := Dump(secs, ""); !strings.Contains(d, "\nsymbols\n") || !strings.Contains(d, "◍") {
		t.Fatalf("symbols:\n%s", d)
	}
}

// A pasted name is one line; a host that is off is not brought to the front.
func TestInputEdgeCases(t *testing.T) {
	m := multiHostModel(t)
	m.width, m.height, m.focused, m.panel = 40, 30, true, panelAgents
	m, _ = press(m, 'n')
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune("my\r\nname\x1b[31m\t!")})
	if m = next.(Model); m.renameText != "my  name[31m !" || !m.renaming {
		t.Fatalf("pasted %q", m.renameText)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	m.panel, m.cursor[panelHosts] = panelHosts, 2 // gamma, off
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter on an off host says so")
	}
	next, _ = next.(Model).Update(cmd())
	if got := next.(Model).actionErr; got != "gamma is off · c on its row connects it" {
		t.Fatalf("message %q", got)
	}
}

// No size of the pane makes a frame panic or overrun its height.
func TestTinyPanes(t *testing.T) {
	m := multiHostModel(t)
	m.focused = true
	m.fail("something that did not work, told at length so that it wraps")
	for _, w := range []int{1, 2, 6, 28} {
		for h := 1; h <= 14; h++ {
			if n := len(render(m, w, h)); n != h {
				t.Fatalf("%dx%d: %d lines", w, h, n)
			}
			m.width, m.height = w, h
			m.clamp()
			m.openHostInfo("beta")
			if n := len(render(m, w, h)); n > h {
				t.Fatalf("help %dx%d: %d lines", w, h, n)
			}
			m.help = nil
		}
	}
}
