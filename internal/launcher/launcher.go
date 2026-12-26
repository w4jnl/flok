// Package launcher creates and attaches the outer tmux server that hosts the sidebar pane and
// the inner client pane, and keeps runtime.json for the nav/layout commands.
package launcher

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"text/template"
	"time"

	"golang.org/x/term"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/remote"
	"github.com/w4jnl/flok/internal/snapshot"
	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/termtheme"
	"github.com/w4jnl/flok/internal/tmux"
)

//go:embed outer.tmux.conf.tmpl
var outerTmpl string

// Runtime describes the running outer/inner pair for other flok commands.
type Runtime struct {
	OuterSocket    string    `json:"outer_socket"`
	OuterSession   string    `json:"outer_session"`
	SidebarPane    string    `json:"sidebar_pane"`
	RightPane      string    `json:"right_pane"`
	SidebarPID     int       `json:"sidebar_pid"`
	InnerSocket    string    `json:"inner_socket"`
	InnerClientTTY string    `json:"inner_client_tty"`
	FullWidth      int       `json:"full_width"`
	RailWidth      int       `json:"rail_width"`
	TerminalApp    string    `json:"terminal_app,omitempty"` // TERM_PROGRAM of the terminal that ran `flok up`
	TmuxVersion    string    `json:"tmux_version,omitempty"` // `tmux -V` seen by `flok up`, so other commands skip the fork
	StartedAt      time.Time `json:"started_at"`
	// Remote hosts (absent without any): RightPane keeps meaning "the pane next to the sidebar in
	// window 0", which is the front host's work pane; LocalPane is the local attach loop's pane
	// wherever it currently sits, FrontHost names whose pane is in front ("" = local) and Hosts
	// the parked window and pane of every host.
	LocalPane     string              `json:"local_pane,omitempty"`
	FrontHost     string              `json:"front_host,omitempty"`
	PreviousFront string              `json:"previous_front,omitempty"` // the front before the last switch ("local" for local)
	Hosts         map[string]HostPane `json:"hosts,omitempty"`
}

// Version is the tmux version recorded by `flok up` (detected when the record predates it).
func (r Runtime) Version() tmux.Version {
	if r.TmuxVersion != "" {
		return tmux.ParseVersion(r.TmuxVersion)
	}
	return tmux.DetectVersion("")
}

// Features are the capabilities of that tmux.
func (r Runtime) Features() tmux.Features { return tmux.FeaturesFor(r.Version()) }

// SidebarCommand is the shell command of the sidebar pane. The environment goes through
// env(1) rather than tmux's -e flag, which new-session/split-window/respawn-pane only grew in
// tmux 3.0-3.2 (RHEL 8 ships 2.7).
func SidebarCommand(bin, rightPane string) string {
	return "env FLOK_OUTER=1 FLOK_RIGHT_PANE=" + rightPane + " " + tmux.ShellQuote(bin) + " sidebar"
}

func attachLoopCommand(bin string) string {
	return "env FLOK_OUTER=1 " + tmux.ShellQuote(bin) + " _attach-loop"
}

func RuntimePath() string { return filepath.Join(config.StateDir(), "runtime.json") }
func quitMarker() string  { return filepath.Join(config.StateDir(), "quit") }

// withRuntimeLock serializes runtime.json read-modify-write cycles between `flok up`, the
// sidebar and the nav commands.
func withRuntimeLock(fn func() error) error {
	lock, err := os.OpenFile(RuntimePath()+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}

func WriteRuntime(r Runtime) error {
	return withRuntimeLock(func() error { return state.WriteJSONAtomic(RuntimePath(), r) })
}

func ReadRuntime() (Runtime, error) {
	var r Runtime
	data, err := os.ReadFile(RuntimePath())
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(data, &r)
}

// UpdateRuntime applies fn to the stored runtime (if any) and writes it back, under the lock.
func UpdateRuntime(fn func(*Runtime)) error {
	return withRuntimeLock(func() error {
		r, err := ReadRuntime()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fn(&r)
		return state.WriteJSONAtomic(RuntimePath(), r)
	})
}

// outerData feeds outer.tmux.conf.tmpl; F gates every option or hook the given tmux lacks.
type outerData struct {
	Bin, Border, ExtraConf, Width, DefaultTerminal string
	F                                              tmux.Features
}

// DefaultTerminal is the TERM the outer gives the inner client: tmux-256color when the host
// has that terminfo entry (RHEL keeps it in ncurses-term, which minimal installs lack), else
// screen-256color. Without a usable entry the inner `tmux attach` fails and the outer dies.
func DefaultTerminal() string {
	if _, err := exec.LookPath("infocmp"); err != nil {
		return "tmux-256color"
	}
	if err := exec.Command("infocmp", "tmux-256color").Run(); err != nil {
		return "screen-256color"
	}
	return "tmux-256color"
}

// RenderOuterConf fills the embedded template for a tmux with the given features.
func RenderOuterConf(cfg config.Config, bin string, f tmux.Features) (string, error) {
	tmpl, err := template.New("outer").Parse(outerTmpl)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	err = tmpl.Execute(&b, outerData{Bin: bin, Border: ActivePalette(cfg).CurrentLine, DefaultTerminal: DefaultTerminal(),
		ExtraConf: config.ExpandHome(cfg.Outer.ExtraConf), Width: strconv.Itoa(cfg.Sidebar.Width), F: f})
	return b.String(), err
}

// WriteOuterConf renders the outer config into the state dir and returns its path.
func WriteOuterConf(cfg config.Config, bin string, f tmux.Features) (string, error) {
	text, err := RenderOuterConf(cfg, bin, f)
	if err != nil {
		return "", err
	}
	p := filepath.Join(config.StateDir(), "outer.conf")
	return p, os.WriteFile(p, []byte(text), 0o644)
}

func termSize() (int, int) {
	for _, f := range []*os.File{os.Stdout, os.Stdin, os.Stderr} {
		if w, h, err := term.GetSize(int(f.Fd())); err == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	return 200, 50
}

// Up creates the outer session (or reuses it) and, unless detach is set, replaces this
// process with `tmux attach`.
func Up(cfg config.Config, bin string, detach bool) error {
	if os.Getenv("TMUX") != "" && !detach {
		return errors.New("flok up: run it from a plain terminal, not inside tmux")
	}
	if os.Getenv("TMUX") == "" && cfg.Theme.Mode != "dark" && cfg.Theme.Mode != "light" {
		_, _ = DetectTerminalTheme() // before tmux owns the terminal; the sidebar follows the record
	}
	ver := tmux.DetectVersion("")
	if ver.Known && !ver.AtLeast(tmux.Floor.Major, tmux.Floor.Minor) {
		return fmt.Errorf("tmux %s is too old: flok needs %s or newer", ver, tmux.Floor)
	}
	inner := tmux.NewLocal(cfg.Inner.Socket).SetVersion(ver)
	if _, err := inner.Run("list-sessions"); err != nil {
		if err := startInner(inner, cfg); err != nil {
			return fmt.Errorf("start inner tmux server: %w", err)
		}
	}
	confPath, err := WriteOuterConf(cfg, bin, tmux.FeaturesFor(ver))
	if err != nil {
		return err
	}
	outer := tmux.NewLocal(cfg.Outer.Socket).SetVersion(ver)
	sess := cfg.Outer.Session
	if _, err := outer.Run("has-session", "-t", sess); err != nil {
		if err := createOuter(cfg, bin, confPath, outer, sess, ver); err != nil {
			return err
		}
	} else if err := ensureSidebar(cfg, bin, outer); err != nil {
		return err
	}
	if cfg.Bar.Enabled {
		if runtime.GOOS != "darwin" {
			fmt.Fprintln(os.Stderr, "flok: [bar] enabled is ignored: the menu bar companion is macOS only")
		} else if err := StartBar(cfg, bin); err != nil {
			fmt.Fprintln(os.Stderr, "flok: menu bar:", err)
		}
	}
	if detach {
		return nil
	}
	return runAttach(outer, sess)
}

// bootstrapSession names the throwaway session that starts the inner server. tmux resolves a
// session target that matches no session exactly by prefix, so while tmux-resurrect recreates a
// saved session called "flok" its has-session/split-window calls would land in a bootstrap
// called "flok-bootstrap" (and the panes die with it). The name therefore starts with a
// character no session name starts with, and flok addresses it by id only.
const bootstrapSession = "~flok"

// startInner starts the inner server. tmux sources the user's config before it creates the
// first session, and tmux-continuum launches the tmux-resurrect restore in the background from
// that config, so the restore and the bootstrap session race. A bootstrap named like a saved
// session ("main") used to take that session's first pane: tmux-resurrect treats a pane that
// already exists as off limits and restores neither its directory nor its process, which
// silently lost the agent that lived there. The bootstrap therefore carries a name no save file
// uses, and the attach loop retires it (finishBootstrap) once the restore is over. The client
// still attaches right away: tmux-resurrect relaunches programs with switch-client and
// send-keys, which need an attached client.
func startInner(inner tmux.Client, cfg config.Config) error {
	_, err := inner.Run("new-session", "-d", "-s", bootstrapSession)
	return err
}

// finishBootstrap retires the bootstrap session after a tmux-resurrect restore had its chance:
// when other sessions exist the clients on the bootstrap move to one of them and it is killed,
// otherwise it becomes the configured session (default main). It runs from the attach loop, so
// it never writes to the terminal.
func finishBootstrap(inner tmux.Client, cfg config.Config, id string) {
	if id == "" {
		return
	}
	if on, _ := inner.Run("show-options", "-gqv", "@continuum-restore"); strings.TrimSpace(on) == "on" {
		waitForResurrectRestore(90*time.Second, resurrectRestoreRunning)
	}
	var others []sessionInfo
	for _, si := range listSessions(inner) {
		if si.ID != id {
			others = append(others, si)
		}
	}
	if len(others) == 0 {
		_, _ = inner.Run("rename-session", "-t", id, bootstrapTarget(cfg))
		return
	}
	home := pickHome(others, cfg.Inner.Session)
	if clients, err := inner.Run("list-clients", "-t", id, "-F", "#{client_tty}"); err == nil {
		for _, tty := range strings.Split(strings.TrimSpace(clients), "\n") {
			if tty != "" {
				_, _ = inner.Run("switch-client", "-c", tty, "-t", home)
			}
		}
	}
	_, _ = inner.Run("kill-session", "-t", id)
}

type sessionInfo struct {
	ID, Name string
	Activity int64
}

func listSessions(inner tmux.Client) []sessionInfo {
	out, err := inner.Run("list-sessions", "-F", "#{session_id}\t#{session_name}\t#{session_activity}")
	if err != nil {
		return nil
	}
	var list []sessionInfo
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 2 || f[0] == "" {
			continue
		}
		si := sessionInfo{ID: f[0], Name: f[1]}
		if len(f) == 3 {
			si.Activity, _ = strconv.ParseInt(strings.TrimSpace(f[2]), 10, 64)
		}
		list = append(list, si)
	}
	return list
}

// bootstrapID returns the id of the bootstrap session, "" when there is none.
func bootstrapID(inner tmux.Client) string {
	for _, si := range listSessions(inner) {
		if si.Name == bootstrapSession {
			return si.ID
		}
	}
	return ""
}

// pickHome chooses where clients leave the bootstrap for: the configured session when it
// exists, else the most recently active one.
func pickHome(sessions []sessionInfo, preferred string) string {
	best := sessions[0]
	for _, si := range sessions {
		if preferred != "" && si.Name == preferred {
			return si.ID
		}
		if si.Activity > best.Activity {
			best = si
		}
	}
	return best.ID
}

// bootstrapTarget is the name the bootstrap session keeps when nothing else was restored.
func bootstrapTarget(cfg config.Config) string {
	if cfg.Inner.Session != "" {
		return cfg.Inner.Session
	}
	return "main"
}

// waitForResurrectRestore blocks while tmux-resurrect's restore script runs, up to max. The
// script is spawned in the background while the config loads, so it normally already runs
// when the bootstrap exists; a short grace covers its start-up, and a restore that
// tmux-continuum decided against (another server running, too long since start) costs at most
// that grace.
func waitForResurrectRestore(max time.Duration, running func() bool) {
	const grace, step = 2 * time.Second, 200 * time.Millisecond
	start := time.Now()
	seen := false
	for {
		active := running()
		seen = seen || active
		if !active && (seen || time.Since(start) > grace) {
			return
		}
		if time.Since(start) > max {
			return
		}
		time.Sleep(step)
	}
}

// resurrectRestoreRunning reports whether a tmux-resurrect restore (or the tmux-continuum
// wrapper that starts it) is alive.
func resurrectRestoreRunning() bool {
	out, err := exec.Command("ps", "-axo", "command=").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if isResurrectRestore(line) {
			return true
		}
	}
	return false
}

// isResurrectRestore matches the restore script's own process line ("bash …/restore.sh" or the
// script exec'd directly), not any command that merely mentions the file.
func isResurrectRestore(cmdline string) bool {
	f := strings.Fields(cmdline)
	if len(f) == 0 {
		return false
	}
	script := f[0]
	switch filepath.Base(f[0]) {
	case "bash", "sh", "zsh", "dash", "ksh":
		if len(f) < 2 {
			return false
		}
		script = f[1]
	}
	if !strings.HasSuffix(script, "/restore.sh") && !strings.HasSuffix(script, "/continuum_restore.sh") {
		return false
	}
	return strings.Contains(script, "resurrect") || strings.Contains(script, "continuum")
}

func barPIDFile() string  { return filepath.Join(config.StateDir(), "flok-bar.pid") }
func barLockFile() string { return filepath.Join(config.StateDir(), "flok-bar.lock") }

// BarBinary finds flok-bar next to the flok binary, else on PATH.
func BarBinary(bin string) (string, error) {
	if p := filepath.Join(filepath.Dir(bin), "flok-bar"); fileExists(p) {
		return p, nil
	}
	return exec.LookPath("flok-bar")
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// BarRunning says whether a flok-bar runs, and its pid (0 when that is not known). The lock the bar
// holds is the truth: a pid file outlives a crash or a restart of the Mac, and its number may be
// another program's by then.
func BarRunning() (int, bool) {
	if !barLockHeld() {
		return 0, false
	}
	data, err := os.ReadFile(barPIDFile())
	if err != nil {
		return 0, true
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 || !isBar(pid) {
		return 0, true
	}
	return pid, true
}

func barLockHeld() bool {
	f, err := os.Open(barLockFile())
	if err != nil {
		return false // no bar ever ran here
	}
	defer f.Close() // which gives the lock back
	return syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

// isBar says whether the process is a flok-bar; nothing else is ever signalled.
func isBar(pid int) bool {
	out, err := exec.Command("ps", "-ww", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && filepath.Base(strings.TrimSpace(string(out))) == "flok-bar"
}

// StartBar launches flok-bar detached (single instance: a duplicate exits on its own flock).
func StartBar(cfg config.Config, bin string) error {
	if _, running := BarRunning(); running {
		return nil
	}
	path, err := BarBinary(bin)
	if err != nil {
		return errors.New("flok-bar not found next to flok or on PATH ([bar] enabled = true)")
	}
	cmd := exec.Command(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	null, _ := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if null != nil {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // reap it if it exits while this `flok up` is still attached
	return nil                     // the bar writes its pid once it holds the lock
}

// StopBar ends flok-bar and waits a moment for it to go, so that a `flok up` right after starts a
// new one instead of finding the old one's lock.
func StopBar() {
	pid, running := BarRunning()
	if running && pid == 0 { // it may have just started and not written its pid yet
		time.Sleep(100 * time.Millisecond)
		pid, running = BarRunning()
	}
	if running && pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for i := 0; i < 20 && barLockHeld(); i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
	_ = os.Remove(barPIDFile())
}

func createOuter(cfg config.Config, bin, confPath string, outer *tmux.Local, sess string, ver tmux.Version) error {
	cols, rows := termSize()
	home, _ := os.UserHomeDir()
	_ = os.Remove(RuntimePath())                                         // a leftover from an earlier outer must not leak into this one
	_ = UpdateRuntime(func(r *Runtime) { r.TmuxVersion = ver.String() }) // the sidebar reads it at start
	_ = SetTerminalFocus(true)                                           // a fresh outer is visible and, until a hook says otherwise, focused
	_ = SetSidebarHidden(false)
	resetKeepAwake() // every session starts with keep-awake off
	create := []string{"-f", confPath, "new-session", "-d", "-s", sess, "-n", "main", "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows),
		"-c", home, attachLoopCommand(bin)}
	if os.Getenv("FLOK_TMUX_VERBOSE") != "" { // the outer server logs every command (tmux-server-<pid>.log in the cwd): e2e debugging
		create = append([]string{"-vv"}, create...)
	}
	if _, err := outer.Run(create...); err != nil {
		return fmt.Errorf("create outer session: %w", err)
	}
	right, err := tmux.Display(outer, sess, "#{pane_id}")
	if err != nil {
		return err
	}
	out, err := outer.Run("split-window", "-hb", "-l", strconv.Itoa(cfg.Sidebar.Width), "-t", right, "-c", home,
		"-P", "-F", "#{pane_id}", SidebarCommand(bin, right))
	if err != nil {
		return fmt.Errorf("create sidebar pane: %w", err)
	}
	sidebar := strings.TrimSpace(out)
	if outer.Features().PaneOptions { // keep a crashed sidebar's pane so `flok up` can respawn it
		_, _ = outer.Run("set-option", "-p", "-t", sidebar, "remain-on-exit", "on")
	}
	// normalise to the pinned layout (the client attaching next may have another size)
	_, _ = outer.Run("set-option", "-w", "-t", sess, "main-pane-width", strconv.Itoa(cfg.Sidebar.Width), ";",
		"select-layout", "-t", sess, "main-vertical")
	_, _ = outer.Run("select-pane", "-t", right)
	// The sidebar pane is already running and may have recorded its pid and client tty: merge.
	if err := UpdateRuntime(func(r *Runtime) {
		r.OuterSocket, r.OuterSession, r.SidebarPane, r.RightPane = cfg.Outer.Socket, sess, sidebar, right
		r.InnerSocket, r.FullWidth, r.RailWidth = cfg.Inner.Socket, cfg.Sidebar.Width, cfg.Sidebar.RailWidth
		r.TerminalApp, r.TmuxVersion, r.StartedAt = os.Getenv("TERM_PROGRAM"), ver.String(), time.Now()
	}); err != nil {
		return err
	}
	// remote hosts get their parked work panes now, so they are connecting while the client
	// attaches; a failure here is reported, never fatal
	if set, err := hosts.Load(config.StateDir()); err == nil && len(set.Enabled()) > 0 {
		_ = UpdateRuntime(func(r *Runtime) { r.LocalPane = right })
		for _, h := range set.Enabled() {
			if _, err := EnsureHostPane(outer, sess, bin, h.Name); err != nil {
				fmt.Fprintf(os.Stderr, "flok: host %s: %v\n", h.Name, err)
			}
		}
	}
	return nil
}

// ensureSidebar respawns a dead sidebar pane in an existing outer session.
func ensureSidebar(cfg config.Config, bin string, outer *tmux.Local) error {
	rt, err := ReadRuntime()
	if err != nil || rt.SidebarPane == "" {
		return nil
	}
	dead, err := tmux.Display(outer, rt.SidebarPane, "#{pane_dead}")
	if err != nil {
		return nil // pane gone; the user can `down` and `up`
	}
	if dead == "1" {
		_, err = outer.Run("respawn-pane", "-k", "-t", rt.SidebarPane, SidebarCommand(bin, rt.RightPane))
	}
	return err
}

// RestoreLocalPane starts a new local attach loop next to a sidebar left alone in its window and
// records it as the front. It is for a work pane that was killed (the kill item of the outer's
// pane menu): the loop never ran its teardown, so the outer, the sidebar and runtime.json stayed
// behind with nothing attached to the inner server, and `flok up` only re-attached to that.
func RestoreLocalPane(outer tmux.Client, sidebar, bin string) (string, error) {
	home, _ := os.UserHomeDir()
	out, err := outer.Run("split-window", "-h", "-d", "-t", sidebar, "-c", home, "-P", "-F", "#{pane_id}", attachLoopCommand(bin))
	if err != nil {
		return "", fmt.Errorf("create work pane: %w", err)
	}
	pane := strings.TrimSpace(out)
	if pane == "" {
		return "", errors.New("create work pane: tmux named no pane")
	}
	_, _ = outer.Run("select-layout", "-t", sidebar, "main-vertical", ";", "select-pane", "-t", pane)
	return pane, UpdateRuntime(func(r *Runtime) {
		r.RightPane, r.FrontHost = pane, ""
		if r.LocalPane != "" || len(r.Hosts) > 0 {
			r.LocalPane = pane
		}
	})
}

// runAttach attaches this terminal to the outer session and waits. A deliberate teardown
// (prefix d, `flok down`) kills the outer server, which makes the tmux client exit 1 with
// "[server exited]"; that is a normal end for `flok up`, so it returns nil then and launcher
// chains such as `flok up || tmux attach` do not fall through into plain tmux.
func runAttach(outer *tmux.Local, sess string) error {
	path, err := exec.LookPath("tmux")
	if err != nil {
		return err
	}
	cmd := exec.Command(path, outer.Argv("attach-session", "-t", sess)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	runErr := cmd.Run()
	if _, err := outer.Run("has-session", "-t", sess); err != nil {
		return nil // the outer is gone: detach or down, not a failure
	}
	return runErr
}

// sessionIDs lists the inner server's session ids ("" -> server gone).
func sessionIDs(inner tmux.Client) map[string]bool {
	out, err := inner.Run("list-sessions", "-F", "#{session_id}")
	if err != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			ids[l] = true
		}
	}
	return ids
}

// OuterSocketEnv is the global environment variable the attach loop sets on the inner server:
// the outer server's socket path, the terminal behind flok. A program in one of the user's
// sessions that must ask the real terminal something (an image protocol riding on the outer's
// allow-passthrough, for instance) cannot see the outer from inside the inner: its $TMUX names
// the inner server. It reads this instead (`tmux show-environment -g FLOK_OUTER_SOCKET`, so
// panes older than the variable see it too) and asks that server (`tmux -S <path>
// display-message -p …`). Unset again when the outer goes.
const OuterSocketEnv = "FLOK_OUTER_SOCKET"

// publishOuterSocket tells the inner server where the terminal behind flok is (OuterSocketEnv).
func publishOuterSocket(inner tmux.Client, outer *tmux.Local) {
	if outer != nil && outer.Path != "" {
		_, _ = inner.Run("set-environment", "-g", OuterSocketEnv, outer.Path)
	}
}

// forgetOuterSocket takes it away again: a stale path would send a program to a dead socket.
func forgetOuterSocket(inner tmux.Client) {
	_, _ = inner.Run("set-environment", "-gu", OuterSocketEnv)
}

// AttachLoop runs inside the outer's right pane: it attaches the inner client and decides what
// a client exit means. A destroyed session (kill-session while attached) re-attaches to another
// one; an explicit detach (prefix d) ends the outer like a normal detach would end `tmux attach`,
// unless inner.reattach_on_detach is set; `down` and a vanished inner server end it too.
func AttachLoop(cfg config.Config) error {
	outer := tmux.FromEnv()
	inner := tmux.NewLocal(cfg.Inner.Socket)
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		env = append(env, kv)
	}
	boot := bootstrapID(inner)           // a cold start's throwaway session, "" otherwise
	go finishBootstrap(inner, cfg, boot) // retired once a resurrect restore is over
	failures := 0
	for {
		before := sessionIDs(inner)
		delete(before, boot)             // its retirement is not a destroyed session, so a later detach still closes the outer
		publishOuterSocket(inner, outer) // before every attach: an inner server that came back gets it again
		args := inner.Argv("attach-session")
		if cfg.Inner.Session != "" {
			if _, err := inner.Run("has-session", "-t", cfg.Inner.Session); err == nil {
				args = append(args, "-t", cfg.Inner.Session)
			}
		}
		cmd := exec.Command("tmux", args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.Env = env
		started := time.Now()
		runErr := cmd.Run()
		if _, err := os.Stat(quitMarker()); err == nil {
			_ = os.Remove(quitMarker())
			break
		}
		after := sessionIDs(inner)
		if len(after) == 0 {
			break // inner server gone
		}
		destroyed := false
		for id := range before {
			if !after[id] {
				destroyed = true
			}
		}
		if runErr != nil && time.Since(started) < 2*time.Second {
			failures++
			if failures >= 3 {
				fmt.Fprintln(os.Stderr, "flok: inner attach keeps failing:", runErr)
				time.Sleep(3 * time.Second)
				break
			}
			time.Sleep(time.Second)
			continue
		}
		failures = 0
		if !destroyed && !cfg.Inner.ReattachOnDetach {
			break // the user detached on purpose
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = os.Remove(RuntimePath())
	snapshot.Remove(config.StateDir())
	resetKeepAwake()
	StopBar()
	forgetOuterSocket(inner) // before the kill: this process lives in the outer's pane
	if outer != nil {
		_, _ = outer.Run("kill-server")
	}
	remote.CloseMasters(cfg.Hosts, config.StateDir())
	_ = remote.RestoreLocalKeys(inner, config.StateDir()) // the sidebar died with the outer: its keys go too
	return nil
}

// Down stops the outer server; the inner server keeps running, only flok's keys and
// OuterSocketEnv are taken out of it.
func Down(cfg config.Config) error {
	_ = os.WriteFile(quitMarker(), []byte("1"), 0o644)
	outer := tmux.NewLocal(cfg.Outer.Socket)
	inner := tmux.NewLocal(cfg.Inner.Socket)
	_, err := outer.Run("kill-server")
	_ = os.Remove(quitMarker())
	_ = os.Remove(RuntimePath())
	snapshot.Remove(config.StateDir())
	resetKeepAwake()
	StopBar()
	forgetOuterSocket(inner)
	remote.CloseMasters(cfg.Hosts, config.StateDir())
	_ = remote.RestoreLocalKeys(inner, config.StateDir())
	if err != nil && noServer(err.Error()) {
		return nil
	}
	return err
}

// noServer reads tmux's two ways of saying that nothing listens on the socket: a server that went,
// and a socket that was never made since the machine started. Nothing to stop is not a failure.
func noServer(msg string) bool {
	return strings.Contains(msg, "no server running") ||
		strings.Contains(msg, "error connecting to") && (strings.Contains(msg, "No such file or directory") || strings.Contains(msg, "Connection refused"))
}

// SetTerminalFocus records whether the terminal window showing the outer client is focused
// (the outer's client-focus-in/out hooks run `flok _focus 1|0`).
func SetTerminalFocus(focused bool) error {
	return state.New(config.StateDir()).SetTerminalFocus(focused)
}

// DetectTerminalTheme asks the terminal this process runs in for its background and records the
// result for the sidebar ([theme] mode = auto). A terminal that answers but does not report its
// background clears the record (the sidebar falls back to dark); no terminal at all keeps it.
func DetectTerminalTheme() (termtheme.Result, error) {
	st := state.New(config.StateDir())
	r, err := termtheme.Detect(time.Second)
	switch {
	case err == nil:
		_ = st.SetTerminalTheme(r.Theme, r.BG)
	case errors.Is(err, termtheme.ErrNoReply):
		_ = st.SetTerminalTheme("", "")
	}
	return r, err
}

// ActivePalette is the palette for the terminal flok runs in: [theme] mode, else the theme
// detected at flok up.
func ActivePalette(cfg config.Config) config.Palette {
	theme, _ := state.New(config.StateDir()).TerminalTheme()
	return cfg.Theme.Resolve(cfg.Theme.IsDark(theme))
}

// SetSidebarHidden records whether `flok hide` zoomed the work pane over the sidebar.
func SetSidebarHidden(hidden bool) error {
	return state.New(config.StateDir()).SetSidebarHidden(hidden)
}

// resetKeepAwake turns keep-awake off with the session: it is not carried over to the next one.
func resetKeepAwake() { _ = state.New(config.StateDir()).SetKeepAwake(false) }
