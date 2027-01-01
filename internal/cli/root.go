// Package cli dispatches flok subcommands.
package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/launcher"
	"github.com/w4jnl/flok/internal/notes"
)

// Version is stamped at build time: -ldflags "-X github.com/w4jnl/flok/internal/cli.Version=v0.1.0".
var Version = "dev"

const usageText = `flok — herdr-like agent sidebar for tmux

usage: flok <command>

  up          start (or re-attach) the sidebar + your tmux server in a nested outer session
              (--detach: create it without attaching)
  down        stop the outer session (your tmux server keeps running)
  keep-awake  [on|off|toggle|status] [--notify]: keep the Mac awake with the display on while flok runs
              (off by default, no argument toggles; macOS only)
  link        [on|off|toggle|status] [--notify]: switch the relay link off and on again (no
              argument toggles; it stays off across restarts until on); join <relay>: join
              the relay by a code and its QR shown here, approved from the phone app or
              another flok (no token in config.toml); approve <code> | list | forget | leave;
              admin [--clear]: keep an admin token in the state dir, not config.toml
  phone       pair [--open|--json] | list | forget <name|id>: pair the phone app with the relay
              by a code and its QR shown here (through the relay link), list or revoke phones
  tenant      list | show <name> | approve <code> --tenant <name> | rename | remove: the tenants
              on the relay (each the floks and phones that see each other), with an admin
              token (flok link admin, or [link] admin)
  sidebar     run the sidebar UI in the current pane (used by up)
  status      print sessions and agents once (--json for machine output)
  jump        switch the inner client to the newest agent needing input (else newest done)
  next, prev  cycle through agent panes in sidebar order        [--client <tty>]
  toggle      sidebar full width <-> rail;  hide: zoom the work area (sidebar takes no space)
  goto        [pane] [--no-focus]: switch to an agent pane (%12 here, beta:%12 on a remote
              host) and bring the terminal window to the front (used by the menu bar app)
  edit-config open config.toml: in a new tmux window with [bar] editor, else the default app
  reload      restart the sidebar pane after editing config.toml (work pane untouched)
  focus       move the outer cursor into the sidebar pane
  keys        keybinds help (tmux popup); --print [--filter q] dumps it as text
  explain     show which screen-detection rules match agent panes (debugging)
  doctor      check tmux, hooks, sounds, manifests and the running outer session
  theme       [auto|dark|light]: show the terminal background flok detects, or switch the
              sidebar between its dark and light palette
  install     write a commented default config.toml if none exists, wire the Claude Code /
              Copilot CLI hooks and, with no tmux configuration at all, offer a starter
              tmux.conf (--config, --claude, --copilot, --tmux-conf; opt-in: --tmux prints
              the key snippet, --tmux-resurrect the tmux-resurrect integration);
              --remove takes flok's hooks out again
  resurrect   tmux-resurrect integration (save <state-file>; called by its save hook)
  menu        agents | sessions | servers: a tmux menu over the work pane (prefix A / S / @)
  log         an agent's session: every prompt with its time, the answer in a line, a turn in
              full [%12|beta:%12] [--open: popup over the work pane] [--print [-n N]]
  last        session | window | pane | agent | server: back to the previous one
              (bind your keys to these with [keys] map in config.toml)
  host        remote tmux servers shown next to the local one: add <name> <user@host>
              [--mode full|plain], set, remove, connect, disconnect, list, status, front,
              install (put flok on the host from here), reconnect (flok host --help)
  serve       --stdio: run headless on this host for a flok on another machine (started over
              ssh by that flok; --hello prints the greeting and exits)
  relay       <toggle|hide|focus|jump|next|keep-awake|link|log|menu …|host …>: a flok key pressed inside
              a served host's tmux (bound there by flok while connected)
  hook        hook receiver used by the agents (stdin JSON; never call by hand)
  completion  print a bash or zsh completion script (flok completion bash|zsh)
  version     print the version
`

func usage() { fmt.Fprint(os.Stderr, usageText) }

// Main runs the CLI and returns the exit code.
func Main(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	// help and version first: they must answer whatever state config.toml is in
	if text, ok := helpFor(args); ok {
		fmt.Println(text)
		return 0
	}
	switch args[0] {
	case "version", "--version", "-V":
		if stdoutIsTerminal() { // the lockup for people; "flok X.Y.Z" for scripts and the brew test
			fmt.Println(Lockup(Version))
		} else {
			fmt.Println("flok", strings.TrimPrefix(Version, "v"))
		}
		return 0
	}
	if err := checkArgs(args); err != nil {
		fmt.Fprintf(os.Stderr, "flok %s: %v\n\n%s\n", args[0], err, commandHelp(args[0]))
		return 2
	}
	cfg, err := config.Load("")
	if err != nil {
		var ok bool
		if cfg, ok = withoutConfig(args[0], err); !ok {
			fmt.Fprintln(os.Stderr, "flok: config:", err)
			return 1
		}
	}
	switch args[0] {
	case "up":
		for _, w := range cfg.Warnings {
			fmt.Fprintln(os.Stderr, "flok:", w)
		}
		detach := len(args) > 1 && (args[1] == "--detach" || args[1] == "-d")
		return report(launcher.Up(cfg, binPath(), detach))
	case "down":
		return report(launcher.Down(cfg))
	case "keep-awake":
		return runKeepAwake(cfg, args[1:])
	case "link":
		return runLink(cfg, args[1:])
	case "phone":
		return runPhone(cfg, args[1:])
	case "tenant":
		return runTenant(cfg, args[1:])
	case "sidebar":
		return runSidebar(cfg)
	case "status":
		return runStatus(cfg, args[1:])
	case "hook":
		return runHook(cfg, args[1:])
	case "log":
		return runLog(cfg, args[1:])
	case "keys":
		return runKeys(cfg, args[1:])
	case "goto":
		return runGoto(cfg, args[1:])
	case "edit-config":
		return runEditConfig(cfg, args[1:])
	case "explain":
		return runExplain(cfg, args[1:])
	case "doctor":
		return runDoctor(cfg)
	case "theme":
		return runTheme(cfg, args[1:])
	case "jump", "next", "prev":
		return runNav(cfg, args[0], args[1:])
	case "toggle", "hide", "focus", "reload":
		return runLayout(cfg, args[0], args[1:])
	case "install":
		return runInstall(cfg, args[1:])
	case "resurrect":
		return runResurrect(cfg, args[1:])
	case "host":
		return runHost(cfg, args[1:])
	case "menu":
		return runMenu(cfg, args[1:])
	case "last":
		return runLast(cfg, args[1:])
	case "serve":
		return runServe(cfg, args[1:])
	case "relay":
		return runRelay(cfg, args[1:])
	case "_attach-loop":
		if len(args) > 2 && args[1] == "--host" {
			return report(launcher.AttachLoopHost(cfg, args[2]))
		}
		return report(launcher.AttachLoop(cfg))
	case "_notes-import": // the hook's detached worker: git state, then nt agent import (notes.Finish); the hook chose the nt ("" = none here)
		if len(args) == 3 {
			notes.Finish(config.StateDir(), args[1], args[2], time.Now(), hookLog)
		}
		return 0
	case "_focus":
		return report(launcher.SetTerminalFocus(len(args) > 1 && args[1] == "1"))
	case "completion":
		return runCompletion(args[1:])
	}
	fmt.Fprintf(os.Stderr, "flok: unknown command %q\n\n", args[0])
	usage()
	return 2
}

// withoutConfig is what a command runs with when config.toml does not parse: the defaults, for the
// commands that must work all the same, or ok = false. Those are the hook (Copilot denies every
// tool when one fails, and Claude's states would freeze; it says so once in hook.log, never on its
// output), its worker, the outer's focus hook, and the commands that stop flok or help to repair
// the file. The sockets of a running flok come from runtime.json, so `flok down` stops the right
// one without the file that named it.
func withoutConfig(cmd string, err error) (config.Config, bool) {
	cfg := config.Default()
	switch cmd {
	case "hook":
		logConfigError(err)
		return cfg, true
	case "_notes-import", "_focus":
		return cfg, true
	case "down", "doctor", "edit-config", "reload":
	default:
		return cfg, false
	}
	if rt, rerr := launcher.ReadRuntime(); rerr == nil {
		if rt.OuterSocket != "" {
			cfg.Outer.Socket = rt.OuterSocket
		}
		if rt.InnerSocket != "" {
			cfg.Inner.Socket = rt.InnerSocket
		}
	}
	cfg.Warnings = []string{fmt.Sprintf("config.toml: %v", err)}
	if cmd == "down" || cmd == "edit-config" { // doctor lists it, reload explains what it means there
		fmt.Fprintf(os.Stderr, "flok: config.toml: %v (going on with the defaults)\n", err)
	}
	return cfg, true
}

// logConfigError writes a broken config.toml to hook.log once per state of the file, not once per
// hook event: config-error in the state dir remembers what was said.
func logConfigError(err error) {
	said := err.Error()
	if fi, serr := os.Stat(config.ConfigFile()); serr == nil {
		said = fi.ModTime().UTC().Format(time.RFC3339Nano) + " " + said
	}
	mark := filepath.Join(config.StateDir(), "config-error")
	if old, rerr := os.ReadFile(mark); rerr == nil && string(old) == said {
		return
	}
	_ = os.WriteFile(mark, []byte(said), 0o600)
	hookLog("config.toml: %v (the hooks go on with the defaults)", err)
}

func report(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "flok:", err)
		return 1
	}
	return 0
}

// binPath is this executable for bindings, hooks and the outer panes: symlinks resolved, so a
// start through ~/.local/bin/flok or another link binds the real binary (a link that goes away
// later would leave every key answering "returned 127"), except that a Homebrew Cellar path is
// mapped back to the stable /opt/homebrew/bin link, which outlives upgrades.
func binPath() string {
	p, err := os.Executable()
	if err != nil {
		return "flok"
	}
	if !filepath.IsAbs(p) {
		if a, err := filepath.Abs(p); err == nil {
			p = a
		}
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if i := strings.Index(p, "/Cellar/"); i >= 0 {
		if link := filepath.Join(p[:i], "bin", filepath.Base(p)); fileExists(link) {
			return link
		}
	}
	return p
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
