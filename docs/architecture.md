# Architecture

[‹ development](development.md)

How the parts of flok work inside, for whoever changes them (people and coding agents): the
process roles, the state pipeline, the phone side, the menu bar, the end-to-end suites and the
conventions with their reasons. The rules to keep are the short list in [CLAUDE.md](../CLAUDE.md);
update this page in the same change as the code it describes.

## Process roles

One binary, several roles selected by subcommand (`internal/cli/root.go`):

- `flok up` (`internal/launcher`): renders `outer.tmux.conf.tmpl` into the state dir, creates
  the outer session whose right pane runs `flok _attach-loop` and whose left pane runs
  `flok sidebar`, writes `runtime.json`, then execs `tmux attach`. `_attach-loop` decides what a
  client exit means (destroyed session → re-attach elsewhere; deliberate detach → kill outer);
  before every attach it sets `FLOK_OUTER_SOCKET` (`launcher.OuterSocketEnv`, the outer's socket
  path) in the inner server's global environment, for programs inside the sessions that must ask
  the real terminal (inline images through the outer's `allow-passthrough`), and its teardown and
  `Down` unset it (m5 checks both).
- `flok sidebar` (`internal/cli/sidebar.go` → `internal/ui`): the long-lived Bubble Tea
  program. It knows it is inside the outer via `FLOK_OUTER`, its own pane via `TMUX_PANE`, and
  the work pane via `FLOK_RIGHT_PANE` or `runtime.json`.
- `flok hook <agent>` (`internal/cli/hook.go`): the receiver Claude Code / Copilot call on
  every event. It must stay fast, silent and always exit 0 (Copilot denies tools when a hook
  fails). It identifies the pane from `TMUX_PANE`, maps the raw JSON through the agent adapter,
  applies the state machine under a per-pane flock, plays sounds, and appends to `events.log`.
- `flok serve --stdio` (`internal/cli/serve.go` → `remote.Serve`): the headless role a local flok
  starts over ssh on a remote host (`hosts.json`, mode `full`). It runs the same poller as the
  sidebar and streams JSON-lines frames (`internal/remote/proto`: hello/snap/event/pong/error
  out, goto/seen/visible/ping in); it holds `serve.lock` (flock) so `flok hook` on that host
  stays silent while served, and ends on stdin EOF or 45 s after the last byte of a side that pings
  (a dead connection keeps the lock otherwise; writes give up then too). `remote.Manager` is the local end: one
  goroutine per enabled host, `full` over `serve`, `plain` driving `tmux.Remote` (ssh + quoted
  tmux command) with a per-host store under `$FLOK_STATE/hosts/<name>/`; states and backoff in
  `internal/remote/ssh.go`. a frame to a host may be `proto.MaxAnswerLine` long when its serve says `big-frames` (an answer's files), `MaxLine` otherwise, and the sender checks first; the attach loop leaves its client's tty in the host's tmux as `@flok-client-<id>` (`remote.ClientOption`), so jumps move that client and not another one attached there; ssh argv is always exec'd, never a shell; remote strings come from
  `hosts.Validate`-checked fields through `tmux.ShellQuote`.
- `flok _attach-loop --host <name>` (`launcher.AttachLoopHost`) runs in a host's parked outer
  window `flok-host-<name>` and keeps `ssh -t … tmux attach` alive; `internal/ui/hosts.go` is the
  sidebar's side: `hosts.json` changes (store watcher) → `applyHosts` → `remote.Manager.Apply`
  plus `launcher.EnsureHostPane`/`KillHostPane`; manager messages → `onRemote`; `refederate`
  joins the local merge and the hosts' views (`m.fed` published, `m.snap` rendered with the
  front host's sessions); a host that goes out of reach keeps its last view for `lostKeep` (10 min), its
  agents marked `Stale` in the panel, snapshot.json and on the phone (`hostView.current`,
  `keepsView`; dropped at once when its tmux is gone or it needs the user), and `notePush` keeps
  their states, so a reconnect repeats nothing and announces what finished meanwhile; `swapCmd` (`ui/swap.go`) swaps a host's parked pane with the one next to the sidebar
  (`swap-pane`, zoom preserved) and records `right_pane`/`front_host` in runtime.json; `gotoCmd`
  swaps first when the target host is not in front. Swaps move panes between the windows named
  after the hosts, so a host's pane soon sits in another host's window: work panes are always
  identified by their start command (`launcher.ScanWorkPanes`, `pane_start_command`, which tmux
  prints in double quotes), never by the window they sit in; a second loop for the same host is a
  stray and is killed; every 5th poll the sidebar re-reads which pane is next to it and resyncs
  `front`/runtime.json (`resyncFront`). flok's keys inside a remote session: `remote.InstallKeys`
  binds `prefix b B g o a u U v`, the menus `A S @` and the server keys in the host's running tmux (serve does it in full mode with
  `run-shell "<flok> relay <cmd>"`, the plain-mode conn with `set-option -g @flok-request <cmd>`)
  and restores the host's own bindings on disconnect, one tmux invocation each way; the originals
  are recorded in that server as `@flok-orig-<key>` user options in the same invocation that
  binds, and an install reads them first, so a session that died between unbind and rebind (a
  killed serve, a mode flip racing it) never costs the host a binding. `Keys.SetPrefix` mirrors
  the local prefix (`remote.Deps.LocalPrefix`, `[hosts] prefix`): `prefix` ← local, `prefix2` ←
  the host's own when it was None, `<local> send-prefix` / `<own> send-prefix -2`, recorded as
  `@flok-orig-prefix`/`-prefix2` with the held key list in `@flok-orig-keys`; full mode learns it from
  a `prefix` frame after the hello, gated on `hello.Features` (`proto.ServeFeatures`), which
  doctor, `host status`, the info screen and the footer also read to flag a remote flok that
  predates the relay; `flok relay` files a request the serve
  forwards as a `request` frame, `#{@flok-request}` rides in the clients snapshot format and
  `poller.Deps.OnRequest` clears it; the sidebar runs `flok <cmd>` against its own outer
  (`runKeyCommand`). Servers-panel keys: `hostKey` in `ui/hosts.go` (c d r m x i I, Space peeks).
  `flok host install <name>` (`remote.Install`, `internal/remote/install.go`; the release side in
  `internal/release`: target from `uname -sm`, version rules, `sha256sums.txt`, tar.gz in memory)
  puts flok on a host over the same ssh: a probe, then the binary streamed to a fixed sh script's
  stdin (`Proc.CloseStdin` ends it) that verifies `version` on a temp file before `mv` into
  `~/.local/bin` (on `remote_path`, probed by the manager, so no host config); a same-OS/CPU host
  gets this executable, another the release asset (latest resolved through the
  `releases/latest/download/sha256sums.txt` redirect, no API); the path is recorded in
  `hosts.json` (a change makes the manager reconnect) or a `reconnect` request is filed; `I` in
  the servers panel runs `flok host install <name> --open` detached (a popup via
  `keys.PopupArgsTitled`, a window before 3.2); the footer names the install for a `no flok`/
  `old flok` host. Only ever write `~/.local/bin/flok` there.
  `flok last session|window|pane|server` (`internal/cli/last.go` → a `last` request with `Kind`
  and where the client is right now, as the last poll may be a second old;
  `ui/history.go`: `noteFocus` at the end of `refederate` records the front's focus, newest
  first, `lastTarget` walks it scoped like tmux: pane within the window, window within the
  session, session, agent pane and server anywhere, skipping gone sessions; `lastCmd` → `gotoCmd`/`frontCmd`,
  with tmux's own last-window/last-pane/switch-client -l as the local fallback; no sidebar → tmux's own last-*). `[keys] map` (`config.Keys.Map`,
  `remote.KeyMap` validates against `IsKeyCommand`) adds user keys to both key sets: locally
  `InstallLocalKeys(…, extra)` binds them whatever they held (saved like `all`), on hosts
  `remote.Deps.ExtraKeys` rides in the `prefix` frame (`Frame.Keys`, `FeatureKeyMap`) for
  serve's `Keys.SetKeys` and goes straight into plain mode's `InstallKeys`. A `;` key is `\;`
  as a tmux argument (`keyArg`) and `semicolon` in the records (`keyToken`): an argument that
  ends in `;` ends the tmux command. Locally, `runSidebar` calls `remote.InstallLocalKeys` (mode
  `[keys] bind`: missing/all/off) so the snippet is optional; a key running flok's command for it through this binary (or bare `flok`, `sameFlok`) is left alone, one running it through another path is rebound (`binPath` resolves symlinks, Cellar → the stable brew link), one running another
  legacy flok command (`flokSub`/`isLegacy`: an older snippet's `A` = prev, `S` = the servers
  menu) is rebound in both modes and only unbound at the end (never saved: a restored line would
  raise the footer notice at every start); what it bound is in `$FLOK_STATE/keys.json` and
  `RestoreLocalKeys` (sidebar exit, `flok down`, the attach-loop teardown) undoes exactly that. Server keys:
  `flok host next|prev|last` and `front <N>`, the menus `flok menu agents|sessions|servers` on
  `prefix A/S/@` (`internal/cli/menu.go`: display-menu over the work pane, items run `flok goto
  <paneref|sessionref> --no-focus` / `host front N`; `flok host menu` = servers; `flok goto` takes
  `$5`/`beta:$5` session refs, remote ones through a `goto` request with `Session`) (rotation order = local + enabled hosts;
  `runtime.json` `previous_front`; the menu is an outer `display-menu` over the work pane,
  3.0+); `notifyFront` flashes the new front's name on that server's status line (`notify`
  frame in full mode, `display-message` over ssh in plain mode). One-shot commands aimed at a remote host
  (`flok goto beta:%12`, `flok jump`/`next`/`prev` with hosts, `flok host front`) cannot open ssh
  themselves: they file a JSON request in `$FLOK_STATE/requests/` (`state.WriteRequest`), which
  the store watcher delivers and `ui/requests.go` runs (older than 10 s are dropped; the poll
  tick drains the mailbox too, the fallback for a watcher event that was lost). `flok doctor`
  probes every registered host with one fixed command (`internal/cli/doctor_hosts.go`). Without a
  host in `hosts.json` every one of these is a no-op and the single-host code paths, frames and
  JSON stay byte-identical.
- `flok jump|next|prev|toggle|hide|focus|reload` (`internal/cli/nav.go`): one-shot commands
  bound in the user's tmux.conf. They build a throwaway merge snapshot (no registry poll, too
  slow) and read `runtime.json` to find the outer panes and the inner client tty.
- `flok log` (`internal/cli/log.go`, `internal/ui/log.go`): the turns of a session. Three layers,
  so that another agent's log is one more reader: `feed.Source` (`Turns`: a page before a cursor,
  `Turn`: one in full) with an entry per agent id in `sources`; `lineFile`, the Source over a
  JSON-lines file, which needs only the agent's line parser (`claude.go`: an `Item` and a `Mark`:
  sent mid-turn, woken by background work, ended, interrupted) and reads windows from the file's
  end (8 MB, doubled until the page is full: transcripts reach hundreds of MB); and
  `internal/sessionlog`, the question and answer about a pane (`Read`), which also walks back
  across `/clear`: the hook sees `SessionStart` with source `clear`, the machine hands out the
  transcript before it (`Effects.Cleared`) and `Store.SetCleared` writes `cleared/<session>.json`.
  A cursor is `<session>@<offset>.<line id>` and only reaches files the pane's record leads to.
  The view asks every second with the last answer's tag (size and state; 3 s on a host) and a host
  is asked `flok log --json` over its shared ssh connection: read there, drawn here. `--open` puts
  it in an outer `display-popup` exactly over the work pane. An open turn is shown as running only
  while the agent's record says so. `o` asks for the turn and then each of its pictures (the query the
  phone uses, `Item` and `Index`) and hands copies to the viewer (`internal/cli/pictures.go`; the file's
  extension comes from its data, never from the name a host sent). m12 covers it. The phone asks the same (`GET /api/log`, a `log`
  frame each way, `wire.FeatureLog`): the sidebar reads off its loop (`ui/link.go` `logCmd`) with
  the CLI's `sessionlog.ReaderFor`, and the relay hands `log_page` on as raw JSON, so a new field
  needs no new relay. m11 covers it, for a local and a beta pane.
- `flok keep-awake [on|off|toggle|status]` (`internal/cli/keepawake.go`, macOS only): writes the
  `keep-awake` marker in the state dir and waits for the sidebar to confirm through
  `snapshot.json`. The **sidebar** holds the power assertions (`internal/awake`: IOKit's
  `IOPMAssertionCreateWithName` through `ebitengine/purego`, so no cgo; `ui/keepawake.go` follows
  the marker via the store's fsnotify watch and publishes `KeepAwake`), which is why they end with
  the sidebar process even on a crash. `[keep_awake] presence` adds a nudger goroutine to the
  held `awake.Assertion`: every 30 s, after 60 s of HID idle time, it posts an empty
  `flagsChanged` event through CoreGraphics (idle detectors like Teams read that clock, power
  assertions do not); it needs Accessibility (`AXIsProcessTrusted`, granted to the terminal app),
  and its state (`active`/`blocked`) is published as `keep_awake_presence`, with a republish
  when it changes between polls (`awakeHold.presenceMoved`). `createOuter`, `Down` and the
  attach-loop teardown reset the marker; `flok status`, `doctor` and flok-bar read the state
  with `Snapshot.SidebarAlive`/`KeepAwakeHeld` so a dead sidebar's lingering snapshot never
  shows it on.

## State pipeline (the part that spans files)

```
tmux.TakeSnapshot (one tmux call: sessions;panes;clients)
state.Store.LoadAgents/LoadSeen (hook records + seen marks, files in $FLOK_STATE)
claudereg (claude agents --json, matched by pane tty)
rules.Set.Evaluate (capture-pane + title + OSC 9;4, per hook-less pane)
        │
        ▼
merge.Tracker.Build(merge.Inputs) ──► merge.Snapshot{Spaces, Agents, Focus, NewlySeen}
        │                                   │
        ▼                                   ▼
ui.Model renders it            ui persists NewlySeen via Store.MarkSeen
```

- `internal/agent` is the shared model: `Agent`, `Space`, `State` (working/blocked/paused/done/
  idle/unknown; `paused` = a Stop with `background_tasks` in flight, reason `waiting`, the
  kinds of work as the tool (`2 agents + shell`) and the tasks' names as the detail, cleared by
  the next tool start, prompt or Stop, or by the merge's stale rule after `StaleWorking`; a
  `monitor` task never counts (`agent.BackgroundTasks`): it is a watch that may never fire, such
  as the comment watch on an artifact the session published, and a Stop behind one is a plain
  stop with the watch named in `events.log`; older hosts send paused as working+waiting and
  `proto.ToMerge` maps it), `Event`/`EventKind` (agent-neutral hook events), and the `Adapter` interface
  (process names, title parsing) plus optional `HookMapper`. Adapters self-register in `init()`;
  `claude.go` and `copilot.go` are the two implementations.
- `internal/state/machine.go` is the pure hook state machine: `Apply(agent, event, focused, now)`
  returns `Effects{Sound, Delete}`. It never touches files; `store.go` does (atomic temp+rename,
  flock per pane). `Agent.Cwd`, and with it the row name, is the directory the session started
  in (taken at SessionStart, the first event, or a new session id), never a later hook's cwd
  (Claude's Bash tool keeps a `cd`); the merge pins a hook-less pane's first path the same way
  (`track.cwd`). Names the user chose with `n` live in `names.json` (`Store.TieNames`/`SetName`,
  keyed by pane ref and tied to the tmux server they were given on, since pane ids start over with it) and are laid over the federated agents in `ui.applyNames`. `done` is only produced when the pane is not focused; `focused` is a lazy
  callback because it costs a tmux call.
- `internal/merge/merge.go` is the authority merge. For panes with `HasHooks` the hook record
  wins, with narrow escape hatches keyed on title/screen history kept in the per-pane `track`
  (e.g. two idle registry samples or three idle-screen polls, six while the registry says busy, clear a stale `working`, two idle-screen polls clear a stale
  `blocked`). Panes without hooks fall back to title → registry → screen rules. `done` becomes
  `idle` the moment the user looks at the pane; the seen mark is persisted by the caller from
  `Snapshot.NewlySeen`. Change state semantics here and in `machine.go` together, and cover them
  in `merge_test.go` / `machine_test.go`, which construct `Inputs` directly without tmux.
  Agents come out of `Build` in `Inputs.AgentOrder`: `stable` (the default; `SortAgentsStable`:
  the sessions' order, then window and pane, so rows never move and `1`-`9` stay put) or
  `priority` (`SortAgents`: blocked, done, working, idle, newest first); `Rollup` picks a
  session's state by priority either way, and `Federate` keeps a stable order as local + hosts in
  registry order (it re-sorts only for `priority`). `Build` is not idempotent (per-pane counters
  advance per call), so multi-host views are joined above it by `merge.Federate`, which stamps `Host` on agents, spaces and focus (`""` = local, so
  single-host keys, files and JSON stay byte-identical) and re-sorts; `agent.PaneRef` (`%12`,
  `beta:%12`) is the cross-host pane key. Host names keep their case (an ssh alias such as
  `dockerAMS`) but are unique and looked up regardless of case (`hosts.Set.Get`, the per-host
  dirs share a case-insensitive filesystem on macOS); the merge, snapshot and request mailbox
  compare hosts exactly, so anything taking a typed name resolves it to the registered spelling
  first (`flok host …`, `flok goto`, `runRequest`).
- `internal/rules` is a port of herdr's manifest engine. Manifests under `manifests/*.toml` are
  embedded and **copied verbatim from herdr under Apache-2.0** (see `NOTICE`); edit only the
  attribution header, otherwise drop a newer herdr file in. Load order is bundled →
  `~/.config/flok/agents/`, later replacing earlier by id. `testdata/*.txt` are
  captured screens; `TestClaudeFixtures` pins which rule id wins for each. `flok explain` runs
  `Manifest.Explain` on live panes for debugging.
- `internal/poller` is the state pipeline without the rendering: the tmux poll, the registry and
  screen samplers, the fsnotify watch on the store, the merge with its persistence (seen marks,
  corrections, stale hook records) and the sound transitions. `ui.Model` holds one `*poller.Poller`
  and drives it from Bubble Tea commands (`Poll`/`Rebuild`/`PollScreen`/`PollRegistryIfDue`
  return the work, `ApplySnapshot`/`ApplyRegistry`/`ApplyScreen` take the results);
  `poller.Run` drives the same pipeline headless for `flok serve` and plain-mode remote hosts.
  The sequencing rules below live there now; `internal/tmux/tmuxtest.Fake` is the tmux stand-in
  both packages' tests use.
- `internal/push` posts `[notify]` events (ntfy headers or JSON, bearer token, bounded queue on
  its own goroutine, `ProxyFromEnvironment`); `ui/push.go` `notePush` runs at the end of
  `refederate` and diffs the federated agents' states against the last view (primed, not
  announced, at start; blocked / done / error only; 2 s gap per pane and kind), so local and
  remote agents are covered alike, and hands the same transitions to the link;
  `config.InstanceName` is `[link] name` or the short hostname.
- flok on the phone: `internal/link` is the sidebar's outbound WebSocket to the relay
  (`[link] url`/`token`, `github.com/coder/websocket`, `ProxyFromEnvironment`, backoff, a
  `hello` then `snap`/`event`/`screen`/`ack` frames out and `answer`/`seen`/`subscribe` in;
  `internal/link/wire` is the frame set shared with the relay and the app; the snapshot is
  deduped and always precedes the events announced with it, so the relay's badge is right;
  frames are deflated where the other end agrees: permessage-deflate with context takeover on
  `/link` and `/api/ws` (coder/websocket `CompressionContextTakeover`, both ends; the read
  limits count inflated bytes), `flok-link/2` inside the tunnel, `link.Status.Compressed` →
  `snapshot.json` `link.compressed`, the relay logs `, compressed`).
  The feed (`internal/feed`): the readable view of an agent's session for the phone, read from
  Claude Code's transcript file (`transcript_path` in every hook payload → `agent.Event.Transcript`
  → `Agent.Transcript` on the hook record): `feed.Parse` keeps the user's prompts, the
  assistant's text blocks and each tool call as one line (`feed.Line`: `Ran <Bash description>`,
  `Read <file>`; never input or output), skips thinking, tool results, side chains, the
  compaction summary (`isCompactSummary`; the `compact_boundary` system line is the note) and
  the tagged text Claude Code puts into user turns. `origin.kind` tells the user's words
  (trusted even when they start with a tag: a paste, a slash command) from another session's
  (`Item.From`) and from wakes; a prompt sent while the agent works is a `queued_command`
  attachment. `feed.Tail` follows one file, a large one from near its end, and hands out a
  `Reset` (`MaxItems`, cut by `feed.Keep`: old tool lines before prompts, as the relay does) then
  deltas; when the record names another transcript (a `/clear`) the reader makes a new Tail. A subscription (the same `subscribe` as screens)
  brings `feed` frames besides `screen` ones: the sidebar tails its own panes on the link tick
  (`feedSubs`, `Model.feedTails`; a pane without a transcript, Copilot or hook-less or on a
  plain-mode host, gets one `Note` so the app shows the screen), serve tails a full-mode host's
  on its capture tick (`proto.TypeFeed`, `FeatureFeed`; an older serve earns a Note from the
  sidebar), the relay forwards and keeps the feed per watched pane (a Reset for the next
  viewer), and the app (`FeedView`, `FeedMarkdown` pure, `FeedState` in `Relay`) shows it or
  the screen behind a switch (`AgentPane`; Settings › Agent "Open agents on the screen").
  `wire.FeatureFeed` in the instance's features; m11 covers the local and the beta pane.
  Pictures the agent sent (`feed/picture.go`): the result line of `SendUserFile` becomes a
  `KindImages` item that carries names, never a path. The app asks for one by the item's id and an
  index over the session log's route (`GET /api/log?item=`, `LogQuery.Item`, `flok log --json --item`
  on a host; `wire.FeatureImage`): `sessionlog.picture` finds the line again (`Source.Item`) in the
  pane's session or one it cleared, so no other file can be reached, and `Image.Read` refuses a file
  that is not a picture or not the one sent (size, time) and shrinks it by pixels, not by its longest
  side, so a long page stays readable. One is decoded at a time. webp and heic go as they are.
  `ui/link.go` feeds it from `publish` and `notePush`, acts on commands (`agentByRef` against
  `m.fed`, local answers through `remote.TypeAnswer` on the inner server, remote ones through
  `Manager.Answer`: an `answer` frame and its `ack` in full mode, `send-keys` over ssh in plain
  mode; screens: local and plain-mode panes captured every second from the sidebar, full-mode
  ones by serve on a `capture` frame → `screen` frames, resent after a host reconnects; always
  `poller.CaptureShown`, rows as the terminal shows them, never the rules' `-J` capture, which
  glues a row onto one whose wrapped flag stuck after an in-place repaint; taken with its styles,
  which `readShown` removes after reading Claude Code's dim suggestion by them, `Screen.Suggest`; `answer.ParseMenu` reads a list from the text,
  `Screen.Menu`, and `answer.Choose` picks from it, by its words and with a look before Enter), logs
  every command to `events.log` and puts the link's state in the footer (after 30 s down),
  `snapshot.json` (`link`) and at the right end of the brand line (`ui/brand.go` `linkMark`).
  `flok link on|off|toggle` (`cli/link.go`, `prefix U`, flok-bar's "Relay link" row via
  `bar.LinkRow`) writes the `link-off` marker, which outlives the session (unlike keep-awake);
  the poller reads it with the other markers (`SnapshotMsg.LinkOff`) and the sidebar calls
  `link.Client.SetOff`: a `bye` frame (`wire.ByeOff`) then a close, queued events dropped, a
  dial in progress abandoned; the relay then shows the instance `off` (`wire.Instance.Off`),
  leaves it out of the badge (`badgeLocked`) and syncs its alerts away. An answer says what it is for: `answer.Expect` (the state, reason and `since` the phone saw, from
  the snapshot or the push) and `answer.Check` refuse one whose prompt is gone, and a text with
  Enter into a permission prompt unless `Force` (the user was asked); checked in the sidebar for
  every pane, so an older host is covered, and again in `remote.TypeAnswer`. The relay waits 8 s
  for the ack, 30 s for a form, up to 60 s with files; a wait that ends without one is a 504 with
  `unconfirmed`, never "failed". What a permission is about travels whole as `Agent.Ask`
  (`agent.ToolAsk`, from the PermissionRequest itself, gone with the block): `ToolDetail` is the last
  tool started, cut for a row, and may be another tool's.
  `internal/answer` is the allowlist every path goes through:
  named keys, text of ≤ 8000 printable runes (one line of ≤ `MaxText` 200 is typed with
  `send-keys -l --`, anything longer or multi-line, `Long`, is pasted through the tmux buffer
  `flok-answer` with `paste-buffer -p`, bracketed, so Claude Code takes it as one paste; a
  trailing `;` escaped; errors never quote the text) and `Files` (≤ `MaxFiles` 6, image or
  PDF, ≤ 4 MB each, names reduced to safe characters; `file`, one, is folded in by
  `Normalize`), which `remote.TypeAnswer` hands one by one to an `answer.Saver`
  (`$FLOK_STATE/attach/<stamp>-<name>`, swept after a day: the sidebar's dir for local
  panes, serve's own for a full-mode host, `~/.local/state/flok/attach` streamed over ssh for
  plain mode, `conn.saveRemote`) and types as their paths after the text (`WithPaths`,
  `@path` for Copilot). A question form (Claude Code's AskUserQuestion): the PreToolUse hook's
  `tool_input` becomes `agent.Form` (`FormFromInput`, bounded) on the record (`Agent.Form`,
  set and cleared with `Reason` in `machine.go`; Claude announces the form a second time as a
  `PermissionRequest` for the tool, same input, no tool_use_id, and as a permission
  notification naming it: `agent.question` keeps both a `question`, and a repeated block
  without a form keeps the form it has), rides in the snapshot and to the app, which
  renders it (`Views/QuestionFormView.swift`, `FormDraft` pure) and answers with
  `answer.Answer.Form` (`FormAnswer`, choices by index plus own words); `TypeAnswer` hands that
  to `answer.Fill` (`internal/answer/form.go`), which drives the agent's own form through the
  tmux client key by key, parsing `capture-pane` after every key (`parseForm`), so a key that
  did not take stops it with a message; the choreography (digits toggle or pick, the free-text
  row takes every key as text, ↓ to Next or Submit, Enter, the review; a lone single-select
  question has no tab bar and no review, only its ` ☐ Header` line, and a digit submits it) is
  pinned by `TestFill` against a stand-in and `TestFillLive` against the real form (skipped
  without `FLOK_LIVE_FORM`; `TestParseFormLive` parses a pane read-only); the push for a
  question carries `wire.Event.Question` (`Form.Summary`).
  Long text, files and forms are features: `wire.FeatureLongText`/`FeatureFiles`/`FeatureForm`
  in the instance's hello (shown to the app as `Instance.Features`; the relay's `tooOldFor`
  refuses with the update named) and `proto.FeatureLongText`/`FeatureFiles`/`FeatureForm` in a
  serve's hello (`ui.hostFeatureNotice`). The relay's `/api/answer` body may be `answer.MaxBody` (36 MB),
  frames from the relay to an instance `wire.MaxRelayFrame` (36 MB); the app's socket stays small.
  `internal/relay` (`relay.go` the server and its lock, `instances.go` the links, `api.go` the app's HTTP and stream, `push.go` and `live.go` the pushes, `deviceapi.go`, `phoneapi.go`, `join.go`, `tenants.go`, `store.go` the files, fsynced) is `flok-relay` (`cmd/flok-relay`: serve, tail, token, tenants, instances, phones, pin, health): `/link` for
  instances (bearer: a flok's own key from a join, a static instance token or an admin token,
  `linkAuth`; the newest connection under a name replaces the older; within a tenant a flok
  that joined by code owns its name, another key or a config token under it is refused), and
  `/link/tls`, the same frames inside TLS 1.3 to the relay's own key (`internal/link/tunnel`:
  `websocket.NetConn` + `crypto/tls`, lines of JSON inside, deflated after the auth exchange
  when both ends offer the ALPN `flok-link/2` (`Conn.Compress`; never before the token, so it
  shares no deflate window with what follows; `flok-link/1` stays for older ends), `link-key.pem` in the data dir,
  `flok-relay pin`; the instance pins it with `[link] pin`, sends its token as the first frame
  inside, and a proxy that inspects HTTPS reads nothing; `relay/linkconn.go` puts both behind
  `frameConn`; `tunnel_only` refuses the plain path; m11 checks it through a byte-logging tap),
  `/api/*` for the app (bearer: an optional static device token, or a paired phone's own key,
  kept hashed in `phones.json`, `relay/phones.go`; `POST /api/pair`, the one call without a
  token and per-IP throttled (`pairlimit.go`), redeems a code the relay minted for an
  instance's `phone` link frame, one live code per instance, 5 min, once, and tells that
  instance `paired` under the request's id; `forgetPhone` drops the key, the phone's devices and
  closes its streams with `wire.CloseForgotten`; `/api/ws` live stream, `/api/answer` waits for the
  instance's ack, `/api/screen` one look at a pane for the expanded notification, `/api/log` the session log), subscriptions
  refcounted per instance and pane (a watched pane's last screen is kept, so a second viewer gets
  it at once), the last snapshot kept while offline, per-device notification settings
  (`relay/prefs.go`: kinds on/off, sound, time-sensitive, mutes by instance+host+agent name; with
  the registration and `PUT /api/devices/{token}/prefs`, checked before every push), pushes
  worded like the sidebar (title agent, subtitle instance / host · session, flok's sounds
  `flok-request.caf`/`flok-done.caf`), a silent sync push when an agent stops waiting, and Live
  Activities (`relay/live.go`: the overview over all instances, started by push-to-start on an
  idle → busy edge, updated on state changes, ended after a quiet: the end at priority 10,
  resent every `EndRetry` while the phone still lists the activity (`liveEnding`), given up
  after `EndGiveUp`, closed by the phone's report without it or the service's 410, and the app
  ends a quiet overview itself within 15 s of coming to the front; followed agents; tokens via
  `PUT /api/devices/{token}/activity`; while a phone runs the overview, done/error go as its
  update's `alert` instead of a notification (`liveAlert`, `Prefs.finishedInIsland`, a
  badge-only push for the badge, the notification as fallback; `finished_as_notification`
  opts out)) through `internal/relay/apns` (HTTP/2, ES256 provider token cached 50 min,
  categories `FLOK_PERMISSION`/`FLOK_QUESTION`/`FLOK_DONE`, badge = unseen over all instances,
  410 forgets the device) to the devices in `devices.json`. `deploy/relay` has the Dockerfile
  (scratch + CA bundle), the Portainer compose with Traefik labels and the example configs; the
  release workflow publishes `ghcr.io/w4jnl/flok-relay` for amd64 and arm64 with plain docker
  (no third-party actions). Pairing a phone: `flok phone pair|list|forget` (`internal/cli/phone.go`;
  `--open` a popup, `p` in the servers panel) files a `phone` request in the mailbox, the
  sidebar (`ui/relayops.go`) sends the `phone` link frame, and the relay's reply (and the later
  `paired`) is written to `$FLOK_STATE/replies/<id>.json` for the command to poll; the QR
  (`internal/qr`, the journal's encoder with a half-block terminal renderer) holds
  `flok://pair?code=…&relay=<link.OriginURL>`, which the app's `FlokLink.pairing` reads from a
  scan (`QRScanner`, VisionKit) or the Camera app and `PairView` redeems at `/api/pair`;
  `Relay.State.forgotten` follows a 401 on a paired key or the `forgotten` close reason.
  Tenants (`relay/tenants.go`, `relay/join.go`): a tenant is the set of floks and phones that see
  each other; `Server.tenants` holds one `tenant` per id (its instances by name, their pairing
  codes, its sync and live timers), apps carry theirs, and every fan-out, badge, sync push,
  overview, list, subscription and `request` is per tenant; `tenants.json` and `instances.json`
  (key sha256, names, hostnames, last seen, approved by) join `phones.json` and `devices.json`,
  which gain a `tenant` field (empty = `DefaultTenant`, the relay's own, where the config's
  `instance_tokens`/`admin_tokens`/`device_tokens` link and sign in). A flok joins like a phone
  pairs with the roles flipped (the device flow): `flok link join <relay>` (`cli/join.go`,
  `link.Joiner`, HTTPS, no key yet) asks `POST /api/enroll` for a code and a poll secret (the
  code is on a screen, so it cannot fetch the key), shows the code screen (`cli/codescreen.go`,
  shared with `flok phone pair`) and long-polls `GET /api/enroll/{id}`; an approver looks it up
  and approves it into its own tenant: a paired phone (`GET /api/enroll/code/{code}`,
  `POST /api/enroll/approve`; the app's `ApproveView`, `FlokLink.linking`), a linked flok
  (`enroll` link frame, `flok link approve`), or the admin flok (`tenant` link frame, `flok
  tenant approve --tenant`, made when new; `tenantOp` refuses a link without an admin token);
  a flok of that name online in the tenant refuses the approval, an offline one is replaced on
  accept. The Mac shows who approved it and for which tenant, Enter (or `--yes`, `--json`)
  accepts (`POST …/accept`: only now a record and the key exist, the relay's pin comes along),
  and `state.LinkFile` (`link.json`, 0600) is written; `Store.LinkSettings` makes it win over
  `[link] url/token/pin`, the sidebar's `newLinker` reads it and a `relink` request (filed by
  join and leave when a sidebar runs) rebuilds the client (`linkMsg.from` drops a replaced
  link's last words). `flok link approve|list|forget|leave` and `flok tenant list|show|approve|
  remove` go through the mailbox like `flok phone` (`relayCmd` in `cli/relaycmd.go`,
  `ui/relayops.go`, replies in `$FLOK_STATE/replies/<id>.json`); `forgetInstance` closes the
  link with `wire.CloseInstanceForgotten` and sends the phones an `instance` frame with `Gone`
  (the app drops it); `removeTenant` forgets its floks and phones; `tenant rename` renames one,
  the default too (`tenantStore.def`, a record in tenants.json for its name alone; the tenant's
  name is an `atomic.Pointer` since `label` reads it without the lock; the phones get the
  `instances` frame again, which carries `tenant_info`). An admin token rides besides the
  flok's own credential: `[link] admin` → `link.AdminHeader` (`X-Flok-Admin`) on the plain
  link, `Frame.Admin` in the tunnel's auth frame → `linkAuth(tok, admin)`, so a flok joined
  into any tenant can manage tenants; an admin token as `[link] token`, or `[link] admin` alone
  (no token, no join record yet), links into the default tenant with the same powers. `flok
  link admin` (`cli/join.go` `linkOps.admin`) keeps it in the state dir instead
  (`state.LinkAdminFile`, `link-admin`, 0600, the token alone so it can be written by hand),
  read with `term.ReadPassword` on a terminal, else from stdin, never from argv (ps, shell
  history); `Store.LinkSettings` resolves it like the join record (kept wins over `[link]
  admin`, `AdminKept` says which, for `flok link status` and doctor), so a config.toml kept in
  git holds no secret; it is not part of a join (`flok link leave` keeps it, `--clear` removes
  it) and it files the same `relink` request. `New` refuses a relay nothing could link in to (`ErrNothingLinks`). The iOS app lives in `app/ios` (SwiftUI, iOS 17+, Swift 6 strict
  concurrency; XcodeGen `project.yml` → `Flok.xcodeproj`, not committed; `make ios-project`,
  `ios-build`, `ios-test` against the iPhone 15 simulator, no signing; `ios-device` (`IOS_DEVICE=<udid>` picks one; a new device is registered in the developer account on the way) installs on
  the phone on the cable, `ios-testflight` archives and uploads with `ExportOptions.plist`;
  `Local.xcconfig` holds the team id and, optional, the App Store Connect API key the Makefile signs in with (`ASC_AUTH`); `Shared/` is compiled into the app and its two notification
  extensions: `FlokNotificationService` puts the brand state tile on a push (`Tiles/`, from
  `assets/icons/gen`), `FlokNotificationContent` is the expanded card in the brand's dress
  (`Shared/NotificationCard.swift`, JetBrains Mono bundled) that fetches the screen and answers
  through `RelayAPI`, reading the relay and token from the keychain group both entitlements
  share; `FlokWidgets` is the Live Activity, `Flok/LiveActivities.swift` its token plumbing): `Model/Wire.swift` mirrors the relay JSON (snake_case, Go's RFC 3339 dates),
  `Model/Relay.swift` is the `@MainActor @Observable` client (URLSessionWebSocketTask to
  `/api/ws`, backoff, subscriptions resent on reconnect, HTTP for answer/seen/devices so a
  lock-screen action works without the socket), `Model/Drafts.swift` a draft per agent with its failure, `Model/Presence.swift` what is live, gone or away and the permission banner, `Shared/Expect.swift` the prompt an answer is for, `RootView` a split view on regular width; `Notifications.swift` the categories
  (`APPROVE` = Enter, `DENY` = Escape, `SEEN`) and the APNs token → `/api/devices` once per
  relay+token. The simulator takes `-relayURL`, `-deviceToken` and `-open inst:%N` launch
  arguments; `simctl push` delivers a payload file for the notification path. `app/API.md` is
  the platform-neutral contract an Android app would implement; `FlokScreens` (own scheme,
  `make ios-screens`) is a UI test that walks the app for the README's phone screenshots, run by
  `assets/demo/phone.sh` against a local relay fed by `assets/demo/phoneinst` (made-up
  instances), which also answers its request for a push with `simctl push` (`assets/diagram`
  renders the README's architecture picture); a Debug build registers with
  `sandbox: true` and the relay pushes each device through the service its token belongs to
  (`apns.Device`), so Xcode and TestFlight builds share one relay. Notification delegate
  methods use the completion-handler forms and call the handler on the main thread: the async
  forms call it from the concurrency pool and UIKit aborts the app on a tapped notification.
  The app lock (`Model/LockGate.swift`, the decisions pure in `LockPolicy.swift`, Settings ›
  Privacy; the pattern is §3.10 of `../ios-design-and-solution-guide.md`, shared with the
  journal): `.deviceOwnerAuthentication` after the app was in the background longer than the
  grace (`LockGrace`: `.after(Duration)` on a `ContinuousClock`, never `Date`, or
  `.untilTomorrow` = the calendar day changed; stored as seconds, -1 the sentinel), on launch
  when `lockOnLaunch` (off, the last background's date in `UserDefaults` is the start of the
  measure), never from the inactive bounce of the prompt itself; the phone's own recent biometric unlock counts
  (`touchIDAuthenticationAllowableReuseDuration` = `min(grace, 5 min)`); the cover is a second
  `UIWindow` above `.alert`, so sheets hide too; the relay keeps streaming behind it; `RootView`
  holds a `flok://pair` or `flok://link` in `pendingURL` until unlocked and `AgentView` marks
  nothing seen while locked. `Shared/Privacy.swift` is the *Hide details until unlocked* flag,
  an item in the keychain group the extensions already read (`FlokWidgets` gained that
  entitlement for it; an App Group would be a capability the developer account has to grant
  first, which automatic signing could not do), read by `.hiddenWhenLocked()`
  (`.privacySensitive`) on the Live Activity's names, places and labels and the card's screen
  lines; `LiveActivities.repaint` re-sends the running activities their content when it
  changes.
- Session reports into nt (`internal/notes`, docs/notes.md): the hook's last step
  (`notes.Observe`) feeds every event into a journal per agent session
  (`$FLOK_STATE/sessions/<session id>.json`: `Record`, the contract nt imports, plus the open
  block/wait and the import state), always, and on a start, block, wait, Stop, error or end
  (`Apply` says when) spawns the detached worker `flok _notes-import <session> <nt>`
  (`notes.Spawn`/`Finish`): before it takes the journal's lock (the hook waits for that one) it reads the git state, two seconds at most (branch and head once, the head again at
  the end; the hook's round trip carries no git) and, with nt resolved by the hook
  (`notes.Resolve`: off | auto = nt on PATH | a path; "" when the state dir is served or
  `[notes]` is off), execs `nt agent import` with the whole record, 2 s timeout, a failure
  logged once per session; a SessionStart after the end (a resume) clears `ended` again, so the
  resumed part ends on its own; `Prune` sweeps ended journals after 14 days. The record carries nt's agent slugs (`claude-code`, `copilot-cli`),
  the Stop's `last_assistant_message` first line (`Event.Message`, `Model` too), tool counts
  (never arguments), and whole-session totals; nt owns the file format, the lock, the digests
  and `nt agent write`. Remote hosts: a served host's hook journals and never imports; the
  local side claims the host after the hello (`notes` frame: `Deps.NotesName` = the instance
  name, `hosts.Host.Notes` "" on | off | take, the cursor from `hosts/<name>/notes-cursor`);
  serve answers with the holder (`notes.Claim`, `notes-importer.json`, 7-day TTL) and, when
  granted, sends `report` frames (`FeatureNotes`) every 2 s for journals changed since the
  cursor; `ui.importReport` runs the import off the UI goroutine with the alias as `Host`,
  `onNotesImported` moves the cursor or logs to events.log once; a refused claim is a footer
  warning. m2 (a fake `nt` on PATH) and m10 (the claim, the report frame, the sidebar's import)
  cover it.
- What the footer says is in `ui/warnings.go`: a poll's error goes with the next good poll, an
  action's stays six seconds or until the next key, warnings are sorted by severity and all of them are in
  the help (`snapshot.json` `messages`, in the file only).
- `internal/ui/model.go` drives three independent poll cadences from config (`poll_ms` for the
  tmux snapshot, `registry_poll_ms`, `screen_poll_ms`) plus an fsnotify watch on the store so
  hook writes re-render immediately. CPU rules that are easy to undo by accident: an unchanged
  poll (fingerprint of the raw tmux output + hook records) skips the merge and keeps the cached
  frame (the fast path calls `Publisher.Heartbeat` so flok-bar still sees a live snapshot); only
  the 1 s tick spawns tmux — screen results, registry samples and hook/marker changes go through
  `rebuild()`, which re-merges the cached tmux snapshot (`screenSeq` still advances once per
  sample with results, identical or not, because the merge counts samples); all screen captures
  go in one tmux invocation (`captureAll`), and a sample is judged again at `ApplyScreen` when
  the pane's title or progress moved while the capture was out (`ScreenSample`; a late sample
  judged against the old title flipped a hook-less row working → idle → done on slow runners); the registry is only queried while a Claude
  turn/prompt is open or a pane lacks hooks (else once a minute); sidebar focus comes from
  `tea.FocusMsg`/`BlurMsg` with an outer `pane_active window_zoomed_flag` check every 5th poll as
  fallback; **idle mode** (`sidebar-hidden` = 1, written by `flok hide`/`toggle` and verified against
  `window_zoomed_flag`) pauses the spinner and stretches polls and captures to `idle_poll_ms`,
  with an fsnotify watch on that marker for prompt resume — an unfocused terminal window is
  deliberately not idle, it is usually still visible; the
  renderer runs at `fps` (15). `FLOK_CPUPROFILE=<file>` in the sidebar's environment writes a
  30 s CPU profile after start (`tmux -L flok set-environment -g …` then `flok reload`). Sounds are played by the hook by default
  (`sounds.player = "hook"`); the sidebar only plays them for title/screen-derived transitions or
  when `player = "sidebar"`.

## Menu bar companion (flok-bar)

`cmd/flok-bar` (build tag darwin) is the only cgo package: `fyne.io/systray`. Keep everything
under `internal/` cgo-free. The bar reads `snapshot.json`, which `internal/ui` publishes through
`internal/snapshot.Publisher` after every merge (changed content or a 5 s heartbeat), renders it
with the pure functions in `internal/bar`, and forwards clicks to `flok goto <pane>`
(`internal/cli/goto.go` → `nav.Go`, `Store.MarkSeen`, `internal/focus.Terminal`; the pane is a
`PaneRef` string, `beta:%12` for a remote agent, which goes through the sidebar's request mailbox)
and clicks on the pre-created host rows to `flok host front <name> --focus`. The bar's "Edit config…" runs `flok edit-config` (new tmux window with `[bar] editor`, else
`open`), "Reload sidebar" runs `flok reload` and the "Keep awake" checkbox runs
`flok keep-awake toggle` (checked and ⚡ in the title from the snapshot's `KeepAwake`). `flok up`
spawns it when `[bar] enabled` (`launcher.StartBar`; the bar holds `flok-bar.lock`, which is what says that one runs, and writes its pid to `flok-bar.pid` itself; only a process named flok-bar is ever signalled), `flok down` and the
attach-loop teardown stop it, and it quits by itself 30 s after `runtime.json`/the snapshot
vanish (`FLOK_BAR_GONE_AFTER` shortens that for tests). systray gotchas: menus cannot grow (slots
are pre-created and hidden), an icon can be swapped but never removed, `systray.Run` owns the
main thread. Icons come from `assets/icons/gen` (`make icons`). e2e coverage: `scripts/e2e/m6.sh`
(set `FLOK_E2E_BAR=1` to also exercise the process; it shows a menu bar item briefly).

## End-to-end scripts

`scripts/e2e/lib.sh` builds `bin/flok` and a fake agent binary named `claude`
(`scripts/e2e/fakeagent`), then starts isolated tmux servers `e2e-inner` / `e2e-outer` with a
private `FLOK_STATE` and `FLOK_CONFIG` in a temp dir. The real tmux server is never touched.
Each `mN.sh` sources lib.sh and asserts on `capture-pane` output of the sidebar with
`expect`/`wait_for`; `hook <agent> '<json>'` replays a hook payload against the fake agent's
pane. Suites: m1 title-driven states, m2 hook-driven states, m3 nav/toggle/keys, m4 screen
rules for hook-less agents, m5 launcher lifecycle (detach, killed session, reattach), m6
snapshot.json / goto / flok-bar plumbing, m7 the terminal bell (an outer `alert-bell` hook
observes the BEL), m8 `flok resurrect save`, m9 keep-awake (`pmset -g assertions` against the
sidebar pid on macOS, the macOS-only message elsewhere), m10 remote hosts: `fake_ssh_setup` /
`fake_host` in lib.sh put a fake `ssh` on PATH that runs the remote command locally against
isolated servers `e2e-<host>` with per-host state and config (`$T/down-<host>` / `$T/auth-<host>`
simulate failures) and `rhook` replays a hook on a host, m11 flok on the phone (pairing too: `flok phone pair --json` through the sidebar, `/api/pair`, list, forget; joining and tenants: `flok link join --json` from a second state dir approved by `flok link approve`, `/api/enroll/approve` and `flok tenant approve`, `flok link list|forget`, `flok tenant list|show|rename|remove`; the sidebar links with an instance token alone, is refused the tenants, then `flok link admin` hands it the admin token from stdin and the relink carries it): it builds and runs
the real `flok-relay` on 127.0.0.1 with a stand-in APNs (`scripts/e2e/fakehttp`, the Go HTTP
stand-in m2 also uses for ntfy: it listens before it reports its port, because on macOS a connect to
a bound-but-unlistened port is dropped, not refused) and a generated P-256 key (openssl), links the sidebar to it through `E2E_EXTRA_CONFIG`, drives the relay's API with curl
and `flok-relay tail`, answers a local and a remote (beta, full mode) agent, and restarts the
relay. They need a real `tmux` on PATH and `python3` (to read `runtime.json`).
`lib.sh` exports `TMUX_VER`/`tmux_at_least MAJ MIN` for checks older servers cannot pass.
Timing rules, learned from a month of CI: assert a transition with `expect_soon NAME PATTERN
CMD…` (polls until it holds; `expect_soon … capture` for the sidebar), never `sleep; expect`;
a wait placed after an action must only be satisfiable after the transition (`wait_gone` the
old row first, `wait_json` on `last_connected`/`served`/`snapshot.json`), because
`wait_for` matches a stale render instantly; a fixed dwell is only right for a negative check
("nothing changed"); `paint` writes screen fixtures atomically; `kill_server`/`kill_serve`/
`serve_pid` instead of raw `kill-server`/`pkill -f`/`pgrep -f` (system-wide); the e2e config
samples screens every 500 ms. `set -Eeuo pipefail` with an ERR trap: a command failing outside
a check prints `ABORT file:line: cmd` and the summary says `aborted`; `scripts/e2e/run-all.sh`
(what CI runs) runs every suite even after a failure, kills one after `E2E_SUITE_TIMEOUT`, runs
a suite that did not pass once more (passing then it is `flaky` in the table and the run stays
green, so a flake stays visible without a red main; `E2E_RERUN=0` turns that off), and writes
the per-suite table to the step summary; the debug artifact keeps the suites that did not pass
and the first run of a flaky one (`<suite>.first`). The unit tests run only in the `test` job:
none needs a tmux (`tmuxtest.Fake`), and a hung package ends it after `-timeout 120s`.

## Conventions worth knowing

- tmux is always driven by exec (`internal/tmux.Client`); there is no library binding. Prefer
  IDs (`$5`, `@12`, `%17`) over names in targets, and batch commands with `;` in one invocation
  as `nav.Go` and `TakeSnapshot` do.
- Paths and env: `FLOK_CONFIG`, `FLOK_STATE` override the XDG locations; `FLOK_OUTER`,
  `FLOK_RIGHT_PANE`, `TMUX_PANE` are set by the launcher for the sidebar pane. Tests and e2e
  scripts rely on the first two for isolation.
- `internal/install` edits Claude Code `settings.json` and `~/.copilot/hooks` idempotently and
  keys on the ` hook claude` marker in the command string to find its own entries. It also holds
  the starter `tmux.conf.tmpl` (go:embed, text/template: `{{.Conf}}`, `{{.Plugins}}` as `~`
  paths, `{{.Resurrect}}` = `TmuxResurrectSnippet`) that `flok install` offers when
  `FindTmuxConf` finds nothing (`--tmux-conf` writes it outright, never over an existing file;
  `TmuxConfPath` picks `~/.tmux.conf` below tmux 3.1). Keep it loadable by tmux 2.7: no
  `terminal-features` or `choose-tree -Z` without a version guard; m8 loads it on an isolated
  server with a stub tpm. Adding a new
  Claude hook event means updating `ClaudeEvents` there and the `MapHook` switch in
  `agent/claude.go`.
- Claude Code's title convention (spinner glyph ranges while working, `✳` idle) is duplicated in
  `agent/claude.go` and in the `osc_title_working` rule of `manifests/claude.toml`; keep them in
  step when Claude changes its spinner.
- Platforms: macOS first, Linux as a pure terminal interface (no flok-bar). Sounds go through
  `notify.Player`, which picks the first of afplay, mpv, ffplay, pw-play, paplay, play on PATH or
  runs `[sounds] command`; the bundled sounds are WAV (paplay/pw-play cannot decode mp3 on
  RHEL 9). With no player, `[sounds] bell = "auto"` makes `notify.Bell` write BEL into the outer's
  work pane (the inner client tty from runtime.json), which the outer forwards to the terminal,
  also over ssh; `notify.Compose` picks the sounder per mode. `focus.Strategy` "auto" is "none"
  off macOS; `[bar] enabled` is ignored off macOS with a message. A libghostty-based redesign was
  studied (Sep 2026) and rejected: only the VT parser is public, all bindings are cgo; the outer
  tmux is the one host that runs everywhere.
- Light/dark: `flok up` asks the terminal for its background (OSC 11 with a DA1 sentinel,
  `internal/termtheme`) before tmux owns it and records `terminal-theme` in the state dir; the
  sidebar reads it each poll (fsnotify for instant switches), `config.Theme` resolves `mode`
  against it, and `borderCmd` recolours the outer border. Do not rely on tmux's `client_theme`:
  it can report the OS appearance instead of the actual background (Dracula on a Light Mac).
- tmux versions: flok runs on 2.7 (RHEL 8) and newer, everything from 3.3. The gates are
  `tmux.Features` (`internal/tmux/version.go`, derived from `tmux -V`, recorded by `flok up` in
  `runtime.json` as `tmux_version` so other commands do not fork). The outer config template is
  rendered per version (`launcher.RenderOuterConf`, pinned by `render_test.go`); never add a
  tmux option, hook, flag or format modifier without a gate there — an unknown option does not
  stop tmux, it dumps the errors into a view-mode overlay on the work pane (lib.sh asserts
  `pane_in_mode` is 0 after `up`). `-e VAR=val` flags are banned (3.0–3.3 only): pane and popup
  commands go through `launcher.SidebarCommand` / an `env …` prefix. `keys.PopupArgs` picks the
  popup shape (none < 3.2, bare 3.2, bordered 3.3+); the tmux.conf snippet binds `?` to
  `flok keys --open`, which falls back to a window. From 3.4 tmux escapes non-printable bytes
  in `list-*` output as vis(3) octal (`\037` for the separator): `tmux.Decode` undoes it when
  the client's `Features.EscapedOutput` says so, so always take snapshots through
  `tmux.TakeSnapshotRaw`/`Decode`, never split raw output. CI runs the e2e suites on macOS
  (3.7), Ubuntu (3.4) and Rocky 9 (3.2a); the 2.7 job (Rocky 8) was dropped on 2026-10-04, the
  2.7 gates stay; keep scripts POSIX/GNU-safe (no BSD `sed -i ''`, use `sed -i.bak … && rm`).
