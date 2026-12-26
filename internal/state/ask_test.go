package state

import (
	"strings"
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/agent"
)

// The command next to Approve is the prompt's own, whole, and goes with the prompt.
func TestPermissionCarriesItsCommand(t *testing.T) {
	a := agent.Agent{}
	hook := func(raw map[string]any) {
		t.Helper()
		raw["session_id"] = "s"
		ev, ok := agent.MapHook("claude", raw)
		if !ok {
			t.Fatalf("ignored: %v", raw)
		}
		Apply(&a, ev, func() bool { return true }, time.Now())
	}
	cmd := "npm run db:reset && npm test -- --reporter=verbose\nrm -rf tmp"
	bash := map[string]any{"command": cmd}
	hook(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": bash, "tool_use_id": "1"})
	hook(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Read", "tool_input": map[string]any{"file_path": "/x/notes.md"}, "tool_use_id": "2"})
	hook(map[string]any{"hook_event_name": "PermissionRequest", "tool_name": "Bash", "tool_input": bash})
	if a.Ask != cmd || a.ToolDetail != "notes.md" {
		t.Fatalf("ask %q, detail %q", a.Ask, a.ToolDetail)
	}
	hook(map[string]any{"hook_event_name": "Notification", "notification_type": "permission_prompt", "message": "Claude needs your permission"})
	if a.Ask != cmd {
		t.Fatalf("the bare notification took the command: %q", a.Ask)
	}
	hook(map[string]any{"hook_event_name": "PermissionRequest", "tool_name": "mcp__x__y", "tool_input": map[string]any{"a": 1}})
	if a.State != agent.Blocked {
		t.Fatalf("state %s", a.State)
	}
	hook(map[string]any{"hook_event_name": "UserPromptSubmit"})
	if a.Ask != "" {
		t.Fatalf("left behind: %q", a.Ask)
	}
	if got := agent.ToolAsk("Bash", map[string]any{"command": strings.Repeat("x", 5000)}); len([]rune(got)) != 2000 || !strings.HasSuffix(got, "…") {
		t.Fatalf("not bounded: %d", len(got))
	}
}
