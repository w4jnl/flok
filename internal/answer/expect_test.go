package answer

import (
	"testing"
	"time"

	"github.com/w4jnl/flok/internal/agent"
)

func TestCheck(t *testing.T) {
	at := time.Date(2026, 12, 26, 10, 0, 0, 123456789, time.UTC)
	enter := []string{"Enter"}
	saw := func(state, reason string, since time.Time) *Expect {
		return &Expect{State: state, Reason: reason, Since: since}
	}
	for _, c := range []struct {
		name   string
		a      Answer
		st     agent.State
		reason string
		want   error
	}{
		{"approve the prompt it saw", Answer{Keys: enter, Expect: saw("blocked", "permission:Bash", at.Truncate(time.Second))}, agent.Blocked, "permission:Bash", nil},
		{"approve a later prompt", Answer{Keys: enter, Expect: saw("blocked", "permission:Bash", at.Add(-time.Minute))}, agent.Blocked, "permission:Bash", ErrPromptGone},
		{"approve another tool's prompt", Answer{Keys: enter, Expect: saw("blocked", "permission:Read", at)}, agent.Blocked, "permission:Bash", ErrPromptGone},
		{"approve after it went on", Answer{Keys: enter, Expect: saw("blocked", "permission:Bash", at)}, agent.Working, "", ErrPromptGone},
		{"reply to a done agent seen since", Answer{Text: "go on", Keys: enter, Expect: saw("done", "", at)}, agent.Idle, "", nil},
		{"reply to a done agent that asks by now", Answer{Text: "go on", Keys: enter, Expect: saw("done", "", at)}, agent.Blocked, "question", ErrNewPrompt},
		{"a text into a permission prompt", Answer{Text: "no, use staging", Keys: enter}, agent.Blocked, "permission:Bash", ErrPermission},
		{"the same with key spelled return", Answer{Text: "no, use staging", Keys: []string{"return"}}, agent.Blocked, "permission", ErrPermission},
		{"the same, meant", Answer{Text: "no, use staging", Keys: enter, Force: true}, agent.Blocked, "permission:Bash", nil},
		{"a file into a permission prompt", Answer{Files: []File{{Name: "a.png"}}, Keys: enter}, agent.Blocked, "permission:Bash", ErrPermission},
		{"a choice of the menu", Answer{Text: "1", Keys: enter}, agent.Blocked, "permission:Bash", nil},
		{"a text to a question", Answer{Text: "the second", Keys: enter}, agent.Blocked, "question", nil},
		{"an old app, no expectation", Answer{Keys: enter}, agent.Blocked, "permission:Bash", nil},
	} {
		if err := Check(c.a, c.st, c.reason, at); err != c.want {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func TestNormalizeKeepsExpect(t *testing.T) {
	e := &Expect{State: "blocked"}
	for _, a := range []Answer{{Text: "x", Expect: e, Force: true}, {Form: &FormAnswer{Answers: []Choice{{Selected: []int{0}}}}, Expect: e, Force: true}} {
		n, err := Normalize(a)
		if err != nil || n.Expect != e || !n.Force {
			t.Errorf("%+v → %+v, %v", a, n, err)
		}
	}
}
