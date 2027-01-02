package poller

import "testing"

func TestReadShown(t *testing.T) {
	const rule = "\x1b[38;5;244m──────────────\n"
	box := func(in string) string {
		return "⏺ Done.\n\n" + rule + "\x1b[39m❯\u00a0" + in + "\n" + rule + "  \x1b[38;5;248mstatus\x1b[39m\n"
	}
	for name, c := range map[string]struct{ in, want string }{
		"dim words":                  {box("\x1b[2myes, run it\x1b[0m"), "yes, run it"},
		"the cursor on the first":    {box("\x1b[7my\x1b[0;2mes, run it\x1b[0m"), "yes, run it"},
		"wrapped":                    {box("\x1b[2myes, run it and\n  then merge\x1b[0m"), "yes, run it and then merge"},
		"empty":                      {box(""), ""},
		"typed":                      {box("yes, run it"), ""},
		"typed, a dim rest":          {box("/model\x1b[2m [name]\x1b[0m"), ""},
		"one typed letter, dim rest": {box("y\x1b[2mes\x1b[0m"), ""},
		"a true colour is not dim":   {box("\x1b[38;2;200;200;200myes\x1b[39m"), ""},
		"dim in a true colour":       {box("\x1b[38;2;9;9;9;2myes\x1b[0m"), "yes"},
		"bold off is dim off":        {box("\x1b[2m\x1b[22myes\x1b[0m"), ""},
		"an example":                 {box("\x1b[2mTry \"fix lint errors\"\x1b[0m"), ""},
		"no box":                     {"❯\u00a0\x1b[2mwords\x1b[0m\n", ""},
		"cut off below":              {rule + "❯\u00a0\x1b[2mwords\x1b[0m\n", ""},
		"an older box above":         {box("\x1b[2mold\x1b[0m") + box("typed"), ""},
	} {
		if got := readShown(c.in).Suggest; got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	styled := "\x1b[1mbold\x1b[0m  \n\x1b]8;;https://x.test\x1b\\link\x1b]8;;\x1b\\ \x0eq\x0f\n\x1b[4:3mwavy\x1b[0m\n"
	if got := readShown(styled).Text; got != "bold\nlink q\nwavy\n" {
		t.Errorf("text %q", got)
	}
}
