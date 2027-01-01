package state

import (
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/agent"
)

func TestTurnUnfocused(t *testing.T) {
	unfocused := func() bool { return false }
	now := time.Now()
	var a agent.Agent
	var sounds []string
	step := func(ev agent.Event, f func() bool) {
		now = now.Add(time.Second)
		fx := Apply(&a, ev, f, now)
		if fx.Sound != "" {
			sounds = append(sounds, fx.Sound)
		}
	}
	step(agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart", AgentSessionID: "s1"}, unfocused)
	if a.State != agent.Idle || !a.HasHooks || a.Kind != "claude" {
		t.Fatalf("after start: %+v", a)
	}
	step(agent.Event{Kind: agent.EvPrompt}, unfocused)
	step(agent.Event{Kind: agent.EvToolStart, Tool: "Bash", Detail: "npm test", ToolUseID: "t1"}, unfocused)
	if a.State != agent.Working || a.CurrentTool != "Bash" || a.TurnStarted.IsZero() {
		t.Fatalf("after tool start: %+v", a)
	}
	step(agent.Event{Kind: agent.EvBlocked, Reason: "permission", Tool: "Bash", ToolUseID: "t1"}, unfocused)
	step(agent.Event{Kind: agent.EvBlocked, Reason: "permission", Tool: "Bash"}, unfocused) // Notification duplicate
	if a.State != agent.Blocked || a.Reason != "permission:Bash" || len(a.Notifications) != 1 {
		t.Fatalf("after block: %+v", a)
	}
	step(agent.Event{Kind: agent.EvToolEnd, Tool: "Bash"}, unfocused)
	if a.State != agent.Working || a.CurrentTool != "" {
		t.Fatalf("after tool end: %+v", a)
	}
	step(agent.Event{Kind: agent.EvStop}, unfocused)
	step(agent.Event{Kind: agent.EvStop}, unfocused) // agent_completed duplicate
	if a.State != agent.Done || len(a.Notifications) != 2 || UnseenSince(a, time.Time{}) != 2 {
		t.Fatalf("after stop: %+v", a)
	}
	if got := len(sounds); got != 2 || sounds[0] != "blocked" || sounds[1] != "done" {
		t.Fatalf("sounds %v", sounds)
	}
	seenAt := now
	if UnseenSince(a, seenAt) != 0 {
		t.Fatal("seen should clear unseen")
	}
	step(agent.Event{Kind: agent.EvPrompt}, unfocused)
	if a.State != agent.Working || a.Notifications != nil {
		t.Fatalf("new prompt should reset: %+v", a)
	}
	form := &agent.Form{Questions: []agent.Question{{Text: "Which?", Options: []agent.Option{{Label: "a"}, {Label: "b"}}}}}
	step(agent.Event{Kind: agent.EvBlocked, Reason: "question", Tool: "AskUserQuestion", Form: form, ToolUseID: "q1"}, func() bool { return true })
	if a.State != agent.Blocked || a.Reason != "question" || a.Form != form || len(sounds) != 2 {
		t.Fatalf("question while focused must not beep, and carries its form: %+v %v", a, sounds)
	}
	// the same block announced again without the form (a permission notification) keeps it
	step(agent.Event{Kind: agent.EvBlocked, Reason: "question", Tool: "AskUserQuestion"}, unfocused)
	if a.Form != form || len(a.Notifications) != 1 {
		t.Fatalf("a repeated question must keep its form and stay one block: %+v", a)
	}
	// Claude's "Claude needs your permission" notification names no tool: the question stays one
	step(agent.Event{Kind: agent.EvBlocked, Reason: "permission"}, unfocused)
	if a.Reason != "question" || a.Form != form || len(a.Notifications) != 1 {
		t.Fatalf("a bare permission notification must not replace the question: %+v", a)
	}
	// a different block takes it away
	step(agent.Event{Kind: agent.EvBlocked, Reason: "permission", Tool: "Bash", ToolUseID: "t9"}, unfocused)
	if a.Form != nil || a.Reason != "permission:Bash" {
		t.Fatalf("a new block must drop the form: %+v", a)
	}
	step(agent.Event{Kind: agent.EvBlocked, Reason: "question", Tool: "AskUserQuestion", Form: form, ToolUseID: "q1b"}, unfocused)
	step(agent.Event{Kind: agent.EvToolEnd, Tool: "AskUserQuestion"}, unfocused) // answered: the form goes with the block
	if a.State != agent.Working || a.Form != nil {
		t.Fatalf("after the question's tool end: %+v", a)
	}
	step(agent.Event{Kind: agent.EvBlocked, Reason: "question", Tool: "AskUserQuestion", Form: form, ToolUseID: "q2"}, unfocused)
	step(agent.Event{Kind: agent.EvStop, Reason: "error"}, unfocused)
	if a.State != agent.Done || a.Reason != "error" || a.Form != nil || sounds[len(sounds)-1] != "error" {
		t.Fatalf("error stop: %+v %v", a, sounds)
	}
	if fx := Apply(&a, agent.Event{Kind: agent.EvSessionEnd}, unfocused, now); !fx.Delete {
		t.Fatal("session end should delete")
	}
}

func TestStopFocusedIsIdleAndNudge(t *testing.T) {
	focused := func() bool { return true }
	now := time.Now()
	a := agent.Agent{State: agent.Working, TurnStarted: now}
	if fx := Apply(&a, agent.Event{Kind: agent.EvStop}, focused, now); fx.Sound != "" || a.State != agent.Idle {
		t.Fatalf("focused stop: %+v %+v", a, fx)
	}
	a = agent.Agent{State: agent.Working}
	if fx := Apply(&a, agent.Event{Kind: agent.EvNudge}, func() bool { return false }, now); fx.Sound != "done" || a.State != agent.Done {
		t.Fatalf("nudge while working: %+v %+v", a, fx)
	}
	if fx := Apply(&a, agent.Event{Kind: agent.EvNudge}, func() bool { return false }, now); fx.Sound != "" {
		t.Fatalf("nudge while done must be silent: %+v", fx)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	a, fx, err := s.Update("%7", func(a *agent.Agent) Effects {
		return Apply(a, agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart"}, nil, now)
	})
	if err != nil || fx.Delete || a.State != agent.Idle {
		t.Fatalf("update: %v %+v", err, a)
	}
	all := s.LoadAgents()
	if len(all) != 1 || all["%7"].Kind != "claude" {
		t.Fatalf("load: %+v", all)
	}
	if err := s.MarkSeen("%7", now); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadSeen()["%7"]; !got.Equal(now) {
		t.Fatalf("seen %v want %v", got, now)
	}
	if _, fx, _ := s.Update("%7", func(a *agent.Agent) Effects { return Effects{Delete: true} }); !fx.Delete {
		t.Fatal("delete")
	}
	if len(s.LoadAgents()) != 0 || len(s.LoadSeen()) != 0 {
		t.Fatal("delete should remove both files")
	}
}

func TestDeleteAgentIfUnchanged(t *testing.T) {
	s := New(t.TempDir())
	first := time.Now()
	_, _, err := s.Update("%7", func(a *agent.Agent) Effects {
		a.AgentSessionID, a.LastEventAt = "session", first
		return Effects{}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAgentIfUnchanged("%7", "session", first.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(s.LoadAgents()) != 1 {
		t.Fatal("changed record must not be deleted")
	}
	if err := s.DeleteAgentIfUnchanged("%7", "session", first); err != nil {
		t.Fatal(err)
	}
	if len(s.LoadAgents()) != 0 {
		t.Fatal("unchanged stale record was not deleted")
	}
}

// A Stop while background subagents run is a pause, not the end: the agent stays working
// ("waiting"), idle_prompt does not end it, and the Stop after the wake-up turn does.
func TestWaitingForBackgroundTasks(t *testing.T) {
	unfocused := func() bool { return false }
	now := time.Now()
	a := agent.Agent{State: agent.Working, TurnStarted: now, HasHooks: true}
	fx := Apply(&a, agent.Event{Kind: agent.EvWaiting, Name: "Stop", Reason: "waiting", Tool: "2 agents", Detail: "Explore: docs; Plan: design"}, unfocused, now.Add(time.Second))
	if fx.Sound != "" || a.State != agent.Paused || a.Reason != "waiting" || a.CurrentTool != "2 agents" || a.ToolDetail != "Explore: docs; Plan: design" || len(a.Notifications) != 0 {
		t.Fatalf("waiting: %+v %+v", a, fx)
	}
	if fx := Apply(&a, agent.Event{Kind: agent.EvNudge}, unfocused, now.Add(70*time.Second)); fx.Sound != "" || a.State != agent.Paused {
		t.Fatalf("idle_prompt must not end a paused turn: %+v %+v", a, fx)
	}
	// a subagent reports back: the wake-up turn runs a tool (working again), then ends for good
	Apply(&a, agent.Event{Kind: agent.EvToolStart, Tool: "Read", Detail: "x.go"}, unfocused, now.Add(80*time.Second))
	if a.State != agent.Working || a.Reason != "" || a.CurrentTool != "Read" {
		t.Fatalf("tool start clears waiting: %+v", a)
	}
	fx = Apply(&a, agent.Event{Kind: agent.EvStop, Name: "Stop"}, unfocused, now.Add(90*time.Second))
	if a.State != agent.Done || fx.Sound != "done" || len(a.Notifications) != 1 {
		t.Fatalf("final stop: %+v %+v", a, fx)
	}
}

// The row is named after the directory the session started in: a cd Claude keeps between Bash
// calls (reported as cwd on later hooks) must not rename it; a new session names it anew.
func TestTranscriptKept(t *testing.T) {
	now := time.Now()
	a := &agent.Agent{}
	Apply(a, agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart", AgentSessionID: "s1", Transcript: "/t/s1.jsonl"}, nil, now)
	Apply(a, agent.Event{Kind: agent.EvToolStart, Agent: "claude", Name: "PreToolUse", AgentSessionID: "s1", Tool: "Bash"}, nil, now)
	if a.Transcript != "/t/s1.jsonl" {
		t.Fatalf("a payload without the path keeps it: %q", a.Transcript)
	}
	Apply(a, agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart", AgentSessionID: "s2", Transcript: "/t/s2.jsonl"}, nil, now)
	if a.Transcript != "/t/s2.jsonl" {
		t.Fatalf("a new session names its own: %q", a.Transcript)
	}
}

// A /clear goes on in a new file: the one before is handed out to be noted, once.
func TestClearedNamesTheSessionBefore(t *testing.T) {
	now := time.Now()
	start := func(a *agent.Agent, path string, cleared bool) string {
		return Apply(a, agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart", Transcript: path, Cleared: cleared}, nil, now).Cleared
	}
	a := &agent.Agent{}
	for i, c := range []struct {
		path    string
		cleared bool
		want    string
	}{{"/t/s1", true, ""}, {"/t/s2", true, "/t/s1"}, {"/t/s2", true, ""}, {"/t/s3", false, ""}} {
		if got := start(a, c.path, c.cleared); got != c.want {
			t.Errorf("step %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestCwdPinnedToTheSessionStart(t *testing.T) {
	now := time.Now()
	a := &agent.Agent{}
	Apply(a, agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart", AgentSessionID: "s1", Cwd: "/w/gamma-exposure-app"}, nil, now)
	Apply(a, agent.Event{Kind: agent.EvPrompt, Agent: "claude", Name: "UserPromptSubmit", AgentSessionID: "s1", Cwd: "/w/gamma-exposure-app"}, nil, now)
	Apply(a, agent.Event{Kind: agent.EvToolStart, Agent: "claude", Name: "PreToolUse", AgentSessionID: "s1", Cwd: "/w/gamma-exposure-app/engine", Tool: "Bash"}, nil, now)
	if a.Cwd != "/w/gamma-exposure-app" {
		t.Fatalf("a cd inside the session renamed the row: %q", a.Cwd)
	}
	Apply(a, agent.Event{Kind: agent.EvToolEnd, Agent: "claude", Name: "PostToolUse", AgentSessionID: "s2", Cwd: "/w/other"}, nil, now)
	if a.Cwd != "/w/other" {
		t.Fatalf("a new session takes its own directory: %q", a.Cwd)
	}
	Apply(a, agent.Event{Kind: agent.EvSessionStart, Agent: "claude", Name: "SessionStart", AgentSessionID: "s2", Cwd: "/w/third"}, nil, now)
	if a.Cwd != "/w/third" {
		t.Fatalf("a session start always names the row: %q", a.Cwd)
	}
}

// A permission prompt stays while another tool (a parallel one, a subagent's) ends; its own
// tool's end, and any tool start, clears it. The ids decide when both sides have one, else the
// tool names.
func TestToolEndLeavesAnotherToolsPrompt(t *testing.T) {
	away := func() bool { return false }
	now := time.Now()
	block := func(reason, tool, id string) agent.Event {
		return agent.Event{Kind: agent.EvBlocked, Reason: reason, Tool: tool, ToolUseID: id}
	}
	end := func(tool, id string) agent.Event {
		return agent.Event{Kind: agent.EvToolEnd, Tool: tool, ToolUseID: id}
	}
	for _, tc := range []struct {
		name   string
		events []agent.Event
		want   agent.State
	}{
		{"another tool", []agent.Event{block("permission", "Bash", ""), end("Read", "")}, agent.Blocked},
		{"another tool, only the end has an id", []agent.Event{block("permission", "Bash", ""), end("Read", "t9")}, agent.Blocked},
		{"another use of the same tool", []agent.Event{block("permission", "Bash", "t1"), end("Bash", "t2")}, agent.Blocked},
		{"its own end by id", []agent.Event{block("permission", "Bash", "t1"), end("Bash", "t1")}, agent.Working},
		{"its own end by name", []agent.Event{block("permission", "Bash", ""), end("Bash", "t1")}, agent.Working},
		{"a later start", []agent.Event{block("permission", "Bash", "t1"), {Kind: agent.EvToolStart, Tool: "Read", ToolUseID: "t2"}}, agent.Working},
		{"a prompt that names nothing", []agent.Event{block("permission", "", ""), end("Read", "t2")}, agent.Working},
		{"a question answered", []agent.Event{block("question", "AskUserQuestion", "q1"), block("question", "AskUserQuestion", ""), end("AskUserQuestion", "q1")}, agent.Working},
		{"a question, another tool ends", []agent.Event{block("question", "AskUserQuestion", "q1"), end("Read", "t2")}, agent.Blocked},
		{"the bare notification keeps the id", []agent.Event{block("permission", "Bash", "t1"), block("permission", "", ""), end("Bash", "t2")}, agent.Blocked},
		{"the next prompt without an id", []agent.Event{block("permission", "Bash", "t1"), block("permission", "Write", ""), end("Write", "t2")}, agent.Working},
	} {
		a := agent.Agent{PaneID: "%1"}
		for _, ev := range append([]agent.Event{{Kind: agent.EvPrompt}}, tc.events...) {
			Apply(&a, ev, away, now)
		}
		if a.State != tc.want {
			t.Errorf("%s: %s (%s), want %s", tc.name, a.State, a.Reason, tc.want)
		}
		if tc.want == agent.Blocked && a.Reason == "" {
			t.Errorf("%s: the reason is gone", tc.name)
		}
	}
}
