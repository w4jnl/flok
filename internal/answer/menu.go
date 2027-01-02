package answer

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Menu is a list an agent draws in its pane to pick a line from: a permission with its choices,
// a plan to approve, /model. It is read from the screen alone, so it is there for prompts no
// hook tells of. A question form (agent.Form) is not one: it has an answer of its own.
type Menu struct {
	Title   string       `json:"title"`          // the line the list stands under: "Do you want to proceed?"
	Text    string       `json:"text,omitempty"` // what else is said between the title and the list
	Options []MenuOption `json:"options"`
	Cursor  int          `json:"cursor"` // the highlighted option, which Enter would take
}

// MenuOption is one line of a Menu.
type MenuOption struct {
	Label   string `json:"label"`
	Detail  string `json:"detail,omitempty"`  // what stands beside or under it
	Current bool   `json:"current,omitempty"` // ticked: what is set now
}

// Pick takes one line of a menu. It repeats the menu it was chosen from: with another one on the
// screen by then nothing is pressed.
type Pick struct {
	Title  string   `json:"title"`
	Labels []string `json:"labels"` // every option's label, in order
	Option int      `json:"option"` // index into Labels
}

const (
	maxMenuOptions = 20
	maxMenuText    = 400 // runes of a label, a detail, the title or the text
)

var (
	// the last line of a list names the key that leaves it; "esc to interrupt" is a working agent
	menuFootRe = regexp.MustCompile(`(?i)\besc to (cancel|close|exit|go back)\b`)
	menuRowRe  = regexp.MustCompile(`^(\s*)([❯›↑↓]?)(\s*)((\d+)\.\s+)?(\S.*)$`)
	menuGapRe  = regexp.MustCompile(`\s{2,}`)
)

// ErrMenuGone refuses a pick whose menu is not on the screen any more.
var ErrMenuGone = errors.New("not sent: that list is gone or changed, look at the agent again")

// ParseMenu reads the menu a pane's text ends with; nil when it shows none. What makes one: the
// last line says how to leave it, and above that, between blank lines, stand options in one
// column with the marker ❯ before one of them. Claude Code's prompt box and what the user typed
// earlier also begin with ❯, but nothing under them says "esc to cancel".
func ParseMenu(text string) *Menu {
	if parseForm(text).ok {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = unbox(l)
	}
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	if end == 0 || !menuFootRe.MatchString(lines[end-1]) {
		return nil
	}
	at := -1
	for i := end - 2; i >= 0 && !isMenuRule(lines[i]); i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "❯") {
			at = i
			break
		}
	}
	if at < 0 {
		return nil
	}
	first, last := at, at
	for first > 0 && lines[first-1] != "" && !isMenuRule(lines[first-1]) {
		first--
	}
	for last < end-2 && lines[last+1] != "" && !isMenuRule(lines[last+1]) {
		last++
	}
	m := &Menu{Cursor: -1}
	mark := menuRowRe.FindStringSubmatch(lines[at])
	if mark == nil {
		return nil
	}
	numbered, col := mark[5] != "", startCol(mark)
	top := -1
	for i := first; i <= last; i++ {
		r := menuRowRe.FindStringSubmatch(lines[i])
		if r == nil {
			continue
		}
		row := r[5] == "" && startCol(r) == col
		if numbered { // in sequence, so a number in the words is none; the 9. over a 10. may be indented
			row = r[5] == strconv.Itoa(len(m.Options)+1) && startCol(r) >= col-1 && startCol(r) <= col+1
		}
		switch {
		case row:
			if top < 0 {
				top = i
			}
			if i == at {
				m.Cursor = len(m.Options)
			}
			m.Options = append(m.Options, menuOption(r[6]))
		case top >= 0 && r[2] == "" && startCol(r) > col: // a description under its option
			o := &m.Options[len(m.Options)-1]
			o.Detail = clip(strings.TrimSpace(o.Detail + " " + strings.TrimSpace(lines[i])))
		}
	}
	if m.Cursor < 0 || len(m.Options) < 2 || len(m.Options) > maxMenuOptions {
		return nil
	}
	var words []string
	for i := top - 1; i >= 0 && !isMenuRule(lines[i]) && top-i < 20; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			words = append([]string{t}, words...)
		}
	}
	if n := len(words); n > 1 && lines[top-1] != "" { // the question right above the list, without a blank line
		words = append([]string{words[n-1]}, words[:n-1]...)
	}
	if len(words) > 0 {
		m.Title, m.Text = clip(words[0]), clip(strings.Join(words[1:], "\n"))
	}
	return m
}

// menuOption takes a row's words apart: a tick, and a second column as the detail.
func menuOption(s string) MenuOption {
	var o MenuOption
	parts := menuGapRe.Split(strings.TrimSpace(s), 2)
	o.Label = parts[0]
	if len(parts) > 1 {
		o.Detail = clip(parts[1])
	}
	if l, ok := strings.CutSuffix(o.Label, "✔"); ok {
		o.Label, o.Current = strings.TrimSpace(l), true
	}
	o.Label = clip(o.Label)
	return o
}

// startCol is the column a row's number or words start in.
func startCol(r []string) int { return len([]rune(r[1] + r[2] + r[3])) }

// unbox takes off the frame some versions draw around a list.
func unbox(l string) string {
	l = strings.TrimRight(l, " ")
	if t := strings.TrimLeft(l, " "); strings.HasPrefix(t, "│") && strings.HasSuffix(t, "│") && t != "│" {
		l = strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(t, "│"), "│"), " ")
	} else if strings.HasPrefix(t, "╰─") {
		return ""
	}
	return l
}

func isMenuRule(l string) bool {
	t := strings.TrimSpace(l)
	for _, r := range []string{"───", "╌╌╌", "▔▔▔", "━━━", "╭──"} {
		if strings.HasPrefix(t, r) {
			return true
		}
	}
	return false
}

func clip(s string) string {
	if r := []rune(s); len(r) > maxMenuText {
		return string(r[:maxMenuText-1]) + "…"
	}
	return s
}

// shows says whether m is the menu p was chosen from, wherever its cursor stands.
func (p Pick) shows(m *Menu) bool {
	if m == nil || m.Title != p.Title || len(m.Options) != len(p.Labels) {
		return false
	}
	for i, o := range m.Options {
		if o.Label != p.Labels[i] {
			return false
		}
	}
	return true
}

func (p Pick) check() error {
	if len(p.Labels) < 2 || len(p.Labels) > maxMenuOptions {
		return fmt.Errorf("a pick names the %d options of its list, want 2 to %d", len(p.Labels), maxMenuOptions)
	}
	if p.Option < 0 || p.Option >= len(p.Labels) {
		return fmt.Errorf("a pick of option %d, the list has %d", p.Option+1, len(p.Labels))
	}
	for _, s := range append([]string{p.Title}, p.Labels...) {
		if len([]rune(s)) > maxMenuText {
			return fmt.Errorf("a pick's words are at most %d characters", maxMenuText)
		}
	}
	return nil
}

// Choose takes a line of the menu the pane shows: the marker is moved there with the arrows, and
// Enter is pressed only once the screen shows the same menu with the marker on that line. Digits
// are not used: not every list has numbers, and some take them for text.
func Choose(run func(args ...string) (string, error), pane string, p Pick) error {
	look := func() (*Menu, error) {
		out, err := run("capture-pane", "-p", "-t", pane)
		if err != nil {
			return nil, err
		}
		return ParseMenu(out), nil
	}
	await := func(d time.Duration, cond func(*Menu) bool) (bool, error) {
		for end := time.Now().Add(d); ; time.Sleep(formPoll) {
			m, err := look()
			if err != nil || cond(m) {
				return err == nil, err
			}
			if time.Now().After(end) {
				return false, nil
			}
		}
	}
	m, err := look()
	if err != nil {
		return err
	}
	if !p.shows(m) {
		return ErrMenuGone
	}
	if n := p.Option - m.Cursor; n != 0 {
		key := "Down"
		if n < 0 {
			key, n = "Up", -n
		}
		args := []string{"send-keys", "-t", pane}
		for range n {
			args = append(args, key)
		}
		if _, err := run(args...); err != nil {
			return err
		}
		ok, err := await(formStep, func(m *Menu) bool { return p.shows(m) && m.Cursor == p.Option })
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("the list did not move to that line, nothing was chosen: finish it on the screen")
		}
	}
	if _, err := run("send-keys", "-t", pane, "Enter"); err != nil {
		return err
	}
	ok, err := await(formStep, func(m *Menu) bool { return !p.shows(m) })
	if err != nil {
		return fmt.Errorf("%s: %w", Unconfirmed, err)
	}
	if !ok {
		return errors.New("the list is still there after Enter: finish it on the screen")
	}
	return nil
}
