package answer

import (
	"errors"
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/agent"
)

// Expect is what the sender saw when it answered: the agent's state, why, and since when, as the
// snapshot and the push carry them. An answer to a prompt that is gone must not reach the next
// one.
type Expect struct {
	State  string    `json:"state"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since,omitzero"`
}

// ErrPromptGone and ErrPermission are the refusals of Check; the app shows them as they are.
var (
	ErrPromptGone = errors.New("not sent: that prompt is gone, look at the agent again")
	ErrNewPrompt  = errors.New("not sent: the agent asks something by now, look at it first")
	ErrPermission = errors.New("not sent: the agent waits for a permission, and Enter after a text would pick the highlighted choice")
)

// Unconfirmed starts the error of an answer that may have been typed all the same: whoever had it
// last did not say. The relay passes it on as unconfirmed, so the phone never offers a plain
// "try again".
const Unconfirmed = "sent, but not confirmed"

// sinceSlack forgives the clock digits a phone drops when it echoes a time.
const sinceSlack = time.Second

// Check decides whether an answer may still be typed into an agent in this state. With Expect,
// an answer to a prompt needs that very prompt, and one written while nothing was asked is not
// typed into a prompt that came up since. Without Force, a text with Enter is never typed into a
// permission prompt: its menu ignores the words and Enter takes the highlighted Yes. A single
// character is a choice of the menu (1, y), not a reply.
func Check(a Answer, st agent.State, reason string, since time.Time) error {
	blocked := st == agent.Blocked
	if e := a.Expect; e != nil {
		if e.State == string(agent.Blocked) {
			moved := !e.Since.IsZero() && !since.IsZero() && e.Since.Sub(since).Abs() > sinceSlack
			if !blocked || e.Reason != reason || moved {
				return ErrPromptGone
			}
		} else if blocked {
			return ErrNewPrompt
		}
	}
	if blocked && !a.Force && IsPermission(reason) && presses(a, "Enter") &&
		(len([]rune(strings.TrimSpace(a.Text))) > 1 || len(a.Files) > 0 || a.File != nil) {
		return ErrPermission
	}
	return nil
}

// IsPermission reports a blocked reason that is a permission prompt: permission, permission:Bash.
func IsPermission(reason string) bool {
	return reason == "permission" || strings.HasPrefix(reason, "permission:")
}

func presses(a Answer, key string) bool {
	for _, k := range a.Keys {
		if keyByLower[strings.ToLower(strings.TrimSpace(k))] == key {
			return true
		}
	}
	return false
}
