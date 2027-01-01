// Package state applies hook events to an agent record and persists records as files.
package state

import (
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/agent"
)

// Effects tells the caller what to do after Apply besides saving the record.
type Effects struct {
	Sound  string // "" | done | blocked | error
	Delete bool
	// Cleared is the transcript of the session a /clear just ended, to be noted as the one
	// before the record's (Store.SetCleared).
	Cleared string
}

// Apply updates a with ev. focused is evaluated lazily, only for transitions where it matters.
func Apply(a *agent.Agent, ev agent.Event, focused func() bool, now time.Time) Effects {
	var fx Effects
	if a.Kind == "" {
		a.Kind = ev.Agent
	}
	prevSession := a.AgentSessionID
	if ev.AgentSessionID != "" {
		a.AgentSessionID = ev.AgentSessionID
	}
	// The row is named after the directory the session started in. Claude Code's Bash tool keeps
	// a `cd` between calls and reports it as cwd on every later hook; that must not rename the
	// row, so cwd is taken at the session's start (or its first event) and again for a new one.
	if ev.Cwd != "" && (a.Cwd == "" || ev.Kind == agent.EvSessionStart || (ev.AgentSessionID != "" && ev.AgentSessionID != prevSession)) {
		a.Cwd = ev.Cwd
	}
	if ev.Transcript != "" {
		if ev.Cleared && a.Transcript != ev.Transcript {
			fx.Cleared = a.Transcript
		}
		a.Transcript = ev.Transcript
	}
	a.LastEvent, a.LastEventAt, a.HasHooks, a.Source = ev.Name, now, true, "hook"
	set := func(s agent.State) {
		if a.State != s {
			a.State, a.StateSince = s, now
		}
	}
	switch ev.Kind {
	case agent.EvSessionStart:
		a.State, a.StateSince = agent.Idle, now
		a.Reason, a.Form, a.CurrentTool, a.ToolDetail, a.LastToolUseID = "", nil, "", "", ""
		a.TurnStarted, a.Notifications = time.Time{}, nil
	case agent.EvSessionRefresh:
	case agent.EvPrompt:
		set(agent.Working)
		a.TurnStarted, a.Reason, a.Form, a.CurrentTool, a.ToolDetail, a.Notifications = now, "", nil, "", "", nil
	case agent.EvToolStart:
		set(agent.Working)
		a.CurrentTool, a.ToolDetail, a.Reason, a.Form = ev.Tool, ev.Detail, "", nil
		if a.TurnStarted.IsZero() {
			a.TurnStarted = now
		}
	case agent.EvToolEnd:
		if a.State == agent.Blocked && otherTool(a, ev) {
			break // a parallel tool (or a subagent's) finished: the prompt is still up
		}
		set(agent.Working)
		a.CurrentTool, a.ToolDetail, a.Reason, a.Form = "", "", "", nil
		if a.TurnStarted.IsZero() {
			a.TurnStarted = now
		}
	case agent.EvBlocked:
		reason := ev.Reason
		if reason == "permission" && ev.Tool != "" {
			reason = "permission:" + ev.Tool
		}
		// Claude's permission notification ("Claude needs your permission") names no tool: while
		// a block is up it is that block again, whatever it is (a question form too), and says
		// nothing the record does not know.
		bare := reason == "permission" && ev.ToolUseID == ""
		dup := a.State == agent.Blocked && ((ev.ToolUseID != "" && ev.ToolUseID == a.LastToolUseID) || (ev.ToolUseID == "" && (sameBlock(a.Reason, reason) || bare)))
		set(agent.Blocked)
		if ev.ToolUseID != "" {
			a.LastToolUseID = ev.ToolUseID
		} else if !(dup && (bare || a.Reason == reason)) {
			a.LastToolUseID = "" // another prompt, which did not say its id: the old one names nothing here
		}
		if !(dup && bare && a.Reason != "") {
			a.Reason = reason
		}
		if ev.Form != nil || !dup { // the form goes with its question; the same block announced again without it keeps it
			a.Form = ev.Form
		}
		if ev.Ask != "" || !dup {
			a.Ask = ev.Ask
		}
		if !dup {
			addNotification(a, "blocked", now)
			if !focused() {
				fx.Sound = "blocked"
			}
		}
	case agent.EvNudge:
		if a.State == agent.Working { // idle_prompt also fires while paused: that ends nothing
			fx = stop(a, "", focused, now)
		}
	case agent.EvWaiting:
		// The main turn ended but background tasks will wake the agent: paused, showing what it
		// waits for (the kinds as the tool, the tasks' names as the detail), no sound and nothing
		// unseen until the real end of the work.
		set(agent.Paused)
		a.Reason, a.Form, a.CurrentTool, a.ToolDetail = "waiting", nil, ev.Tool, ev.Detail
		if a.TurnStarted.IsZero() {
			a.TurnStarted = now
		}
	case agent.EvStop:
		switch a.State {
		case agent.Working, agent.Blocked, agent.Paused:
			fx = stop(a, ev.Reason, focused, now)
		case "", agent.Unknown:
			set(agent.Idle)
		}
	case agent.EvSessionEnd:
		fx.Delete = true
	}
	if a.State != agent.Blocked {
		a.Ask = "" // it belongs to the prompt
	}
	return fx
}

// otherTool reports whether a tool end belongs to another tool use than the one the agent is
// blocked on. The ids decide when both sides have one, the tool names otherwise; a block that
// names neither is ended by any tool end, as it cannot be told apart.
func otherTool(a *agent.Agent, ev agent.Event) bool {
	if ev.ToolUseID != "" && a.LastToolUseID != "" {
		return ev.ToolUseID != a.LastToolUseID
	}
	tool, ok := strings.CutPrefix(a.Reason, "permission:")
	return ok && ev.Tool != "" && ev.Tool != tool
}

// sameBlock treats "permission" and "permission:Bash" as the same pending block.
func sameBlock(have, want string) bool {
	if have == want {
		return true
	}
	return len(have) >= 10 && len(want) >= 10 && have[:10] == "permission" && want[:10] == "permission"
}

func stop(a *agent.Agent, reason string, focused func() bool, now time.Time) Effects {
	a.CurrentTool, a.ToolDetail, a.TurnStarted, a.Reason, a.Form = "", "", time.Time{}, reason, nil
	if focused() {
		a.State, a.StateSince = agent.Idle, now
		return Effects{}
	}
	a.State, a.StateSince = agent.Done, now
	kind := "done"
	if reason == "error" {
		kind = "error"
	}
	addNotification(a, kind, now)
	return Effects{Sound: kind}
}

func addNotification(a *agent.Agent, kind string, now time.Time) {
	a.Notifications = append(a.Notifications, agent.Notification{Kind: kind, At: now})
	if n := len(a.Notifications); n > 20 {
		a.Notifications = a.Notifications[n-20:]
	}
}

// UnseenSince counts notifications newer than seenAt.
func UnseenSince(a agent.Agent, seenAt time.Time) int {
	n := 0
	for _, x := range a.Notifications {
		if x.At.After(seenAt) {
			n++
		}
	}
	return n
}
