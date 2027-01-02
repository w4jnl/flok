package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/sessionlog"
)

// LogDeps is what `flok log` hands its view: whose log it is and how to ask for it, here or on
// a host.
type LogDeps struct {
	Name  string // the agent's, with its host
	Every time.Duration
	Read  func(ctx context.Context, q sessionlog.Query) (sessionlog.Answer, error)
	Copy  func(text string) error
	Show  func(ctx context.Context, pics []LogPicture) error // in a viewer of their own
	Now   func() time.Time
}

// LogPicture is a picture the agent sent, with its name.
type LogPicture struct {
	Name string
	feed.Picture
}

// LogModel is the session log: a row per prompt with the answer in a line, newest at the
// bottom, and one turn in full. It runs in a popup over the work pane and never touches the
// agent's own screen.
type LogModel struct {
	d     LogDeps
	theme Theme
	w, h  int

	ans     sessionlog.Answer // the last one: the agent's state, the tag
	turns   []feed.Turn
	more    bool
	loaded  bool
	older   bool // a page of older turns is on its way
	err     error
	said    string // the footer's word on the last key (copied)
	amiss   bool   // said tells of something that did not work
	opening bool   // pictures are on their way to the viewer
	frame   int
	cur     int // the turn under the cursor
	top     int // the first line shown
	filter  string
	editing bool // the filter is being typed

	detail  *feed.Detail
	asked   string // the cursor of the turn asked for in full
	dtop    int
	toolsOn bool // every tool line, instead of one line per run of them

	help bool // the keys and symbols, over whatever is shown
	htop int

	rev     int // counts the changes of turns
	wheeled int // lines the wheel turned since the last logWheelMsg, which is on its way when not 0
	laid    *logLaid
}

// logLaid keeps what was laid out. A session has hundreds of turns and a swipe over the
// trackpad sends hundreds of wheel events: laying all of it out for each once took so long that
// the events queued for minutes, with Esc behind them.
type logLaid struct {
	key   logKey
	lines []logLine

	detail  *feed.Detail
	dw      int
	toolsOn bool
	dlines  []string

	view   string
	viewed bool // view is what View would draw
}

// logKey is all the list's layout depends on. The cursor and the spinner are not in it: they
// change no line's place, and View draws their turns anew.
type logKey struct {
	w, h, rev   int
	filter      string
	more, older bool
	state       agent.State
	reason      string
	today       string
}

type logPageMsg struct {
	ans   sessionlog.Answer
	err   error
	older bool
}
type logDetailMsg struct {
	cursor string
	ans    sessionlog.Answer
	err    error
}
type logShownMsg struct {
	shown, total int
	err          error // the first picture's that is not among them
}
type logTickMsg struct{}
type logFrameMsg struct{}
type logWheelMsg struct{}

// logWheelEvery gathers the wheel's events into one move a frame.
const logWheelEvery = 16 * time.Millisecond

func NewLog(theme Theme, d LogDeps) LogModel {
	return LogModel{theme: theme, d: d, cur: -1, laid: &logLaid{}}
}

func (m LogModel) Init() tea.Cmd { return tea.Batch(m.ask(sessionlog.Query{}, false), logFrame()) }

func logFrame() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return logFrameMsg{} })
}

func (m LogModel) ask(q sessionlog.Query, older bool) tea.Cmd {
	read := m.d.Read
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ans, err := read(ctx, q)
		return logPageMsg{ans, err, older}
	}
}

func (m LogModel) askTurn(cursor string) tea.Cmd {
	read := m.d.Read
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ans, err := read(ctx, sessionlog.Query{Turn: cursor})
		return logDetailMsg{cursor, ans, err}
	}
}

func (m LogModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if e, ok := msg.(tea.MouseMsg); ok { // before anything that costs: they come by the hundred
		d := 0
		switch {
		case e.Button == tea.MouseButtonWheelUp:
			d = -3
		case e.Button == tea.MouseButtonWheelDown:
			d = 3
		case e.Action != tea.MouseActionPress:
			return m, nil
		}
		if d != 0 {
			if m.wheeled == 0 {
				cmd = tea.Tick(logWheelEvery, func(time.Time) tea.Msg { return logWheelMsg{} })
			}
			if m.wheeled += d; m.wheeled == 0 {
				m.wheeled = d // never 0 while the message is on its way
			}
			return m, cmd
		}
	}
	m.laid.viewed = false
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case logFrameMsg:
		m.frame++
		cmd = logFrame()
	case logTickMsg:
		return m, m.ask(sessionlog.Query{Tag: m.ans.Tag}, false)
	case logPageMsg:
		cmd = m.onPage(msg)
	case logWheelMsg:
		d := m.wheeled
		m.wheeled = 0
		cmd = m.wheel(d)
	case logDetailMsg:
		if msg.cursor != m.asked {
			return m, nil // another turn was asked for since
		}
		if m.err = msg.err; msg.err == nil && msg.ans.Detail != nil {
			m.detail = msg.ans.Detail
		} else if m.detail == nil {
			m.asked = ""
		}
	case logShownMsg:
		m.opening = false
		m.said, m.amiss = shownWord(msg)
	case tea.MouseMsg:
		switch {
		case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.asked == "" && !m.help:
			if i := m.turnAt(msg.Y); i >= 0 {
				m.cur = i
				cmd = m.open()
			}
		}
	case tea.KeyMsg:
		// fast typing and a paste come as one message of several runes: one by one
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 {
			var cmds []tea.Cmd
			for _, r := range msg.Runes {
				if c := m.key(string(r), []rune{r}); c != nil {
					cmds = append(cmds, c)
				}
			}
			cmd = tea.Batch(cmds...)
			break
		}
		cmd = m.key(msg.String(), msg.Runes)
	}
	m.clamp()
	return m, cmd
}

// onPage takes the newest turns (a refresh) or a page of older ones.
func (m *LogModel) onPage(msg logPageMsg) tea.Cmd {
	again := func(d time.Duration) tea.Cmd {
		return tea.Tick(d, func(time.Time) tea.Msg { return logTickMsg{} })
	}
	if msg.older {
		m.older = false
		if m.err = msg.err; msg.err != nil || msg.ans.Page == nil {
			m.more = m.more && msg.err != nil
			return nil
		}
		p := msg.ans.Page
		lines := len(m.lines())
		m.rev++
		m.turns = append(append([]feed.Turn(nil), p.Turns...), m.turns...)
		m.more = p.More && len(p.Turns) > 0
		m.cur += len(p.Turns)
		m.top += len(m.lines()) - lines // what is on screen stays where it is
		if m.filter != "" {
			return m.askOlder() // a filter looks through all of them
		}
		return nil
	}
	every := m.d.Every
	if m.err = msg.err; msg.err != nil {
		m.loaded = true
		return again(5 * every)
	}
	if msg.ans.Same {
		return again(every)
	}
	follow := m.cur < 0 || m.cur == len(m.turns)-1
	m.loaded, m.ans = true, msg.ans
	m.rev++
	p := msg.ans.Page
	m.ans.Page = nil
	if p == nil { // a note instead
		m.turns, m.more = nil, false
		return again(every)
	}
	at := -1
	if len(p.Turns) > 0 {
		for i := range m.turns {
			if m.turns[i].Cursor == p.Turns[0].Cursor {
				at = i
			}
		}
	}
	if at < 0 { // the first page, or so much is new that they do not meet
		m.turns, m.more = p.Turns, p.More
	} else {
		m.turns = append(m.turns[:at:at], p.Turns...)
	}
	if follow {
		m.cur = len(m.turns) - 1
		if m.asked == "" {
			m.show(m.cur)
		}
	}
	cmds := []tea.Cmd{again(every)}
	if n := len(m.turns); m.detail != nil && n > 0 && m.asked == m.turns[n-1].Cursor {
		cmds = append(cmds, m.askTurn(m.asked)) // the turn being read goes on
	}
	return tea.Batch(cmds...)
}

func (m *LogModel) askOlder() tea.Cmd {
	if !m.more || m.older || len(m.turns) == 0 {
		return nil
	}
	m.older = true
	return m.ask(sessionlog.Query{Before: m.turns[0].Cursor}, true)
}

func (m *LogModel) key(k string, runes []rune) tea.Cmd {
	m.said, m.amiss = "", false
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.editing {
		switch k {
		case "esc":
			m.filter, m.editing = "", false
			m.show(m.cur)
		case "enter":
			m.editing = false
		case "backspace":
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		default:
			if len(runes) > 0 {
				m.filter += oneLine(runes)
			}
		}
		m.nearest()
		if m.filter != "" {
			return m.askOlder()
		}
		return nil
	}
	page := max(1, m.body()-2)
	if m.help {
		switch k {
		case "esc", "q", "?", "enter":
			m.help = false
		case "j", "down":
			m.htop++
		case "k", "up":
			m.htop--
		case "pgdown", "ctrl+d", " ":
			m.htop += page
		case "pgup", "ctrl+u":
			m.htop -= page
		}
		return nil
	}
	if k == "?" {
		m.help, m.htop = true, 0
		return nil
	}
	if m.asked != "" {
		switch k {
		case "esc", "q", "h", "left", "backspace":
			m.detail, m.asked = nil, ""
			m.show(m.cur)
		case "j", "down":
			m.dtop++
		case "k", "up":
			m.dtop--
		case "pgdown", "ctrl+d", " ":
			m.dtop += page
		case "pgup", "ctrl+u":
			m.dtop -= page
		case "g", "home":
			m.dtop = 0
		case "G", "end":
			m.dtop = 1 << 30
		case "n", "p":
			was := m.cur
			m.move(map[string]int{"n": 1, "p": -1}[k])
			if m.cur != was {
				return m.open()
			}
		case "t":
			m.toolsOn = !m.toolsOn
		case "o":
			return m.pictures()
		case "y":
			if m.detail != nil {
				m.copy("the answer", answerText(m.detail.Items))
			}
		}
		return nil
	}
	switch k {
	case "esc", "q":
		if k == "esc" && m.filter != "" {
			m.filter = ""
			m.show(m.cur)
			return nil
		}
		return tea.Quit
	case "/":
		m.editing = true
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
		return m.nearTop()
	case "pgdown", "ctrl+d", " ":
		return m.page(page)
	case "pgup", "ctrl+u":
		return m.page(-page)
	case "g", "home":
		if s := m.shown(); len(s) > 0 {
			m.cur = s[0]
			m.show(m.cur)
		}
		m.top = 0
		return m.nearTop()
	case "G", "end":
		if s := m.shown(); len(s) > 0 {
			m.cur = s[len(s)-1]
			m.show(m.cur)
		}
	case "enter", "l", "right":
		return m.open()
	case "o":
		return m.pictures()
	case "y":
		if m.cur >= 0 && m.cur < len(m.turns) {
			var t []string
			for _, p := range m.turns[m.cur].Prompts {
				t = append(t, p.Text)
			}
			m.copy("the prompt", strings.Join(t, "\n\n"))
		}
	}
	return nil
}

func (m *LogModel) copy(what, text string) {
	if text == "" || m.d.Copy == nil {
		return
	}
	if err := m.d.Copy(text); err != nil {
		m.err = err
		return
	}
	m.said = "copied " + what
}

// pictures opens all the pictures of the turn under the cursor, or of the one being read, in a
// viewer: they are told apart there, by looking at them.
func (m *LogModel) pictures() tea.Cmd {
	if m.cur < 0 || m.cur >= len(m.turns) || m.d.Show == nil || m.opening {
		return nil
	}
	m.opening, m.said = true, "opening the pictures…"
	read, show, cursor := m.d.Read, m.d.Show, m.turns[m.cur].Cursor
	return func() tea.Msg {
		// each question has its own time: a host sends the pictures one by one
		ask := func(q sessionlog.Query) (sessionlog.Answer, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return read(ctx, q)
		}
		ans, err := ask(sessionlog.Query{Turn: cursor})
		if err != nil || ans.Detail == nil {
			return logShownMsg{err: err}
		}
		var out logShownMsg
		var pics []LogPicture
		for _, it := range ans.Detail.Items {
			for i, img := range it.Images {
				out.total++
				a, err := ask(sessionlog.Query{Item: it.ID, Index: i})
				if err == nil && a.Image == nil {
					err = errors.New("no picture in the answer")
				}
				if err != nil {
					if out.err == nil {
						out.err = err
					}
					continue
				}
				pics = append(pics, LogPicture{img.Name, *a.Image})
			}
		}
		out.total = max(out.total, ans.Detail.Turn.Images) // a very long turn leaves items out
		if len(pics) == 0 {
			return out
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := show(ctx, pics); err != nil {
			return logShownMsg{total: out.total, err: err}
		}
		out.shown = len(pics)
		return out
	}
}

// shownWord is what the footer says of it, and whether something is missing.
func shownWord(s logShownMsg) (string, bool) {
	why := ""
	if s.err != nil {
		why = s.err.Error()
	}
	switch {
	case s.shown == 0 && why != "":
		return why, true
	case s.total == 0:
		return "no pictures in this turn", true
	case s.shown == s.total:
		return "opened " + plural(s.shown, "picture"), false
	case why == "":
		why = "the turn is too long to read whole"
	}
	return fmt.Sprintf("opened %d of %s; %s", s.shown, plural(s.total, "picture"), why), true
}

// answerText is what the agent wrote in a turn, tools left out.
func answerText(items []feed.Item) string {
	var out []string
	for _, it := range items {
		if it.Kind == feed.KindText {
			out = append(out, it.Text)
		}
	}
	return strings.Join(out, "\n\n")
}

func (m *LogModel) open() tea.Cmd {
	if m.cur < 0 || m.cur >= len(m.turns) {
		return nil
	}
	m.detail, m.dtop = nil, 0
	m.asked = m.turns[m.cur].Cursor
	return m.askTurn(m.asked)
}

// nearTop asks for the turns before the loaded ones while there is still a page to go, so that
// scrolling up does not stop at them.
func (m *LogModel) nearTop() tea.Cmd {
	if s := m.shown(); len(s) > 0 && (m.cur <= s[0]+2 || m.top <= m.body()) {
		return m.askOlder()
	}
	return nil
}

// shown are the indexes of the turns the filter leaves.
func (m LogModel) shown() []int {
	q := strings.ToLower(m.filter)
	out := make([]int, 0, len(m.turns))
	for i, t := range m.turns {
		hit := q == "" || strings.Contains(strings.ToLower(t.Reply+"\n"+t.Later), q)
		for _, p := range t.Prompts {
			hit = hit || strings.Contains(strings.ToLower(p.From+"\n"+p.Text), q)
		}
		if hit {
			out = append(out, i)
		}
	}
	return out
}

// move steps the cursor over the turns shown.
func (m *LogModel) move(d int) {
	s := m.shown()
	for i, t := range s {
		if t == m.cur {
			m.cur = s[min(max(i+d, 0), len(s)-1)]
			m.show(m.cur)
			return
		}
	}
	m.nearest()
}

// nearest puts the cursor on a turn the filter leaves.
func (m *LogModel) nearest() {
	s := m.shown()
	if len(s) == 0 {
		return
	}
	best := s[len(s)-1]
	for _, t := range s {
		if t >= m.cur {
			best = t
			break
		}
	}
	m.cur = best
	m.show(best)
}

// page moves the list and its cursor by d lines; at either end the cursor goes on to the last
// turn there.
func (m *LogModel) page(d int) tea.Cmd {
	lines := m.lines()
	at := 0
	for i, l := range lines {
		if l.turn == m.cur {
			at = i
			break
		}
	}
	m.top += d
	m.clamp()
	to := min(max(at+d, 0), len(lines)-1)
	step := 1 // a line between turns: the turn after it, or before it at the end
	if d > 0 {
		step = -1
	}
	for _, s := range []int{step, -step} {
		for i := to; i >= 0 && i < len(lines); i += s {
			if lines[i].turn >= 0 {
				m.cur = lines[i].turn
				m.show(m.cur)
				return m.nearTop()
			}
		}
	}
	return nil
}

// wheel scrolls by lines; in the list the cursor comes along when its turn leaves the screen.
func (m *LogModel) wheel(d int) tea.Cmd {
	if m.help {
		m.htop += d
		return nil
	}
	if m.asked != "" {
		m.dtop += d
		return nil
	}
	m.top += d
	m.clamp()
	lines := m.lines()
	first, last := -1, -1
	for i := m.top; i < min(len(lines), m.top+m.body()); i++ {
		if t := lines[i].turn; t >= 0 {
			if first < 0 {
				first = t
			}
			last = t
		}
	}
	if first >= 0 {
		m.cur = min(max(m.cur, first), last)
		if d > 0 && m.top+m.body() >= len(lines) {
			m.cur = last // at the end: follow again
		}
	}
	return m.nearTop()
}

// show scrolls so that turn i is on screen, whole when it fits.
func (m *LogModel) show(i int) {
	if m.h == 0 {
		return
	}
	lines := m.lines()
	first, last := -1, -1
	for n, l := range lines {
		if l.turn == i {
			if first < 0 {
				first = n
			}
			last = n
		}
	}
	if first < 0 {
		return
	}
	if first > 0 && lines[first-1].turn < 0 {
		first-- // the day it is under
	}
	if last >= m.top+m.body() {
		m.top = last - m.body() + 1
	}
	if first < m.top {
		m.top = first
	}
}

func (m LogModel) body() int { return max(1, m.h-3) } // the title, and the footer with a line above it

func (m *LogModel) clamp() {
	m.top = max(0, min(m.top, len(m.lines())-m.body()))
	if m.asked != "" {
		m.dtop = max(0, min(m.dtop, len(m.detailLines())-m.body()))
	}
	if m.help {
		m.htop = max(0, min(m.htop, len(m.helpLines())-m.body()))
	}
}

func (m LogModel) turnAt(y int) int {
	lines := m.lines()
	if i := m.top + y - 1; y >= 1 && y <= m.body() && i < len(lines) {
		return lines[i].turn
	}
	return -1
}

// logLine is one line on screen and the turn it belongs to, -1 for none.
type logLine struct {
	text string
	turn int
}

const logGutter = 9 // "› 14:02  "

func day(t, now time.Time) string {
	y, m, d := t.Date()
	if ny, nm, nd := now.Date(); y == ny && m == nm && d == nd {
		return "today"
	} else if y != ny {
		return t.Format("Mon 2 January 2006")
	}
	return t.Format("Mon 2 January")
}

// took is a duration in the fewest words: "40s", "6m", "1h 27m".
func took(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

func (m LogModel) style(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (m LogModel) rule(text string) string {
	return m.style(m.theme.CommentText).Render(ansi.Truncate("  ── "+text+" "+strings.Repeat("─", max(0, m.w-8-ansi.StringWidth(text))), m.w, ""))
}

// lines is the list as laid out, without the cursor.
func (m LogModel) lines() []logLine {
	k := logKey{m.w, m.h, m.rev, m.filter, m.more, m.older, m.ans.State, m.ans.Reason, m.d.Now().Local().Format(time.DateOnly)}
	if m.laid.lines == nil || m.laid.key != k {
		at := m
		at.cur = -1
		m.laid.key, m.laid.lines = k, at.layOut()
	}
	return m.laid.lines
}

// layOut draws the list: the day where it changes, where the conversation was cleared, and the
// turns.
func (m LogModel) layOut() []logLine {
	out := []logLine{}
	now := m.d.Now()
	s := m.shown()
	switch {
	case m.older:
		out = append(out, logLine{m.style(m.theme.CommentText).Render("  earlier prompts…"), -1})
	case m.more:
		out = append(out, logLine{m.style(m.theme.CommentText).Render("  ↑ earlier prompts"), -1})
	}
	last := ""
	for _, i := range s {
		t := m.turns[i]
		if !t.Cleared.IsZero() && m.filter == "" {
			out = append(out, logLine{m.rule("cleared " + t.Cleared.Local().Format("15:04")), -1})
		}
		if d := day(t.At().Local(), now.Local()); d != last && !t.At().IsZero() {
			out = append(out, logLine{m.rule(d), -1})
			last = d
		}
		for _, l := range m.turnLines(i) {
			out = append(out, logLine{l, i})
		}
		if m.h >= 20 {
			out = append(out, logLine{"", -1})
		}
	}
	if n := len(out); n > 0 && out[n-1].text == "" {
		out = out[:n-1]
	}
	return out
}

// turnLines draws a turn; the one under the cursor on the current line's colour from edge to edge.
func (m LogModel) turnLines(i int) []string {
	if i != m.cur {
		return m.layOutTurn(i)
	}
	m.theme.CommentText = m.theme.CommentOnLine
	out := m.layOutTurn(i)
	on, off, _ := strings.Cut(lipgloss.NewStyle().Background(m.theme.CurrentLine).Render("x"), "x")
	for n, l := range out {
		if on != "" { // every styled piece ends with a reset, which takes the background along
			l = on + strings.ReplaceAll(l, off, off+on)
		}
		out[n] = pad(l, m.w, lipgloss.NewStyle()) + off
	}
	return out
}

func (m LogModel) layOutTurn(i int) []string {
	t, th := m.turns[i], m.theme
	w := max(10, m.w-logGutter-1)
	replyLines := 2
	if m.h < 20 {
		replyLines = 1
	}
	mark := "  "
	prompt := m.style(th.FG).Bold(true)
	if i == m.cur {
		mark, prompt = m.style(th.Cyan).Bold(true).Render("› "), prompt.Foreground(th.Cyan)
	}
	var out []string
	add := func(lead, text string) { out = append(out, lead+text) }
	blank := strings.Repeat(" ", logGutter)

	running := i == len(m.turns)-1 && t.State == feed.TurnOpen && m.ans.Running()
	meta := ""
	if d := sessionlog.Took(t); d > 0 && !running {
		meta = took(d)
	}
	if t.Tools > 0 && m.w >= 70 {
		if meta != "" {
			meta += " · "
		}
		meta += plural(t.Tools, "tool")
	}
	if t.Images > 0 {
		if meta != "" {
			meta += " · "
		}
		meta += plural(t.Images, "picture")
	}
	for n, p := range t.Prompts {
		text := Plain(p.Text)
		lead, pw := blank, w
		if !p.At.IsZero() {
			lead = "  " + m.style(th.CommentText).Render(p.At.Local().Format("15:04")) + "  "
		}
		if n == 0 {
			lead = mark + strings.TrimPrefix(lead, "  ")
			if meta != "" {
				pw = max(10, w-ansi.StringWidth(meta)-2)
			}
		}
		if p.From != "" {
			text = "⇠ " + Plain(p.From) + ": " + text
		}
		for k, l := range wrapWords(text, pw, 2) {
			st := prompt
			if p.From != "" {
				st = st.Foreground(th.Purple)
			}
			line := st.Render(l)
			if k == 0 && n == 0 && meta != "" {
				line = pad(line, pw, lipgloss.NewStyle()) + "  " + m.style(th.CommentText).Render(meta)
			}
			add(lead, line)
			lead = blank
		}
	}
	reply := func(glyph string, gc lipgloss.Color, text string, tc lipgloss.Color, most int) {
		lead := blank + m.style(gc).Render(glyph) + " "
		for _, l := range wrapWords(text, w-2, most) {
			add(lead, m.style(tc).Render(l))
			lead = blank + "  "
		}
	}
	text, later := Plain(t.Reply), Plain(t.Later)
	switch {
	case t.State == feed.TurnInterrupted:
		if text == "" {
			text = "no answer"
		}
		reply("✕", th.Orange, "interrupted · "+text, th.CommentText, replyLines)
	case text != "":
		glyph, gc := "✓", th.Done
		if running && later == "" {
			glyph, gc = "·", th.CommentText // said on the way, not the answer yet
		}
		reply(glyph, gc, text, th.FG, replyLines)
	case !running:
		reply("–", th.CommentText, "no written answer", th.CommentText, 1)
	}
	if later != "" {
		reply("↳", th.CommentText, t.LaterAt.Local().Format("15:04")+" "+later, th.CommentText, 1)
	}
	if running {
		if m.ans.State == agent.Blocked {
			reply("●", th.Blocked, "waits for you: "+strings.TrimPrefix(m.ans.Reason, "permission:"), th.Blocked, 1)
		} else {
			doing := "working " + took(m.d.Now().Sub(t.At()))
			if t.Doing != "" {
				doing += " · " + Plain(t.Doing)
			}
			reply(spinnerFrames[m.frame%len(spinnerFrames)], th.Working, doing, th.CommentText, 1)
		}
	}
	return out
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Plain is a transcript's text made safe to draw: an escape sequence in it is not ours to run.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || !unicode.IsControl(r) {
			return r
		}
		if r == '\t' {
			return ' '
		}
		return -1
	}, ansi.Strip(strings.ReplaceAll(s, "\t", "    ")))
}

// detailLines is the turn in full as laid out.
func (m LogModel) detailLines() []string {
	if m.detail == nil {
		return nil
	}
	if l := m.laid; l.detail != m.detail || l.dw != m.w || l.toolsOn != m.toolsOn {
		l.detail, l.dw, l.toolsOn, l.dlines = m.detail, m.w, m.toolsOn, m.layOutDetail()
	}
	return m.laid.dlines
}

// layOutDetail draws one turn in full: the prompts, the answer, and its tools as one line per
// run of them, or each with t.
func (m LogModel) layOutDetail() []string {
	th := m.theme
	w := max(10, min(m.w-logGutter-1, 110)) // a wide terminal is too wide a line to read
	blank := strings.Repeat(" ", logGutter)
	comment := m.style(th.CommentText)
	var out []string
	gap := func() {
		if n := len(out); n > 0 && out[n-1] != "" {
			out = append(out, "")
		}
	}
	at := func(t time.Time) string {
		if t.IsZero() {
			return blank
		}
		return "  " + comment.Render(t.Local().Format("15:04")) + "  "
	}
	var run []feed.Item
	flush := func() {
		if len(run) == 0 {
			return
		}
		lead := at(run[0].At)
		if m.toolsOn {
			for _, it := range run {
				out = append(out, at(it.At)+comment.Render("· "+ansi.Truncate(Plain(it.Text), w-2, "…")))
			}
		} else {
			var names []string
			count := map[string]int{}
			for _, it := range run {
				if count[it.Tool]++; count[it.Tool] == 1 {
					names = append(names, it.Tool)
				}
			}
			for i, n := range names {
				names[i] = fmt.Sprintf("%d %s", count[n], Plain(n))
			}
			out = append(out, lead+comment.Render(ansi.Truncate("▸ "+plural(len(run), "tool")+": "+strings.Join(names, ", "), w, "…")))
		}
		run = nil
	}
	if m.detail.Cut {
		out = append(out, blank+comment.Render("a very long turn: its oldest tool lines are left out"))
	}
	for _, it := range m.detail.Items {
		if it.Kind == feed.KindTool {
			if len(run) == 0 && !m.toolsOn {
				gap()
			}
			run = append(run, it)
			continue
		}
		flush()
		gap()
		lead := at(it.At)
		switch it.Kind {
		case feed.KindPrompt:
			col, text := th.Cyan, Plain(it.Text)
			if it.From != "" {
				col, text = th.Purple, "⇠ "+Plain(it.From)+"\n"+text
			}
			for _, para := range strings.Split(text, "\n") {
				ls := wrapWords(para, w-2, 0)
				if len(ls) == 0 {
					ls = []string{""}
				}
				for _, l := range ls {
					out = append(out, lead+m.style(col).Render("▌ ")+m.style(th.FG).Bold(true).Render(l))
					lead = blank
				}
			}
		case feed.KindImages:
			names := make([]string, len(it.Images))
			for i, img := range it.Images {
				names[i] = Plain(img.Name)
			}
			for _, l := range wrapWords("▣ "+strings.Join(names, ", ")+": "+Plain(it.Text), w, 2) {
				out = append(out, lead+comment.Render(l))
				lead = blank
			}
		case feed.KindText:
			for _, l := range m.markdown(Plain(it.Text), w) {
				out = append(out, lead+l)
				lead = blank
			}
		default:
			out = append(out, lead+comment.Render("── "+strings.ToLower(Plain(it.Text))+" ──"))
		}
	}
	flush()
	return out
}

// markdown draws an answer plainly: headings bold, lists hanging, code as it is, emphasis
// marks taken off. What it does not know stays as written.
func (m LogModel) markdown(text string, w int) []string {
	th := m.theme
	var out []string
	code := false
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			code = !code
			continue
		}
		if code || strings.HasPrefix(t, "|") {
			for _, c := range strings.Split(ansi.Hardwrap(l, w, true), "\n") {
				out = append(out, m.style(th.Cyan).Render(c))
			}
			continue
		}
		if t == "" {
			if n := len(out); n > 0 && out[n-1] != "" {
				out = append(out, "")
			}
			continue
		}
		st := m.style(th.FG)
		if strings.HasPrefix(t, "#") {
			st, t = st.Bold(true), strings.TrimLeft(t, "# ")
		}
		indent := len(l) - len(strings.TrimLeft(l, " "))
		bullet := ""
		if i := strings.IndexByte(t, ' '); i > 0 && i <= 3 && (strings.ContainsAny(t[:1], "-*+>") && i == 1 || strings.HasSuffix(t[:i], ".") && t[0] >= '0' && t[0] <= '9') {
			bullet, t = t[:i+1], strings.TrimSpace(t[i+1:])
			if strings.ContainsAny(bullet[:1], "*+-") {
				bullet = "• "
			}
		}
		indent = min(indent, 8)
		lead := strings.Repeat(" ", indent) + bullet
		t = strings.NewReplacer("**", "", "`", "").Replace(t)
		for _, x := range wrapWords(t, max(5, w-ansi.StringWidth(lead)), 0) {
			out = append(out, lead+st.Render(x))
			lead = strings.Repeat(" ", ansi.StringWidth(lead))
		}
	}
	return out
}

// helpLines is what ? shows: the keys, and what the signs and colours of the list mean.
func (m LogModel) helpLines() []string {
	th := m.theme
	fg, dim := m.style(th.FG), m.style(th.CommentText)
	var out []string
	head := func(s string) { out = append(out, " "+m.style(th.Purple).Bold(true).Render(s)) }
	row := func(st lipgloss.Style, sign, what string) {
		out = append(out, "   "+pad(st.Render(sign), 22, lipgloss.NewStyle())+fg.Render(what))
	}
	key := m.style(th.Pink).Bold(true)
	head("keys")
	row(key, "j k / arrows", "next, previous prompt; in a turn: scroll")
	row(key, "PgDn PgUp", "a page; also Space, Ctrl-d and Ctrl-u")
	row(key, "g / G", "first loaded, last prompt; in a turn: begin, end")
	row(key, "Enter", "the turn in full")
	row(key, "n / p", "in a turn: the next, previous prompt")
	row(key, "t", "in a turn: every tool on its own line")
	row(key, "o", "open the turn's pictures, all in one viewer")
	row(key, "/", "find in prompts and answers")
	row(key, "y", "copy the prompt; in a turn: the answer")
	row(key, "Esc / q", "back, close")
	head("the list")
	row(fg.Bold(true), "prompt", "you wrote it")
	row(m.style(th.Purple).Bold(true), "⇠ name: prompt", "another agent sent it")
	row(m.style(th.Done), "✓", "the answer")
	row(dim, "·", "said on the way, the answer is still to come")
	row(m.style(th.Orange), "✕", "you interrupted it")
	row(dim, "↳", "said later, when background work was done")
	row(m.style(th.Blocked), "●", "the agent waits for you")
	row(dim, "–", "the turn has no written answer")
	return out
}

func (m LogModel) View() string {
	if !m.laid.viewed {
		m.laid.view, m.laid.viewed = m.draw(), true
	}
	return m.laid.view
}

func (m LogModel) draw() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	th := m.theme
	dim, fg := m.style(th.CommentText), m.style(th.FG)
	title, hint := "", ""
	var body []string
	if m.help {
		title, hint = fg.Bold(true).Render("session log"), "esc back"
		body = m.helpLines()
		body = body[min(m.htop, len(body)):]
	} else if m.asked != "" {
		title = fg.Bold(true).Render(Plain(m.d.Name))
		if m.cur >= 0 && m.cur < len(m.turns) {
			t := m.turns[m.cur]
			word := day(t.At().Local(), m.d.Now().Local()) + " " + t.At().Local().Format("15:04")
			if d := sessionlog.Took(t); d > 0 {
				word += " · " + took(d)
			}
			title += dim.Render("  " + word)
		}
		hint = "esc back"
		body = m.detailLines()
		if m.detail == nil {
			body = []string{"", dim.Render("  reading the turn…")}
		}
		body = body[min(m.dtop, len(body)):]
	} else {
		title = fg.Bold(true).Render(Plain(m.d.Name))
		if n := len(m.turns); n > 0 {
			word := plural(n, "prompt")
			if m.more {
				word = fmt.Sprintf("the last %d prompts", n)
			}
			if m.filter != "" {
				word = fmt.Sprintf("%d of %s", len(m.shown()), word)
			}
			title += dim.Render("  " + word)
		}
		hint = "esc close"
		lines := m.lines()
		switch {
		case !m.loaded:
			body = []string{"", dim.Render("  reading the session…")}
		case m.ans.Note != "":
			for _, l := range wrapWords(Plain(m.ans.Note), m.w-4, 0) {
				body = append(body, "  "+dim.Render(l))
			}
			body = append([]string{""}, body...)
		case len(m.turns) == 0 && m.err == nil:
			body = []string{"", dim.Render("  no prompts in this session yet")}
		case len(lines) == 0 && m.err == nil:
			body = []string{"", dim.Render("  no prompt or answer with “" + Plain(m.filter) + "”")}
		}
		fresh, n := map[int][]string{}, 0 // the turns that look different now: under the cursor, running
		for i := m.top; i > 0 && i < len(lines) && lines[i-1].turn == lines[i].turn; i-- {
			n++ // the first turn on screen begins above it
		}
		for i := m.top; len(body) < m.body() && i < len(lines); i++ {
			l := lines[i]
			if i > m.top {
				if n++; l.turn != lines[i-1].turn {
					n = 0
				}
			}
			if l.turn >= 0 && (l.turn == m.cur || l.turn == len(m.turns)-1) {
				if fresh[l.turn] == nil {
					fresh[l.turn] = m.turnLines(l.turn)
				}
				if f := fresh[l.turn]; n < len(f) {
					l.text = f[n]
				}
			}
			body = append(body, l.text)
		}
	}
	out := []string{joinLR(" "+title, dim.Render(hint+" "), m.w)}
	for i := 0; i < m.body(); i++ {
		l := ""
		if i < len(body) {
			l = ansi.Truncate(body[i], m.w, "")
		}
		out = append(out, l)
	}
	foot := ""
	key := func(k, what string) string { return fg.Render(k) + dim.Render(" "+what) }
	var pics []string // the key for them, where there are some
	if m.cur >= 0 && m.cur < len(m.turns) && m.turns[m.cur].Images > 0 {
		pics = []string{key("o", "pictures")}
	}
	switch {
	case m.help:
		foot = key("esc", "back")
	case m.err != nil:
		foot = m.style(th.Orange).Render(Plain(oneLine([]rune(m.err.Error()))))
	case m.said != "":
		col := th.Green
		if m.amiss {
			col = th.Orange
		}
		foot = m.style(col).Render(Plain(oneLine([]rune(m.said))))
	case m.editing:
		foot = dim.Render("find: ") + fg.Render(Plain(m.filter)+"▏") + dim.Render("  enter keep · esc clear")
	case m.asked != "":
		keys := []string{key("PgUp/PgDn", "page"), key("n/p", "other prompts"), key("t", "tools"), key("y", "copy answer"), key("?", "all keys")}
		foot = strings.Join(append(pics, keys...), dim.Render(" · "))
	case m.filter != "":
		foot = dim.Render("find: ") + fg.Render(Plain(m.filter)) + dim.Render("  esc clear")
	default:
		keys := []string{key("enter", "open")}
		keys = append(append(keys, pics...), key("PgUp/PgDn", "page"), key("/", "find"), key("y", "copy"), key("?", "all keys"))
		foot = strings.Join(keys, dim.Render(" · "))
	}
	if m.h >= 3 {
		out = append(out, "", ansi.Truncate(" "+foot, m.w, "…"))
	}
	if len(out) > m.h {
		out = out[:m.h]
	}
	return strings.Join(out, "\n")
}
