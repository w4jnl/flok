package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/w4jnl/flok/internal/agent"
)

type layout struct {
	rail                  bool
	brandRows             int // lines the brand takes on top (see brand.go)
	hostsTop, hostsRows   int // servers panel (multi-host only)
	spacesTop, spacesRows int
	agentsTop, agentsRows int // agentsRows counts agents, each perAgent lines tall
	footerY, footerRows   int // the footer starts at footerY and is footerRows tall (message lines + status line)
	perAgent              int
}

func (m Model) isRail() bool { return m.width > 0 && m.width < m.d.Cfg.Sidebar.RailThreshold }

func (m Model) layout() layout {
	h := m.height
	nS, nA := len(m.snap.Spaces), len(m.snap.Agents)
	brand := m.brandRows()
	nH := m.hostRowCount() // 0 without remote hosts: the layout is the single-host one
	hostsRows := nH
	if max := h / 4; nH > 0 && hostsRows > max && max >= 1 {
		hostsRows = max
	}
	if m.isRail() {
		extra := 0 // host rows and their separator
		if nH > 0 {
			extra = hostsRows + 1
		}
		avail := h - 1 - brand - extra // separator, brand mark
		if avail < 2 {
			avail = 2
		}
		s := nS
		if max := avail / 2; s > max {
			s = max
		}
		a := avail - s
		if nA < a {
			extra := a - nA
			if grow := nS - s; grow < extra {
				extra = grow
			}
			s += extra
			a -= extra
		}
		return layout{rail: true, brandRows: brand, hostsTop: brand, hostsRows: hostsRows, spacesTop: brand + extra, spacesRows: s,
			agentsTop: brand + extra + s + 1, agentsRows: a, perAgent: 1}
	}
	per := m.agentRows()
	extra := 0 // servers header, rows and the blank line under them
	if nH > 0 {
		extra = 1 + hostsRows + 1
	}
	fr := len(m.footerLines(m.width))
	avail := h - 3 - fr - brand - extra // two headers, one blank line, the footer, brand line
	if avail < 1+per {
		avail = 1 + per
	}
	maxS := int(float64(h) * m.d.Cfg.Sidebar.SessionsMaxRatio)
	if maxS < 1 {
		maxS = 1
	}
	s := nS
	if s > maxS {
		s = maxS
	}
	if s < 1 {
		s = 1
	}
	a := (avail - s) / per
	if nA < a { // spare agent slots: let the sessions list grow into them
		grow := (a - nA) * per
		if nS-s < grow {
			grow = nS - s
		}
		if grow > 0 {
			s += grow
			a = (avail - s) / per
		}
	}
	if a < 1 {
		a = 1
	}
	return layout{brandRows: brand, hostsTop: 1 + brand, hostsRows: hostsRows, spacesTop: 1 + brand + extra, spacesRows: s,
		agentsTop: 1 + brand + extra + s + 2, agentsRows: a, footerY: h - fr, footerRows: fr, perAgent: per}
}

// agentRows is the configured number of lines per agent row, clamped to 1..2.
func (m Model) agentRows() int {
	per := m.d.Cfg.Sidebar.AgentRows
	if per < 1 {
		per = 1
	}
	if per > 2 {
		per = 2
	}
	return per
}

// rowAt maps a screen row to (panel, index) for mouse clicks.
func (m Model) rowAt(y int) (int, int, bool) {
	lay := m.layout()
	if lay.hostsRows > 0 && y >= lay.hostsTop && y < lay.hostsTop+lay.hostsRows {
		i := y - lay.hostsTop + m.offset[panelHosts]
		return panelHosts, i, i < m.hostRowCount()
	}
	if y >= lay.spacesTop && y < lay.spacesTop+lay.spacesRows {
		i := y - lay.spacesTop + m.offset[panelSpaces]
		return panelSpaces, i, i < len(m.snap.Spaces)
	}
	per := lay.perAgent
	if per < 1 {
		per = 1
	}
	if y >= lay.agentsTop && y < lay.agentsTop+lay.agentsRows*per {
		i := (y-lay.agentsTop)/per + m.offset[panelAgents]
		return panelAgents, i, i < len(m.snap.Agents)
	}
	return 0, 0, false
}

func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	if m.help != nil {
		return m.help.View()
	}
	if m.vc != nil && m.vc.valid {
		return m.vc.s
	}
	var out string
	if m.isRail() {
		out = m.viewRail()
	} else {
		out = m.viewFull()
	}
	if m.vc != nil {
		m.vc.s, m.vc.valid = out, true
	}
	return out
}

func pad(s string, w int, base lipgloss.Style) string {
	if gap := w - ansi.StringWidth(s); gap > 0 {
		return s + base.Render(strings.Repeat(" ", gap))
	}
	return ansi.Truncate(s, w, "")
}

// joinLR puts left and right at the two ends of a w-wide line. When both do not fit, the
// right side (the lesser hint) goes and the left is cut, never overrun.
func joinLR(left, right string, w int) string {
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	if lw+rw+1 > w {
		return pad(ansi.Truncate(left, w, "…"), w, lipgloss.NewStyle())
	}
	return left + strings.Repeat(" ", w-lw-rw) + right
}

// wrapWords breaks plain text into lines of at most w cells at spaces (a longer word is cut),
// at most maxLines of them: what does not fit ends the last line with an ellipsis.
func wrapWords(s string, w, maxLines int) []string {
	if w < 1 {
		w = 1
	}
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		for ansi.StringWidth(word) > w { // a word wider than the line: hard cut
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			head := ansi.Truncate(word, w, "")
			lines = append(lines, head)
			word = strings.TrimPrefix(word, head)
		}
		switch {
		case cur == "":
			cur = word
		case ansi.StringWidth(cur)+1+ansi.StringWidth(word) <= w:
			cur += " " + word
		default:
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if maxLines > 0 && len(lines) > maxLines {
		rest := strings.Join(lines[maxLines-1:], " ")
		lines = append(lines[:maxLines-1], ansi.Truncate(rest, w, "…"))
	}
	return lines
}

func (m Model) viewFull() string {
	t, w, lay := m.theme, m.width, m.layout()
	hdr := lipgloss.NewStyle().Foreground(t.Purple).Bold(true)
	dim := lipgloss.NewStyle().Foreground(t.Comment)
	blank := strings.Repeat(" ", w)

	lines := make([]string, 0, m.height)
	mark := m.linkMark() // the relay link: on the brand line, else on the first header
	if lay.brandRows > 0 {
		lines = append(lines, joinLR(m.brandWordmark(), mark, w))
		mark = ""
	}
	sessions := "sessions"
	if lay.hostsRows > 0 {
		more := m.hiddenRows(panelHosts, m.hostRowCount(), lay.hostsRows, func(i int) bool {
			if host, _ := m.hostAt(i); host != "" {
				return m.remotes[host].snap.Unseen > 0
			}
			return m.local.Unseen > 0
		})
		lines = append(lines, joinLR(hdr.Render("servers"), joinHints(more, mark), w))
		mark = ""
		for r := 0; r < lay.hostsRows; r++ {
			if i := m.offset[panelHosts] + r; i < m.hostRowCount() {
				lines = append(lines, m.hostRow(i, w))
			} else {
				lines = append(lines, blank)
			}
		}
		lines = append(lines, blank)
		sessions = "sessions · " + hostLabel(m.front)
	}
	more := m.hiddenRows(panelSpaces, len(m.snap.Spaces), lay.spacesRows, func(i int) bool {
		s := m.snap.Spaces[i]
		return s.AgentCount > 0 && (s.Rollup == agent.Blocked || s.Rollup == agent.Done)
	})
	right := joinHints(more, mark)
	if room := w - ansi.StringWidth(right) - 1; right != "" && room >= 8 { // a long host name gives way
		sessions = ansi.Truncate(sessions, room, "…")
	}
	lines = append(lines, joinLR(hdr.Render(sessions), right, w))
	for r := 0; r < lay.spacesRows; r++ {
		if i := m.offset[panelSpaces] + r; i < len(m.snap.Spaces) {
			lines = append(lines, m.spaceRow(i, w))
		} else {
			lines = append(lines, blank)
		}
	}
	lines = append(lines, blank)
	title := hdr.Render("agents")
	if m.snap.Unseen > 0 {
		title += " " + lipgloss.NewStyle().Foreground(t.Orange).Render(fmt.Sprintf("· %d", m.snap.Unseen))
	}
	order := "" // the stable order needs no word; the priority one says so, rows move
	if m.d.Cfg.Sidebar.AgentOrder == "priority" {
		order = "priority"
	}
	hidden := m.hiddenRows(panelAgents, len(m.snap.Agents), lay.agentsRows, func(i int) bool {
		return m.snap.Agents[i].State == agent.Blocked || m.snap.Agents[i].Unseen > 0
	})
	if order != "" {
		order = dim.Render(order)
	}
	lines = append(lines, joinLR(title, joinHints(order, hidden), w))
	for r := 0; r < lay.agentsRows; r++ {
		if i := m.offset[panelAgents] + r; i < len(m.snap.Agents) {
			lines = append(lines, m.agentRow(i, w, lay.perAgent)...)
		} else {
			for k := 0; k < lay.perAgent; k++ {
				lines = append(lines, blank)
			}
		}
	}
	foot := m.footerLines(w)
	if len(foot) > m.height { // a pane a line or two high: the end of the footer is all there is
		foot = foot[len(foot)-m.height:]
	}
	for len(lines) < m.height-len(foot) {
		lines = append(lines, blank)
	}
	if len(lines) > m.height-len(foot) {
		lines = lines[:m.height-len(foot)]
	}
	lines = append(lines, foot...)
	return strings.Join(lines, "\n")
}

// rowFrame is a row's background and first cell: while the sidebar has the keyboard, the
// selected row is a full-width bar with a pink › in front, so the cursor is never in doubt;
// otherwise the cell is blank and only the current row keeps its quiet background.
// rowFrame is a row's background and gutter: the keyboard cursor › (pink) when the sidebar has
// the keyboard and the row is selected, else ▶ on the row of the pane in front (the session
// and the agent you are on), else a space.
func (m Model) rowFrame(sel, current bool) (lipgloss.Style, string) {
	t := m.theme
	base := lipgloss.NewStyle()
	if current || (sel && m.focused) {
		base = base.Background(t.CurrentLine)
	}
	if sel && m.focused {
		return base, base.Foreground(t.Pink).Bold(true).Render("›")
	}
	if current {
		return base, base.Foreground(t.Purple).Bold(true).Render("▶")
	}
	return base, base.Render(" ")
}

func (m Model) spaceRow(i, w int) string {
	t := m.theme
	s := m.snap.Spaces[i]
	sel := m.panel == panelSpaces && m.cursor[panelSpaces] == i
	base, lead := m.rowFrame(sel, s.Current)
	glyph, col := m.sessionGlyph(s)
	nameStyle := base.Foreground(t.FG)
	if sel && m.focused {
		nameStyle = nameStyle.Foreground(t.Pink).Bold(true)
	} else if s.Current {
		nameStyle = nameStyle.Bold(true)
	}
	branch := ""
	if m.d.Cfg.Sidebar.ShowBranch {
		branch = s.Branch
	}
	avail := w - 3
	bw := 0
	if branch != "" {
		if max := avail / 2; ansi.StringWidth(branch) > max {
			branch = ansi.Truncate(branch, max, "…")
		}
		bw = ansi.StringWidth(branch) + 1
		if avail-bw < 6 {
			branch, bw = "", 0
		}
	}
	name := ansi.Truncate(s.SessionName, avail-bw, "…")
	gap := avail - bw - ansi.StringWidth(name)
	if gap < 0 {
		gap = 0
	}
	row := lead + base.Foreground(t.On(base, col)).Render(glyph) + base.Render(" ") +
		nameStyle.Render(name) + base.Render(strings.Repeat(" ", gap))
	if branch != "" {
		row += base.Render(" ") + base.Foreground(t.On(base, t.Comment)).Render(branch)
	}
	return pad(row, w, base)
}

// sessionGlyph is a session's state glyph and its colour: its agents' most urgent state, still
// and grey while its host is lost.
func (m Model) sessionGlyph(s agent.Space) (string, lipgloss.Color) {
	t := m.theme
	switch v := m.remotes[s.Host]; {
	case s.AgentCount == 0:
		return "○", t.Comment
	case s.Host != "" && !v.lostAt.IsZero():
		return t.Glyph(s.Rollup, 0), t.Comment
	}
	return t.Glyph(s.Rollup, m.frame), t.StateColor(s.Rollup)
}

// agentGlyph is an agent's state glyph and its colour; a stale one stands still and grey.
func (m Model) agentGlyph(a agent.Agent) (string, lipgloss.Color) {
	if a.Stale {
		return m.theme.Glyph(a.State, 0), m.theme.Comment
	}
	return m.theme.Glyph(a.State, m.frame), m.theme.StateColor(a.State)
}

func (m Model) agentRight(a agent.Agent) (string, lipgloss.Color) {
	t := m.theme
	if a.Stale { // the glyph still says what it did when its host was lost
		return "stale", t.Comment
	}
	now := time.Now()
	switch a.State {
	case agent.Working:
		el := elapsed(a.TurnStarted, now)
		if el == "" {
			el = elapsed(a.StateSince, now)
		}
		if a.CurrentTool != "" {
			return a.CurrentTool + " " + el, t.Working
		}
		return el, t.Working
	case agent.Blocked:
		r := a.Reason
		if r == "" {
			r = "input"
		}
		return strings.Replace(r, "permission:", "perm:", 1), t.Blocked
	case agent.Done:
		s := "done"
		if a.Unseen > 0 {
			s += fmt.Sprintf(" · %d", a.Unseen)
		}
		return s, t.Done
	case agent.Idle:
		return a.Kind, t.Comment
	case agent.Paused: // the background work it waits for, as Claude listed it: "shell", "2 agents"
		return "bg " + a.CurrentTool, t.Comment // short: the column is narrow
	}
	return a.Kind + " ?", t.Comment
}

// agentRow renders one agent as per lines: state glyph + project label + state detail, and
// (per == 2) a dim "kind · title" line, like herdr's workspace/agent rows.
func (m Model) agentRow(i, w, per int) []string {
	t := m.theme
	a := m.snap.Agents[i]
	sel := m.panel == panelAgents && m.cursor[panelAgents] == i
	focused := a.PaneID != "" && a.PaneID == m.snap.Focus.PaneID && a.Host == m.snap.Focus.Host
	base, lead := m.rowFrame(sel, focused)
	label := a.Name
	if label == "" {
		label = a.SessionName
	}
	if !a.HasHooks {
		label = "~" + label
	}
	if a.Host != "" && per < 2 { // one line per agent: the host goes in front of the label
		label = a.Host + "/" + label
	}
	right, rcol := m.agentRight(a)
	if per > 1 { // the kind moves to the second line
		switch a.State {
		case agent.Idle:
			right = ""
		case agent.Unknown:
			right = "?"
		}
	}
	avail := w - 3
	rw := 0
	if right != "" {
		if max := avail / 2; ansi.StringWidth(right) > max {
			right = ansi.Truncate(right, max, "…")
		}
		rw = ansi.StringWidth(right) + 1
		if avail-rw < 6 {
			right, rw = "", 0
		}
	}
	label = ansi.Truncate(label, avail-rw, "…")
	gap := avail - rw - ansi.StringWidth(label)
	if gap < 0 {
		gap = 0
	}
	nameStyle := base.Foreground(t.FG)
	if a.Stale {
		nameStyle = base.Foreground(t.On(base, t.Comment))
	}
	if focused { // the agent you are on
		nameStyle = nameStyle.Bold(true)
	}
	if sel && m.focused {
		nameStyle = nameStyle.Foreground(t.Pink).Bold(true)
	}
	glyph, gcol := m.agentGlyph(a)
	row := lead + base.Foreground(t.On(base, gcol)).Render(glyph) + base.Render(" ") +
		nameStyle.Render(label) + base.Render(strings.Repeat(" ", gap))
	if right != "" {
		row += base.Render(" ") + base.Foreground(t.On(base, rcol)).Render(right)
	}
	if per < 2 {
		return []string{pad(row, w, base)}
	}
	sub := a.Kind
	if a.Host != "" {
		sub = a.Host + " · " + sub
	}
	if a.Title != "" && !strings.EqualFold(a.Title, a.Name) && !genericTitle(a.Title) {
		sub += " · " + a.Title
	}
	sub = ansi.Truncate(sub, w-3, "…")
	line2 := base.Render("   ") + base.Foreground(t.On(base, t.Comment)).Render(sub)
	return []string{pad(row, w, base), pad(line2, w, base)}
}

// genericTitle reports the placeholder titles agents show before they name a session.
func genericTitle(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "claude code", "claude", "copilot", "copilot cli", "github copilot":
		return true
	}
	return false
}

// footerMsgRows is how many lines a footer message (an error, a warning) may take.
const footerMsgRows = 3

// footerMessage is what the footer has to say and its colour: why the last action failed, the
// poll's error, else the first warning and how many more there are (the help lists them).
func (m Model) footerMessage() (string, lipgloss.Color) {
	switch {
	case m.actionErr != "":
		return m.actionErr, m.theme.Red
	case m.errText != "":
		return m.errText, m.theme.Red
	case len(m.snap.Warnings) > 0:
		msg := m.snap.Warnings[0]
		if n := len(m.snap.Warnings) - 1; n > 0 {
			msg += fmt.Sprintf(" (+%d)", n)
		}
		return msg, m.theme.Orange
	}
	return "", m.theme.Orange
}

// hiddenRows says how many rows of a panel are scrolled out above and below its rows visible
// ones, orange where one of them waits for you: "+2 ↑ +3 ↓", "" when all are in view.
func (m Model) hiddenRows(panel, n, rows int, waits func(i int) bool) string {
	var parts []string
	side := func(from, to int, arrow string) {
		if to <= from {
			return
		}
		col := m.theme.Comment
		for i := from; i < to; i++ {
			if waits(i) {
				col = m.theme.Orange
			}
		}
		parts = append(parts, lipgloss.NewStyle().Foreground(col).Render(fmt.Sprintf("+%d %s", to-from, arrow)))
	}
	top := m.offset[panel]
	side(0, min(top, n), "↑")
	side(top+rows, n, "↓")
	return strings.Join(parts, " ")
}

// joinHints puts the right-hand parts of a header together, the empty ones left out.
func joinHints(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// footerLines is the bottom of the panel: a message when there is one (an error, else the
// first warning), wrapped over up to footerMsgRows lines instead of cut off, a blank line, and
// the status line, always: the keys that work here, or why they do not. A short panel drops
// the blank line, a very short one keeps a single line and shows the message alone.
func (m Model) footerLines(w int) []string {
	t := m.theme
	plain, dim := lipgloss.NewStyle(), lipgloss.NewStyle().Foreground(t.Comment)
	msg, colour := m.footerMessage()
	pink := lipgloss.NewStyle().Foreground(t.Pink)
	var status []string
	one := func(s string, style lipgloss.Style) { // a note; wrapped like the hints when it is too long
		for _, l := range wrapWords(s, w, 2) {
			status = append(status, pad(style.Render(l), w, plain))
		}
	}
	switch {
	case m.renaming:
		one("name: "+m.renameText+"▏", pink)
	case m.confirmRemove != "":
		one("remove "+m.confirmRemove+"? y/n", pink)
	case !m.focused: // keys go to the work pane until the sidebar is clicked or `prefix g` is pressed
		one("click or prefix g to focus", dim)
	case m.prefixPending:
		one(m.prefixTmux+" …", pink)
	case m.panel == panelHosts && m.multiHost():
		status = hintLines("⏎ front · c d r m x i I", "? help", w, dim)
	default:
		status = hintLines("j/k ⏎ ⇥ 1-9", "esc · ? help", w, dim)
	}
	if msg == "" {
		return status
	}
	style := lipgloss.NewStyle().Foreground(colour)
	if m.height < 10 { // no room for two footers: the message matters more
		return []string{pad(style.Render(ansi.Truncate(msg, w, "…")), w, plain)}
	}
	var lines []string
	for _, l := range wrapWords(msg, w, footerMsgRows) {
		lines = append(lines, pad(style.Render(l), w, plain))
	}
	if m.height >= 16 { // air between the message and the keys
		lines = append(lines, strings.Repeat(" ", w))
	}
	return append(lines, status...)
}

// hintLines lays the key hints out: left and right at the two ends of one line when they fit,
// else left wrapped over lines of its own with right on the last one it shares, or on a line of
// its own, right-aligned. Nothing is cut short of a panel narrower than a word.
func hintLines(left, right string, w int, style lipgloss.Style) []string {
	if ansi.StringWidth(left)+1+ansi.StringWidth(right) <= w {
		return []string{joinLR(style.Render(left), style.Render(right), w)}
	}
	plain := lipgloss.NewStyle()
	parts := wrapWords(left, w, 2)
	var out []string
	for i, l := range parts {
		if i == len(parts)-1 && ansi.StringWidth(l)+1+ansi.StringWidth(right) <= w {
			return append(out, joinLR(style.Render(l), style.Render(right), w))
		}
		out = append(out, pad(style.Render(l), w, plain))
	}
	r := ansi.Truncate(right, w, "…")
	return append(out, strings.Repeat(" ", w-ansi.StringWidth(r))+style.Render(r))
}

// railSeparator is the line between the sessions and the agents; a "!" at its end stands for
// the message the wide footer shows, red for an error, orange for a warning.
func (m Model) railSeparator() string {
	t, w := m.theme, m.width
	dim := lipgloss.NewStyle().Foreground(t.Comment)
	if msg, col := m.footerMessage(); msg != "" && w > 1 {
		return dim.Render(strings.Repeat("─", w-1)) + lipgloss.NewStyle().Foreground(col).Bold(true).Render("!")
	}
	return dim.Render(strings.Repeat("─", w))
}

func (m Model) viewRail() string {
	t, w, lay := m.theme, m.width, m.layout()
	plain := lipgloss.NewStyle()
	dim := lipgloss.NewStyle().Foreground(t.Comment)
	cursor := lipgloss.NewStyle().Foreground(t.Pink).Bold(true)
	if !m.focused { // keys are not arriving here: keep the position visible, but quietly
		cursor = lipgloss.NewStyle().Foreground(t.Comment)
	}
	lines := make([]string, 0, m.height)
	// marker shows the keyboard cursor of the active panel: "›" on the selected row.
	marker := func(sel bool, base lipgloss.Style) string {
		if sel {
			return cursor.Background(base.GetBackground()).Render("›")
		}
		return base.Render(" ")
	}
	overflow := func(n int) string { return pad(dim.Render(fmt.Sprintf("+%d", n)), w, plain) }
	if lay.brandRows > 0 {
		for _, l := range m.brandRail() {
			lines = append(lines, pad(l, w, plain))
		}
	}
	if lay.hostsRows > 0 { // "›lo ◐": cursor, two letters, the host's state glyph
		abbr := m.hostAbbrevs()
		for r := 0; r < lay.hostsRows; r++ {
			i := m.offset[panelHosts] + r
			if i >= m.hostRowCount() {
				lines = append(lines, strings.Repeat(" ", w))
				continue
			}
			host, _ := m.hostAt(i)
			_, glyph, col, _, _ := m.hostRowParts(i)
			sel := m.panel == panelHosts && m.cursor[panelHosts] == i
			base := lipgloss.NewStyle()
			if host == m.front {
				base = base.Background(t.CurrentLine)
			}
			name := base.Foreground(t.FG).Bold(sel)
			if col == t.Red {
				name = base.Foreground(t.Red).Bold(sel)
			}
			lines = append(lines, pad(marker(sel, base)+name.Render(abbr[i])+base.Render(" ")+base.Foreground(t.On(base, col)).Render(glyph), w, base))
		}
		lines = append(lines, dim.Render(strings.Repeat("─", w)))
	}

	for r := 0; r < lay.spacesRows; r++ {
		i := m.offset[panelSpaces] + r
		if i >= len(m.snap.Spaces) {
			lines = append(lines, strings.Repeat(" ", w))
			continue
		}
		s := m.snap.Spaces[i]
		sel := m.panel == panelSpaces && m.cursor[panelSpaces] == i
		hidden := len(m.snap.Spaces) - (m.offset[panelSpaces] + lay.spacesRows)
		if r == lay.spacesRows-1 && hidden > 0 && !sel {
			lines = append(lines, overflow(hidden+1))
			continue
		}
		base := lipgloss.NewStyle()
		if s.Current {
			base = base.Background(t.CurrentLine)
		}
		glyph, col := m.sessionGlyph(s) // in the column of the agents' glyphs
		ink := base.Foreground(t.On(base, col)).Bold(sel)
		lines = append(lines, pad(marker(sel, base)+base.Render(" ")+ink.Render(circled(i+1)+" "+glyph), w, base))
	}
	lines = append(lines, m.railSeparator())
	for r := 0; r < lay.agentsRows; r++ {
		i := m.offset[panelAgents] + r
		if i >= len(m.snap.Agents) {
			lines = append(lines, strings.Repeat(" ", w))
			continue
		}
		a := m.snap.Agents[i]
		sel := m.panel == panelAgents && m.cursor[panelAgents] == i
		hidden := len(m.snap.Agents) - (m.offset[panelAgents] + lay.agentsRows)
		if r == lay.agentsRows-1 && hidden > 0 && !sel {
			lines = append(lines, overflow(hidden+1))
			continue
		}
		base := lipgloss.NewStyle()
		cur := a.PaneID != "" && a.PaneID == m.snap.Focus.PaneID && a.Host == m.snap.Focus.Host
		if cur {
			base = base.Background(t.CurrentLine)
		}
		mark := ""
		if a.Unseen > 0 {
			mark = base.Foreground(t.Orange).Render("•")
		}
		glyph, gcol := m.agentGlyph(a)
		if a.Stale {
			mark = base.Foreground(t.On(base, t.Comment)).Render("?")
		}
		// like herdr's collapsed rail: cursor (or ▶ on the agent you are on), the agent index in
		// its state colour, the status glyph
		lead := marker(sel, base) // the rail shows its cursor whenever a row is selected
		if cur && !sel {
			lead = base.Foreground(t.Purple).Bold(true).Render("▶")
		}
		col := base.Foreground(t.On(base, gcol)).Bold(sel)
		lines = append(lines, pad(lead+col.Render(fmt.Sprintf("%2d ", i+1))+col.Render(glyph)+mark, w, base))
	}
	for len(lines) < m.height {
		lines = append(lines, strings.Repeat(" ", w))
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}
