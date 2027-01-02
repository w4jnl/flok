package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/sessionlog"
)

var logNow = time.Date(2027, 1, 1, 14, 30, 0, 0, time.Local)

func logTurns(from, n int) []feed.Turn {
	var out []feed.Turn
	for i := from; i < from+n; i++ {
		at := logNow.Add(time.Duration(i-100) * time.Minute)
		out = append(out, feed.Turn{Cursor: fmt.Sprint("c", i), Prompts: []feed.Prompt{{At: at, Text: fmt.Sprint("prompt ", i)}},
			Reply: fmt.Sprint("answer ", i), Ended: at.Add(40 * time.Second), State: feed.TurnDone, Tools: 2})
	}
	return out
}

// logRig is a log with its reader faked; do runs the reads a key asked for, ticks left out.
type logRig struct {
	t      *testing.T
	m      LogModel
	asked  []sessionlog.Query
	answer func(q sessionlog.Query) (sessionlog.Answer, error)
	copied string
}

func newLogRig(t *testing.T, w, h int, answer func(q sessionlog.Query) (sessionlog.Answer, error)) *logRig {
	r := &logRig{t: t, answer: answer}
	r.m = NewLog(Theme{}, LogDeps{Name: "flok", Every: time.Hour, Now: func() time.Time { return logNow },
		Copy: func(s string) error { r.copied = s; return nil },
		Read: func(_ context.Context, q sessionlog.Query) (sessionlog.Answer, error) {
			r.asked = append(r.asked, q)
			return r.answer(q)
		}})
	r.send(tea.WindowSizeMsg{Width: w, Height: h})
	r.run(r.m.ask(sessionlog.Query{}, false))
	return r
}

func (r *logRig) send(msg tea.Msg) {
	m, cmd := r.m.Update(msg)
	r.m = m.(LogModel)
	switch msg := msg.(type) {
	case logPageMsg:
		if msg.older {
			r.run(cmd) // a filter asks on; a refresh would wait for its tick
		}
	case tea.KeyMsg, tea.MouseMsg, logWheelMsg:
		r.run(cmd)
	}
}

func (r *logRig) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			r.run(c)
		}
	case nil, tea.QuitMsg:
	default:
		r.send(msg)
	}
}

func (r *logRig) keys(ks ...string) {
	for _, k := range ks {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		for name, typ := range map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "up": tea.KeyUp, "ctrl+u": tea.KeyCtrlU, "ctrl+d": tea.KeyCtrlD, "pgup": tea.KeyPgUp} {
			if k == name {
				msg = tea.KeyMsg{Type: typ}
			}
		}
		r.send(msg)
	}
}

func (r *logRig) view() string {
	r.t.Helper()
	v := ansi.Strip(r.m.View())
	lines := strings.Split(v, "\n")
	if len(lines) != r.m.h {
		r.t.Fatalf("%d lines in a window of %d:\n%s", len(lines), r.m.h, v)
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > r.m.w {
			r.t.Fatalf("a line of %d cells in %d:\n%s", ansi.StringWidth(l), r.m.w, l)
		}
	}
	return v
}

func (r *logRig) has(want ...string) {
	r.t.Helper()
	v := r.view()
	for _, w := range want {
		if !strings.Contains(v, w) {
			r.t.Fatalf("no %q in:\n%s", w, v)
		}
	}
}

func pages(q sessionlog.Query) (sessionlog.Answer, error) {
	switch {
	case q.Turn != "":
		return sessionlog.Answer{Detail: &feed.Detail{Items: []feed.Item{
			{Kind: feed.KindPrompt, Text: "prompt of " + q.Turn}, {Kind: feed.KindTool, Tool: "Bash", Text: "Ran make"}, {Kind: feed.KindTool, Tool: "Read", Text: "Read a.go"},
			{Kind: feed.KindText, Text: "## Title\n- **bold** item\n\nlast words"}}}}, nil
	case q.Before == "c60":
		return sessionlog.Answer{Page: &feed.Page{Turns: logTurns(20, 40), More: true}}, nil
	case q.Before == "c20":
		return sessionlog.Answer{Page: &feed.Page{Turns: logTurns(0, 20)}}, nil
	}
	return sessionlog.Answer{State: agent.Idle, Tag: "t", Page: &feed.Page{Turns: logTurns(60, 40), More: true}}, nil
}

func TestLogListAndTurn(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {50, 12}, {160, 50}, {20, 4}} {
		r := newLogRig(t, size[0], size[1], pages)
		r.view()
		r.keys("k", "k", "enter")
		r.view()
		r.keys("t", "j", "G", "n", "esc", "g")
		r.view()
	}
	r := newLogRig(t, 80, 24, pages)
	r.has("the last 40 prompts", "› 14:29  prompt 99", "✓ answer 99", "40s · 2 tools", "enter open")
	r.keys("k", "enter")
	r.has("prompt of c98", "▸ 2 tools: 1 Bash, 1 Read", "Title", "• bold item", "last words", "esc back")
	r.keys("t")
	r.has("· Ran make", "· Read a.go")
	r.keys("y")
	if r.copied != "## Title\n- **bold** item\n\nlast words" {
		t.Errorf("copied %q", r.copied)
	}
	r.keys("p")
	r.has("prompt of c97")
	r.keys("esc")
	r.has("› 14:27  prompt 97")
	r.keys("y")
	if r.copied != "prompt 97" {
		t.Errorf("copied %q", r.copied)
	}
	// a click opens the turn under it
	for y, l := range strings.Split(r.view(), "\n") {
		if strings.Contains(l, "answer 96") {
			r.send(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, Y: y})
		}
	}
	r.has("prompt of c96")
}

func TestLogOlderPagesAndFilter(t *testing.T) {
	r := newLogRig(t, 80, 24, pages)
	r.keys("g")
	if len(r.m.turns) != 80 || r.m.turns[r.m.cur].Cursor != "c60" {
		t.Fatalf("the page before comes, the cursor stays on its turn: %d turns, %s", len(r.m.turns), r.m.turns[r.m.cur].Cursor)
	}
	r.has("prompt 60")
	// a filter reads on to the beginning; several runes in one message are typed one by one
	r = newLogRig(t, 80, 24, pages)
	r.keys("/", "PROMPT 7", "enter")
	r.has("11 of 100 prompts", "prompt 73", "prompt 79")
	r.keys("esc")
	if r.m.filter != "" || len(r.m.shown()) != 100 {
		t.Errorf("esc clears the filter")
	}
	r.keys("/", "nowhere")
	r.has("no prompt or answer with “nowhere”")
}

// Ctrl-u alone goes from the newest prompt to the very first, over the pages loaded on the way,
// with the cursor in view and never going back; Ctrl-d comes all the way down again.
func TestLogPagesThroughTheSession(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {100, 60}, {50, 12}, {477, 84}} {
		r := newLogRig(t, size[0], size[1], pages)
		at := func() string { return r.m.turns[r.m.cur].Prompts[0].Text }
		num := func() (n int) { _, _ = fmt.Sscanf(at(), "prompt %d", &n); return }
		was := num()
		for i := 0; at() != "prompt 0"; i++ {
			r.keys("ctrl+u")
			if num() >= was || i > 100 {
				t.Fatalf("%v: Ctrl-u stuck at %s (was %d, %d loaded)", size, at(), was, len(r.m.turns))
			}
			was = num()
			r.has("› ")
		}
		for i := 0; at() != "prompt 99"; i++ {
			r.keys("ctrl+d")
			if num() <= was || i > 100 {
				t.Fatalf("%v: Ctrl-d stuck at %s", size, at())
			}
			was = num()
			r.has("› ")
		}
	}
}

// A swipe sends hundreds of wheel events: they become one move, lay nothing out, and leave the
// next key at once.
func TestLogWheel(t *testing.T) {
	r := newLogRig(t, 80, 24, pages)
	up := tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress}
	top, laid, asked, flushes := r.m.top, &r.m.lines()[0], len(r.asked), 0
	for range 5 {
		m, cmd := r.m.Update(up)
		r.m = m.(LogModel)
		if cmd != nil {
			flushes++
		}
		r.m.View()
	}
	if flushes != 1 || r.m.top != top || len(r.asked) != asked {
		t.Fatalf("%d moves for 5 events, top %d → %d", flushes, top, r.m.top)
	}
	r.send(logWheelMsg{})
	if r.m.top != top-15 || &r.m.lines()[0] != laid {
		t.Errorf("top %d, want %d; laid out again: %v", r.m.top, top-15, &r.m.lines()[0] != laid)
	}
	r.has("› ")
	r.keys("k", "k")
	if &r.m.lines()[0] != laid {
		t.Error("the cursor lays nothing out again")
	}
	r.has("› ")
}

func TestLogHelp(t *testing.T) {
	r := newLogRig(t, 80, 24, pages)
	r.keys("?")
	r.has("Ctrl-u", "⇠ name: prompt", "another agent sent it", "esc back")
	r.keys("?")
	r.has("› 14:29  prompt 99", "PgUp/PgDn page", "? all keys")
	r.keys("enter", "?", "esc")
	r.has("prompt of c99", "? all keys")
	small := newLogRig(t, 50, 10, pages)
	small.keys("?", "ctrl+d", "ctrl+d", "ctrl+d")
	small.has("–     ")
}

func TestLogFollowsAndStays(t *testing.T) {
	n, state := 3, agent.Working
	r := newLogRig(t, 80, 24, func(q sessionlog.Query) (sessionlog.Answer, error) {
		ts := logTurns(95, n)
		last := &ts[n-1]
		last.State, last.Reply, last.Doing = feed.TurnOpen, "", "Ran make test"
		return sessionlog.Answer{State: state, Reason: "permission:Bash", Tag: fmt.Sprint(n), Page: &feed.Page{Turns: ts}}, nil
	})
	r.has("working 3m · Ran make test")
	n = 4
	r.send(logPageMsg{ans: must(r.answer(sessionlog.Query{}))})
	if r.m.cur != 3 {
		t.Errorf("on the last row the log follows: %d", r.m.cur)
	}
	r.keys("k")
	n, state = 5, agent.Blocked
	r.send(logPageMsg{ans: must(r.answer(sessionlog.Query{}))})
	if r.m.cur != 2 {
		t.Errorf("elsewhere it stays: %d", r.m.cur)
	}
	r.has("waits for you: Bash")
	r.send(logPageMsg{err: errors.New("beta: away\nfor now")})
	r.has("prompt 95", "beta: away for now")
	state = agent.Idle // its session ended in the middle: no spinner for ever
	r.send(logPageMsg{ans: must(r.answer(sessionlog.Query{}))})
	r.has("no written answer")
}

func must(a sessionlog.Answer, err error) sessionlog.Answer {
	if err != nil {
		panic(err)
	}
	return a
}

func TestLogRows(t *testing.T) {
	yesterday := logNow.AddDate(0, 0, -1)
	r := newLogRig(t, 90, 40, func(sessionlog.Query) (sessionlog.Answer, error) {
		return sessionlog.Answer{State: agent.Idle, Page: &feed.Page{Turns: []feed.Turn{
			{Cursor: "a", Prompts: []feed.Prompt{{At: yesterday, Text: "evil \x1b[2J\x07text"}}, Reply: "fine", State: feed.TurnInterrupted, Ended: yesterday.Add(time.Minute)},
			{Cursor: "b", Cleared: logNow.Add(-30 * time.Minute), Prompts: []feed.Prompt{{At: logNow.Add(-20 * time.Minute), From: "docs", Text: "check"}, {At: logNow.Add(-19 * time.Minute), Text: "and more"}},
				Reply: "checked", Later: "all green", LaterAt: logNow.Add(-5 * time.Minute), State: feed.TurnDone},
		}}}, nil
	})
	r.has("── Thu 31 December 2026", "evil text", "✕ interrupted · fine", "── cleared 14:00", "── today", "⇠ docs: check", "14:11  and more", "✓ checked", "↳ 14:25 all green")
	if strings.ContainsAny(r.m.View(), "\x07") || strings.Contains(r.m.View(), "[2J") {
		t.Error("control characters of a transcript reach the terminal")
	}
	r = newLogRig(t, 60, 20, func(sessionlog.Query) (sessionlog.Answer, error) {
		return sessionlog.Answer{Note: "flok cannot read the sessions of copilot yet"}, nil
	})
	r.has("flok cannot read the sessions of copilot yet")
}

// The times and the later updates are there to be read, so they meet the contrast for text.
func TestLogGreyIsReadable(t *testing.T) {
	cfg := config.Default()
	for name, p := range map[string]config.Palette{"dark": cfg.Theme.Palette, "light": cfg.Theme.Light} {
		th := NewTheme(p)
		c, ok1 := parseHex(th.CommentText)
		b, ok2 := parseHex(th.BG)
		if !ok1 || !ok2 || contrast(c, b) < minContrast {
			t.Errorf("%s: %s on %s", name, th.CommentText, th.BG)
		}
	}
}

// o opens all of a turn's pictures at once, and says what is missing.
func TestLogPictures(t *testing.T) {
	gone := map[string]bool{}
	sent := 3
	rig := func(w int) (*logRig, *[]string) {
		r := newLogRig(t, w, 24, func(q sessionlog.Query) (sessionlog.Answer, error) {
			at := fmt.Sprint(q.Item, "/", q.Index)
			switch {
			case q.Item != "" && gone[at]:
				return sessionlog.Answer{}, feed.ErrImageGone
			case q.Item != "":
				return sessionlog.Answer{Image: &feed.Picture{Mime: "image/png", Data: []byte(at)}}, nil
			case q.Turn == "c99":
				return sessionlog.Answer{Detail: &feed.Detail{Turn: feed.Turn{Images: sent}, Items: []feed.Item{{Kind: feed.KindPrompt, Text: "show me"},
					{ID: "i1", Kind: feed.KindImages, Text: "two", Images: []feed.Image{{Name: "a.png"}, {Name: "b.png"}}},
					{ID: "i2", Kind: feed.KindImages, Images: []feed.Image{{Name: "c.png"}}}}}}, nil
			}
			a, err := pages(q)
			if a.Page != nil {
				a.Page.Turns[len(a.Page.Turns)-1].Images = sent
			}
			return a, err
		})
		shown := &[]string{}
		r.m.d.Show = func(_ context.Context, pics []LogPicture) error {
			for _, p := range pics {
				*shown = append(*shown, p.Name+"="+string(p.Data))
			}
			return nil
		}
		return r, shown
	}
	r, shown := rig(100)
	r.has("40s · 2 tools · 3 pictures", "enter open · o pictures")
	r.keys("o")
	r.has("opened 3 pictures")
	if got := strings.Join(*shown, " "); got != "a.png=i1/0 b.png=i1/1 c.png=i2/0" {
		t.Errorf("shown %q", got)
	}
	r.keys("enter")
	r.has("o pictures · PgUp/PgDn page")
	gone["i1/1"] = true
	r.keys("o")
	r.has("opened 2 of 3 pictures; the picture is gone")
	gone["i1/0"], gone["i2/0"] = true, true
	*shown = nil
	r.keys("o")
	if r.has("the picture is gone"); len(*shown) > 0 || strings.Contains(r.view(), "opened") {
		t.Errorf("a viewer for nothing: %v", *shown)
	}
	// a turn without
	r.keys("esc", "k")
	if strings.Contains(r.view(), "o pictures") {
		t.Error("the key is offered where there are none")
	}
	r.keys("o")
	r.has("no pictures in this turn")
	// one press at a time, and a viewer that does not start
	gone = map[string]bool{}
	r, _ = rig(40)
	r.m.opening = true
	r.keys("o")
	if len(r.asked) != 1 {
		t.Errorf("asked %+v", r.asked)
	}
	r.m.opening = false
	r.m.d.Show = func(context.Context, []LogPicture) error { return errors.New("no desktop here") }
	r.keys("o")
	r.has("no desktop here")
}

// The turn under the cursor has its background on every cell of its lines, and no other has.
func TestLogCursorIsALine(t *testing.T) {
	was := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(was)
	r := newLogRig(t, 90, 24, pages)
	r.m.theme = NewTheme(config.Default().Theme.Palette)
	r.m.laid = &logLaid{}
	r.keys("k")
	lines := 0
	for _, l := range strings.Split(r.m.View(), "\n") {
		cells, on, bg := 0, 0, false
		for s := l; s != ""; {
			if s[0] == '\x1b' {
				end := strings.IndexByte(s, 'm')
				seq := s[:end+1]
				if seq == "\x1b[0m" {
					bg = false
				} else if strings.Contains(seq, "48;2;") {
					bg = true
				}
				s = s[end+1:]
				continue
			}
			_, n := utf8.DecodeRuneInString(s)
			cells++
			if bg {
				on++
			}
			s = s[n:]
		}
		text := ansi.Strip(l)
		if strings.Contains(text, "prompt 98") || strings.Contains(text, "answer 98") {
			lines++
			if on != 90 || cells != 90 {
				t.Errorf("%d of %d cells on the line's colour: %q", on, cells, l)
			}
		} else if on > 0 {
			t.Errorf("coloured as well: %q", l)
		}
	}
	if lines != 2 {
		t.Errorf("%d lines of the turn on screen", lines)
	}
}
