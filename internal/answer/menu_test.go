package answer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func screen(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func brief(m *Menu) string {
	if m == nil {
		return "none"
	}
	var b strings.Builder
	b.WriteString(m.Title)
	for i, o := range m.Options {
		mark := "|"
		if i == m.Cursor {
			mark = "|>"
		}
		b.WriteString(mark + o.Label)
		if o.Detail != "" {
			b.WriteString(" (" + o.Detail + ")")
		}
		if o.Current {
			b.WriteString(" *")
		}
	}
	return b.String()
}

// The menus as Claude Code 2.1.358 draws them (testdata), older ones, and Copilot's.
func TestParseMenu(t *testing.T) {
	rules := filepath.Join("..", "rules", "testdata")
	for path, want := range map[string]string{
		"testdata/menu_perm.txt":  "Do you want to proceed?|>Yes|Yes, and don’t ask again for: python3 *|Yes, and switch to auto mode · auto mode handles these prompts for you|No",
		"testdata/menu_trust.txt": "Trust this folder?|No, exit|>Yes, I trust this folder",
		"testdata/menu_model.txt": "Select model|Default (recommended) (Opus 5.6 · For complex work and everyday tasks)|Opus 5.6 (For complex work and everyday tasks)" +
			"|Fable 5.2 (For your toughest challenges)|Sonnet 5.6 (Most efficient for simpler tasks)|>Haiku 5.5 (Fastest for quick answers) *",
		"testdata/menu_plan.txt":                             "Would you like to proceed?|>Yes, and use auto mode|Yes, manually approve edits|Tell Claude what to change (shift+tab to approve with this feedback)",
		"testdata/menu_plan3.txt":                            "Would you like to proceed?|Yes, and use auto mode|Yes, manually approve edits|>Tell Claude what to change (shift+tab to approve with this feedback)",
		"testdata/menu_resume.txt":                           "none", // a search, not a list
		filepath.Join(rules, "claude_model_picker.txt"):      "Select model|>Default (recommended)|Sonnet|Opus",
		filepath.Join(rules, "claude_permission_bash.txt"):   "Do you want to proceed?|>Yes|Yes, and don't ask again for: rm -rf /tmp/x|No",
		filepath.Join(rules, "copilot_selection.txt"):        "Copilot wants to run: git push origin main|>Yes|No|Always allow",
		filepath.Join(rules, "claude_prompt_box.txt"):        "none",
		filepath.Join(rules, "claude_prompt_box_titled.txt"): "none",
		filepath.Join(rules, "claude_working.txt"):           "none",
		filepath.Join(rules, "copilot_working.txt"):          "none",
	} {
		if got := brief(ParseMenu(screen(t, path))); got != want {
			t.Errorf("%s:\n got %s\nwant %s", path, got, want)
		}
	}
	if m := ParseMenu(screen(t, "testdata/menu_trust.txt")); m == nil || !strings.Contains(m.Text, "/home/me/work") {
		t.Errorf("the folder to trust is not told: %+v", m)
	}
	for name, text := range map[string]string{
		"a form":                 realFruit,
		"a list the user typed":  "❯ 1. do this\n  2. and that\n\n⏺ Done.\n\n────────\n❯\u00a0\n────────\n  status\n",
		"the same, agent works":  "❯ 1. do this\n  2. and that\n\n✻ Thinking… (esc to interrupt)\n",
		"one line":               "Sure?\n\n❯ 1. Yes\n\nesc to cancel\n",
		"no marker":              "Sure?\n\n  1. Yes\n  2. No\n\nesc to cancel\n",
		"marker above the rule":  "❯ 1. a\n  2. b\n────────\n Working\n\n esc to cancel\n",
		"nothing":                "",
		"words about esc inside": "press esc to cancel\n\n❯ 1. a\n  2. b\n\nbye\n",
	} {
		if m := ParseMenu(text); m != nil {
			t.Errorf("%s is no menu: %s", name, brief(m))
		}
	}
	long := "Pick\n\n"
	for i := 1; i <= 11; i++ {
		mark := "  "
		if i == 10 {
			mark = "❯ "
		}
		long += fmt.Sprintf("%s%2d. row %d\n", mark, i, i)
	}
	if m := ParseMenu(long + "\nEsc to cancel\n"); m == nil || len(m.Options) != 11 || m.Cursor != 9 {
		t.Errorf("eleven rows: %s", brief(m))
	}
}

// fakeMenu is an agent with a list on its screen that follows the arrows and Enter.
type fakeMenu struct {
	rows   []string
	cursor int
	chosen int
	stuck  bool // ignores the arrows
	stays  bool // ignores Enter
	swap   bool // another list comes up as soon as a key arrives
	keys   []string
}

func (f *fakeMenu) run(args ...string) (string, error) {
	if args[0] == "capture-pane" {
		if f.chosen >= 0 {
			return "⏺ on it\n", nil
		}
		var b strings.Builder
		b.WriteString("Go on?\n\n")
		for i, r := range f.rows {
			mark := "  "
			if i == f.cursor {
				mark = "❯ "
			}
			fmt.Fprintf(&b, "%s%d. %s\n", mark, i+1, r)
		}
		return b.String() + "\n esc to cancel\n", nil
	}
	for _, k := range args[3:] {
		f.keys = append(f.keys, k)
		if f.swap {
			f.rows, f.cursor = []string{"Delete all", "Keep"}, 0
			continue
		}
		switch {
		case k == "Down" && !f.stuck:
			f.cursor++
		case k == "Up" && !f.stuck:
			f.cursor--
		case k == "Enter" && !f.stays:
			f.chosen = f.cursor
		}
	}
	return "", nil
}

func TestChoose(t *testing.T) {
	step := formStep
	formStep = 30 * 1e6
	defer func() { formStep = step }()
	rows := []string{"Yes", "Yes, always", "No"}
	p := Pick{Title: "Go on?", Labels: rows}
	for from := range rows {
		for to := range rows {
			f := &fakeMenu{rows: rows, cursor: from, chosen: -1}
			p.Option = to
			if err := Choose(f.run, "%1", p); err != nil || f.chosen != to {
				t.Errorf("from %d to %d: chose %d, %v", from, to, f.chosen, err)
			}
		}
	}
	p.Option = 2
	gone := &fakeMenu{rows: []string{"Yes", "No"}, chosen: -1}
	if err := Choose(gone.run, "%1", p); !errors.Is(err, ErrMenuGone) || len(gone.keys) != 0 {
		t.Errorf("another list: %v, pressed %v", err, gone.keys)
	}
	for name, f := range map[string]*fakeMenu{"stuck": {stuck: true}, "swapped": {swap: true}} {
		f.rows, f.chosen = rows, -1
		if err := Choose(f.run, "%1", p); err == nil || f.chosen >= 0 || strings.Contains(strings.Join(f.keys, " "), "Enter") {
			t.Errorf("%s: %v, pressed %v", name, err, f.keys)
		}
	}
	f := &fakeMenu{rows: rows, chosen: -1, stays: true}
	if err := Choose(f.run, "%1", p); err == nil || !strings.Contains(err.Error(), "still there") {
		t.Errorf("a list that stays: %v", err)
	}
}

func TestNormalizePick(t *testing.T) {
	ok := Pick{Title: "Go on?", Labels: []string{"Yes", "No"}, Option: 1}
	if a, err := Normalize(Answer{Pane: "%1", Pick: &ok}); err != nil || a.Pick == nil || a.Pick.Option != 1 {
		t.Errorf("%+v %v", a, err)
	}
	for name, a := range map[string]Answer{
		"with text":  {Pick: &ok, Text: "x"},
		"with keys":  {Pick: &ok, Keys: []string{"Enter"}},
		"no such":    {Pick: &Pick{Labels: []string{"a", "b"}, Option: 2}},
		"negative":   {Pick: &Pick{Labels: []string{"a", "b"}, Option: -1}},
		"one option": {Pick: &Pick{Labels: []string{"a"}}},
		"too long":   {Pick: &Pick{Labels: []string{"a", strings.Repeat("b", 500)}}},
	} {
		if _, err := Normalize(a); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	if d := Describe(Answer{Pick: &ok}); d != "option 2 of 2" {
		t.Errorf("the log says %q", d)
	}
}
