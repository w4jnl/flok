package feed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The log of a session: its turns, each one request with the answer it got. Nothing in these
// types says which agent wrote them: a Source reads one agent's files into them.

// Turn states.
const (
	TurnOpen        = "open" // no end seen: the agent works on it, or its session ended in the middle
	TurnDone        = "done"
	TurnInterrupted = "interrupted"
)

// Prompt is one request of a turn: the one that started it, or one sent while it ran.
type Prompt struct {
	At   time.Time `json:"at,omitzero"`
	From string    `json:"from,omitempty"` // the agent that sent it; "" = the user
	Text string    `json:"text"`
}

// Turn is one row of the log. Reply is the agent's own answer in a line; when background work
// woke the agent after it, Later is the last thing it said since. Both are its words, cut.
type Turn struct {
	Cursor  string    `json:"cursor"` // names the turn to its Source, and the page before it
	Prompts []Prompt  `json:"prompts"`
	Reply   string    `json:"reply,omitempty"`
	Later   string    `json:"later,omitempty"`
	LaterAt time.Time `json:"later_at,omitzero"`
	Ended   time.Time `json:"ended,omitzero"` // the last thing that happened in it
	State   string    `json:"state"`
	Tools   int       `json:"tools,omitempty"`
	Images  int       `json:"images,omitempty"` // pictures the agent sent in it
	Doing   string    `json:"doing,omitempty"`  // an open turn's last tool line
	Cleared time.Time `json:"cleared,omitzero"` // the conversation was cleared just before this turn
}

// At is when the turn started.
func (t Turn) At() time.Time {
	if len(t.Prompts) == 0 {
		return time.Time{}
	}
	return t.Prompts[0].At
}

// Page is a run of turns, oldest first; More says there are turns before them.
type Page struct {
	Turns []Turn `json:"turns"`
	More  bool   `json:"more,omitempty"`
}

// Detail is one turn in full, as feed items. Cut says some are left out (a very long turn).
type Detail struct {
	Turn  Turn   `json:"turn"`
	Items []Item `json:"items"`
	Cut   bool   `json:"cut,omitempty"`
}

// Source reads the sessions of one kind of agent. A session is what its hooks name (a file for
// Claude Code); a cursor is the Source's own, nobody else looks into it.
type Source interface {
	// Turns returns the last n turns before the cursor, "" = up to the end.
	Turns(ctx context.Context, session, before string, n int) (Page, error)
	// Turn returns one turn in full.
	Turn(ctx context.Context, session, cursor string) (Detail, error)
	// Item returns one item by its id, ErrGone when the session has none.
	Item(ctx context.Context, session, id string) (Item, error)
}

// sources by agent id (agent.Adapter.ID). A new agent's log is a parser for its lines, or a
// Source of its own when its sessions are no line files.
var sources = map[string]Source{
	"claude": lineFile{parse: parseClaude},
}

// SourceFor is the reader of an agent's sessions, nil when flok has none.
func SourceFor(kind string) Source { return sources[kind] }

// ErrGone: a cursor names a turn that is not there (the file was replaced).
var ErrGone = errors.New("that turn is no longer in the session's file")

const (
	// turnWindow is how much of the file's end is read for a page at first, doubled until it
	// holds enough turns: half a gigabyte of transcript costs no full read.
	turnWindow   = 8 << 20
	maxPrompt    = 600 // runes of a prompt in the log; the turn itself has it whole
	maxGist      = 300
	MaxTurnItems = 400
	maxTurnText  = 512 << 10 // bytes of text in a turn in full
)

// lineFile is a Source over a file of JSON lines that is only ever added to.
type lineFile struct {
	parse  func(line []byte) (Item, Mark, bool)
	window int64 // tests: turnWindow
}

// cursor: the offset of the turn's first line and its item's id, which tells a replaced file.
func cursorOf(off int64, id string) string { return strconv.FormatInt(off, 10) + "." + id }

func parseCursor(c string) (off int64, id string, err error) {
	o, id, ok := strings.Cut(c, ".")
	off, err = strconv.ParseInt(o, 10, 64)
	if !ok || err != nil || off < 0 {
		return 0, "", errors.New("not a cursor")
	}
	return off, id, nil
}

func (l lineFile) Turns(ctx context.Context, path, before string, n int) (Page, error) {
	f, err := os.Open(path)
	if err != nil {
		return Page{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Page{}, err
	}
	end := st.Size()
	if before != "" {
		off, _, err := parseCursor(before)
		if err != nil {
			return Page{}, err
		}
		if off > end {
			return Page{}, ErrGone
		}
		end = off
	}
	w := l.window
	if w <= 0 {
		w = turnWindow
	}
	for ; ; w *= 2 {
		start := max(0, end-w)
		b := builder{}
		if err := l.scan(ctx, f, start, end, func(off int64, it Item, m Mark, ok bool) bool {
			b.add(off, it, m, ok)
			return true
		}); err != nil {
			return Page{}, err
		}
		turns := b.turns
		if start > 0 && len(turns) > 0 {
			turns = turns[1:] // its start may be a prompt that belongs to the turn before
		}
		if start > 0 && len(turns) < n {
			continue
		}
		p := Page{More: start > 0}
		if drop := len(turns) - n; drop > 0 {
			turns, p.More = turns[drop:], true
		}
		for _, t := range turns {
			p.Turns = append(p.Turns, t.done())
		}
		return p, nil
	}
}

func (l lineFile) Turn(ctx context.Context, path, cursor string) (Detail, error) {
	start, id, err := parseCursor(cursor)
	if err != nil {
		return Detail{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return Detail{}, err
	}
	defer f.Close()
	var d Detail
	b := builder{}
	first := true
	err = l.scan(ctx, f, start, 1<<62, func(off int64, it Item, m Mark, ok bool) bool {
		if first && (!ok || it.ID != id || off != start) {
			return false
		}
		first = false
		b.add(off, it, m, ok)
		if len(b.turns) > 1 {
			return false
		}
		if ok {
			d.Items = append(d.Items, it)
			if len(d.Items) > 2*MaxTurnItems { // memory: a turn nobody ends
				d.Items, d.Cut = trim(d.Items), true
			}
		}
		return true
	})
	if err != nil {
		return Detail{}, err
	}
	if first || len(b.turns) == 0 {
		return Detail{}, ErrGone
	}
	if len(d.Items) > MaxTurnItems {
		d.Items, d.Cut = trim(d.Items), true
	}
	size := 0
	for i := len(d.Items) - 1; i > 0; i-- {
		if size += len(d.Items[i].Text); size > maxTurnText {
			d.Items, d.Cut = append(d.Items[:1:1], d.Items[i+1:]...), true
			break
		}
	}
	d.Turn = b.turns[0].done()
	return d, nil
}

// Item looks near the end first, where what is on a phone mostly is. Only a line with the id in
// it is parsed.
func (l lineFile) Item(ctx context.Context, path, id string) (Item, error) {
	if id == "" {
		return Item{}, ErrGone
	}
	f, err := os.Open(path)
	if err != nil {
		return Item{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Item{}, err
	}
	with := lineFile{parse: func(line []byte) (Item, Mark, bool) {
		if !bytes.Contains(line, []byte(id)) {
			return Item{}, MarkNone, false
		}
		return l.parse(line)
	}}
	end := st.Size()
	for _, start := range []int64{max(0, end-turnWindow), 0} {
		var found *Item
		if err := with.scan(ctx, f, start, end, func(_ int64, it Item, _ Mark, ok bool) bool {
			if ok && it.ID == id {
				found = &it
			}
			return found == nil
		}); err != nil {
			return Item{}, err
		}
		if found != nil {
			return *found, nil
		}
		if end = start; end == 0 {
			break
		}
	}
	return Item{}, ErrGone
}

// trim keeps a turn's prompt and its newest items, the oldest tool lines going first.
func trim(items []Item) []Item {
	return append(items[:1:1], keep(items[1:], MaxTurnItems-1, MaxTurnItems/2)...)
}

// scan hands fn the lines that start in [start, end); a start inside a line skips to the next.
// The last line counts only when it is finished. fn returns false to stop.
func (l lineFile) scan(ctx context.Context, f *os.File, start, end int64, fn func(off int64, it Item, m Mark, ok bool) bool) error {
	off := start
	if start > 0 {
		off-- // the byte before tells whether start is a line's first
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 256<<10)
	if start > 0 {
		skip, err := r.ReadBytes('\n')
		off += int64(len(skip))
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
	for off < end {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		at := off
		off += int64(len(line))
		if it, m, ok := l.parse(line); ok || m != MarkNone {
			if !fn(at, it, m, ok) {
				return nil
			}
		}
	}
	return nil
}

// builder makes turns of a session's lines.
type builder struct{ turns []*building }

type building struct {
	Turn
	reply, later string // the texts Reply and Later are made of
	woken        bool   // background work went on after an answer
}

func (b *builder) add(off int64, it Item, m Mark, ok bool) {
	var cur *building
	if n := len(b.turns); n > 0 {
		cur = b.turns[n-1]
	}
	if ok && it.Kind == KindPrompt {
		p := Prompt{At: it.At, From: it.From, Text: cut(it.Text, maxPrompt)}
		// a second prompt before any answer, or one the running turn took in, is that turn's
		if cur != nil && cur.State == TurnOpen && (m == MarkMidTurn || (cur.reply == "" && cur.Tools == 0)) {
			cur.Prompts = append(cur.Prompts, p)
			return
		}
		b.turns = append(b.turns, &building{Turn: Turn{Cursor: cursorOf(off, it.ID), Prompts: []Prompt{p}, State: TurnOpen}})
		return
	}
	if cur == nil {
		return
	}
	switch m {
	case MarkWake:
		cur.woken = cur.woken || cur.reply != ""
		return
	case MarkEnd:
		if cur.State == TurnOpen {
			cur.State = TurnDone
		}
		return
	case MarkInterrupted:
		cur.State, cur.Ended = TurnInterrupted, it.At
		return
	}
	switch it.Kind {
	case KindText:
		cur.State, cur.Ended, cur.Doing = TurnOpen, it.At, ""
		if cur.woken {
			cur.later, cur.LaterAt = it.Text, it.At
		} else {
			cur.reply = it.Text
		}
	case KindTool:
		cur.State, cur.Ended, cur.Doing = TurnOpen, it.At, it.Text
		cur.Tools++
	case KindImages:
		cur.Images += len(it.Images)
	}
}

func (b *building) done() Turn {
	t := b.Turn
	t.Reply, t.Later = Gist(b.reply), Gist(b.later)
	if t.State != TurnOpen {
		t.Doing = ""
	}
	return t
}

// Gist is the first line of an answer that says something, markdown taken off: what stands for
// the whole answer in the log. A line that only announces the next ("Two things:") brings it
// along; a heading counts only when nothing else follows.
func Gist(text string) string {
	heading, got, code := "", "", false
	for len(text) > 0 && utf8.RuneCountInString(got) < maxGist {
		var l string
		l, text, _ = strings.Cut(text, "\n")
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "```") {
			code = !code
			continue
		}
		if code || l == "" || strings.HasPrefix(l, "|") || strings.Trim(l, "-*_ ") == "" {
			continue
		}
		plain := plainText(l)
		if plain == "" {
			continue
		}
		if strings.HasPrefix(l, "#") && got == "" {
			if heading == "" {
				heading = plain
			}
			continue
		}
		if got != "" {
			got += " " + plain
			break
		}
		if got = plain; !strings.HasSuffix(plain, ":") {
			break
		}
	}
	if got == "" {
		got = heading
	}
	return cut(got, maxGist)
}

// plainText takes the markdown off one line: list and quote marks, emphasis, code ticks, links.
func plainText(l string) string {
	l = strings.TrimLeft(l, "#>*-+ \t")
	var b bytes.Buffer
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '`', strings.HasPrefix(l[i:], "**"), strings.HasPrefix(l[i:], "__"):
			if l[i] != '`' {
				i++
			}
			continue
		case l[i] == '[':
			if name, rest, ok := strings.Cut(l[i+1:], "]("); ok && !strings.Contains(name, "[") {
				if url, _, ok := strings.Cut(rest, ")"); ok {
					b.WriteString(name)
					i += len(name) + len(url) + 3
					continue
				}
			}
		}
		b.WriteByte(l[i])
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
