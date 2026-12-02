package copilotreg

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func writeLock(t *testing.T, home, session string, pid int, modified time.Time) {
	t.Helper()
	dir := filepath.Join(home, "session-state", session)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".lock", ".hold"} {
		path := filepath.Join(dir, "inuse."+strconv.Itoa(pid)+ext)
		if err := os.WriteFile(path, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
}

// A lock counts only while its pid is a running copilot: Copilot CLI leaves the lock behind when
// it is killed, and the pid may since belong to another program. The newest lock of a process is
// its current session; two equally new ones are ambiguous.
func TestHeld(t *testing.T) {
	home := t.TempDir()
	old := time.Now().Add(-time.Hour)
	now := time.Now()
	writeLock(t, home, "s-live", 100, now)
	writeLock(t, home, "s-stale", 200, old) // an earlier process with pid 200
	writeLock(t, home, "s-current", 200, now)
	writeLock(t, home, "s-shell", 300, now) // pid 300 is a shell now
	writeLock(t, home, "s-dead", 999, now)  // no such process
	writeLock(t, home, "s-tie-a", 400, now)
	writeLock(t, home, "s-tie-b", 400, now)
	procs := map[int]Proc{
		100: {PPID: 10, Name: "copilot"},
		200: {PPID: 20, Name: "copilot"},
		300: {PPID: 30, Name: "zsh"},
		400: {PPID: 40, Name: "copilot"},
	}
	got := Held(home, procs)
	want := map[int]string{100: "s-live", 200: "s-current"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Held = %v, want %v", got, want)
	}
	if got := Held(home, map[int]Proc{300: {Name: "zsh"}}); len(got) != 0 {
		t.Fatalf("no running copilot must hold nothing: %v", got)
	}
}

// A copilot maps to the pane whose pid it descends from; the pane's own copilot is the one nearest
// that pid, not one it started.
func TestByPane(t *testing.T) {
	procs := map[int]Proc{
		11:  {PPID: 10, Name: "zsh"}, // %1: shell 10 -> zsh 11 -> copilot 100 -> copilot 101
		100: {PPID: 11, Name: "copilot"},
		101: {PPID: 100, Name: "copilot"},
		20:  {PPID: 1, Name: "copilot"},  // %2: the pane runs copilot itself
		300: {PPID: 30, Name: "copilot"}, // %3: two copilots side by side
		301: {PPID: 30, Name: "copilot"},
		500: {PPID: 1, Name: "copilot"}, // no pane
	}
	held := map[int]string{100: "outer", 101: "inner", 20: "direct", 300: "a", 301: "b", 500: "elsewhere"}
	panes := map[int]string{10: "%1", 20: "%2", 30: "%3"}
	got := ByPane(held, procs, panes)
	want := map[string]string{"%1": "outer", "%2": "direct"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ByPane = %v, want %v", got, want)
	}
}
