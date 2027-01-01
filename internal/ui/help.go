package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/w4jnl/flok/internal/keys"
)

// helpRow is one rendered line of the keybinds overlay: a section header or a binding.
type helpRow struct {
	header  bool
	section string
	key     string
	label   string
}

// HelpModel is the herdr-style keybinds overlay, used standalone in a tmux popup and embedded
// in the sidebar.
type HelpModel struct {
	theme      Theme
	rows       []helpRow
	filter     string
	filtering  bool
	offset     int
	width      int
	height     int
	standalone bool
	closed     bool
	title      string // "keybinds", or what else is shown ("host beta")
}

type helpClosedMsg struct{}

func NewHelp(theme Theme, sections []keys.Section, standalone bool) HelpModel {
	return HelpModel{theme: theme, rows: helpRows(sections), standalone: standalone, title: "keybinds"}
}

func helpRows(sections []keys.Section) []helpRow {
	var rows []helpRow
	for _, s := range sections {
		rows = append(rows, helpRow{header: true, section: s.Name})
		for _, b := range s.Bindings {
			key := b.Key
			if b.Repeat {
				key += " (repeat)"
			}
			rows = append(rows, helpRow{section: s.Name, key: key, label: b.Label})
		}
	}
	return rows
}

// Init runs in a help of its own process only (the popup): the sidebar's messages are asked for.
func (m HelpModel) Init() tea.Cmd { return loadMessages }

// visible applies the filter, keeping headers that still have rows.
func (m HelpModel) visible() []helpRow {
	if m.filter == "" {
		return m.rows
	}
	q := strings.ToLower(m.filter)
	var out []helpRow
	var pending *helpRow
	for i := range m.rows {
		r := m.rows[i]
		if r.header {
			pending = &m.rows[i]
			continue
		}
		if strings.Contains(strings.ToLower(r.key), q) || strings.Contains(strings.ToLower(r.label), q) ||
			strings.Contains(strings.ToLower(r.section), q) {
			if pending != nil {
				out = append(out, *pending)
				pending = nil
			}
			out = append(out, r)
		}
	}
	return out
}

func (m HelpModel) bodyHeight() int {
	h := m.height - 3 // title, hint, footer
	if h < 1 {
		h = 1
	}
	return h
}

func (m HelpModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case helpMessagesMsg:
		m.rows = append(helpRows(withMessages(nil, msg)), m.rows...)
	case tea.MouseMsg:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.offset -= 3
		case tea.MouseButtonWheelDown:
			m.offset += 3
		}
	case tea.KeyMsg:
		// Characters that arrive in one read (fast typing, send-keys, paste) come as a single
		// multi-rune message; handle them one by one so "/kill" works like "/", "k", "i", ...
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
			var model tea.Model = m
			var cmd tea.Cmd
			for _, r := range msg.Runes {
				model, cmd = model.(HelpModel).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
				if cmd != nil {
					return model, cmd
				}
			}
			return model, nil
		}
		k := msg.String()
		if m.filtering {
			switch k {
			case "esc":
				m.filter, m.filtering = "", false
			case "enter":
				m.filtering = false
			case "backspace":
				if r := []rune(m.filter); len(r) > 0 {
					m.filter = string(r[:len(r)-1])
				}
			case "ctrl+c":
				return m.close()
			default:
				if len(msg.Runes) > 0 && msg.Type == tea.KeyRunes {
					m.filter += string(msg.Runes)
				}
			}
			m.offset = 0
			return m, nil
		}
		switch k {
		case "esc", "q", "enter", "ctrl+c", "?":
			if k == "esc" && m.filter != "" {
				m.filter = ""
				return m, nil
			}
			return m.close()
		case "/":
			m.filtering = true
		case "j", "down":
			m.offset++
		case "k", "up":
			m.offset--
		case "pgdown", "ctrl+d", " ":
			m.offset += m.bodyHeight()
		case "pgup", "ctrl+u":
			m.offset -= m.bodyHeight()
		case "g", "home":
			m.offset = 0
		case "G", "end":
			m.offset = 1 << 30
		}
	}
	m.clamp()
	return m, nil
}

func (m *HelpModel) clamp() {
	max := len(m.content()) - m.bodyHeight()
	if m.offset > max {
		m.offset = max
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m HelpModel) close() (tea.Model, tea.Cmd) {
	m.closed = true
	if m.standalone {
		return m, tea.Quit
	}
	return m, func() tea.Msg { return helpClosedMsg{} }
}

func (m HelpModel) View() string {
	if m.width == 0 {
		return ""
	}
	t, w := m.theme, m.width
	plain := lipgloss.NewStyle()
	dim := lipgloss.NewStyle().Foreground(t.CommentText)
	title := lipgloss.NewStyle().Foreground(t.FG).Bold(true).Render(m.title)
	badge := lipgloss.NewStyle().Foreground(t.BG).Background(t.Purple).Bold(true).Render(" esc close ")
	lines := []string{joinLR(title, badge, w)}
	if m.filtering || m.filter != "" {
		cur := ""
		if m.filtering {
			cur = "▏"
		}
		lines = append(lines, pad(dim.Render("search: ")+lipgloss.NewStyle().Foreground(t.FG).Render(m.filter+cur), w, plain))
	} else {
		lines = append(lines, pad(dim.Render("press / to filter by command or shortcut"), w, plain))
	}
	body := m.bodyHeight()
	content := m.content()
	for i := m.offset; i < len(content) && len(lines) < body+2; i++ {
		lines = append(lines, content[i])
	}
	for len(lines) < body+2 {
		lines = append(lines, strings.Repeat(" ", w))
	}
	footer := dim.Render("search ") + lipgloss.NewStyle().Foreground(t.Cyan).Render("/") + dim.Render(" · scroll ") +
		lipgloss.NewStyle().Foreground(t.FG).Render("j/k/↑↓/pgup/pgdn") + dim.Render(" · close ") +
		lipgloss.NewStyle().Foreground(t.FG).Render("esc/enter")
	lines = append(lines, pad(ansi.Truncate(footer, w, ""), w, plain))
	if len(lines) > m.height { // a pane of a few lines
		lines = lines[:max(1, m.height)]
	}
	return strings.Join(lines, "\n")
}

// content is the body, one entry per line on screen: headers, and bindings with their key in a
// column and the label wrapped next to it, or below it where the pane is too narrow for both.
// Scrolling counts these lines, so the last one can always be reached.
func (m HelpModel) content() []string {
	t, w := m.theme, m.width
	plain := lipgloss.NewStyle()
	rows := m.visible()
	keyW := 10
	for _, r := range rows {
		if !r.header && ansi.StringWidth(r.key) > keyW {
			keyW = ansi.StringWidth(r.key)
		}
	}
	if keyW > 30 {
		keyW = 30
	}
	stacked := w < keyW+22
	labelW, labelStyle := w-keyW-2, lipgloss.NewStyle().Foreground(t.FG)
	if stacked {
		labelW, labelStyle = w-2, lipgloss.NewStyle().Foreground(t.CommentText)
	}
	var out []string
	for _, r := range rows {
		if r.header {
			out = append(out, pad(lipgloss.NewStyle().Foreground(t.Purple).Bold(true).Render(r.section), w, plain))
			continue
		}
		keyText := ansi.Truncate(r.key, min(keyW, w), "…")
		key := lipgloss.NewStyle().Foreground(t.Pink).Bold(true).Render(keyText)
		label := wrapWords(r.label, labelW, 0)
		if stacked {
			out = append(out, pad(key, w, plain))
			for _, l := range label {
				out = append(out, pad("  "+labelStyle.Render(l), w, plain))
			}
			continue
		}
		if len(label) == 0 {
			label = []string{""}
		}
		for i, l := range label {
			left, gap := "", keyW+2
			if i == 0 {
				left, gap = key, keyW+2-ansi.StringWidth(keyText)
			}
			out = append(out, pad(left+strings.Repeat(" ", gap)+labelStyle.Render(l), w, plain))
		}
	}
	return out
}

// Dump renders the sections as plain text (for `keys --print` and tests).
func Dump(sections []keys.Section, filter string) string {
	m := NewHelp(Theme{}, sections, true)
	m.filter = filter
	var b strings.Builder
	for _, r := range m.visible() {
		if r.header {
			b.WriteString("\n" + r.section + "\n")
			continue
		}
		b.WriteString("  " + r.key + strings.Repeat(" ", max(1, 26-ansi.StringWidth(r.key))) + r.label + "\n")
	}
	return b.String()
}

// WithSidebarSections slots the sidebar's own key sections into a help: after the flok
// bindings (the leading flok sections, when tmux has any), before the tmux tables.
func WithSidebarSections(secs []keys.Section, multiHost bool) []keys.Section {
	side := append(SidebarKeySections(multiHost), SymbolSection())
	n := 0
	for n < len(secs) && strings.HasPrefix(secs[n].Name, keys.FlokSection) {
		n++
	}
	out := append([]keys.Section{}, secs[:n]...)
	out = append(out, side...)
	return append(out, secs[n:]...)
}

// SymbolSection explains the signs the sidebar uses.
func SymbolSection() keys.Section {
	row := func(k, l string) keys.Binding { return keys.Binding{Key: k, Label: l} }
	return keys.Section{Name: "symbols", Bindings: []keys.Binding{
		row(strings.Join(spinnerFrames, ""), "working"),
		row("●", "waits for you: a permission, a question"),
		row("✓", "done, not looked at yet"),
		row("○", "idle"),
		row("◍", "answered, background work still runs"),
		row("◌", "no state known yet; a host: connecting"),
		row("✗", "a host out of reach (the row says why)"),
		row("stale · ?", "as last seen: the host is not connected right now"),
		row("▶", "the server, session and agent in front of you"),
		row("›", "the cursor"),
		row("~", "before a name: no hooks, read from the screen (flok install)"),
		row("•", "on the rail: something you have not seen"),
		row("!", "on the rail: a message, widen the sidebar to read it"),
		row("+N ↑ ↓", "rows scrolled out of view, orange when one waits for you"),
		row("⇄ · –", "the relay link (the phone): connected, away or refused by colour · switched off"),
	}}
}

// SidebarKeySections describes the sidebar's own keys for the help overlay (the rest of it
// lists the tmux bindings); the servers section appears with remote hosts.
func SidebarKeySections(multiHost bool) []keys.Section {
	row := func(k, l string) keys.Binding { return keys.Binding{Key: k, Label: l} }
	secs := []keys.Section{{Name: "sidebar", Bindings: []keys.Binding{
		row("j / k", "move the cursor"),
		row("Tab / Shift-Tab", "next / previous panel"),
		row("Enter", "open the row and hand the keyboard to the work pane"),
		row("1-9 · ! @ # …", "agent N · session N"),
		row("g / G", "first / last row"),
		row("n", "name the agent row (Enter saves; an empty name restores its directory)"),
		row("v", "session log of the agent row: your prompts with times, the answers in a line"),
		row("r", "refresh"),
		row("Esc / q", "keyboard back to the work pane"),
	}}}
	if multiHost {
		secs = append(secs, keys.Section{Name: "sidebar · servers", Bindings: []keys.Binding{
			row("Enter", "bring the host's work pane to the front"),
			row("Space", "the same, the keyboard stays in the sidebar"),
			row("c / d", "connect / disconnect (persisted: off until c)"),
			row("r", "reconnect now"),
			row("m", "flip the mode: full ↔ plain"),
			row("x", "remove the host (asks y/n)"),
			row("i", "host details"),
			row("I", "install or upgrade flok on the host from here (a popup shows it)"),
			row("p", "pair a phone: a popup shows the code and its QR (flok phone pair)"),
		}})
	}
	return secs
}
