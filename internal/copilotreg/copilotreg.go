// Package copilotreg finds the session each running Copilot CLI process holds open and maps it
// to a tmux pane. While a process has a session open, Copilot CLI keeps
// session-state/<session-id>/inuse.<pid>.lock in its home directory. That lock is the only record
// of a session whose hooks never fired: Copilot CLI sends sessionStart with the first prompt, so
// a session that was resumed and not yet prompted has no hook record. The lock is an internal of
// Copilot CLI, not an interface: if its layout changes, the lookup finds nothing and callers fall
// back to the hook record.
package copilotreg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// maxHops bounds the walk from a Copilot CLI process up to the pane it runs in.
const maxHops = 8

// Proc is one row of the process table.
type Proc struct {
	PPID int
	Name string // the executable's name, without its directory
}

// Home is Copilot CLI's directory: $COPILOT_HOME, else ~/.copilot.
func Home() string {
	if v := os.Getenv("COPILOT_HOME"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".copilot")
}

// Sessions maps panes to the Copilot CLI session their process holds open. panes maps each
// pane's pid (#{pane_pid}) to its pane ID.
func Sessions(home string, panes map[int]string) (map[string]string, error) {
	procs, err := ProcTable()
	if err != nil {
		return nil, err
	}
	return ByPane(Held(home, procs), procs, panes), nil
}

// ProcTable returns pid -> process for all processes.
func ProcTable() (map[int]Proc, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	table := map[int]Proc{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		// macOS prints the executable's path, which may contain spaces; Linux prints the name.
		table[pid] = Proc{PPID: ppid, Name: filepath.Base(strings.Join(f[2:], " "))}
	}
	return table, nil
}

// Held returns the session each running Copilot CLI process holds open, by pid. A lock whose pid
// is not a running copilot is stale: Copilot CLI leaves it behind when it is killed. When one
// process has locks in several session dirs (a stale lock of an earlier process with the same
// pid, or an older session the process left), the newest lock is the current one; two equally
// new locks are ambiguous and the process is left out.
func Held(home string, procs map[int]Proc) map[int]string {
	live := map[int]bool{}
	for pid, p := range procs {
		if p.Name == "copilot" {
			live[pid] = true
		}
	}
	if len(live) == 0 {
		return nil
	}
	locks, _ := filepath.Glob(filepath.Join(home, "session-state", "*", "inuse.*.lock"))
	type lock struct {
		session   string
		modified  time.Time
		ambiguous bool
	}
	newest := map[int]lock{}
	for _, path := range locks {
		pid, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "inuse."), ".lock"))
		if err != nil || !live[pid] {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil {
			continue
		}
		session := filepath.Base(filepath.Dir(path))
		cur, seen := newest[pid]
		switch {
		case !seen || fi.ModTime().After(cur.modified):
			newest[pid] = lock{session: session, modified: fi.ModTime()}
		case fi.ModTime().Equal(cur.modified) && session != cur.session:
			cur.ambiguous = true
			newest[pid] = cur
		}
	}
	out := map[int]string{}
	for pid, l := range newest {
		if !l.ambiguous {
			out[pid] = l.session
		}
	}
	return out
}

// ByPane maps the held sessions to panes by walking up from each Copilot CLI process to a pane's
// pid. When one pane holds several (a copilot started by another), the one nearest the pane's
// pid is the pane's own; two at the same depth are ambiguous and the pane is left out.
func ByPane(held map[int]string, procs map[int]Proc, panes map[int]string) map[string]string {
	type hit struct {
		session   string
		depth     int
		ambiguous bool
	}
	nearest := map[string]hit{}
	for pid, session := range held {
		pane, depth, ok := paneOf(pid, procs, panes)
		if !ok {
			continue
		}
		cur, seen := nearest[pane]
		switch {
		case !seen || depth < cur.depth:
			nearest[pane] = hit{session: session, depth: depth}
		case depth == cur.depth && session != cur.session:
			cur.ambiguous = true
			nearest[pane] = cur
		}
	}
	out := map[string]string{}
	for pane, h := range nearest {
		if !h.ambiguous {
			out[pane] = h.session
		}
	}
	return out
}

func paneOf(pid int, procs map[int]Proc, panes map[int]string) (pane string, depth int, ok bool) {
	for depth = 0; depth <= maxHops; depth++ {
		if pane, ok = panes[pid]; ok {
			return pane, depth, true
		}
		p, known := procs[pid]
		if !known || p.PPID <= 1 {
			break
		}
		pid = p.PPID
	}
	return "", 0, false
}
