package poller

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/merge"
	"github.com/w4jnl/flok/internal/rules"
	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/tmux"
	"github.com/w4jnl/flok/internal/tmux/tmuxtest"
)

func newTestPoller(t *testing.T) (*Poller, *tmuxtest.Fake) {
	t.Helper()
	cfg := config.Default()
	cfg.Sounds.Enabled = false
	ft := &tmuxtest.Fake{Screens: map[string]string{}}
	return New(Deps{Cfg: cfg, Tmux: ft, Store: state.New(t.TempDir())}), ft
}

func TestCaptureAllSplitsOneInvocation(t *testing.T) {
	f := &tmuxtest.Fake{Screens: map[string]string{"%1": "one a\none b\n", "%2": "\n╭──╮\n│ > │\n╰──╯\n"}}
	got := CaptureAll(f, []string{"%1", "%2"}, 0)
	if len(f.Calls) != 1 {
		t.Fatalf("want one tmux call, got %d", len(f.Calls))
	}
	for pane, want := range f.Screens {
		if got[pane] != want {
			t.Errorf("%s: got %q want %q", pane, got[pane], want)
		}
	}
}

func TestCaptureAllFallsBackForMissingPane(t *testing.T) {
	f := &tmuxtest.Fake{Screens: map[string]string{"%1": "first\n", "%3": "third\n"}}
	got := CaptureAll(f, []string{"%1", "%2", "%3"}, 0)
	if got["%1"] != "first\n" || got["%3"] != "third\n" {
		t.Errorf("got %q", got)
	}
	if _, ok := got["%2"]; ok {
		t.Errorf("vanished pane must be absent, got %q", got["%2"])
	}
	// the batch aborted at %2, so %3 (and %2 itself) were retried individually
	if len(f.Calls) != 3 {
		t.Errorf("want batch + 2 single captures, got %d calls", len(f.Calls))
	}
}

// The phone gets the rows as the terminal shows them: no -J, which would glue a row onto the
// one before it whenever that one still carries the wrapped flag from an overflow long since
// repainted.
func TestCaptureShownTakesRowsApart(t *testing.T) {
	f := &tmuxtest.Fake{Screens: map[string]string{"%1": "│ text\n│ more\n", "%2": "two\n"}}
	got := CaptureShown(f, []string{"%1", "%2"})
	if got["%1"].Text != f.Screens["%1"] || got["%2"].Text != f.Screens["%2"] || len(f.Calls) != 1 {
		t.Fatalf("got %v in %d calls", got, len(f.Calls))
	}
	for i, a := range f.Calls[0] {
		if a == "-J" {
			t.Errorf("the phone's capture joins wrapped lines: %q", f.Calls[0])
		}
		if a == "capture-pane" && (f.Calls[0][i+1] != "-p" || f.Calls[0][i+2] != "-e" || f.Calls[0][i+3] != "-t") {
			t.Errorf("want capture-pane -p -e -t <pane>, got %q", f.Calls[0][i:])
		}
	}
	// the rules' capture still joins, with the scrollback it is given
	CaptureAll(f, []string{"%1"}, 3)
	if want := []string{"capture-pane", "-p", "-J", "-t", "%1", "-S", "-3"}; !reflect.DeepEqual(f.Calls[1][6:], want) {
		t.Errorf("rules capture %q, want %q", f.Calls[1][6:], want)
	}
}

func TestStoreEventWanted(t *testing.T) {
	root := "/s"
	for name, want := range map[string]bool{
		"/s/agents/1.json": true, "/s/seen/1.json": true, "/s/requests/17.json": true, "/s/sidebar-hidden": true, "/s/terminal-theme": true, "/s/terminal-focus": false,
		"/s/keep-awake": true, "/s/link-off": true,
		"/s/hosts.json": true, "/s/hosts.json.lock": false, "/s/hosts.json.7.tmp": false,
		"/s/agents/1.json.lock": false, "/s/agents/1.json.123.tmp": false,
		"/s/snapshot.json": false, "/s/snapshot.json.42.tmp": false, "/s/runtime.json": false, "/s/events.log": false,
	} {
		if got := StoreEventWanted(root, name); got != want {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
}

func TestIntervalsAndFloors(t *testing.T) {
	p, _ := newTestPoller(t)
	p.d.Cfg.Sidebar.PollMs, p.d.Cfg.Sidebar.ScreenPollMs, p.d.Cfg.Sidebar.IdlePollMs = 1000, 2000, 3000
	if p.PollInterval(false) != time.Second || p.ScreenInterval(false) != 2*time.Second {
		t.Fatalf("visible: %v %v", p.PollInterval(false), p.ScreenInterval(false))
	}
	if p.PollInterval(true) != 3*time.Second || p.ScreenInterval(true) != 3*time.Second {
		t.Fatalf("idle: %v %v", p.PollInterval(true), p.ScreenInterval(true))
	}
	p.d.Cfg.Sidebar.IdlePollMs = 500 // below the floor: idle never polls faster than the normal cadence
	if p.PollInterval(true) != time.Second || p.ScreenInterval(true) != 2*time.Second {
		t.Fatalf("idle floor: %v %v", p.PollInterval(true), p.ScreenInterval(true))
	}
	p.d.PollFloorMs, p.d.ScreenFloorMs = 1500, 3000 // a remote host driven over ssh polls slower
	if p.PollInterval(false) != 1500*time.Millisecond || p.ScreenInterval(false) != 3*time.Second {
		t.Fatalf("raised floors: %v %v", p.PollInterval(false), p.ScreenInterval(false))
	}
}

func TestScreenResultsRebuildWithoutTmux(t *testing.T) {
	p, ft := newTestPoller(t)
	p.Prime(tmux.Snapshot{}, "raw")
	seq := p.screenSeq
	if p.ApplyScreen(ScreenMsg{Results: nil}) || p.screenSeq != seq {
		t.Fatal("empty results must not count as a sample")
	}
	res := map[string]rules.Result{"%1": {Matched: true, State: agent.Idle, RuleID: "idle"}}
	for i := 1; i <= 2; i++ { // identical samples still count: the merge tallies consecutive idle screens
		if !p.ApplyScreen(ScreenMsg{Results: res}) || p.screenSeq != seq+i {
			t.Fatalf("sample %d: screenSeq %d", i, p.screenSeq)
		}
		msg := p.Rebuild(false)()
		if !msg.Rebuilt {
			t.Fatalf("expected a rebuilt message, got %#v", msg)
		}
		if !p.ApplySnapshot(msg, false) || p.lastScrSeq != p.screenSeq {
			t.Fatal("the rebuilt message must run the merge")
		}
	}
	if len(ft.Calls) != 0 {
		t.Fatalf("screen results must not spawn tmux, got %v", ft.Calls)
	}
}

func TestRebuildReloadsStoreWithoutTmux(t *testing.T) {
	p, ft := newTestPoller(t)
	if msg := p.Rebuild(true)(); msg.Rebuilt || len(ft.Calls) != 1 {
		t.Fatalf("before the first poll rebuild must poll tmux (rebuilt=%v calls=%d)", msg.Rebuilt, len(ft.Calls))
	}
	ft.Calls = nil
	p.Prime(tmux.Snapshot{}, "raw")
	_, _, _ = p.d.Store.Update("%7", func(a *agent.Agent) state.Effects { a.State = agent.Working; return state.Effects{} })
	msg := p.Rebuild(true)()
	if !msg.Rebuilt || len(ft.Calls) != 0 {
		t.Fatalf("rebuild must not spawn tmux (rebuilt=%v calls=%v)", msg.Rebuilt, ft.Calls)
	}
	if msg.Hook["%7"].State != agent.Working {
		t.Fatal("rebuild(true) must reload hook records")
	}
}

// An unchanged poll skips the merge; force (the sidebar showed an error) runs it anyway.
func TestApplySnapshotSkipsUnchangedInputs(t *testing.T) {
	p, _ := newTestPoller(t)
	msg := p.Poll()()
	if !p.ApplySnapshot(msg, false) {
		t.Fatal("the first poll must merge")
	}
	if p.ApplySnapshot(msg, false) {
		t.Fatal("an identical poll must not merge again")
	}
	if !p.ApplySnapshot(msg, true) {
		t.Fatal("force must merge")
	}
}

func TestRegistryNeededIgnoresNodePanes(t *testing.T) {
	p, _ := newTestPoller(t)
	p.d.Registry = true
	p.tmuxSnap = tmux.Snapshot{Panes: []tmux.Pane{{ID: "%1", Command: "node"}}}
	if p.registryNeeded() {
		t.Fatal("a node pane alone must not keep the registry hot")
	}
	p.snap = merge.Snapshot{Agents: []agent.Agent{{PaneID: "%2", Kind: "claude", Source: "hook", State: agent.Working}}}
	if !p.registryNeeded() {
		t.Fatal("an open Claude turn needs registry samples")
	}
	p.d.Registry = false
	if p.PollRegistryIfDue() != nil || p.PollRegistry() != nil {
		t.Fatal("a disabled registry is never polled")
	}
}

// Hook-less agents (title/screen/registry): a watched pane is silent unless when_focused, and a
// watched turn that ends idle (never done) then sounds like a finished one.
func TestSoundTransitionsWhenFocused(t *testing.T) {
	for _, tc := range []struct {
		name        string
		whenFocused bool
		focus       string
		states      []agent.State
		want        []string
	}{
		{"watched, default", false, "%1", []agent.State{agent.Working, agent.Blocked, agent.Working, agent.Idle}, nil},
		{"watched, when_focused", true, "%1", []agent.State{agent.Working, agent.Blocked, agent.Working, agent.Idle}, []string{"blocked", "done"}},
		{"unwatched, default", false, "%2", []agent.State{agent.Working, agent.Blocked, agent.Working, agent.Done}, []string{"blocked", "done"}},
		{"looking at a done pane is silent", true, "%1", []agent.State{agent.Done, agent.Idle}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestPoller(t)
			p.d.Cfg.Sounds.Enabled, p.d.Cfg.Sounds.WhenFocused, p.d.Cfg.Sounds.MinIntervalMs = true, tc.whenFocused, 0
			var played []string
			p.d.Sound = func(_, kind string) { played = append(played, kind) }
			for i, st := range tc.states {
				if i == 0 {
					p.prevState["%1"] = st // the first sample is the starting point, not a transition
				}
				p.snap = merge.Snapshot{Focus: merge.Focus{PaneID: tc.focus}, Agents: []agent.Agent{{PaneID: "%1", State: st, Source: "title"}}}
				p.soundTransitions()
			}
			if !reflect.DeepEqual(played, tc.want) {
				t.Fatalf("played %v, want %v", played, tc.want)
			}
		})
	}
}

// Run polls at once, merges, and stops with the context.
func TestRunMergesAndStops(t *testing.T) {
	p, ft := newTestPoller(t)
	p.d.Cfg.Sidebar.PollMs = 200
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	merges := 0
	err := Run(ctx, p, func(merge.Snapshot) { merges++ })
	if err != context.DeadlineExceeded {
		t.Fatalf("Run returned %v", err)
	}
	if merges != 1 {
		t.Fatalf("an unchanged server merges once, got %d", merges)
	}
	if len(ft.Calls) < 2 {
		t.Fatalf("Run must keep polling, got %d calls", len(ft.Calls))
	}
}

// A capture scheduled while the title still read idle comes back after a poll saw the spinner:
// applied as judged (idle prompt box) it would undo the working state, so it is judged again
// with the title known now.
func TestLateScreenSampleFollowsTheTitle(t *testing.T) {
	p, ft := newTestPoller(t)
	p.d.Rules, p.d.Adapters = rules.Load(""), agent.Enabled(p.d.Cfg.Agents.Enabled)
	var fp uint64
	snap := func(title string) SnapshotMsg {
		fp++
		return SnapshotMsg{FP: fp, Snap: tmux.Snapshot{Panes: []tmux.Pane{{ID: "%1", SessionID: "$1", SessionName: "A", WindowID: "@1", Command: "claude", Title: title}}}}
	}
	fixture, err := os.ReadFile("../rules/testdata/claude_prompt_box.txt")
	if err != nil {
		t.Fatal(err)
	}
	ft.Screens["%1"] = string(fixture)
	p.ApplySnapshot(snap("✳ fake"), true)
	if len(p.snap.Agents) != 1 {
		t.Fatalf("agents %+v", p.snap.Agents)
	}
	capture := p.PollScreen()             // scheduled with the idle title
	p.ApplySnapshot(snap("◑ fake"), true) // the spinner appeared before the capture came back
	msg := capture()
	if r := msg.Results["%1"]; !r.Matched || r.State != agent.Idle {
		t.Fatalf("the capture itself saw an idle prompt box: %+v", r)
	}
	if !p.ApplyScreen(msg) {
		t.Fatal("a sample")
	}
	if r := p.screen["%1"]; r.State != agent.Working || r.Region != "osc_title" {
		t.Fatalf("applied against the current title: %+v", r)
	}
	// the same sample with the title unchanged is taken as it is
	p.ApplySnapshot(snap("✳ fake"), true)
	msg = p.PollScreen()()
	p.ApplyScreen(msg)
	if r := p.screen["%1"]; r.State != agent.Idle {
		t.Fatalf("unchanged title: %+v", r)
	}
}

// A corrected record keeps nothing of the state it left: a question form left behind would
// still be offered on the phone.
func TestCorrectionClearsTheForm(t *testing.T) {
	p, _ := newTestPoller(t)
	p.d.Store = state.New(t.TempDir())
	since := time.Now().Add(-time.Minute).Round(0)
	_, _, _ = p.d.Store.Update("%1", func(a *agent.Agent) state.Effects {
		*a = agent.Agent{PaneID: "%1", State: agent.Blocked, StateSince: since, Reason: "question", Form: &agent.Form{}, CurrentTool: "x", TurnStarted: since}
		return state.Effects{}
	})
	p.persistCorrection(merge.Correction{PaneID: "%1", From: agent.Blocked, Since: since, Reason: "prompt gone"})
	a := p.d.Store.LoadAgents()["%1"]
	if a.State != agent.Idle || a.Form != nil || a.Reason != "" || a.CurrentTool != "" || !a.TurnStarted.IsZero() || !a.StateSince.After(since) {
		t.Fatalf("record %+v", a)
	}
}

// failingTmux answers like the fake until fail is set.
type failingTmux struct {
	*tmuxtest.Fake
	fail atomic.Bool
}

func (f *failingTmux) Run(args ...string) (string, error) {
	if f.fail.Load() {
		return "", errors.New("no server running")
	}
	return "S\x1f$1\x1fmain\x1f/\x1f1\x1f1\x1f1\x1f1\x1f42\x1f7\n", nil
}

// While the poll fails nothing is announced, not even for a store change; the poll that works
// again announces the view although nothing in it changed.
func TestRunAnnouncesTheRecovery(t *testing.T) {
	p, ft := newTestPoller(t)
	c := &failingTmux{Fake: ft}
	p.d.Tmux, p.d.Cfg.Sidebar.PollMs = c, 200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	views := make(chan merge.Snapshot, 16)
	cmds := make(chan func())
	go func() { _ = RunLoop(ctx, p, func(s merge.Snapshot) { views <- s }, cmds) }()
	if s := <-views; s.Server != "42.7" {
		t.Fatalf("server %q", s.Server)
	}
	c.fail.Store(true)
	for p.PollError() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	cmds <- func() { p.lastFP = 0 } // the rebuild after it merges again
	select {
	case <-views:
		t.Fatal("a view was announced while the poll failed")
	case <-time.After(300 * time.Millisecond):
	}
	c.fail.Store(false)
	select {
	case <-views:
	case <-time.After(3 * time.Second):
		t.Fatal("the recovery was not announced")
	}
}
