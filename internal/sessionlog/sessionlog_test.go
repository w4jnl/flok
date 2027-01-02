package sessionlog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/state"
)

func file(t *testing.T, dir, name string, prompts ...string) string {
	t.Helper()
	var b strings.Builder
	for i, p := range prompts {
		fmt.Fprintf(&b, `{"type":"user","uuid":"%s-%d","timestamp":"2027-01-01T10:0%d:00Z","origin":{"kind":"human"},"message":{"role":"user","content":%q}}`+"\n", name, i, i, p)
		fmt.Fprintf(&b, `{"type":"assistant","uuid":"%s-%da","timestamp":"2027-01-01T10:0%d:30Z","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}`+"\n", name, i, i)
	}
	p := filepath.Join(dir, name+".jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadAcrossClears(t *testing.T) {
	dir := t.TempDir()
	st := state.New(filepath.Join(dir, "state"))
	s1, s2, s3 := file(t, dir, "s1", "a", "b", "c"), file(t, dir, "s2", "d"), file(t, dir, "s3", "e", "f")
	at := time.Date(2027, 1, 1, 14, 5, 0, 0, time.UTC)
	if err := errors.Join(st.SetCleared(s2, s1, at), st.SetCleared(s3, s2, at.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	set := func(kind, transcript string) {
		if _, _, err := st.Update("%1", func(a *agent.Agent) state.Effects {
			a.Kind, a.State, a.Transcript = kind, agent.Working, transcript
			return state.Effects{}
		}); err != nil {
			t.Fatal(err)
		}
	}
	set("claude", s3)
	ctx := context.Background()
	read := func(q Query) Answer {
		t.Helper()
		q.Pane = "%1"
		a, err := Read(ctx, st, q)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	show := func(p *feed.Page) string {
		var out []string
		for _, x := range p.Turns {
			if !x.Cleared.IsZero() {
				out = append(out, "--"+x.Cleared.Format("15:04"))
			}
			out = append(out, x.Prompts[0].Text)
		}
		return strings.Join(out, " ")
	}
	all := read(Query{})
	if got := show(all.Page); got != "a b c --14:05 d --15:05 e f" || all.Page.More || !all.Running() {
		t.Fatalf("whole log: %q more %v", got, all.Page.More)
	}
	// page by page, over the files' borders
	var got []string
	before := ""
	for range 10 {
		p := read(Query{N: 2, Before: before}).Page
		got = append([]string{show(p)}, got...)
		if !p.More {
			break
		}
		before = p.Turns[0].Cursor
	}
	if s := strings.Join(got, " | "); s != "a b | c --14:05 d | --15:05 e f" {
		t.Errorf("pages: %s", s)
	}
	if d := read(Query{Turn: all.Page.Turns[0].Cursor}).Detail; d == nil || len(d.Items) != 2 || d.Items[0].Text != "a" || d.Turn.Cursor != all.Page.Turns[0].Cursor {
		t.Errorf("a turn from before the clears: %+v", d)
	}
	if again := read(Query{Tag: all.Tag}); !again.Same || again.Page != nil {
		t.Errorf("nothing new: %+v", again)
	}
	// only files the pane's record leads to are read
	for _, c := range []string{"other@0.x", "../s1@0.s1-0", "s1"} {
		if _, err := Read(ctx, st, Query{Pane: "%1", Turn: c}); !errors.Is(err, feed.ErrGone) {
			t.Errorf("cursor %q: %v", c, err)
		}
	}
	// a picture is reached through the line that says the agent sent it, also from before a clear
	pic := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(pic, []byte("\x89PNG\r\n\x1a\n not really"), 0o600); err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(s1)
	sent := fmt.Sprintf(`{"type":"user","uuid":"pic1","timestamp":"2100-01-01T10:00:00Z","message":{"role":"user","content":[]},"toolUseResult":{"attachments":[{"path":%q,"isImage":true}]}}`+"\n", pic)
	if err := os.WriteFile(s1, append(old, sent...), 0o600); err != nil {
		t.Fatal(err)
	}
	if img := read(Query{Item: "pic1"}).Image; img == nil || img.Mime != "image/png" {
		t.Errorf("a sent picture: %+v", img)
	}
	if ts := read(Query{}).Page.Turns; ts[2].Images != 1 || ts[1].Images != 0 {
		t.Errorf("the turn that sent it says so: %+v", ts)
	}
	for _, q := range []Query{{Item: "pic1", Index: 1}, {Item: "s1-0"}, {Item: pic}} {
		q.Pane = "%1"
		if _, err := Read(ctx, st, q); !errors.Is(err, feed.ErrImageGone) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	// just cleared: the new session has no file yet
	s4 := filepath.Join(dir, "s4.jsonl")
	if err := st.SetCleared(s4, s3, at); err != nil {
		t.Fatal(err)
	}
	set("claude", s4)
	if p := read(Query{}).Page; p == nil || !strings.HasSuffix(show(p), "e f") {
		t.Errorf("right after a clear the log is still there: %+v", p)
	}
	// the earliest file is gone: the log begins after it, and the note about it is swept
	os.Remove(s1)
	if p := read(Query{}).Page; show(p) != "d --15:05 e f" {
		t.Errorf("without the first file: %s", show(p))
	}
	_ = st.SetCleared(s4, s3, at)
	if _, err := os.Stat(filepath.Join(st.Dir, "cleared", "s2.json")); !os.IsNotExist(err) {
		t.Errorf("the note about a file that is gone stays: %v", err)
	}
	// no log: always with a reason
	set("copilot", "")
	if a := read(Query{}); !strings.Contains(a.Note, "copilot") {
		t.Errorf("copilot: %+v", a)
	}
	if a, err := Read(ctx, st, Query{Pane: "%9"}); err != nil || a.Note == "" {
		t.Errorf("no agent: %+v %v", a, err)
	}
}
