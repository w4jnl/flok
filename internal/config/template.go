package config

import (
	"errors"
	"os"
	"path/filepath"
)

// Template is the commented default configuration `flok install` writes when none exists.
// Every key is optional; the values shown are the built-in defaults.
const Template = `# flok configuration - https://github.com/w4jnl/flok
# Every key is optional; the values shown are the defaults. Uncomment to change.
# After editing: flok reload (restarts only the sidebar pane).

[inner]
# socket = "default"          # your tmux server (-L name)
# session = ""                # attach a specific session; empty = most recent
# reattach_on_detach = false  # true: prefix d re-attaches at once instead of closing flok

[outer]
# socket = "flok"
# session = "flok"
# extra_conf = "~/.config/flok/outer.extra.conf"   # sourced by the generated outer tmux config

[sidebar]
# width = 28                  # columns; pinned across window resizes
# rail_width = 6              # collapsed rail (prefix b)
# rail_threshold = 12         # narrower than this renders the rail
# sessions_max_ratio = 0.4    # at most this share of the height for the sessions list
# session_order = "index"     # index (tmux's chooser order) | name | activity
# agent_rows = 2              # 2: project + "kind · title"; 1: single line per agent
# agent_order = "stable"      # stable: rows keep their place (session order, then window and pane; the
                              # glyph and colour show who needs you) | priority: blocked, done, working,
                              # idle, newest first, so rows move as states change
# show_branch = true
# brand = true                # [flok] wordmark on top (the mark on the rail)
# branch_source = "active_pane"   # or "session_path"
# poll_ms = 1000
# idle_poll_ms = 3000         # while the sidebar is hidden (prefix B); the spinner pauses too
# spinner_ms = 250            # working-spinner frame interval in the sidebar
# fps = 15                    # renderer frame-rate cap (Bubble Tea default 60 wakes up far more often)
# registry_poll_ms = 10000    # "claude agents --json" costs ~0.2 s CPU: polled at this rate only while
#                             # a Claude turn/prompt is open or a pane lacks hooks, else once a minute
# screen_poll_ms = 2000
# capture_lines = 0           # extra scrollback lines for screen rules (0 = visible screen only)
# stale_working_min = 30      # a row paused for background work looks idle by design; after this many
                              # minutes that is no longer trusted, and an idle screen turns the row idle

[agents]
# enabled = ["claude", "copilot"]
# manifest_dir = "~/.config/flok/agents"   # per-agent TOML overrides of the bundled manifests
# use_herdr_cache = false     # also read herdr's manifest cache when herdr is installed
# screen_rules = "auto"       # auto | always | never

[keys]
# bind = "missing"            # at start the sidebar binds flok's keys (prefix a A o b B g u ?) in your
                              # tmux server for the session: missing = only keys nothing else uses
                              # (tmux's own o and ? stay), all = override them, off = never; the
                              # snippet from flok install --tmux makes them permanent instead
# show_mouse = false
# tables = ["prefix", "root", "copy-mode-vi"]
# [keys.map]                  # your own keys for flok commands, bound here and inside every connected
# Tab = "last session"        # host's tmux while flok runs (the old binding comes back after); the
# l = "last window"           # last … commands go back to the previously focused session, window,
# ";" = "last pane"           # pane or server across every server; any flok key command works
# O = "last server"           # (menu sessions, host next, jump, …); "last agent" goes back to the
#                             # previous agent pane on any server
# [keys.labels]               # command prefix -> label in the help popup
# "select-pane -L" = "west"

[sounds]
# enabled = true
# player = "hook"             # hook | sidebar | none (who plays: the hook process or the sidebar)
# command = ""                # "" = first on PATH of afplay, mpv, ffplay, pw-play, paplay, play;
                              # or your own, e.g. "paplay --volume=40000 {file}" ({file}, {volume} expand)
# bell = "auto"               # auto: ring the terminal bell instead when no player exists (headless/ssh
                              # hosts, the bell reaches your local terminal); always: bell and sound; never
# volume = 0.6
# min_interval_ms = 750
# when_focused = false        # true: sound (and mark done) also for the agent pane you are looking at
# done = ""                   # empty = bundled sound; or e.g. "/System/Library/Sounds/Glass.aiff"
# blocked = ""
# error = ""

[bar]                         # macOS menu bar companion (flok-bar), started by flok up
# enabled = false
# animate = true              # spin ◐◓◑◒ in the menu bar while an agent works
# animate_ms = 0              # frame interval; 0 = the sidebar's spinner_ms (250, 4 fps); each frame
                              # redraws the status item (CPU), 500 halves that
# color = true                # icon teal while an agent works, icon and badge orange while one waits on
                              # you; the spinner stays in the menu bar colour (state palette; no extra CPU)
# icon_size = 18              # icon height in points (16 = the usual systray size)
# blink = true                # while an agent waits on you the icon blinks (outline/solid, ~1.15 s) until
                              # the terminal window is focused
# badge = true                # show "● N" for agents waiting for you
# focus = "auto"              # click-to-return: auto | aerospace | applescript | none | "shell command"
# app = ""                    # terminal to focus; empty = the one flok up ran in (TERM_PROGRAM)
# max_rows = 16
# editor = ""                 # "Edit config" in the bar: "nvim" opens it in a new tmux window of your
                              # server; empty opens the file with the macOS default app

[keep_awake]                  # macOS: flok keep-awake / the menu bar's "Keep awake" row
# presence = false            # true: while keep-awake is on, also keep you "active" in Teams, Slack
                              # and other apps that watch input idle time, with an empty modifier-key
                              # event after 60 s without input; needs Accessibility for your terminal

[hosts]                       # remote tmux servers shown next to the local one; the list itself is
                              # dynamic: flok host add [<name>] <user@host> (flok host --help)
# ssh = "ssh"                 # ssh binary; aliases, jump hosts and keys come from ~/.ssh/config
# ssh_options = []            # extra ssh arguments, e.g. ["-o", "IdentitiesOnly=yes"]
# connect_timeout_s = 10
# backoff_max_s = 30          # reconnect backoff 1, 2, 4 … up to this many seconds
# multiplex = true            # one ControlMaster connection per host, shared by the data channel,
                              # tmux calls and the work pane (sockets under the state dir)
# serve_command = "flok serve --stdio"
                              # what mode full runs on the host; flok host add --flok <path> names
                              # the binary per host when it is not on the PATH below
# remote_path = "/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin:/opt/local/bin"
                              # appended to PATH for every command flok runs on a host: a
                              # non-interactive ssh shell sees only the system PATH, so Homebrew's
                              # tmux and flok would be invisible without it ($HOME expands there)
# session = "main"            # a host whose tmux is not running gets this session from its work pane
                              # (tmux new-session); flok host add --session <name> sets it per host
# keys = true                 # while a host is connected, bind flok's keys in its tmux (prefix b B g o
                              # a u U, the menus A S @, N P O F1…F9, as locally) so they work inside its
                              # sessions; the host's own bindings of those keys come back on disconnect
# prefix = true               # a connected host's tmux also takes the local prefix (its own moves to
                              # prefix2, so both work there) and gets its own back on disconnect

[theme]                       # Dracula; state tokens may name a colour or a hex value
# mode = "auto"               # auto: follow the terminal background, asked at flok up | dark | light
                              # the colours themselves, each a hex value: bg, current_line, fg, comment,
                              # cyan, green, orange, pink, purple, red, yellow (docs/reference.md)
# working = "cyan"
# blocked = "orange"
# done = "green"
# idle = "comment"
# brand = "#3FD0D4"           # wordmark / rail mark accent

# [theme.light]               # palette for light terminals (Dracula's Alucard); same keys as [theme]
# brand = "#12999D"

[notify]                      # a message on your phone when an agent needs you or finishes
# url = ""                    # an ntfy topic (https://ntfy.sh/<your-topic>, or your own ntfy), or any
                              # endpoint that takes the JSON form (format = "json"); "" = off
# token = ""                  # sent as Authorization: Bearer <token>
# format = "ntfy"             # ntfy: Title/Priority/Tags headers and a text line | json: {instance, host,
                              # agent, pane, kind, reason, at}
# events = ["blocked", "done", "error"]

[notes]                       # session reports into nt (github.com/w4jnl/nt): the hook keeps a journal
                              # per agent session (turns, tools as names and counts, blocks, questions,
                              # waits, errors) and hands it to nt agent import, which writes the session's
                              # report into your notes; remote hosts' agents too (flok host notes <name> off
                              # leaves one out). docs/notes.md
# command = "off"             # off | auto: the nt on PATH | a path to nt

[link]                        # flok on your phone: this flok's name, and the relay it dials out to
# name = ""                   # "" = the machine's short hostname (home, office, …)
# url = ""                    # your flok-relay: wss://flok.example.net/link (or https://flok.example.net);
                              # "" = off. Outbound only, HTTPS_PROXY is honoured. prefix U (flok link)
                              # switches it off and on again while flok runs.
# token = ""                  # one of the relay's instance_tokens; not needed once this flok joined by code
                              # (flok link join), which lands its own key in the state dir
# admin = ""                  # one of the relay's admin_tokens: this flok may manage the relay's tenants
                              # (flok tenant list | show | approve | rename | remove); alone, it links too
# pin = ""                    # the relay's key, as flok-relay pin prints it (sha256:…): the link then
                              # runs inside TLS to that key, so a proxy that inspects HTTPS (an office
                              # proxy with its own root certificate) reads nothing, the token included
`

// WriteTemplate creates the config file with Template when it does not exist yet.
// It returns true when a file was written. The file may come to hold tokens ([link], [notify]), so
// it is the user's alone.
func WriteTemplate(path string) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, []byte(Template), 0o600)
}
