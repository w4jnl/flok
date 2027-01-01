package ui

import (
	"fmt"
	"math"
	"strconv"

	"github.com/charmbracelet/lipgloss"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/config"
)

type Theme struct {
	BG, CurrentLine, FG, Comment, Cyan, Green, Orange, Pink, Purple, Red, Yellow lipgloss.Color
	Working, Blocked, Done, Idle                                                 lipgloss.Color
	Brand                                                                        lipgloss.Color // wordmark / rail mark accent
	CommentOnLine                                                                lipgloss.Color // Comment, readable on CurrentLine
	CommentText                                                                  lipgloss.Color // Comment, readable on BG: for text to be read, not a hint beside it
}

// minContrast is WCAG's ratio for body text.
const minContrast = 4.5

// readable moves col towards fg in small steps until it stands out from bg; colours that are
// not #rrggbb cannot be measured and give fg.
func readable(col, fg, bg lipgloss.Color) lipgloss.Color {
	c, ok1 := parseHex(col)
	f, ok2 := parseHex(fg)
	b, ok3 := parseHex(bg)
	if !ok1 || !ok2 || !ok3 {
		return fg
	}
	for step := 0; step <= 20; step++ {
		var x [3]float64
		for i := range x {
			x[i] = math.Round(c[i] + (f[i]-c[i])*float64(step)/20)
		}
		if contrast(x, b) >= minContrast {
			return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", int(x[0]), int(x[1]), int(x[2])))
		}
	}
	return fg
}

func parseHex(c lipgloss.Color) (rgb [3]float64, ok bool) {
	s := string(c)
	if len(s) != 7 || s[0] != '#' {
		return rgb, false
	}
	n, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return rgb, false
	}
	return [3]float64{float64(n >> 16), float64(n >> 8 & 0xff), float64(n & 0xff)}, true
}

// contrast is WCAG 2's ratio of two colours, 1 to 21.
func contrast(a, b [3]float64) float64 {
	lum := func(c [3]float64) float64 {
		var l float64
		for i, w := range [3]float64{0.2126, 0.7152, 0.0722} {
			v := c[i] / 255
			if v <= 0.03928 {
				v /= 12.92
			} else {
				v = math.Pow((v+0.055)/1.055, 2.4)
			}
			l += w * v
		}
		return l
	}
	hi, lo := lum(a), lum(b)
	if hi < lo {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05)
}

// On is a colour as it is drawn in a row of the given style: grey on the current row's
// background is hard to read, so it gives way to a lighter (or darker) one there.
func (t Theme) On(row lipgloss.Style, col lipgloss.Color) lipgloss.Color {
	if _, none := row.GetBackground().(lipgloss.NoColor); none || col != t.Comment {
		return col
	}
	return t.CommentOnLine
}

func NewTheme(c config.Palette) Theme {
	t := Theme{BG: lipgloss.Color(c.BG), CurrentLine: lipgloss.Color(c.CurrentLine), FG: lipgloss.Color(c.FG),
		Comment: lipgloss.Color(c.Comment), Cyan: lipgloss.Color(c.Cyan), Green: lipgloss.Color(c.Green),
		Orange: lipgloss.Color(c.Orange), Pink: lipgloss.Color(c.Pink), Purple: lipgloss.Color(c.Purple),
		Red: lipgloss.Color(c.Red), Yellow: lipgloss.Color(c.Yellow)}
	tok := func(name string, def lipgloss.Color) lipgloss.Color {
		switch name {
		case "":
			return def
		case "cyan":
			return t.Cyan
		case "green":
			return t.Green
		case "orange":
			return t.Orange
		case "pink":
			return t.Pink
		case "purple":
			return t.Purple
		case "red":
			return t.Red
		case "yellow":
			return t.Yellow
		case "comment":
			return t.Comment
		case "fg":
			return t.FG
		}
		return lipgloss.Color(name)
	}
	t.CommentOnLine = readable(t.Comment, t.FG, t.CurrentLine)
	t.CommentText = readable(t.Comment, t.FG, t.BG)
	t.Working = tok(c.Working, t.Cyan)
	t.Blocked = tok(c.Blocked, t.Orange)
	t.Done = tok(c.Done, t.Green)
	t.Idle = tok(c.Idle, t.Comment)
	t.Brand = tok(c.Brand, lipgloss.Color("#3FD0D4"))
	return t
}

var spinnerFrames = []string{"◐", "◓", "◑", "◒"}

func (t Theme) StateColor(s agent.State) lipgloss.Color {
	switch s {
	case agent.Working:
		return t.Working
	case agent.Blocked:
		return t.Blocked
	case agent.Done:
		return t.Done
	case agent.Idle:
		return t.Idle
	}
	return t.Comment // unknown, and paused: answered, waiting on background work, nothing to watch
}

func (t Theme) Glyph(s agent.State, frame int) string {
	switch s {
	case agent.Working:
		return spinnerFrames[frame%len(spinnerFrames)]
	case agent.Blocked:
		return "●"
	case agent.Done:
		return "✓"
	case agent.Idle:
		return "○"
	case agent.Paused:
		return "◍" // still: the agent answered and waits for background work to wake it
	}
	return "◌"
}

// circled returns ①..⑳ for 1..20, "+" beyond.
func circled(n int) string {
	if n >= 1 && n <= 20 {
		return string(rune(0x2460 + n - 1))
	}
	return "+"
}
