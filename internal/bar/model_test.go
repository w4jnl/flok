package bar

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/snapshot"
)

// title is the title's plain text, its runs joined.
func title(s snapshot.Snapshot, f snapshot.Freshness, frame int, o Options) string {
	return Join(TitleRuns(s, f, frame, o))
}

func TestTitleHeaderRows(t *testing.T) {
	now := time.Now()
	o := Options{Animate: true, Badge: true}
	empty := snapshot.Snapshot{}
	if title(empty, snapshot.Fresh, 0, o) != "○" || Header(empty, snapshot.Fresh) != "flok · 0 agents" {
		t.Fatalf("empty: %q %q", title(empty, snapshot.Fresh, 0, o), Header(empty, snapshot.Fresh))
	}
	if title(empty, snapshot.Gone, 0, o) != "–" || Header(empty, snapshot.Gone) != "flok not running" {
		t.Fatal("gone rendering")
	}
	s := snapshot.Snapshot{Agents: []snapshot.Agent{
		{PaneID: "%1", Name: "flok", Kind: "claude", State: agent.Working, Tool: "Bash", StateSince: now.Add(-42 * time.Second)},
		{PaneID: "%2", Name: "mwrelay", Kind: "claude", State: agent.Blocked, Reason: "permission:Bash", StateSince: now},
		{PaneID: "%3", Name: "journal", Kind: "claude", State: agent.Done, Unseen: 2, StateSince: now.Add(-time.Minute)},
		{PaneID: "%4", Name: "idle-one", Kind: "copilot", State: agent.Idle},
	}}
	if got := title(s, snapshot.Fresh, 2, o); got != "◑ ● 2" {
		t.Fatalf("title %q", got)
	}
	if got := title(s, snapshot.Fresh, 2, Options{Animate: false, Badge: false}); got != "◐" {
		t.Fatalf("static title %q", got)
	}
	if got := Header(s, snapshot.Fresh); got != "flok · 4 agents · 2 waiting" {
		t.Fatalf("header %q", got)
	}
	rows := Rows(s, now, 0)
	order := ""
	for _, r := range rows {
		order += r.PaneID
	}
	if order != "%1%2%3%4" { // the sidebar's: 1-9 mean the same agent in both
		t.Fatalf("order %s", order)
	}
	if rows[1].Label != "mwrelay · claude" || rows[1].Detail != "perm:Bash" || !rows[1].Attention {
		t.Fatalf("blocked row %+v", rows[1])
	}
	if rows[2].Detail != "done · 2" || rows[0].Detail != "Bash 0:42" || rows[3].Detail != "idle" || rows[3].Attention {
		t.Fatalf("rows %+v", rows)
	}
	if len(Rows(s, now, 2)) != 2 {
		t.Fatal("max rows")
	}
	if got := MoreAgents(s, 1); got != "+3 more · 2 waiting" {
		t.Fatalf("more %q", got)
	}
	if MoreAgents(s, 4) != "" || MoreAgents(s, 3) != "+1 more" {
		t.Fatalf("more %q", MoreAgents(s, 3))
	}
}

func TestRemoteHostsInTheDropdown(t *testing.T) {
	now := time.Now()
	s := snapshot.Snapshot{
		Agents: []snapshot.Agent{
			{PaneID: "%1", Name: "flok", Kind: "claude", State: agent.Idle},
			{PaneID: "%1", Host: "beta", Name: "api", Kind: "claude", State: agent.Blocked, Reason: "question", StateSince: now},
		},
		Hosts: []snapshot.Host{
			{Name: "beta", Mode: "full", State: "connected", Agents: 1, Pending: 1, Front: true},
			{Name: "gamma", Mode: "plain", State: "auth", Detail: "Permission denied"},
			{Name: "delta", Mode: "plain", State: "disabled"},
			{Name: "eps", Mode: "full", State: "oldflok", Detail: "flok 0.4.4 there is too old (no serve)"},
			{Name: "zeta", Mode: "plain", State: "noserver", Detail: "no server running on /tmp/tmux-0/default"},
		},
		FrontHost: "beta",
	}
	if got := Header(s, snapshot.Fresh); got != "flok · 2 agents · 1 waiting · 5 hosts (3 down)" {
		t.Fatalf("header %q", got)
	}
	rows := Rows(s, now, 0)
	if rows[1].PaneID != "beta:%1" || rows[1].Label != "api · claude @beta" || rows[1].Detail != "question" || rows[0].PaneID != "%1" || rows[0].Label != "flok · claude" {
		t.Fatalf("rows %+v", rows)
	}
	hosts := HostRows(s)
	if len(hosts) != 6 || hosts[0].Name != "local" || hosts[0].Label != "local · 1 agent" || hosts[0].Front || hosts[0].Attention ||
		hosts[1].Label != "beta · full · 1 agent · 1 waiting" || !hosts[1].Front || !hosts[1].Attention ||
		hosts[2].Label != "gamma · plain · needs auth" || hosts[3].Label != "delta · plain · off" || hosts[3].Front || hosts[4].Label != "eps · full · old flok" || hosts[5].Label != "zeta · plain · no tmux server" {
		t.Fatalf("host rows %+v", hosts)
	}
	if got := MoreHosts(hosts, 1); got != "+5 more · 1 waiting" || MoreHosts(hosts, 6) != "" {
		t.Fatalf("more hosts %q", got)
	}
	s.Hosts[0].State = "unreachable" // the last that was heard of beta's agent, marked as such
	if rows = Rows(s, now, 0); rows[1].Detail != "question · lost" || rows[0].Detail != "idle" {
		t.Fatalf("lost host %+v", rows)
	}
	s.Hosts[0].State = "connected"
	// local in front, with an agent waiting there
	s.FrontHost, s.Hosts[0].Front = "", false
	s.Agents[0].State, s.Agents[0].Unseen = agent.Done, 1
	if hosts = HostRows(s); hosts[0].Label != "local · 1 agent · 1 waiting" || !hosts[0].Front || !hosts[0].Attention || hosts[1].Front {
		t.Fatalf("local row %+v", hosts[:2])
	}
	if HostRows(snapshot.Snapshot{}) != nil || Header(snapshot.Snapshot{}, snapshot.Fresh) != "flok · 0 agents" {
		t.Fatal("no hosts: nothing added")
	}
}

func TestTitleRunsColours(t *testing.T) {
	s := snapshot.Snapshot{Agents: []snapshot.Agent{{PaneID: "%1", State: agent.Working}, {PaneID: "%2", State: agent.Blocked}}}
	runs := TitleRuns(s, snapshot.Fresh, 1, Options{Animate: true, Badge: true})
	if len(runs) != 2 || runs[0].Color != "" || runs[1].Color != "attention" || runs[1].Text != " ● 1" {
		t.Fatalf("runs: %+v", runs)
	}
	idle := TitleRuns(snapshot.Snapshot{Agents: []snapshot.Agent{{PaneID: "%1", State: agent.Idle}}}, snapshot.Fresh, 0, Options{Badge: true})
	if len(idle) != 1 || idle[0].Color != "" || idle[0].Text != "○" {
		t.Fatalf("idle: %+v", idle)
	}
	if gone := TitleRuns(snapshot.Snapshot{}, snapshot.Gone, 0, Options{}); len(gone) != 1 || gone[0].Text != "–" {
		t.Fatalf("gone: %+v", gone)
	}
	for _, tok := range []string{"working", "attention", "done", "idle"} {
		if _, ok := Palette[tok]; !ok {
			t.Fatalf("palette lacks %s", tok)
		}
	}
}

func TestTitleKeepAwake(t *testing.T) {
	o := Options{Animate: true, Badge: true}
	s := snapshot.Snapshot{KeepAwake: true, Agents: []snapshot.Agent{{PaneID: "%1", State: agent.Working}, {PaneID: "%2", State: agent.Blocked}}}
	if got := title(s, snapshot.Fresh, 2, o); got != "◑ ⚡ ● 1" {
		t.Fatalf("title %q", got)
	}
	runs := TitleRuns(s, snapshot.Fresh, 2, o)
	if len(runs) != 3 || runs[1].Text != " "+KeepAwakeSign || runs[1].Color != "" {
		t.Fatalf("runs %+v", runs)
	}
	if got := title(snapshot.Snapshot{KeepAwake: true}, snapshot.Fresh, 0, o); got != "○ ⚡" {
		t.Fatalf("idle title %q", got)
	}
	for _, f := range []snapshot.Freshness{snapshot.Stale, snapshot.Gone} { // not running: the dash stays alone
		if got := title(s, f, 0, o); got != "–" {
			t.Fatalf("freshness %v: %q", f, got)
		}
	}
}

func TestSolidBlink(t *testing.T) {
	if Solid(false, true, false, 0) || Solid(false, true, false, 1) {
		t.Fatal("nothing pending: outline")
	}
	if !Solid(true, false, false, 1) || !Solid(true, true, true, 1) {
		t.Fatal("pending without blink, or with the terminal focused: solid, no motion")
	}
	if !Solid(true, true, false, 0) || Solid(true, true, false, 1) {
		t.Fatal("pending, unfocused, blink: alternate by phase")
	}
}

func TestIconColor(t *testing.T) {
	if IconColor(true, true) != "attention" || IconColor(false, true) != "working" || IconColor(false, false) != "" {
		t.Fatal("icon colour by state")
	}
	for tok := range Palette {
		if _, ok := PaletteLight[tok]; !ok {
			t.Fatalf("light palette lacks %s", tok)
		}
	}
}

func TestLinkRow(t *testing.T) {
	withLink := func(st, detail string) snapshot.Snapshot {
		return snapshot.Snapshot{Link: &snapshot.Link{State: st, Detail: detail, Encrypted: true, Compressed: true}}
	}
	if _, _, _, shown := LinkRow(snapshot.Snapshot{}, snapshot.Fresh); shown {
		t.Error("a sidebar without [link] url shows the row")
	}
	if _, _, _, shown := LinkRow(withLink("connected", ""), snapshot.Stale); shown {
		t.Error("a stale snapshot shows the row")
	}
	for _, c := range []struct {
		st, detail, title, tip string
		checked                bool
	}{
		{"connected", "", "Relay link", "connected to your relay, encrypted, compressed", true},
		{"off", "", "Relay link", "switched off: the phone shows this flok as off (flok link on)", false},
		{"connecting", "", "Relay link · connecting", "this flok's connection to your relay, for the phone app (flok link)", true},
		{"unreachable", "no pong from the relay", "Relay link · out of reach", "no pong from the relay", true},
		{"refused", "the relay refused the token ([link] token)", "Relay link · refused", "the relay refused the token ([link] token)", true},
	} {
		title, tip, checked, shown := LinkRow(withLink(c.st, c.detail), snapshot.Fresh)
		if !shown || title != c.title || tip != c.tip || checked != c.checked {
			t.Errorf("%s: %q %q checked=%v shown=%v", c.st, title, tip, checked, shown)
		}
	}
}

func TestFailureAndSpoken(t *testing.T) {
	exit := errors.New("exit status 1")
	if got := Failure("\nflok: pane %9 not found\nmore\n", exit); got != "⚠ pane %9 not found" {
		t.Fatalf("%q", got)
	}
	if got := Failure("", exit); got != "⚠ exit status 1" {
		t.Fatalf("%q", got)
	}
	if got := []rune(Failure(strings.Repeat("ü", 200), exit)); len(got) != 82 || got[81] != '…' {
		t.Fatalf("%d runes", len(got))
	}
	s := snapshot.Snapshot{KeepAwake: true, Agents: []snapshot.Agent{{State: agent.Blocked}, {State: agent.Working}}}
	if got := Spoken(s, snapshot.Fresh); got != "flok, 1 agent waiting for you, keeping the Mac awake" {
		t.Fatalf("%q", got)
	}
	if got := Spoken(s, snapshot.Gone); got != "flok not running" {
		t.Fatalf("%q", got)
	}
}
