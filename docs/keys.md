# Keys

[‹ README](../README.md)

The keys flok binds in your tmux are listed in the [README](../README.md#keys). This page has
how they get there, the keys inside the sidebar, going back across servers, and the help popup.

## How the keys get there

The sidebar binds these keys in your tmux server when it starts and removes them when it ends
(`flok down`, a detach, a crash of the outer): nothing in tmux.conf. `[keys] bind` says how far
it goes: `missing` (the default) binds only the keys nothing else uses, so tmux's own `prefix o`
(next pane) and `prefix ?` (list-keys) keep working and flok's jump and help are reached from the
sidebar instead; `all` takes those over for the session too and puts them back at the end; `off`
binds nothing. If you would rather have the bindings in your config, `flok install --tmux` prints
the same keys as a snippet (paste it below the tpm `run` line, where plugins cannot overwrite
it); the sidebar then leaves them alone. A key still running an older snippet's flok command
(`prefix A` was "previous agent", `prefix S` the servers menu) is brought up to date for the
session, the footer says so, and the current snippet replaces the old one. `flok doctor` lists
which keys flok has, which are unbound, which tmux or you bound to something else and which an
older snippet still holds.

## Inside the sidebar

Inside the sidebar (`prefix g`, a click, or `flok focus`):

| key | action |
|---|---|
| `j` `k` / arrows / wheel | move the cursor |
| `Tab` / `Shift-Tab` | cycle the panels: servers (with remote hosts), sessions, agents |
| `Space` | servers panel: bring the host's work pane to the front, keyboard stays in the sidebar |
| `c` / `d` | servers panel: connect / disconnect the host (persisted: `off` until `c`) |
| `r` | servers panel: reconnect the host now (elsewhere: refresh) |
| `m` | servers panel: flip the host's mode, full ↔ plain |
| `x` | servers panel: remove the host (asks `y/n` in the footer) |
| `i` | servers panel: host details (target, mode, state and hint, flok and tmux versions, agents) |
| `p` | servers panel: pair a phone, a popup shows the code and its QR (`flok phone pair --open`) |
| `Enter` | open the selected row and hand the keyboard to the work pane (a servers row brings that host's work pane to the front) |
| `1`-`9` | open agent N; `!` `@` `#` … open session N |
| `g` / `G` | first / last row |
| `v` | agents panel: the session log of the agent row, over the work pane (below) |
| `n` | name the agent row under the cursor (Enter saves; an empty name restores the directory name) |
| `?` | keybinds help, with the footer's messages in full and the symbols explained |
| `Esc` / `q` | keyboard back to the work pane |

An agent row is named after the directory its session started in (a `cd` Claude keeps between
Bash calls does not rename it); `n` gives it a name of your own, which sticks to that pane across
the agent's sessions, until the tmux server it lives in ends (`names.json` in the state dir).
The cursor stays on its agent, session or server while rows come and go. A click opens the row but keeps the
keyboard in the sidebar. The footer says where the keyboard
is; in rail mode the `›` cursor is pink while the sidebar has it.

A panel that is too short for its rows says so in its header: `+3 ↓` for three rows below, `↑`
for rows above, orange when one of them waits for you. When a key could not do what it should
(a pane that is gone, a host that is not connected), the footer says why for six seconds or
until the next key. Warnings follow, the one that needs you first; `(+2)` stands for two more,
which the help lists. The rail has no footer: a `!` at the end of the line above the agents stands for the
message, red for an error, orange for a warning, and `n` and `x`, which ask something there,
widen the sidebar first.

Any `prefix <key>` chord typed
while the sidebar has focus is replayed into the work pane, so all your bindings keep working;
only `prefix b` keeps the cursor in the sidebar so you can collapse it and continue.

## The session log

`prefix v` opens the log of the agent in front of you, `v` the one of the agent row under the
cursor: a popup over the work pane (a window of its own before tmux 3.2), with the sidebar still
beside it. Each row is a prompt with its time and, under it, the first line of the agent's answer;
at the right how long it took and how many tools it ran. `✓` is an answer, `✕` a turn you
interrupted, `↳` what the agent said later, when background work woke it. `⇠ name:` is a prompt
another agent sent. The turn under the cursor has a background of its own, as in the sidebar. A line
marks each day and each `/clear`.

| key | in the list | in a turn |
|---|---|---|
| `j` `k` / arrows | next / previous prompt | scroll |
| `PgDn` `PgUp`, `Space`, `Ctrl-d` `Ctrl-u` | a page; earlier prompts load on the way up | a page |
| wheel | scroll | scroll |
| `g` / `G` | first loaded / last prompt; on the last one the log follows | begin / end |
| `Enter` / click | the turn in full | |
| `n` / `p` | | next / previous prompt |
| `/` | find in prompts and answers, back to the session's beginning; Esc clears it | |
| `t` | | each tool as a line, or a run of them as one |
| `o` | open the turn's pictures | the same |
| `y` | copy the prompt | copy the answer |
| `?` | all keys, and what the signs mean | the same |
| `Esc` / `q` | close | back to the list |

A turn in which the agent sent you pictures says how many at its right end. `o` opens them all
together, in Preview on a Mac (elsewhere in the desktop's own viewer), from a host too. They are
copies, a very large one made smaller, so nothing you do there reaches the agent's files. A picture whose
file was removed or changed since is left out, and the last line says so. The copies go the next
time you press `o` a day or more later.

It is read from the agent's own session file, on the machine the agent runs on, so a host needs a
flok that knows `flok log` and full mode. Claude Code's sessions are the ones flok can read; for
another agent the log says so. Nothing is typed into the agent and nothing of the log is kept elsewhere: a
session whose file Claude Code has removed is gone from the log too. A `/clear` made before this
version is where the log begins.

## Going back, on any server

`flok last session` and `last server` return to the previously
focused session or server, wherever that was: the sidebar keeps one focus history across every
server, so the key that left a session on `beta` for one here brings you back to `beta`, host
swap included. `last window` and `last pane` go back within the current session and the current
window, as tmux's own `last-window` and `last-pane` do, so the same keys behave the same inside
a remote session. `last agent` returns to the previous agent pane, on any server. They have no
default key; name yours in `config.toml`:

```toml
[keys.map]
Tab = "last session"
l = "last window"
";" = "last pane"
O = "last server"
"'" = "last agent"
```

Any flok key command works there (`Tab = "menu sessions"`). A mapped key is bound whatever it
held, locally and inside every connected host's tmux (the host's flok must be as new as this
one; the footer says so otherwise), and put back when flok ends; the keybinds help lists them
in their own `flok · going back` section. Without a running sidebar they fall back to tmux's own
`last-*`.

## The help popup

It opens with the sidebar's messages, if there are any, and ends with the symbols the sidebar
uses.
`prefix ?` runs `flok keys` in a tmux popup. It reads `list-keys` for the prefix, root and
copy-mode tables of the inner server, keeps tmux's own notes as labels for stock bindings,
translates common commands for the rest (`select-pane -L` becomes "pane left"), groups plugin
bindings by the plugin directory in their `run-shell` path, and hides mouse bindings unless asked.
Nothing is hand-maintained: what the popup shows is what your server has bound right now.
