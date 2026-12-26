package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/w4jnl/flok/internal/agent"
)

// Store keeps hook-owned agent records (agents/), seen marks (seen/) and an event log
// under one directory. Writes are atomic (temp + rename) and serialized per pane with flock.
type Store struct {
	Dir     string
	namesMu sync.Mutex // names.json is read, changed and written from two goroutines of the sidebar
}

func New(dir string) *Store {
	_ = os.MkdirAll(filepath.Join(dir, "agents"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "seen"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, RequestsDir), 0o755)
	return &Store{Dir: dir}
}

func fileID(pane string) string {
	return strings.NewReplacer("%", "", "/", "_").Replace(pane)
}

func (s *Store) agentPath(pane string) string {
	return filepath.Join(s.Dir, "agents", fileID(pane)+".json")
}
func (s *Store) seenPath(pane string) string {
	return filepath.Join(s.Dir, "seen", fileID(pane)+".json")
}

// Update loads the pane's record, applies fn under an exclusive lock and saves the result.
func (s *Store) Update(pane string, fn func(a *agent.Agent) Effects) (agent.Agent, Effects, error) {
	lock, err := os.OpenFile(s.agentPath(pane)+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return agent.Agent{}, Effects{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return agent.Agent{}, Effects{}, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	a := agent.Agent{PaneID: pane}
	if data, err := os.ReadFile(s.agentPath(pane)); err == nil {
		_ = json.Unmarshal(data, &a)
	}
	a.PaneID = pane
	fx := fn(&a)
	if fx.Delete {
		_ = os.Remove(s.agentPath(pane))
		_ = os.Remove(s.seenPath(pane))
		return a, fx, nil
	}
	return a, fx, writeJSON(s.agentPath(pane), a)
}

// WriteJSONAtomic marshals v (indented) and replaces path with a temp file + rename, so readers
// never see a partial file. Other packages' registries (hosts.json) use it too.
func WriteJSONAtomic(path string, v any) error { return writeJSON(path, v) }

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// DeleteAgentIfUnchanged removes a stale record only if no hook has updated it since the
// caller's snapshot. It intentionally leaves the lock file in place so concurrent users keep
// synchronizing on the same inode.
func (s *Store) DeleteAgentIfUnchanged(pane, agentSessionID string, lastEventAt time.Time) error {
	lock, err := os.OpenFile(s.agentPath(pane)+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	data, err := os.ReadFile(s.agentPath(pane))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var a agent.Agent
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if a.AgentSessionID != agentSessionID || !a.LastEventAt.Equal(lastEventAt) {
		return nil
	}
	if err := os.Remove(s.agentPath(pane)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(s.seenPath(pane)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// LoadAgents returns all hook-owned records keyed by pane id.
func (s *Store) LoadAgents() map[string]agent.Agent {
	out := map[string]agent.Agent{}
	files, _ := filepath.Glob(filepath.Join(s.Dir, "agents", "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var a agent.Agent
		if json.Unmarshal(data, &a) == nil && a.PaneID != "" {
			out[a.PaneID] = a
		}
	}
	return out
}

type seenRecord struct {
	SeenAt time.Time `json:"seen_at"`
}

// MarkSeen records that the user looked at the pane at t.
func (s *Store) MarkSeen(pane string, t time.Time) error {
	return writeJSON(s.seenPath(pane), seenRecord{SeenAt: t})
}

// LoadSeen returns seen marks keyed by pane id (a bare "%N" id, reconstructed from the file name).
func (s *Store) LoadSeen() map[string]time.Time {
	out := map[string]time.Time{}
	files, _ := filepath.Glob(filepath.Join(s.Dir, "seen", "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var r seenRecord
		if json.Unmarshal(data, &r) == nil {
			out["%"+strings.TrimSuffix(filepath.Base(f), ".json")] = r.SeenAt
		}
	}
	return out
}

// TerminalFocused reports the last client-focus-in/out hook of the outer server (default true).
func (s *Store) TerminalFocused() bool { return readFlag(s.Dir, "terminal-focus") != "0" }

// SidebarHidden reports whether `flok hide` zoomed the work pane over the sidebar (default false).
func (s *Store) SidebarHidden() bool { return readFlag(s.Dir, "sidebar-hidden") == "1" }

// SetTerminalFocus and SetSidebarHidden write the 0/1 marker files the sidebar polls and watches;
// while either says "nobody can see the sidebar" it pauses the spinner and polls slowly.
func (s *Store) SetTerminalFocus(focused bool) error {
	return writeFlag(s.Dir, "terminal-focus", focused)
}
func (s *Store) SetSidebarHidden(hidden bool) error {
	return writeFlag(s.Dir, "sidebar-hidden", hidden)
}

// KeepAwake reports whether `flok keep-awake` asked the sidebar to keep the machine awake (default
// false). It is the request; whether the sidebar holds the assertions is in snapshot.json.
func (s *Store) KeepAwake() bool { return readFlag(s.Dir, KeepAwakeFile) == "1" }

// SetKeepAwake writes the keep-awake request the sidebar watches.
func (s *Store) SetKeepAwake(on bool) error { return writeFlag(s.Dir, KeepAwakeFile, on) }

// KeepAwakeFile is the keep-awake request marker in the state dir.
const KeepAwakeFile = "keep-awake"

// LinkOff reports whether `flok link off` switched the relay link off (default false: on when
// [link] url is set). Unlike keep-awake it outlives the session: a link switched off stays off
// across flok down/up until `flok link on`.
func (s *Store) LinkOff() bool { return readFlag(s.Dir, LinkOffFile) == "1" }

// SetLinkOff writes the relay link switch the sidebar watches.
func (s *Store) SetLinkOff(off bool) error { return writeFlag(s.Dir, LinkOffFile, off) }

// LinkOffFile is the relay link switch in the state dir.
const LinkOffFile = "link-off"

// TerminalTheme is the terminal theme `flok up` detected ("dark", "light", or "" when unknown) and
// the background colour it came from ("" when set by hand with `flok theme`).
func (s *Store) TerminalTheme() (theme, bg string) {
	f := strings.Fields(readFlag(s.Dir, "terminal-theme"))
	if len(f) > 0 {
		theme = f[0]
	}
	if len(f) > 1 {
		bg = f[1]
	}
	return theme, bg
}

// SetTerminalTheme records the terminal theme; an empty theme removes the record.
func (s *Store) SetTerminalTheme(theme, bg string) error {
	p := filepath.Join(s.Dir, "terminal-theme")
	if theme == "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return os.WriteFile(p, []byte(strings.TrimSpace(theme+" "+bg)), 0o644)
}

func readFlag(dir, name string) string {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeFlag(dir, name string, v bool) error {
	b := []byte("0")
	if v {
		b = []byte("1")
	}
	return os.WriteFile(filepath.Join(dir, name), b, 0o644)
}

// AppendEvent appends one JSON line to events.log, rotating at 5 MB.
func (s *Store) AppendEvent(v any) {
	p := filepath.Join(s.Dir, "events.log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 5<<20 {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
}

// NamesFile holds the row names chosen in the sidebar (n on an agent row), keyed by pane ref
// ("%12", "beta:%12"): a name sticks to that pane across the agent's sessions in it. Pane ids
// start over with the tmux server, so the file also says which server each host's names belong
// to, under "@" for the local one and "@beta" for a host (no pane ref starts with an "@"; the
// file stays the flat map older floks read).
const NamesFile = "names.json"

// LoadNames returns the chosen names; none when the file is absent or unreadable.
func (s *Store) LoadNames() map[string]string {
	s.namesMu.Lock()
	defer s.namesMu.Unlock()
	return onlyNames(s.readNames())
}

// SetName records a name for a pane ref on the given tmux server ("" when that is not known);
// an empty name forgets it (the row shows its directory again).
func (s *Store) SetName(key, name, server string) error {
	s.namesMu.Lock()
	defer s.namesMu.Unlock()
	names := s.readNames()
	if name == "" {
		delete(names, key)
	} else {
		names[key] = name
		if server != "" {
			names[serverKey(key)] = server
		}
	}
	return s.writeNames(names)
}

// TieNames drops the names of a host ("" = local) that were given to another tmux server than
// the one it runs now, and returns the names that hold. A file from before names knew their
// server takes the running one for theirs.
func (s *Store) TieNames(host, server string) map[string]string {
	s.namesMu.Lock()
	defer s.namesMu.Unlock()
	names := s.readNames()
	have, had := names["@"+host], len(names)
	if server == "" || have == server {
		return onlyNames(names)
	}
	of := 0
	for key := range names {
		if key[0] == '@' || serverKey(key) != "@"+host {
			continue
		}
		if of++; have != "" {
			delete(names, key)
		}
	}
	if of > 0 && have == "" {
		names["@"+host] = server
		_ = s.writeNames(names)
	} else if len(names) != had {
		_ = s.writeNames(names)
	}
	return onlyNames(names)
}

// serverKey is where the file keeps the server of a pane ref's host.
func serverKey(ref string) string {
	host, _, ok := strings.Cut(ref, ":")
	if !ok {
		host = ""
	}
	return "@" + host
}

func onlyNames(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		if k != "" && k[0] != '@' {
			out[k] = v
		}
	}
	return out
}

func (s *Store) readNames() map[string]string {
	out := map[string]string{}
	if data, err := os.ReadFile(filepath.Join(s.Dir, NamesFile)); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	delete(out, "")
	return out
}

// writeNames saves the file without the servers no name refers to, or removes it when no name
// is left.
func (s *Store) writeNames(names map[string]string) error {
	used := map[string]bool{}
	for k := range names {
		if k[0] != '@' {
			used[serverKey(k)] = true
		}
	}
	for k := range names {
		if k[0] == '@' && !used[k] {
			delete(names, k)
		}
	}
	path := filepath.Join(s.Dir, NamesFile)
	if len(names) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeJSON(path, names)
}
