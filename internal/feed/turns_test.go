package feed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The line shapes Claude Code writes, as builders.
var clock int

func stamp() string {
	clock++
	return fmt.Sprintf("2027-01-01T%02d:%02d:%02d.000Z", clock/3600, clock/60%60, clock%60)
}

func said(id, origin, content string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"timestamp":%q,"origin":{"kind":%q},"message":{"role":"user","content":%q}}`, id, stamp(), origin, content)
}
func wrote(id, text string) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":%q,"timestamp":%q,"message":{"role":"assistant","content":[{"type":"text","text":%q}]}}`, id, stamp(), text)
}
func ran(id, file string) string {
	return fmt.Sprintf(`{"type":"assistant","uuid":%q,"timestamp":%q,"message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":%q}}]}}`, id, stamp(), file)
}
func queued(id, kind, content string) string {
	return fmt.Sprintf(`{"type":"attachment","uuid":%q,"timestamp":%q,"attachment":{"type":"queued_command","prompt":%q,"origin":{"kind":%q}}}`, id, stamp(), content, kind)
}
func ended() string {
	return fmt.Sprintf(`{"type":"system","subtype":"turn_duration","uuid":"e%d","timestamp":%q}`, clock, stamp())
}
func peer(id, name, body, task string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"isMeta":true,"timestamp":%q,"origin":{"kind":"peer","name":%q,"body":%q,"senderTaskId":%q},"message":{"role":"user","content":"<wrapped>"}}`, id, stamp(), name, body, task)
}

const stopped = `{"type":"user","uuid":"i1","timestamp":"2027-01-01T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`

func TestParsePrompts(t *testing.T) {
	cases := []struct{ name, line, kind, from, text string }{
		{"typed", said("1", "human", "fix it"), KindPrompt, "", "fix it"},
		{"pasted first", said("1", "human", "<pasted_content id=\"ab\">\nlog line\n</pasted_content>\nwhat is this?"), KindPrompt, "", "log line\nwhat is this?"},
		{"slash command", said("1", "human", "<command-message>review</command-message>\n<command-name>/review</command-name>\n<command-args>all of it</command-args>"), KindPrompt, "", "/review all of it"},
		{"image source", said("1", "human", "see [Image: source: /tmp/a.png]"), KindPrompt, "", "see"},
		{"a tag typed by hand", said("1", "human", "<b> does not work"), KindPrompt, "", "<b> does not work"},
		{"no origin, plain", `{"type":"user","uuid":"1","message":{"role":"user","content":"old"}}`, KindPrompt, "", "old"},
		{"no origin, a tag", `{"type":"user","uuid":"1","message":{"role":"user","content":"<local-command-stdout>x"}}`, "", "", ""},
		{"while it works", queued("1", "human", "also the docs"), KindPrompt, "", "also the docs"},
		{"queued notification", queued("1", "task-notification", "<task-notification>"), "", "", ""},
		{"another session", peer("1", "docs\nagent", "please check", ""), KindPrompt, "docs agent", "please check"},
		{"another session, no name", peer("1", "", "please check", ""), KindPrompt, "another agent", "please check"},
		{"its own subagent", peer("1", "", "report", "t1"), "", "", ""},
		{"task notification", said("1", "task-notification", "<task-notification>done"), "", "", ""},
		{"an origin nobody knows yet", said("1", "cron", "go on"), "", "", ""},
		{"interrupted", stopped, KindNote, "", "Interrupted"},
		{"end of a turn", ended(), "", "", ""},
	}
	for _, c := range cases {
		it, ok := Parse([]byte(c.line))
		if ok != (c.kind != "") || ok && (it.Kind != c.kind || it.From != c.from || it.Text != c.text) {
			t.Errorf("%s: %v %+v", c.name, ok, it)
		}
	}
}

func TestKeepPrompts(t *testing.T) {
	var items []Item
	add := func(kind string, n int) {
		for range n {
			items = append(items, Item{ID: fmt.Sprint(len(items)), Kind: kind})
		}
	}
	add(KindPrompt, 1)
	add(KindTool, 200)
	add(KindText, 1)
	got := Keep(items)
	if len(got) != MaxItems || got[0].Kind != KindPrompt || got[1].ID != fmt.Sprint(len(items)-MaxItems+1) {
		t.Fatalf("the prompt stays, the oldest tools go: %d %+v %+v", len(got), got[0], got[1])
	}
	items = nil
	add(KindText, 200)
	if got := Keep(items); len(got) != MaxItems || got[0].ID != "120" {
		t.Fatalf("without tools the oldest go: %d %s", len(got), got[0].ID)
	}
}

func write(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTailReadsALargeFileFromItsEnd(t *testing.T) {
	var lines []string
	for i := range 300 {
		lines = append(lines, wrote(fmt.Sprint("a", i), "text"))
	}
	p := write(t, lines...)
	want, _ := (&Tail{path: p}).Next()
	for _, w := range []int64{1, 100, 5000, 20000, 1 << 20} {
		got, err := (&Tail{path: p, window: w}).Next()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("window %d: %d items, want %d (%v)", w, len(got.Items), len(want.Items), err)
		}
	}
	tail := &Tail{path: p, window: 20000}
	_, _ = tail.Next()
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintln(f, wrote("new", "more"))
	f.Close()
	if got, err := tail.Next(); err != nil || got == nil || got.Reset || len(got.Items) != 1 || got.Items[0].ID != "new" {
		t.Fatalf("what follows comes alone: %+v %v", got, err)
	}
}

func session() []string {
	return []string{
		wrote("x0", "left over from before the first prompt"),
		said("p1", "human", "first"), ran("t1", "a.go"), wrote("r1", "## Result\n\n**Done**: see [notes](http://x/y)."), ended(),
		said("p2", "human", "second"), said("p2b", "human", "and this"), ran("t2", "b.go"), queued("q2", "human", "also that"), wrote("r2", "Two things:\n- one\n- two"), ended(),
		said("w2", "task-notification", "<task-notification>"), wrote("l2", "The background job is green."), ended(),
		said("p3", "human", "third"), ran("t3", "c.go"), stopped,
		peer("p4", "docs", "fourth", ""), wrote("r4", "Fine."), ended(),
		peer("sub", "", "report", "t9"), ran("t4", "d.go"), ended(),
		said("p5", "human", "fifth"), ran("t5", "e.go"),
	}
}

func TestTurns(t *testing.T) {
	p := write(t, session()...)
	page, err := SourceFor("claude").Turns(context.Background(), p, "", 50)
	if err != nil || page.More || len(page.Turns) != 5 {
		t.Fatalf("%+v %v", page, err)
	}
	var got []string
	for _, x := range page.Turns {
		var ps []string
		for _, q := range x.Prompts {
			ps = append(ps, strings.TrimPrefix(q.From+":"+q.Text, ":"))
		}
		got = append(got, fmt.Sprintf("%s | %s | %s | %s | %d %s", strings.Join(ps, " + "), x.Reply, x.Later, x.State, x.Tools, x.Doing))
	}
	want := []string{
		"first | Done: see notes. |  | done | 1 ",
		"second + and this + also that | Two things: one | The background job is green. | done | 1 ",
		"third |  |  | interrupted | 1 ",
		"docs:fourth | Fine. |  | done | 1 ",
		"fifth |  |  | open | 1 Read e.go",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("turns:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Pages put together are what one read of the whole file gives, whatever the window.
func TestPagesMeetTheWholeFile(t *testing.T) {
	var lines []string
	for range 12 {
		lines = append(lines, session()...)
	}
	lines = append(lines, wrote("big", strings.Repeat("long ", 3000))) // longer than most windows here
	p := write(t, lines...)
	ctx := context.Background()
	all, err := lineFile{parse: parseClaude}.Turns(ctx, p, "", 1000)
	if err != nil || len(all.Turns) < 50 {
		t.Fatalf("%d turns, %v", len(all.Turns), err)
	}
	for _, w := range []int64{1, 300, 1000, 4096, 1 << 20} {
		for _, n := range []int{1, 7, 40} {
			l := lineFile{parse: parseClaude, window: w}
			var joined []Turn
			before := ""
			for {
				pg, err := l.Turns(ctx, p, before, n)
				if err != nil || len(pg.Turns) > n {
					t.Fatalf("window %d, %d a page: %d turns, %v", w, n, len(pg.Turns), err)
				}
				joined = append(append([]Turn(nil), pg.Turns...), joined...)
				if !pg.More || len(pg.Turns) == 0 {
					break
				}
				before = pg.Turns[0].Cursor
			}
			if !reflect.DeepEqual(joined, all.Turns) {
				t.Errorf("window %d, %d a page: %d turns differ from the whole file's %d", w, n, len(joined), len(all.Turns))
			}
		}
	}
}

func TestTurnInFull(t *testing.T) {
	p := write(t, session()...)
	ctx, src := context.Background(), SourceFor("claude")
	page, _ := src.Turns(ctx, p, "", 50)
	d, err := src.Turn(ctx, p, page.Turns[1].Cursor)
	if err != nil || !reflect.DeepEqual(d.Turn, page.Turns[1]) {
		t.Fatalf("%+v %v", d.Turn, err)
	}
	var kinds []string
	for _, it := range d.Items {
		kinds = append(kinds, it.Kind)
	}
	if got := strings.Join(kinds, " "); got != "prompt prompt tool prompt text text" {
		t.Errorf("items: %s", got)
	}
	// the last line half written: not read yet
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprint(f, wrote("half", "half")[:40])
	f.Close()
	if again, err := src.Turns(ctx, p, "", 50); err != nil || !reflect.DeepEqual(again, page) {
		t.Errorf("a half written line changes nothing: %v", err)
	}
	// another file in its place
	if err := os.WriteFile(p, []byte(said("z", "human", "new")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Turn(ctx, p, page.Turns[1].Cursor); !errors.Is(err, ErrGone) {
		t.Errorf("a cursor of the file before: %v", err)
	}
	for _, c := range []string{"", "x", "-4.a", "12"} {
		if _, err := src.Turn(ctx, p, c); err == nil {
			t.Errorf("cursor %q taken", c)
		}
	}
}

func TestLongTurnIsCut(t *testing.T) {
	lines := []string{said("p", "human", "go")}
	for i := range 3 * MaxTurnItems {
		lines = append(lines, ran(fmt.Sprint("t", i), "a.go"))
	}
	p := write(t, append(lines, wrote("r", "Done."))...)
	src := SourceFor("claude")
	page, _ := src.Turns(context.Background(), p, "", 1)
	d, err := src.Turn(context.Background(), p, page.Turns[0].Cursor)
	if err != nil || !d.Cut || len(d.Items) != MaxTurnItems || d.Items[0].Kind != KindPrompt || d.Items[len(d.Items)-1].Text != "Done." || d.Turn.Tools != 3*MaxTurnItems {
		t.Fatalf("%d items, cut %v, %d tools, %v", len(d.Items), d.Cut, d.Turn.Tools, err)
	}
}

func TestGist(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "",
		"# Only a heading":                     "Only a heading",
		"```\ncode\n```\nAfter `it`.":          "After it.",
		"| a | b |\n|---|---|\n\nThe table.":   "The table.",
		"---\n> quoted":                        "quoted",
		"a [x] b [y](u) c":                     "a [x] b y c",
		"snake_case and a*b stay":              "snake_case and a*b stay",
		"Ends with a colon:":                   "Ends with a colon:",
		"unclosed [link](http":                 "unclosed [link](http",
		strings.Repeat("x", 2*maxGist) + "\ny": strings.Repeat("x", maxGist-1) + "…",
	} {
		if got := Gist(in); got != want {
			t.Errorf("Gist(%q) = %q, want %q", in, got, want)
		}
	}
}
