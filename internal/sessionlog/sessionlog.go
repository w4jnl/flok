// Package sessionlog answers questions about an agent's session log: a page of its turns, or
// one turn in full. It knows the pane's hook record and the sessions a /clear left behind, and
// leaves the files to the agent's feed.Source. `flok log` asks it here, and on a host over ssh
// (`flok log --json`).
package sessionlog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/state"
)

// Query names a pane of this machine and what is asked of its log.
type Query struct {
	Pane   string
	Before string // the page before this turn
	Turn   string // this turn in full, instead of a page
	N      int    // turns a page; 0 = PageSize
	Tag    string // the Answer's the caller has: nothing new answers Same

	Item  string // a picture instead: the feed item it came with,
	Index int    // which of its images,
	Small bool   // and whether the size for the feed will do
}

// PageSize is a page's turns, MaxPage the most one may ask for.
const (
	PageSize = 40
	MaxPage  = 1000
)

// Answer is what `flok log --json` prints.
type Answer struct {
	Kind   string        `json:"kind,omitempty"`  // the agent's id
	State  agent.State   `json:"state,omitempty"` // of the agent now: an open turn is only running while it works
	Reason string        `json:"reason,omitempty"`
	Tag    string        `json:"tag,omitempty"`  // of the session as read: its size and the state
	Same   bool          `json:"same,omitempty"` // nothing changed since the Query's tag
	Page   *feed.Page    `json:"page,omitempty"`
	Detail *feed.Detail  `json:"detail,omitempty"`
	Image  *feed.Picture `json:"image,omitempty"`
	Note   string        `json:"note,omitempty"` // why there is no log to read
}

// Read answers q from this machine's state dir and the agent's own files.
func Read(ctx context.Context, st *state.Store, q Query) (Answer, error) {
	a, hooked := st.LoadAgents()[q.Pane]
	if !hooked {
		return Answer{Note: "no log for this pane: flok's hooks have not seen an agent there (flok install)"}, nil
	}
	ans := Answer{Kind: a.Kind, State: a.State, Reason: a.Reason}
	src := feed.SourceFor(a.Kind)
	switch {
	case src == nil:
		ans.Note = fmt.Sprintf("flok cannot read the sessions of %s yet", a.Kind)
		return ans, nil
	case a.Transcript == "":
		ans.Note = "the agent has not named its session yet: its next prompt does"
		return ans, nil
	}
	if q.Item != "" {
		p, err := picture(ctx, st, src, a.Transcript, q)
		if err != nil {
			return ans, err
		}
		ans.Image = &p
		return ans, nil
	}
	fi, err := os.Stat(a.Transcript)
	if errors.Is(err, os.ErrNotExist) {
		ans.Note = "nothing in this session yet"
		if prev, ok := st.Cleared(a.Transcript); !ok || prev.Transcript == "" {
			return ans, nil
		}
		ans.Note = ""
	} else if err != nil {
		return ans, err
	}
	if fi != nil {
		ans.Tag = fmt.Sprintf("%s-%d-%s-%s", key(a.Transcript), fi.Size(), a.State, a.Reason)
	}
	if q.Tag != "" && q.Tag == ans.Tag {
		ans.Same = true
		return ans, nil
	}
	if q.Turn != "" {
		c, ok := find(st, a.Transcript, q.Turn)
		if !ok {
			return ans, feed.ErrGone
		}
		d, err := src.Turn(ctx, c.path, c.inner)
		if err != nil {
			return ans, err
		}
		d.Turn.Cursor = q.Turn
		ans.Detail = &d
		return ans, nil
	}
	p, err := page(ctx, st, src, a.Transcript, q)
	ans.Page = &p
	return ans, err
}

// A cursor outside is the session's key and the Source's cursor.
type place struct{ path, inner string }

func key(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

// find walks back from the pane's session to the one the cursor is in: only files that the
// pane's own record leads to are ever read.
func find(st *state.Store, path, cursor string) (place, bool) {
	k, inner, ok := strings.Cut(cursor, "@")
	if !ok {
		return place{}, false
	}
	for range maxSessions {
		if key(path) == k {
			return place{path, inner}, true
		}
		prev, ok := st.Cleared(path)
		if !ok {
			break
		}
		path = prev.Transcript
	}
	return place{}, false
}

// oneImage: a large picture takes its pixels in memory, so they are read one after the other.
var oneImage = make(chan struct{}, 1)

// picture reads an image of a feed item, in the pane's session or one it cleared: a file is
// only ever reached through the line that says the agent sent it.
func picture(ctx context.Context, st *state.Store, src feed.Source, path string, q Query) (feed.Picture, error) {
	select {
	case oneImage <- struct{}{}:
		defer func() { <-oneImage }()
	case <-ctx.Done():
		return feed.Picture{}, ctx.Err()
	}
	for range maxSessions {
		it, err := src.Item(ctx, path, q.Item)
		if err == nil {
			if q.Index < 0 || q.Index >= len(it.Images) {
				break
			}
			return it.Images[q.Index].Read(q.Small)
		}
		if !errors.Is(err, feed.ErrGone) && !errors.Is(err, os.ErrNotExist) {
			return feed.Picture{}, err
		}
		prev, ok := st.Cleared(path)
		if !ok {
			break
		}
		path = prev.Transcript
	}
	return feed.Picture{}, feed.ErrImageGone
}

// maxSessions bounds the way back through cleared sessions.
const maxSessions = 100

func page(ctx context.Context, st *state.Store, src feed.Source, path string, q Query) (feed.Page, error) {
	n := q.N
	if n <= 0 {
		n = PageSize
	}
	n = min(n, MaxPage)
	before := ""
	if q.Before != "" {
		c, ok := find(st, path, q.Before)
		if !ok {
			return feed.Page{}, feed.ErrGone
		}
		path, before = c.path, c.inner
	}
	var out feed.Page
	for range maxSessions {
		p, err := src.Turns(ctx, path, before, n-len(out.Turns))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return out, err
		}
		for i := range p.Turns {
			p.Turns[i].Cursor = key(path) + "@" + p.Turns[i].Cursor
		}
		prev, more := st.Cleared(path)
		if more && !p.More && len(p.Turns) > 0 {
			p.Turns[0].Cleared = prev.At
		}
		out.Turns = append(p.Turns, out.Turns...)
		out.More = p.More || more
		if p.More || !more || len(out.Turns) >= n {
			break
		}
		path, before = prev.Transcript, ""
	}
	return out, nil
}

// Running says whether an open turn of this answer is being worked on right now.
func (a Answer) Running() bool {
	return a.State == agent.Working || a.State == agent.Blocked
}

// Took is how long a turn took, zero while that is unknown.
func Took(t feed.Turn) time.Duration {
	if t.Ended.IsZero() || t.At().IsZero() || t.Ended.Before(t.At()) {
		return 0
	}
	return t.Ended.Sub(t.At())
}
