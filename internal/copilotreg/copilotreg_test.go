package copilotreg

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
	writeLock(t, home, "s-linux", 500, now)  // Linux: ps comm is the renamed main thread
	writeLock(t, home, "s-proc", 600, now)   // ... and argv[0] is read from /proc
	writeLock(t, home, "s-thread", 700, now) // a MainThread that is no copilot
	read := map[int]string{}
	argv0 = func(pid int) string { read[pid] = "read"; return map[int]string{600: "copilot", 700: "node"}[pid] }
	t.Cleanup(func() { argv0 = readArgv0 })
	procs := map[int]Proc{
		100: {PPID: 10, Name: "copilot"},
		200: {PPID: 20, Name: "copilot"},
		300: {PPID: 30, Name: "zsh"},
		400: {PPID: 40, Name: "copilot"},
		500: {PPID: 50, Name: "MainThread", Argv0: "copilot"},
		600: {PPID: 60, Name: "MainThread"},
		700: {PPID: 70, Name: "MainThread"},
		800: {PPID: 80, Name: "bash"}, // holds no lock: its argv[0] is never read
	}
	got := Held(home, procs)
	want := map[int]string{100: "s-live", 200: "s-current", 500: "s-linux", 600: "s-proc"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Held = %v, want %v", got, want)
	}
	if _, ok := read[800]; ok || len(read) != 3 { // 300, 600, 700: the lock holders ps does not name copilot
		t.Fatalf("argv[0] must be read only for lock holders that ps does not name copilot: %v", read)
	}
	if got := Held(home, map[int]Proc{300: {Name: "zsh"}}); len(got) != 0 {
		t.Fatalf("no running copilot must hold nothing: %v", got)
	}
}

func TestArgv0(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("argv[0] is read from /proc, which only Linux has")
	}
	if got, want := readArgv0(os.Getpid()), filepath.Base(os.Args[0]); got != want {
		t.Fatalf("readArgv0(self) = %q, want %q", got, want)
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
