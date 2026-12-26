package main

import (
	"testing"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/snapshot"
)

func TestFeedOf(t *testing.T) {
	screen := "❯ fix it\n\n⏺ Let me (quickly) look.\n\n⏺ Read(a.tsx)\n  ⎿  Read 2 lines\n"
	f := feedOf(pane{a: snapshot.Agent{State: agent.Working}}, screen)
	if len(f.Items) != 3 || f.Items[0].Kind != feed.KindPrompt || f.Items[1].Kind != feed.KindText || f.Items[2].Text != "Read a.tsx" || f.Items[2].Tool != "Read" {
		t.Fatalf("%+v", f)
	}
	if f = feedOf(pane{a: snapshot.Agent{State: agent.Blocked}}, screen); f.Note == "" || len(f.Items) != 0 {
		t.Fatalf("a waiting agent shows its screen: %+v", f)
	}
}
