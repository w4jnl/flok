package poller

import (
	"strconv"
	"strings"
	"unicode"
)

// Shown is a pane's screen as the phone gets it.
type Shown struct {
	Text string
	// Suggest is what the agent proposes to say next: Claude Code draws it dim in its empty
	// prompt box. Only the style tells it from words typed there.
	Suggest string
}

// maxSuggest bounds a suggestion, in runes; Claude Code's are a short sentence.
const maxSuggest = 500

// cell is one character of a styled capture.
type cell struct {
	r            rune
	dim, reverse bool
}

// readShown takes a styled capture (capture-pane -e) apart: the plain text, which is what the
// capture without -e gives, and the suggestion.
func readShown(styled string) Shown {
	rows := cells(styled)
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = strings.TrimRight(plain(row), " ")
	}
	return Shown{Text: strings.Join(lines, "\n"), Suggest: suggestion(rows, lines)}
}

// suggestion finds the last prompt box (a rule, ❯ and a no-break space, a rule) and returns
// what stands in it when all of it is dim; "" when something was typed, or for the examples of
// a fresh session ("Try …"), which nobody means to send.
func suggestion(rows [][]cell, lines []string) string {
	for i := len(lines) - 1; i > 0; i-- {
		if !strings.HasPrefix(lines[i], "❯\u00a0") || !isRule(lines[i-1]) {
			continue
		}
		var words []string
		for j := i; j < len(rows); j++ {
			if j > i && isRule(lines[j]) {
				s := strings.Join(words, " ")
				if strings.HasPrefix(s, "Try \"") || len([]rune(s)) > maxSuggest {
					return ""
				}
				return s
			}
			row := rows[j]
			if j == i {
				row = row[2:]
			}
			for k, c := range row {
				// the cursor stands on the first character, drawn reversed and not dim
				if !unicode.IsSpace(c.r) && !c.dim && !(j == i && k == 0 && c.reverse) {
					return ""
				}
			}
			if w := strings.TrimSpace(plain(row)); w != "" {
				words = append(words, w)
			}
		}
		return "" // no lower rule: not a whole box
	}
	return ""
}

// isRule tells the lines of the prompt box; one may carry a title.
func isRule(line string) bool { return strings.HasPrefix(line, "───") }

func plain(row []cell) string {
	var b strings.Builder
	for _, c := range row {
		b.WriteRune(c.r)
	}
	return b.String()
}

// cells reads the characters of a styled capture with what is dim and reversed. tmux writes
// colours and attributes (CSI … m), links (OSC 8 … ST) and the shifts of the line-drawing set;
// the style goes on from one row to the next.
func cells(s string) [][]cell {
	rows := [][]cell{nil}
	var dim, reverse bool
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; {
		case r == '\n':
			rows = append(rows, nil)
		case r == '\x0e' || r == '\x0f':
		case r == '\x1b' && i+1 < len(rs) && rs[i+1] == '[':
			j := i + 2
			for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
				j++
			}
			if j < len(rs) && rs[j] == 'm' {
				dim, reverse = sgr(string(rs[i+2:j]), dim, reverse)
			}
			i = j
		case r == '\x1b' && i+1 < len(rs) && rs[i+1] == ']':
			for i += 2; i < len(rs) && rs[i] != '\a' && rs[i] != '\x1b'; i++ {
			}
			if i < len(rs) && rs[i] == '\x1b' {
				i++ // the backslash of ST
			}
		default:
			rows[len(rows)-1] = append(rows[len(rows)-1], cell{r, dim, reverse})
		}
	}
	return rows
}

// sgr applies one CSI … m to dim and reverse. The numbers after 38, 48 and 58 are a colour: the
// 2 of 38;2;r;g;b is not "dim".
func sgr(params string, dim, reverse bool) (bool, bool) {
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		n, err := strconv.Atoi(ps[i])
		if err != nil && ps[i] != "" {
			continue // 4:3 and the like carry their own colons
		}
		switch n {
		case 0:
			dim, reverse = false, false
		case 2:
			dim = true
		case 22:
			dim = false
		case 7:
			reverse = true
		case 27:
			reverse = false
		case 38, 48, 58:
			if i+1 < len(ps) && ps[i+1] == "5" {
				i += 2
			} else if i+1 < len(ps) && ps[i+1] == "2" {
				i += 4
			}
		}
	}
	return dim, reverse
}
