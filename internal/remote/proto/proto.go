// Package proto is the line protocol between a local flok and `flok serve --stdio` on a remote
// host: one JSON object per line, in both directions, over ssh's stdio. Unknown frame types
// and fields are ignored, so additions stay compatible; a change an older side would misread
// bumps Version and the local refuses the hello.
package proto

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"github.com/w4jnl/flok/internal/feed"
	"io"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/answer"
	"github.com/w4jnl/flok/internal/merge"
	"github.com/w4jnl/flok/internal/notes"
)

const (
	// Version of the protocol; the remote's hello carries it.
	Version = 1
	// MaxLine bounds one frame; a snapshot of a busy server is a few hundred KB.
	MaxLine = 4 << 20
	// MaxAnswerLine bounds a frame to a host whose serve advertises FeatureBigFrames: an answer
	// carries its files as base64, a few photos are more than MaxLine.
	MaxAnswerLine = answer.MaxBody + 1<<20
)

// Frame types. Remote to local: hello, snap, event, pong, error. Local to remote: goto, seen,
// visible, ping.
const (
	TypeHello   = "hello"
	TypeSnap    = "snap"
	TypeEvent   = "event"
	TypePong    = "pong"
	TypeError   = "error"
	TypeGoto    = "goto"
	TypeSeen    = "seen"
	TypeVisible = "visible"
	TypePing    = "ping"
	TypeRequest = "request" // remote to local: a flok key pressed inside the host's tmux
	TypeNotify  = "notify"  // local to remote: show a short message on the host's status line
	TypePrefix  = "prefix"  // local to remote: the local tmux prefix, for the host's tmux to take while served
	TypeAnswer  = "answer"  // local to remote: type into an agent pane (an answer from the phone)
	TypeCapture = "capture" // local to remote: stream a pane's visible screen (On), or stop (the phone looks at it)
	TypeScreen  = "screen"  // remote to local: a captured pane's screen, whenever it changed
	TypeFeed    = "feed"    // remote to local: a captured pane's feed (feed.Feed), a Reset first, then what was added
	TypeAck     = "ack"     // remote to local: the outcome of an answer (ID, Error)
	TypeNotes   = "notes"   // local to remote: claim this host's session reports (Name, On, Take, Since); remote to local: who holds the claim (Name, On = granted)
	TypeReport  = "report"  // remote to local: a session's record for nt (notes.Record), whenever it changed
)

// Frame is one line; Type says which payload field is set.
type Frame struct {
	Type  string    `json:"type"`
	Hello *Hello    `json:"hello,omitempty"`
	Snap  *Snapshot `json:"snap,omitempty"`
	Event *Event    `json:"event,omitempty"`
	Error string    `json:"error,omitempty"`
	Goto  *Goto     `json:"goto,omitempty"`
	Pane  string    `json:"pane,omitempty"` // seen
	On    bool      `json:"on,omitempty"`   // visible
	// visible: the tmux option in which the local side's work pane leaves its client's tty
	// (ClientOption), so the serve drives that client and not another one attached there
	Client string    `json:"client,omitempty"`
	Cmd    string    `json:"cmd,omitempty"`  // request: toggle | hide | focus | jump | next | prev | keep-awake | host …
	Text   string    `json:"text,omitempty"` // notify
	Key    string    `json:"key,omitempty"`  // prefix: a tmux key name such as C-a
	Keys   []KeyBind `json:"keys,omitempty"` // prefix: the mapped keys ([keys] map) the host's tmux binds as well
	// answer / ack: what to type into which pane, the request id and its outcome; capture /
	// screen: the pane (Pane, On) and its text
	ID     string         `json:"id,omitempty"`
	Answer *answer.Answer `json:"answer,omitempty"`
	Screen *Screen        `json:"screen,omitempty"`
	Feed   *feed.Feed     `json:"feed,omitempty"`
	// notes: the importer's name, whether it claims (On) or lets go, whether it takes the claim
	// from another (Take), and the cursor the host resends from (Since); report: the record
	Name   string        `json:"name,omitempty"`
	Take   bool          `json:"take,omitempty"`
	Since  time.Time     `json:"since,omitzero"`
	Report *notes.Record `json:"report,omitempty"`
}

// Screen is a pane's visible text, sent while captured (the phone is looking at it).
type Screen struct {
	Pane    string       `json:"pane"`
	Text    string       `json:"text"`
	Suggest string       `json:"suggest,omitempty"` // what the agent proposes to say next (poller.Shown)
	Menu    *answer.Menu `json:"menu,omitempty"`    // the list it shows, to pick from
}

// KeyBind is one mapped key: a tmux key name and the flok key command it runs.
type KeyBind struct {
	Key string `json:"key"`
	Cmd string `json:"cmd"`
}

// Hello opens the stream.
type Hello struct {
	Proto       int      `json:"proto"`
	Version     string   `json:"version"` // flok version on the host
	Hostname    string   `json:"hostname"`
	PID         int      `json:"pid"`
	TmuxVersion string   `json:"tmux_version"`
	StateDir    string   `json:"state_dir"`
	Warnings    []string `json:"warnings,omitempty"`
	Features    []string `json:"features,omitempty"` // what this serve can do; an older flok sends none
}

// Features a serve advertises in its hello. The local side checks them before relying on a
// behaviour, and a flok too old to send any is taken as having none, which is what it has.
const (
	FeatureKeys   = "keys"   // binds flok's keys in the host's tmux and relays them (request frames)
	FeaturePrefix = "prefix" // takes the local prefix on a prefix frame
	FeatureNotify = "notify" // shows notify frames on the status line
	FeatureKeyMap = "keymap" // binds the mapped keys of a prefix frame and relays `last …`
	FeatureAnswer = "answer" // types answer frames into agent panes and streams captured screens (the phone)
	// FeatureLongText: an answer's text may be long and multi-line (pasted through a buffer);
	// FeatureFiles: an answer may carry a file, saved in the host's state dir and typed as its path;
	// FeatureForm: an answer may fill a question form, driven into the agent's pane key by key.
	FeatureLongText = "long-text"
	FeatureFiles    = "files"
	FeatureForm     = "form"
	FeatureMenu     = "menu" // an answer may pick a line of a list on the agent's screen (answer.Pick)
	// FeatureNotes: streams the sessions' records (report frames) to the flok that claims them.
	FeatureNotes = "notes"
	// FeatureFeed: streams a captured pane's feed (feed frames) besides its screen.
	FeatureFeed = "feed"
	// FeatureBigFrames: reads frames of up to MaxAnswerLine; an older serve ends the session
	// over anything beyond MaxLine.
	FeatureBigFrames = "big-frames"
)

// ServeFeatures is what this flok's serve advertises.
var ServeFeatures = []string{FeatureKeys, FeaturePrefix, FeatureNotify, FeatureKeyMap, FeatureAnswer, FeatureLongText, FeatureFiles, FeatureForm, FeatureMenu, FeatureNotes, FeatureFeed, FeatureBigFrames}

// Has says whether the hello advertised a feature.
func (h *Hello) Has(feature string) bool {
	if h == nil {
		return false
	}
	for _, f := range h.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// Snapshot is the host's merged view, the tagged twin of merge.Snapshot without its
// write-back fields (the host's poller persists those itself).
type Snapshot struct {
	Spaces   []Space       `json:"spaces"`
	Agents   []agent.Agent `json:"agents"`
	Focus    Focus         `json:"focus"`
	Unseen   int           `json:"unseen"`
	Warnings []string      `json:"warnings,omitempty"`
	Server   string        `json:"server,omitempty"` // the tmux server's identity: names given to its panes end with it
	TakenAt  time.Time     `json:"taken_at"`
}

type Space struct {
	SessionID   string      `json:"session_id"`
	SessionName string      `json:"session_name"`
	Path        string      `json:"path,omitempty"`
	Branch      string      `json:"branch,omitempty"`
	Attached    bool        `json:"attached"`
	Current     bool        `json:"current"`
	Rollup      agent.State `json:"rollup,omitempty"`
	AgentCount  int         `json:"agent_count"`
}

type Focus struct {
	ClientTTY   string `json:"client_tty,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	SessionName string `json:"session_name,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	PaneID      string `json:"pane_id,omitempty"`
	Found       bool   `json:"found"`
}

// Event is a sound-worthy transition the host did not play (the local side does).
type Event struct {
	Pane string `json:"pane"`
	Kind string `json:"kind"` // done | blocked | error
}

// Goto asks the host to move its attached client (the work pane's ssh session).
type Goto struct {
	Session string `json:"session"`
	Window  string `json:"window,omitempty"`
	Pane    string `json:"pane,omitempty"`
}

// FromMerge converts the host's merge for the wire.
func FromMerge(s merge.Snapshot) Snapshot {
	out := Snapshot{Agents: s.Agents, Unseen: s.Unseen, Warnings: s.Warnings, Server: s.Server, TakenAt: s.TakenAt,
		Focus: Focus{ClientTTY: s.Focus.ClientTTY, SessionID: s.Focus.SessionID, SessionName: s.Focus.SessionName,
			WindowID: s.Focus.WindowID, PaneID: s.Focus.PaneID, Found: s.Focus.Found}}
	for _, sp := range s.Spaces {
		out.Spaces = append(out.Spaces, Space{SessionID: sp.SessionID, SessionName: sp.SessionName, Path: sp.Path, Branch: sp.Branch,
			Attached: sp.Attached, Current: sp.Current, Rollup: sp.Rollup, AgentCount: sp.AgentCount})
	}
	return out
}

// ToMerge is the local side's view of a host, ready for merge.Federate. A flok from before the
// paused state sends a paused agent as working with the reason waiting: it is paused here.
func (s Snapshot) ToMerge() merge.Snapshot {
	agents := append([]agent.Agent(nil), s.Agents...)
	for i := range agents {
		if agents[i].State == agent.Working && agents[i].Reason == "waiting" {
			agents[i].State = agent.Paused
		}
	}
	out := merge.Snapshot{Agents: agents, Unseen: s.Unseen, Warnings: s.Warnings, Server: s.Server, TakenAt: s.TakenAt,
		Focus: merge.Focus{ClientTTY: s.Focus.ClientTTY, SessionID: s.Focus.SessionID, SessionName: s.Focus.SessionName,
			WindowID: s.Focus.WindowID, PaneID: s.Focus.PaneID, Found: s.Focus.Found}}
	for _, sp := range s.Spaces {
		out.Spaces = append(out.Spaces, agent.Space{SessionID: sp.SessionID, SessionName: sp.SessionName, Path: sp.Path, Branch: sp.Branch,
			Attached: sp.Attached, Current: sp.Current, Rollup: sp.Rollup, AgentCount: sp.AgentCount})
	}
	return out
}

// Write sends one frame.
func Write(w io.Writer, f Frame) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// ErrLineTooLong is returned for a frame over the reader's limit; the stream is unusable after it.
var ErrLineTooLong = errors.New("frame exceeds the size limit")

// Reader parses frames. Lines that are not JSON objects are skipped (a chatty remote shell
// profile prints before flok starts) and handed to Noise when set.
type Reader struct {
	r     *bufio.Reader
	Noise func(line string)
	Max   int // the longest frame it takes; 0 = MaxLine
}

func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReaderSize(r, 64<<10)} }

// Next returns the next frame; io.EOF when the stream ended cleanly.
func (r *Reader) Next() (Frame, error) {
	for {
		line, err := r.line()
		if err != nil {
			return Frame{}, err
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if line[0] != '{' {
			if r.Noise != nil {
				r.Noise(string(line))
			}
			continue
		}
		var f Frame
		if err := json.Unmarshal(line, &f); err != nil {
			if r.Noise != nil {
				r.Noise(string(line))
			}
			continue
		}
		return f, nil
	}
}

func (r *Reader) line() ([]byte, error) {
	var buf []byte
	max := r.Max
	if max <= 0 {
		max = MaxLine
	}
	for {
		part, isPrefix, err := r.r.ReadLine()
		if err != nil {
			if err == io.EOF && len(buf) > 0 {
				return buf, nil
			}
			return nil, err
		}
		buf = append(buf, part...)
		if len(buf) > max {
			return nil, ErrLineTooLong
		}
		if !isPrefix {
			return buf, nil
		}
	}
}
