// Package feed turns an agent's transcript into a readable feed for the phone: the user's
// prompts, the assistant's text as it was written, and one short line per tool call, nothing
// of a tool's input or output but the pictures it sent to the user. Claude Code keeps a session's transcript as JSON lines (the
// path is in every hook payload); a Tail follows one file and hands out the items that
// appeared since it last looked.
package feed

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Item kinds.
const (
	KindPrompt = "prompt" // what the user typed
	KindText   = "text"   // what the assistant wrote (markdown)
	KindTool   = "tool"   // a tool call, as one line ("Ran go test ./...", "Read notes.go")
	KindImages = "images" // pictures the agent sent to the user, Text their caption
	KindNote   = "note"   // something about the session itself ("Context compacted", "Interrupted")
)

// Bounds. MaxItems is how many items a feed keeps and a Reset frame carries, the newest
// keepLast of them whatever they are; MaxText cuts a prompt or a text block (runes); MaxLine a
// tool line.
const (
	keepLast = MaxItems / 2
	MaxItems = 80
	MaxText  = 6000
	MaxLine  = 120
)

// Item is one entry of the feed.
type Item struct {
	ID   string    `json:"id"`
	Kind string    `json:"kind"`
	At   time.Time `json:"at,omitzero"`
	Text string    `json:"text"`
	Tool string    `json:"tool,omitempty"` // KindTool: the tool's name, for an icon
	From string    `json:"from,omitempty"` // KindPrompt: the agent that sent it; "" = the user

	Images []Image `json:"images,omitempty"` // KindImages
}

// Feed is what travels: the items of one pane. Reset says the list replaces what the reader
// has (a new subscription, a new transcript); otherwise the items are appended. Note says why
// there is nothing to read when there is not (no transcript for this agent, a host too old).
type Feed struct {
	Pane  string `json:"pane"`
	Reset bool   `json:"reset,omitempty"`
	Note  string `json:"note,omitempty"`
	Items []Item `json:"items,omitempty"`
}

// Tail follows one transcript file. It is safe for one reader at a time per Tail; the methods
// lock, so a tick that overlaps the previous one is harmless.
type Tail struct {
	mu    sync.Mutex
	path  string
	off   int64
	rest  []byte // an incomplete last line, kept until it is finished
	items []Item // the last MaxItems seen
	sent  bool   // whether the reader got a Reset with the items so far

	window int64 // the next first read's share of the file's end
}

// NewTail starts following path: from its beginning, or in a large file from near its end,
// where the items to keep are.
func NewTail(path string) *Tail { return &Tail{path: path, window: firstWindow} }

// firstWindow is how much of a large transcript's end is read at first; four times as much
// while that holds too few items, so a file of hundreds of megabytes costs no full read.
const firstWindow = 8 << 20

// Path is the file this Tail follows.
func (t *Tail) Path() string { return t.path }

// Next reads what was appended since the last call and returns the frame to send: a Reset with
// everything kept the first time (even when empty), then only new items; nil when there is
// nothing new. A file that shrank (a new session took the name) is read again from the start.
func (t *Tail) Next() (*Feed, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fresh, err := t.read()
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if !t.sent {
		t.sent = true
		return &Feed{Reset: true, Items: append([]Item(nil), t.items...)}, nil
	}
	if len(fresh) == 0 {
		return nil, nil
	}
	return &Feed{Items: fresh}, nil
}

// read appends the complete new lines' items to t.items and returns them.
func (t *Tail) read() ([]Item, error) {
	f, err := os.Open(t.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() < t.off { // truncated: start over
		t.off, t.rest, t.items, t.sent, t.window = 0, nil, nil, false, firstWindow
	}
	for w := t.window; t.off == 0 && len(t.items) == 0 && w > 0 && w < st.Size(); w *= 4 {
		items, err := t.from(f, st.Size()-w, true)
		if err != nil || len(items) >= MaxItems {
			t.items = Keep(items)
			return t.items, err
		}
		t.off, t.rest = 0, nil
	}
	fresh, err := t.from(f, t.off, false)
	if len(fresh) > 0 {
		t.items = Keep(append(t.items, fresh...))
	}
	return fresh, err
}

// from reads the lines after off; cut says off is likely inside one, which is skipped.
func (t *Tail) from(f *os.File, off int64, cut bool) ([]Item, error) {
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	t.off = off
	var fresh []Item
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		t.off += int64(len(line))
		switch {
		case cut:
			cut = err != nil
		case len(line) > 0 && err == nil:
			if len(t.rest) > 0 {
				line = append(t.rest, line...)
				t.rest = nil
			}
			if it, ok := Parse(line); ok {
				fresh = append(fresh, it)
			}
		case len(line) > 0: // no newline yet: keep it for the next read
			t.rest = append(t.rest, line...)
		}
		if err != nil {
			return fresh, nil
		}
	}
}

// Keep cuts a feed to MaxItems. One long answer runs more tools than that, and the prompt it
// answers must not scroll out behind them: among the items before the newest keepLast, the
// oldest tool lines go first, then the oldest of the rest.
func Keep(items []Item) []Item { return keep(items, MaxItems, keepLast) }

func keep(items []Item, most, last int) []Item {
	drop := len(items) - most
	if drop <= 0 {
		return items
	}
	old := items[:len(items)-last]
	out := make([]Item, 0, len(items))
	for _, it := range old {
		if it.Kind == KindTool && drop > 0 {
			drop--
			continue
		}
		out = append(out, it)
	}
	return append(append([]Item(nil), out[drop:]...), items[len(items)-last:]...)
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
