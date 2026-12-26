package relay

import (
	"sync"
	"testing"
)

// testLog is t.Logf until the test ends: the server's goroutines may still have a word to say
// after it, and logging to a finished test is a race and a panic.
func testLog(t *testing.T) func(string, ...any) {
	var mu sync.Mutex
	done := false
	t.Cleanup(func() {
		mu.Lock()
		done = true
		mu.Unlock()
	})
	return func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			t.Logf(format, a...)
		}
	}
}
