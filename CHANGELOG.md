# Changelog

User-facing changes per release, newest first. `scripts/release.sh` refuses to tag a version
that has no section here and uses the section as the GitHub release notes, so every release
updates this file first. Dates are the tag dates.

## Unreleased

## 0.18.1 (2027-01-02)

- **The session log opens the pictures an agent sent you.** A turn says how many it has; `o` opens them
  all together in Preview (on Linux in the desktop's own viewer), for an agent on a host too. A
  host's turns show the count once flok there is updated; `o` works with 0.18.0 already.
- **The selected turn in the session log stands out**: its background is coloured from edge to edge.

## 0.18.0 (2027-01-02)

- **Claude's lists are buttons on the phone**, with their own words: every choice of a permission,
  "don't ask again" included, the ways to go on with a plan, `/model`, a folder to trust. The Mac
  presses Enter only when the screen still shows the list you picked from. Needs this version of
  flok (on the agent's host too), the relay and the app; without it Approve and Deny stay.
- **Pictures the agent sends you are in the phone's feed**, as previews that open on the full screen
  to zoom, swipe and share. They are read on the agent's machine when you look and stored nowhere on
  the way. Needs this version of flok (on the agent's host too), the relay and the app.
- **The keyboard closes when a reply is sent** from the phone, so the answer has the room. The app only.

## 0.17.0 (2027-01-02)

**Answering on the phone**

- **Claude's suggestion is a button.** The dim words in its empty prompt stand over the reply field;
  a tap writes them there, to change or to send. Needs this version of flok (on the agent's host
  too), the relay and the app; the rest here needs the app only.
- **The raw keys are there when they are of use.** They open by themselves when the agent waits on
  something the app has no buttons for; otherwise a **Keys** button under the reply field shows them.
- **Stop** takes the send button's place while the agent works and nothing is written, and pulses as
  long as it does. It asks first.
- **More room to write:** the reply field has the full width and grows to ten lines. The
  button in its corner opens the text on the whole screen, where Return is a new line.

## 0.16.0 (2027-01-02)

For the log on the phone, update every part: flok on each Mac and host, the relay and the app. Older
ones keep working together, without it.

**The session log**

- **What you asked and when, with the answer in a line.** `prefix v`, or `v` on an agent in the
  sidebar, opens the log of an agent's session over the work pane: every prompt with its time, the
  agent's answer under it, how long it took. Enter shows a turn in full, `/` finds one, `?` lists
  the keys and signs, Esc is back at the agent's own screen, which is not touched. Prompts from
  other agents carry their name, interrupted turns say so, and the log goes on across a `/clear`
  made from this version on.
- It works for agents on remote hosts (the host needs this version, in full mode) and for Claude
  Code; an agent flok cannot read yet says so. `flok log --print` gives the same as text.
- **On the iPhone and iPad** it is a third view of an agent, next to the feed and the screen: a card
  per prompt, a tap opens the turn in full. The relay keeps nothing of it. Needs this version of the
  relay and the app too; until then the button is not there.

**Popups**

- flok's popups (the key help, a host install, pairing) have your terminal's background again:
  tmux 3.8 drew them on a grey that made the dim text hard to read. The dim lines of the key
  help are lighter as well.
- On tmux 3.2 and 3.2a (RHEL 9) the keys' messages, "nothing pending" and the like, show on the
  status line again instead of a window with "returned 1".

**The feed on the phone**

- **Prompts that were missing are there:** those that begin with pasted text, those sent while the
  agent works, slash commands, and messages from other agents.
- **An interruption no longer looks like something you typed.**
- **Your prompt stays in the feed** when a long answer runs many tools: the oldest tool lines go
  first.
- After a `/clear` the feed goes on with the new session, without leaving the agent first.
- Very large sessions open at once.
- Times on the prompts and the names of other agents need this version of the app.

## 0.15.1 (2026-12-30)

- A host no longer stays on "already served" for a quarter of an hour after this machine changed
  networks: `flok serve` there leaves after 45 s without a sign from this side. Needs the new flok
  on the host (`flok host install <name>`). The relay and the app need no update for it.
- Library updates.

## 0.15.0 (2026-12-26)

Update every part for all of it: flok on each Mac and host, the relay and the app. Older ones keep
working together, without the new checks.

**Answers from the phone**

- **An answer only reaches the prompt it was for.** Approve on an old notification, or a key
  tapped in a tunnel and sent minutes later, could land on whatever the agent asked by then. The
  Mac now refuses it: "that prompt is gone".
- **A text never approves a permission by accident.** Text sent to an agent that waits for a
  permission ends with Enter, and Enter picks the highlighted Yes. The Mac refuses it unless you
  confirm.
- **Not sent, or sent but not confirmed: the difference is said.** Forms and files get more time.
- **Large photos and PDFs reach agents on remote hosts.** Over about 3 MB they ended the
  connection. The host needs this version too.

**iPhone and iPad**

- **A permission shows the whole command, with Approve and Deny,** above the agent's screen.
- **Reply is gone from permission notifications,** where its Enter approved the prompt. The app
  asks before it sends words to an agent that waits for one.
- **What could not be sent stays in the reply field with the reason,** one draft per agent. An
  answer from the Lock Screen that failed tells you.
- **"Not connected · last update 14:02"** when the relay is away. An agent that ended says so.
- **iPad: the agents on the left, the chosen one on the right.**
- A pairing link asks before it replaces your relay.
- Larger touch targets, better contrast, VoiceOver names for the keys, a failed agent with ✗
  instead of ✓, and a layout that holds at the largest text sizes.

**Hosts**

- **A host that drops out of reach keeps its agents for ten minutes,** grey and marked stale, in the
  sidebar, the menu bar and on the phone. A reconnect no longer repeats old notifications, and
  what finished meanwhile is announced once.
- A jump on a host moves the terminal you see in flok, not another one attached there, and
  says so when it fails.

**Sidebar**

- Why a key did nothing stays in the footer for six seconds; the rail shows `!` for a message.
- Panel headers count the rows out of view, orange when one of them waits for you.
- The cursor stays on its agent when the list changes, and the current row's second line is
  readable in dark mode.
- The help lists all messages, explains the symbols and scrolls to its end.
- Another tool finishing no longer clears a permission prompt that is still open. Names given
  with `n` end with their tmux server, so a new pane does not inherit an old name.
- `flok last session` right after a switch, or after a visit of less than a second, goes back; it
  did nothing.

**Commands and install**

- **A typo in config.toml no longer breaks the agents.** Hooks go on with the defaults, and
  `flok down`, `doctor` and `edit-config` keep working. Misspelt keys and values are named by
  `flok doctor`, by `flok up` and in the footer.
- **Copilot CLI no longer risks refusing every tool when flok is gone.** Run `flok install --copilot`
  once. `flok install --remove` takes flok's hooks out again.
- `flok install` changes Claude's settings.json only after a backup, keeps a symlink one, and
  touches only flok's own hooks.
- `--help` after any command explains it instead of running it, and an unknown flag is an error.
  `flok toggle`, `hide`, `focus` and `reload` say when no sidebar runs.
- A permission request for a very large file shows as blocked. A slow git repository no longer
  holds up the agent's hooks.
- Two settings are gone: `[bar] animate_ms` (the menu bar follows the sidebar's `spinner_ms`) and
  `[agents] use_herdr_cache`. A config.toml that still has one works; `flok doctor` names it.

**Menu bar**

- The menu bar and `prefix A` list the agents in the sidebar's order, so `1`-`9` pick the same one.
- It tells why a click failed, says "+N more", respects Reduce Motion and speaks to VoiceOver.
- `flok down` never ends another program that got the old menu bar's process id.

**Relay**

- **"Needs you" pushes survive a dead connection to Apple:** the relay notices and sends again.
- **Joining again, or `flok link forget`, ends every old key of that name,** also after a relay
  restart. A forget the relay could not save is reported.
- One phone can no longer hang the relay. Several agents finishing at once each get their
  notification. Pushes say what is asked: "wants to run Bash".
- The relay's files survive a power cut.

**Releases**

- Tarballs carry a build attestation: `gh attestation verify <file> -R w4jnl/flok`. A release is
  tagged only after a green CI.

## 0.14.3 (2026-12-02)

- **The Copilot CLI fix of 0.14.2 now works on Linux too.** There, Copilot CLI renames its main
  thread, so the process table calls it `MainThread`, and 0.14.2 took every Copilot CLI session
  lock for a stale one. flok now also reads the name the process was started under, as tmux
  does, and a save on Linux keeps those panes as well.

## 0.14.2 (2026-12-02)

- **A tmux-resurrect save keeps Copilot CLI sessions that were not prompted yet.** Copilot CLI
  sends its first hook only with the first prompt, so a session that was resumed (after a
  restore, for example) and not yet given a prompt had no hook record, and the next save stored
  its pane as a plain shell: the restore after that lost the conversation. `flok resurrect save`
  now reads the session from the lock that the running Copilot CLI keeps in
  `~/.copilot/session-state`, and uses the hook record only when there is no lock.

## 0.14.1 (2026-11-25)

- **A session report names the directory the session started in.** A report that began
  mid-session (reports turned on while the agent already ran, or after its journal was
  pruned) took the directory the agent's shell had `cd`'d into at that moment and kept it,
  so the project in the report's name was the shell's, not the session's. A SessionStart,
  a resume or a compaction now corrects it, and the branch and head are read again there.
- **A restart no longer unpairs the phone.** After a reboot the pairing key is sealed until the
  first unlock, and iOS may start the app before that, for a silent push. That start read
  nothing and then saved the nothing it read, which deleted the key: the next opening asked to
  pair again, while the relay still knew the phone. A start that cannot read the keychain now
  leaves it alone and reads it again when you open the app; while the phone is in that state the
  Live Activity and the notification cards hide the details rather than show them.

## 0.14.0 (2026-11-16)

- **A killed work pane comes back.** Killing the work pane next to the sidebar (the Kill item
  of tmux's right-click pane menu, or the kill control in a pane border) left the sidebar alone
  with "no client attached to inner tmux", and neither `flok reload` nor a new `flok up` brought
  the pane back. The sidebar now starts a new one within a few seconds and restarts itself on
  it; your tmux and its sessions are untouched.
- **The reply bar's buttons tap back and give.** The keys, the microphone, the paste button,
  the send button and the chevrons are small and their press was easy to miss; each now gives
  a light haptic tap (the microphone and send a firmer one) and bounces on the tap, dipping,
  flashing in the accent colour and springing back; a reply the agent did not get is an error
  buzz with its message.
- **Dictate in Dutch, Slovak, or any language the phone can hear, and switch under the
  microphone.** Tap the microphone to talk and tap it again to stop (the hold-to-talk is gone,
  a tap does both); hold it to pick the language, among the ones you ticked in Settings ›
  Voice › Languages, and the current one's code shows on the button. On iOS 26 a language
  Apple's SpeechTranscriber lacks, such as Dutch or Slovak, goes through the keyboard's own
  dictation model, still on the phone. Ticking a language costs nothing: iOS fetches its model
  once, at the first dictation in it.
- **Pasting a picture no longer asks "flok would like to paste from…".** The paperclip's
  *Paste Image* read the clipboard itself, which iOS guards with that question every time.
  The clipboard's picture now goes through the system's own paste button, which appears next
  to the paperclip while there is a picture to paste and needs no permission.

## 0.13.3 (2026-11-06)

- **An agent opens at the bottom again, feed and screen.** Opening an agent a second time
  landed somewhere in the middle of its feed, or near the top of a long one, and its screen at
  the top, and stayed there: the feed's scroll to the end ran before the rows had their real
  heights, a feed that came back ending on the same line never triggered another, and the
  screen only scrolled when its text changed, which the text the app already held did not.
  Both now open at their end and keep it while being measured; scrolling up still holds your
  place while new lines arrive.
- **A compaction's summary is no longer the feed's last word.** After Claude Code compacted
  its context, the feed ended on the summary it writes for itself, thousands of characters
  that read like the start of a document, so an idle agent seemed to open at the top. The
  `Context compacted` line stands for it now, and the feed ends on what the agent last did.
- **The feed/screen switch is remembered per agent.** An agent you switched to its screen
  opens on the screen next time, and one you switched back to the feed on the feed; Settings ›
  Agent's "Open agents on the screen" decides for the agents you never switched.
- **An agent without a feed opens on its screen, without the switch.** A Copilot agent, a
  pane without hooks or one on a plain-mode host has no feed to read; the feed side of the
  switch used to show a note that pointed "below", where nothing was. The note now says the
  screen is shown instead, for other apps that read it.

## 0.13.2 (2026-10-31)

- **An older relay no longer promises the feed.** The relay passes on only the features it
  knows from an instance's hello, so a newer flok behind a relay that predates the feed shows
  the app the screen instead of a feed that never comes (the phone said "waiting for the feed"
  until the relay was updated).
- **The island lets go.** The overview Live Activity sometimes stayed on the phone long after
  every agent had gone quiet: its end was one low-priority push, taken as delivered the moment
  APNs accepted it. The end now goes at high priority and again every two minutes while the
  phone still reports the activity, for up to ten minutes; the app also ends a quiet overview
  itself when you open it. While the overview waits out the two quiet minutes before its end,
  the island shows the grey mark instead of "✓ 0".
- **A `flok next` the sidebar missed is picked up within a second.** The sidebar reads its
  request mailbox on every poll besides the file watch, so a one-shot command whose watcher
  event was lost (seen once on CI) runs a moment later instead of never.

## 0.13.1 (2026-10-30)

- **Fixed: a resumed session's end reached nt once.** flok's journal kept the first end of an
  agent session, so a session resumed after an exit never reported the end of its resumed part,
  and nt could not tell a same-day resume from a late hook. A SessionStart after the end now
  reopens the journal; with an nt newer than 0.8.0 the resumed part gets its own report in the folder of the day
  it went on in.

## 0.13.0 (2026-10-30)

- **The agent's feed on the phone.** An agent now opens on a readable view of its session:
  what you asked, what it wrote (as markdown: lists, headings, code), and one line per tool it
  ran, `Ran Run the tests`, `Read notes.go`, `Edited model.go`, with nothing of a tool's input
  or output; a switch at the top shows the terminal as before, and Settings can start there.
  It is read from Claude Code's transcript file (named in every hook payload) on the Mac the
  agent runs on, by the sidebar for its own panes and by `flok serve` for a full-mode host's;
  a Copilot agent, a hook-less pane and a plain-mode host keep the screen alone, and the app
  says so. The feed reflows to the phone and scrolls back through the session, where the
  screen is cut at the Mac's terminal width and holds the last rows only. The relay keeps a
  watched pane's feed for the next viewer, as it keeps its screen; an older flok or relay
  simply shows the screen (`feed` in the instance's features).

## 0.12.0 (2026-10-29)

- **Session reports into nt.** `[notes] command = "auto"` (off by default) makes flok the one
  hook receiver for [nt](https://github.com/w4jnl/nt)'s agent reports: the hook keeps a
  journal per session (the turns with the first line of the answer, the tools as names and
  counts, permission blocks, questions, waits on background work, errors, compactions, the
  totals) and hands it to `nt agent import` at the start, on a block, a wait, a Stop, an error
  and the end, after its own work, so the sidebar never waits on nt. nt writes the report into
  the notes repository and compiles the digests as before, and installs no hooks of its own
  (needs nt 0.7.0 or newer). A full-mode host's agents are reported too: its serve streams
  the journals to the flok that claims them (one machine per host, `flok host notes <name>
  off|on --take`); nothing on the host needs nt. `flok doctor` shows the nt it found and the
  last import. [docs/notes.md](docs/notes.md)

## 0.11.1 (2026-10-28)

- **Fixed: a watch kept an agent paused.** Claude Code lists the comment watch on an artifact
  a session published, and any other monitor (a PR watch, a log tail), among the background
  tasks of every Stop, and flok took it for work in flight: the row stayed paused
  (`bg monitor`) for half an hour after each turn, with no done push and no sound. A monitor
  no longer pauses a turn; shells, subagents, workflows, MCP tasks and cloud sessions still
  do. A paused row now also names what it waits for (the app shows it), and `events.log`
  names the watches a turn ended behind.

## 0.11.0 (2026-10-28)

- **The admin token out of config.toml.** `flok link admin` keeps one of the relay's admin
  tokens in the state dir (`link-admin`, readable by you alone), read from the terminal without
  echo or piped in (`op read … | flok link admin`), never from the command line, where `ps`
  and your shell's history would show it. It counts like `[link] admin` and wins over it, so a
  config.toml you keep in git or share between machines needs no secret: with `[link] url`
  alone it links the flok into the relay's own tenant, beside a join it lets the flok manage
  the tenants. The running sidebar links again with it at once; `flok link admin --clear`
  removes it, `flok link leave` keeps it, and `flok link status` and `flok doctor` say where
  the admin token comes from.

## 0.10.0 (2026-10-27)

- **App: answer an agent's questions with a form.** When Claude Code asks with its question
  form (tabs, numbered options, checkboxes), the phone shows the same form natively: a section
  per question, rows to tick or pick, a field for words of your own, Submit. Your choices go
  to the Mac, which presses them into the agent's own form key by key and reads the screen
  after each, so what Claude gets is exactly what you chose; if the form on the screen does
  not follow, the phone says so and the keys finish it. The push for a question now carries
  the question itself instead of "needs you: question", and the key bar under a question's
  screen offers the keys the form takes (digits, Space, the arrows, Enter, Esc). A flok older
  than this on the instance keeps the keys only; the app says so. Claude Code announces a
  question form a second time as a permission request for its tool: flok now keeps that a
  question, so the sidebar, the push and the phone say `question`, not `perm:AskUserQuestion`.
- **Programs inside flok can find the real terminal.** The inner server's global environment
  carries `FLOK_OUTER_SOCKET`, the outer server's socket path, while flok runs (removed when it
  goes). A program in one of your sessions that must ask the terminal behind flok something, an
  inline-image protocol for one, reads `tmux show-environment -g FLOK_OUTER_SOCKET` and talks to
  that server with `tmux -S <path> …`.

## 0.9.0 (2026-10-19)

- **App: lock it with Face ID.** Settings › Privacy has an app lock, off by default: *Require
  Face ID* (Touch ID or the passcode, whatever the phone has, the passcode always the fallback),
  *Lock after* Immediately, 30 seconds, 1 minute (the default), 5, 15 minutes, 1 hour or
  24 hours away from the app, or *Until tomorrow* (once a day, when the date has changed), and
  *Lock on launch*. Within the grace nothing is asked, and unlocking the phone
  itself with Face ID counts for up to five minutes, so a tap on a push right after unlocking
  the phone opens flok without a second glance. While it is on, the app covers itself with the
  flok mark in the app switcher, holds a pairing or join QR until unlocked, and never asks for
  individual actions. *Hide details until unlocked* redacts agent names and screens in the Live
  Activity and the notification card while the phone is locked, a thing of its own with no
  prompt. The Lock Screen's Approve, Deny and Reply… already needed the phone unlocked; the
  notification card's keys and the share sheet stay behind the phone's own lock.
- **One relay, many tenants, and floks that join by a code.** A tenant is the set of floks and
  phones that see each other; one `flok-relay` now serves any number of them, each blind to the
  others, so a relay you run can take a friend's floks and phone too. A new flok no longer needs
  a token in the relay's config: `flok link join https://flok.example.net` shows a code and its
  QR in the terminal (like `flok phone pair`, with the roles the other way round), a member of
  the tenant approves it (the phone app scans it: Settings › *Link a computer*; a linked flok:
  `flok link approve <code>`; the admin flok: `flok tenant approve <code> --tenant <name>`,
  which also makes a new tenant), the Mac shows who approved it and for which tenant, and Enter
  accepts: the relay hands it a key of its own, kept in `~/.local/state/flok/link.json` with the
  relay's pin, which stands in for `[link]` in config.toml. `flok link list | forget | leave`
  manage the floks of a tenant; `flok tenant list | show | approve | rename | remove` the
  tenants, from a flok whose `[link] admin` holds one of the relay's new `admin_tokens`, whichever
  tenant it lives in (it sees names and times, never another tenant's agents; alone, the admin
  key links the first flok of a fresh relay too; the relay's own tenant can be renamed). The relay's own tenant, `default`, is where its config tokens
  link and where a relay from before tenants finds its phones and devices, so nothing changes
  for an existing setup; `instance_tokens` is optional once floks join. `flok-relay tenants |
  instances` list the files at the container. Needs flok-relay updated: an older relay says
  "predates joining by code", and the relay's data files gain tenant fields (copy the volume
  before, an older relay drops them on its next write).
- **App: a filter for the active agents.** The bell in the list's corner is a menu now with two
  switches, *Needs you* (waiting or finished unseen) and *Active* (working, waiting or paused),
  on their own or together, in attention order; the choice is kept.
- **Pair the phone by scanning a code.** `flok phone pair` on a Mac that runs flok shows a code
  and its QR in the terminal (in a tmux popup with `--open`, or `p` in the sidebar's servers
  panel); scan it with the Camera app or in the app's new Pair sheet, or type the code there, and
  the relay gives that phone a key of its own. The phone's token leaves the relay's config:
  `device_tokens` is optional now (a static one still works, for curl and scripts), the relay
  keeps its phones in `phones.json`, and `flok phone list` / `flok phone forget <name>` show and
  revoke them: a forgotten phone's key stops working, its pushes stop, and its app asks to pair
  again. The request travels over the instance's relay link, so it works through the encrypted
  tunnel too; `flok-relay phones` lists the pairings at the container. Needs flok-relay updated;
  an older relay says so.

## 0.8.1 (2026-10-16)

- **A new app icon** on the phone: the mark in the brand's cyan on a dark tile, drawn larger.
  The master is `assets/brand/flok-appicon.svg`.
- **The screen holds still while you read.** An agent's screen on the phone went to its bottom
  at every refresh, so scrolling up to read something earlier lost the place a second later. It
  now follows the bottom only while you are there: scroll up and it stays put as the screen
  changes under it, scroll back down (or tap the arrow in the corner) and it follows again.
  On iOS 18 and later; an iOS 17 phone keeps to the bottom as before.
- **Wrapped screens keep their shape.** With long lines wrapped on the phone, prose wraps at
  words as before, but a divider as wide as the Mac's pane is cut to the screen instead of
  folding into three rows, and a table (box drawing, `|` columns) keeps its rows whole in a
  strip that scrolls sideways. The push's card cuts its dividers the same way, and a double tap
  fits the widest line of text, not the widest rule. Wrapping is now the default; a phone whose
  owner switched it off keeps scrolling sideways.
- **The phone sees the rows the terminal shows.** Copilot's transcript on the phone had its
  gutter bars `│` glued to the end of the row before, after a run of spaces, and the frame of
  its input box folded into thick bars. The screen was captured with tmux's wrapped lines
  joined, and a row a TUI repaints in place keeps the wrapped flag it got when it once ran
  past the edge, so the next row came along with it. Screens for the phone are now captured
  row by row, from the sidebar for local and plain-mode panes and from a host's flok for
  full-mode ones (that part needs the host's flok updated, `flok host install <name>`). The
  phone's own classifier also knows the block characters (`▀▀▀`, `▁▁▁`) a box is drawn with,
  and with wrapping on it leaves out the right edge of a box wider than the phone, which
  would otherwise land on a row of its own after each wrapped row, or stand alone on an empty
  one; a gutter at the start of a row and a table's bars stay.
- **A host that refuses your key says so.** Now and then a full-mode host whose ssh refused the
  key showed as `unreachable` with `read |0: file already closed` for a detail instead of
  `needs auth` with its hint: the pipe closed under the reader as the process ended, and the
  read error spoke before the exit did. The exit speaks first now, before the hello and after it.

## 0.8.0 (2026-10-15)

- **Talk to an agent from the phone.** Hold the microphone next to the reply field and speak;
  let go and the words are in the field, or sent, if Settings says so. On iOS 26 the recogniser
  runs on the phone (Apple's `SpeechTranscriber`, nothing leaves it) with your agents' names
  and the identifiers on the agent's screen as context, and Apple Intelligence tidies the text:
  punctuation, filler words out, `relay.go` spelled as code. Before iOS 26 it is Apple's speech
  recognition. **Reply…** on every push opens the Lock Screen's text field, dictation included
  (an Apple Watch dictates it too), and types it into the agent, then Enter.
- **Pictures and long text to an agent.** A paperclip in the agent view attaches photos,
  screenshots or the clipboard's picture, up to six, shrunk on the phone, and *flok* is in the
  share sheet for screenshots, photos, a PDF, text or a link from any app. The instance saves
  the files under its state dir (`attach/`, swept after a day; an agent on a remote host: under
  that host's) and types their paths after your words, which Claude Code and Copilot (`@path`) read. A
  reply may be long and multi-line now, up to 8000 characters, pasted through a tmux buffer as
  one bracketed paste instead of typed as keys. Both need flok updated on the instance (and on
  a full-mode host for its agents); the relay names the missing update instead of failing, and
  the app shows what each instance takes. A reply that starts with `-` no longer fails
  (`send-keys` read it as a flag).
- **The relay link and the phone's stream are compressed.** Snapshots and screens travel
  deflated to the relay and on to the phone, with one window for the whole connection: a
  snapshot that changed by one agent's tool costs a few dozen bytes instead of a few kilobytes,
  and a screen you watch on the phone about a hundred bytes a second instead of ten kilobytes.
  The encrypted link compresses inside its TLS, after the token. It takes flok and the relay
  both updated (the app already asks for it); with either one older the frames go as before.
  `flok link status`, `flok doctor` and the menu bar's "Relay link" row say `compressed` when it
  is, and the relay's log says so per instance.

## 0.7.1 (2026-10-13)

- **flok's popups look like your terminal again.** tmux 3.8 gives popups a grey background of
  its own; the keybinds help (`prefix ?`) and the host install popup now ask for the terminal's
  colours, as before. tmux's own menus keep 3.8's look.

- **The card behind a push opens.** A long press on a flok notification showed iOS's plain view:
  the extension that draws flok's card (the agent's screen, keys to answer) did not link the
  framework iOS loads it through, so it quit at once. It now opens as intended.

- **Switch the relay link off and on with `prefix U`.** `flok link` (on, off, toggle, status) or
  the menu bar's new "Relay link" row does the same. Off, nothing leaves the Mac for the relay:
  the phone shows that flok as *off* rather than *offline*, its waiting agents leave the badge
  and the Lock Screen, answers are refused, and what happens meanwhile is not sent later. It
  stays off across restarts until you switch it on. The state is one quiet cell at the right
  end of the sidebar's `[flok]` line: `⇄` green when connected, blinking while it connects,
  orange when the relay is out of reach, red when it refuses, and `–` when switched off;
  `flok status` and `flok doctor` mention a link that is off.

- **A finished agent is one thing on the Lock Screen, not two.** While flok shows in the Dynamic
  Island and on the Lock Screen, a finished or failed agent lights it up, with flok's done sound,
  instead of arriving as a separate notification beside it; the app badge still counts it.
  Permission prompts and questions stay notifications (Approve / Deny, the card, Focus). Settings
  → Notifications → "Finished agents as notifications too" brings the notifications back.

- **An encrypted link for networks whose proxy reads HTTPS.** An office proxy that inspects TLS
  could read everything a flok sends its relay: agent names, screens, your answers, the
  instance token. Set `[link] pin` to the relay's key (`flok-relay pin` prints it) and the link
  runs TLS 1.3 inside the WebSocket, to that key and no other: the proxy sees an upgrade to
  `/link/tls` and data it cannot read, and a proxy that answers with a key of its own is
  refused, naming the key that answered. The token only travels inside. The relay creates its
  key in its data dir at the first start and logs the pin; `tunnel_only`
  (`FLOK_RELAY_TUNNEL_ONLY=1`) refuses links without one. `flok doctor` and `snapshot.json` say
  whether the link is encrypted.

- **A shorter README.** It is the front page now, with a picture of how the parts connect and
  the phone next to the menu bar; the detail (how it works, remote hosts, the phone, keys, every
  command and configuration key, troubleshooting) moved to [`docs/`](https://github.com/w4jnl/flok/tree/main/docs).

## 0.7.0 (2026-10-13)

- **Notifications on the phone, your way.** A new Settings → Notifications page in the app
  turns each kind (permission prompt, question, finished, failed) on or off, picks its sound
  (flok's, the iOS default, silent) and whether it breaks through Focus, and lists the muted
  agents. Mute an agent from its screen (1 hour, until tomorrow, always) or with **Mute 1 h** on
  the notification; a mute survives the agent's restart. The relay holds each phone's settings
  (`PUT /api/devices/{token}/prefs`) and decides before every push, logging what it held back.
- **Notifications look like flok.** flok's own sounds; the agent as the title, instance / host ·
  session under it, the sidebar's glyph and words (`● needs you: perm:Bash`, `✓ done`); a
  state tile in the brand colours as the thumbnail; and a long press opens a flok-styled card
  with the agent's screen as it is now (fetched from the relay, never sent through Apple) and
  keys (1 2 3 y n ↵ esc) that answer from the notification. Time-sensitive alerts now really
  break through Focus (the app has the entitlement).
- **Working agents spin** in the app's list and on the agent screen, like the sidebar's ◐◓◑◒.
- **flok in the Dynamic Island and on the Lock Screen.** A Live Activity, the phone's menu bar:
  what works (◐), what waits on you (●) and what finished unseen (✓) over every instance, the
  most urgent agents with their running time, in the brand's dress. The relay starts it when
  the first agent starts working or asking, keeps it current while the app sleeps, and ends it
  when all has been quiet for two minutes; a tap opens the agent. Follow one agent on its own
  from its screen (⋯ → Follow in Dynamic Island); it goes away a while after the agent finished.
  Switch the overview off in Settings → Notifications.
- **Seen on the phone is seen.** Opening an agent in the app, or answering it (from its screen,
  the lock screen or the notification card), marks it seen like focusing its pane in tmux. And
  when an agent stops waiting on you anywhere, its notification leaves the Lock Screen and the
  badge follows: the relay sends the phones a silent sync push.
- **The app's reply row no longer overlaps itself.** The quick keys have their own row; the
  reply row holds the fold arrow, the text field, a hide-keyboard button while typing, and send.
- **The relay's log tells a phone's registrations apart.** Every push, failed push and
  registration names the device, the start of its token and its Apple service
  (`iPhone 04344cb7… production`), and the app takes the token it registered before out of the
  relay when it registers a new one, so a TestFlight build that replaces an Xcode build leaves
  no stale entry behind.

## 0.6.1 (2026-10-12)

- **One relay for Xcode and TestFlight builds.** `flok-relay` sends each phone's pushes
  through the Apple service its token belongs to (the app says whether it is a development
  build), so `FLOK_RELAY_APNS_SANDBOX` is gone; a leftover one is ignored with a log line.
- **flok for iPhone** (`app/ios`, SwiftUI, iOS 17+): every instance in one list with its
  agents, states and host tags, a "needs you" filter, the live screen of an agent with a key
  bar and a reply field, Approve / Deny / Mark seen from the lock screen, the badge counting
  what waits. It talks to `flok-relay` only; the API it speaks is written down in `app/API.md`
  for the Android app to come. Built from `project.yml` with XcodeGen (`make ios-project`,
  `ios-test`; `ios-device` installs on a phone on the cable, `ios-testflight` uploads to App
  Store Connect); your team id goes in `Local.xcconfig`, the APNs key into the relay.
- **Replies from the phone are sent.** Text and Enter reached Claude Code in one burst, which it
  takes for a paste: the reply sat in the prompt unsent. The text and the keys now go in two
  writes 150 ms apart. Agents on a remote host need this release there too
  (`flok host install <name>`).
- **A remote host whose flok predates the phone** now says so: the phone shows "flok 0.5.2 on
  beta predates the phone … (flok host install beta)" in place of the screen and as the answer's
  error, instead of waiting for a screen that never comes.
- **Keys that outlive the binary they were bound with.** A sidebar started through a symlink
  (`~/.local/bin/flok`) bound every key to that path; when the link went away, each key
  answered `returned 127` and later sidebars left the bindings alone because they ran flok. The
  sidebar now resolves its own path (a Homebrew install keeps the stable `/opt/homebrew/bin`
  link) and rebinds a flok key that runs another binary than itself; the snippet's bare `flok`
  is still left to PATH.

## 0.6.0 (2026-10-10)

- **flok on your phone, the link and the relay.** `flok-relay` is a small service you run
  (one static binary; a container image `ghcr.io/w4jnl/flok-relay` and a Portainer stack behind
  Traefik in `deploy/relay`). With `[link] url` and `token` the sidebar keeps an outbound
  WebSocket to it (through `HTTPS_PROXY`, reconnecting with backoff) and streams its view,
  the blocked / done / error transitions and the screen of a pane while the phone looks at it;
  back come answers (allowlisted keys and a short line, typed into agent panes only, logged in
  `events.log`), seen marks and subscriptions, for agents on the instance's remote hosts too.
  The relay's API (`/api/instances`, `/api/answer`, `/api/seen`, `/api/devices`, `/api/ws`)
  is what the app will speak; `flok-relay tail` shows the stream from a shell; pushes go
  through APNs with your provider key, with categories for lock-screen actions. `flok doctor`
  reports the link, the footer says when the relay is out of reach, `snapshot.json` has a
  `link` block. New e2e suite m11 runs the real relay.
- **A message on your phone.** `[notify] url` posts to an ntfy topic (or any endpoint taking
  the JSON form, `format = "json"`) whenever an agent turns blocked, done or fails, on this
  machine or on any connected host, titled with the instance and the agent (`home · beta/docs`)
  and saying what happened (`needs you: perm:Bash`, `finished`); nothing for the pane in front
  of you, nothing at start, repeats within two seconds dropped. `[link] name` names the
  instance (default: the hostname). `flok doctor` shows the endpoint. The first step of flok on
  the phone; the relay and the app follow.
- **Paused, not working.** An agent that answered while background shells, subagents or
  workflows still run (Claude Code lists them on its Stop hook) was shown as working, spinner
  and all, until the work woke it. It is now `paused`: a still grey `◍`, the detail `bg shell`
  or `bg 2 agents`, no spinner in the menu bar, the session's dot grey too; sounds and the
  unread badge still wait for the real end of the work, and a tool start or the next Stop moves
  it on as before. `agent_order = "priority"` ranks it between working and idle.
- The idle prompt box is recognised again on Claude Code 2.1.29x, which writes the session title
  into the box's top rule: the rule that clears a stale working or blocked row after a few polls
  (an Esc-interrupted turn, a dismissed dialog) had gone blind there.

## 0.5.3 (2026-10-05)

- **Agents keep their place.** The agents panel lists agents in a stable order: the sessions as
  the panel above orders them, then window and pane. A row no longer moves when an agent
  finishes, asks, or you look at it, and `1`-`9` always mean the same agent; the glyph, colour and
  detail still say who needs you, and `prefix o`, the agents menu and the menu bar still pick by
  priority. `[sidebar] agent_order = "priority"` brings the old attention sort back (the header
  then reads `priority`). The pane you are on is now obvious: its agent row, its session row and
  its server row wear a `▶` and the agent's name is bold, in the sidebar and the rail. A
  session's rollup is the state that needs you most among its agents, as before.
- **Going back, on any server.** `flok last session`, `last agent` and `last server` return to
  the previously focused session, agent pane or server wherever it was: the sidebar keeps one
  focus history across the local server and every host, so the key that left a session on `beta`
  for one here brings you back to `beta` (the host comes to the front by itself). `flok last
  window` and `last pane` go back within the current session and window, as tmux's own do, so
  one key set behaves the same inside a remote session. They have no default key: `[keys.map]` in
  config.toml names yours (`Tab = "last session"`, `l = "last window"`, `";" = "last pane"`,
  `O = "last server"`, `"'" = "last agent"`; any flok key command works there). Mapped keys are
  bound whatever they held, locally and inside every connected host's tmux (a host's flok must be
  this version or newer), put back when flok ends, and listed in their own `flok · going back`
  section of the keybinds help. Without a running sidebar they do what tmux's own `last-*` would.
- `flok host next|prev` read the server in front from `runtime.json`, which the switch writes
  at once, instead of the published snapshot, which follows a moment later: two quick presses
  no longer skip a server. CI no longer runs the suites on tmux 2.7 (Rocky 8); flok still
  starts there.

## 0.5.2 (2026-10-02)

- Three tmux menus over the work pane, one key each: `prefix A` the agents (`1`-`9` open one,
  remote ones tagged with their host), `prefix S` the sessions of the server in front (the
  current one marked), `prefix @` the servers (as in `claude @beta`; H and R are resize and
  reload keys in many configs); each links to the other two (`flok menu
  agents|sessions|servers`; `flok host menu` stays as the servers one). The servers menu moves
  from `S` to `@`, and `prefix A` no longer steps to the previous agent (`a` cycles, `o` jumps to
  the one needing you, the menu picks). `flok goto` takes a session id (`$5`, `beta:$5`) as well.
  A sidebar start updates flok's own bindings from an older snippet (`A` = prev, `S` = the
  servers menu) in the local tmux, and the end unbinds them rather than putting them back; the
  footer and `flok doctor` say so, `flok install --tmux` prints the current snippet (a tmux.conf
  reload brings the old binding back until then).
- **A starter tmux.conf for people who have none.** `flok install` notices when neither
  `~/.config/tmux/tmux.conf` nor `~/.tmux.conf` exists and offers to write one: prefix `C-a`,
  mouse, vi keys, splits that keep the directory, the vim navigator keys, and tpm with sensible,
  pain-control, yank, open, resurrect, continuum and the Dracula status line, which install
  themselves at the first tmux start; the flok bits (exact Claude/Copilot conversations in
  resurrect saves, continuum's autosave under flok) are in place. Every line is annotated. `flok
  install --tmux-conf` writes it without asking, never over an existing file; tmux older than
  3.1 gets `~/.tmux.conf`. `flok doctor` warns when there is no tmux configuration.
- `flok install` no longer prints the tmux snippet: the sidebar binds flok's keys itself, and
  `flok install --tmux` prints the snippet for a tmux.conf that should carry them. The README's
  setup drops the tmux.conf step, and the demo recording and menu bar capture are current (the
  capture's scene has a remote host, so the servers block shows).
- Menu bar: the host rows sit under their own `servers` caption, set off from the agents, with
  local listed first (its agents and who is waiting), so the front can be switched back from
  there too.
- A hook-less agent's row no longer flips to done for a moment when a screen sample scheduled
  before its spinner appeared comes back late: the sample is judged against the title the
  sidebar knows now (seen as an m1 failure on a slow CI runner).

## 0.5.1 (2026-09-30)

- **Install flok on a host from here.** `flok host install <name>` (or `I` on the host's row in
  the servers panel, which shows the progress in a tmux popup, or `flok host add … --install`)
  puts flok on a host that has tmux but no flok, or upgrades an old one, over the same ssh:
  a host with your OS and CPU gets this very binary, another gets the release tarball from
  GitHub checked against its `sha256sums.txt` (`--version` picks one, `--from <file>` pushes
  your own build). It lands in `~/.local/bin/flok` there, which flok already looks at, so
  nothing on the host is configured, no root, no curl. The new flok must answer `flok
  version` on the host before it replaces the old one. `--hooks` then wires the Claude Code /
  Copilot hooks there for the agent folders it finds. A host without flok now says so in the
  sidebar footer, with the key; the `no flok` / `old flok` hints, `flok host status` and
  `flok doctor` name the command. `flok host reconnect <name>` asks the running sidebar to
  redial a host (what `r` does). Releases now ship macOS tarballs next to the Linux ones.
- An agent row keeps the name of the directory its session started in: Claude Code's Bash tool
  keeps a `cd` between calls and reported the sub-directory on every later hook, so a row could
  read `engine` for a while instead of its project. `n` on an agent row names it yourself
  (Enter saves, an empty name restores the directory name); the name sticks to that pane and
  is kept in `names.json` in the state dir.
- Sidebar footer: a warning or error wraps over up to three lines above the key hints, with a
  blank line between the two, instead of replacing the hints cut off ("+N" counts further
  warnings); key hints that do not fit the width wrap onto a second line instead of overrunning.
  The keys help (`?` in the sidebar, `prefix ?`) lists flok's bindings, then the sidebar's own
  keys (and the servers panel's), then the tmux tables; the sidebar sections used to sit at the
  very end. The old-flok warning reads `<host>: upgrade flok there, no key relay (<version>)`.
- Remote hosts: changing a host's mode, target or flok path, `r`, and `flok down` no longer wait
  for the old connection to tear down (a dead link could hold the sidebar for the ssh timeout);
  the replacement connects in the background and a replaced connection's last messages can no
  longer overwrite the new one's row. A hook-less pane whose screen shows the model picker
  keeps its `prompt` reason while the picker is open, instead of turning into `input`.

## 0.5.0 (2026-09-28)

flok goes multi-host: one local flok shows and drives tmux servers on other machines over
ssh. Without a host registered nothing changes.

- **Remote hosts.** `flok host add [<name>] <user@host|ssh alias> [--mode full|plain]`
  registers a host in `hosts.json` (`set` changes it in place, `remove`, `connect`,
  `disconnect`, `list`, `status`); `[hosts]` in config.toml holds the ssh defaults. The target
  goes to ssh as typed; the name defaults to the alias or the first DNS label, keeps its case
  (`dockerAMS`) and matches in any case. Mode `full` runs `flok serve --stdio` on the host (its
  hooks, Claude registry and screen rules, streamed back; hooks there stay silent while served
  and the sounds play here). Mode `plain` drives the host's tmux over ssh with titles and screen
  rules only, for hosts where flok cannot be installed.
- **Servers panel.** Above the sessions, local first: `Tab` cycles the three panels, `Enter`
  brings a host's work pane next to the sidebar, `Space` does the same with the keyboard
  staying in the sidebar, `c`/`d` connect or disconnect, `r` reconnects now, `m` flips the mode,
  `x` removes after a `y/n`, `i` shows the host's details. The sessions panel shows the front
  host, the agents panel every host, attention-sorted, remote rows tagged with their host; with
  the keyboard in the sidebar the selected row is a full-width bar with a `›` in front. Each
  host keeps a persistent `ssh -t … tmux attach` pane parked in the outer, so switching is
  instant and survives `flok hide`.
- **Connection states.** Hosts reconnect with backoff. `needs auth`, `no flok`, `old flok` (a
  flok without `serve` there, named with its version), `no tmux server` (the host answers but
  tmux is not running for that user or socket; the work pane then starts one with the session
  from `[hosts] session`, default `main`, or the host's `--session`), `busy` and `incompatible`
  say what to fix, and the sidebar footer names the reason behind a failing host.
  `[hosts] remote_path` (Homebrew, /usr/local and ~/.local/bin by default) is appended to the
  PATH of every command run on a host, since a non-interactive ssh shell sees only the system
  PATH.
- **Navigation across hosts.** `flok goto beta:%12` and `flok jump` reach agents on any host,
  bringing that host to the front first; `flok next`/`prev` walk the front host;
  `flok host front <name>|local` switches hosts from a key binding or script. Servers rotate
  from the keyboard: `prefix N`/`P` next and previous server, `prefix O` the previous one again,
  `prefix S` a tmux menu of them, `prefix F1`…`F9` a server by position (`flok host
  next|prev|last|menu`, `flok host front <N>`), inside remote sessions as well; the server that
  comes to the front flashes `flok: now on <server>` on its status line.
- **flok's keys inside remote sessions.** While a host is connected flok binds `prefix b B g o
  a A u` and the server keys in its running tmux and restores the host's own bindings on
  disconnect (`[hosts] keys`), relaying the key to the local sidebar through `flok relay` on
  full-mode hosts or a tmux user option on plain ones. The host also takes your local prefix
  while connected (`[hosts] prefix`, on by default): its own moves to `prefix2`, so the chords
  you type at home work there and its native ones still do; everything goes back on disconnect.
  A host whose flok predates the key relay is called out by `flok doctor`, `flok host status`,
  the host info screen and the sidebar footer instead of failing silently.
- **Local keys without the snippet.** The sidebar binds flok's keys in the local server at
  start (`[keys] bind`: `missing` leaves tmux's own `o` and `?` alone, `all` takes them over,
  `off` never); `flok down` removes them again, and `flok doctor` reports per key what is
  bound.
- **Menu bar.** Remote agents are tagged `@host`; a row per host shows its agents and waiting
  count, or why it is down, and clicking it brings its pane to the front.
- `prefix u` in the tmux snippet toggles keep-awake; `flok keep-awake --notify` shows the new
  state on tmux's status line instead of printing it, and the keybinds popup labels the key
  "keep the Mac awake (toggle)". Existing installs add the line by hand (`flok install --tmux`
  prints it).
- `flok doctor` probes every registered host over ssh: reachability, tmux and flok versions,
  protocol, Claude Code hooks and terminfo there.
- Dependencies: charmbracelet/x/ansi 0.11.8 with the matching cellbuf, colorprofile and x/term.

Upgrading: a full-mode host needs flok 0.5.0 too (`brew upgrade flok` there); the local
tmux snippet gains `prefix u`, `N`, `P`, `O`, `S` and `F1`…`F9` (`flok install --tmux` prints
it), or `[keys] bind` supplies whatever the snippet lacks.

## 0.4.6 (2026-09-25)

- `[keep_awake] presence = true`: while keep-awake is on, Teams, Slack and other apps that
  watch for input keep showing you as active. After 60 s without input flok posts an empty
  modifier-key event (no key press, no cursor movement), which resets the idle clock those apps
  read; the power assertions alone keep the display on but not your presence. It needs
  Accessibility permission for your terminal app; `flok doctor`, `flok keep-awake status`,
  `flok status` and the menu bar tooltip say when macOS blocks the events.

## 0.4.5 (2026-09-25)

- `flok keep-awake` (macOS): keeps the Mac awake with the display on while flok runs, for agents
  working unattended. Off by default; `flok keep-awake` toggles it, `on`/`off`/`status` also work,
  and the menu bar gets a "Keep awake" checkbox and shows ⚡ next to the state glyph while it is
  on. flok holds the power assertions itself (no `caffeinate`), inside the sidebar, so they end
  with the flok session and a new session starts with keep-awake off. `flok status` shows a
  `keep-awake: on` line while it is on, and `flok doctor` reports it. Closing the lid on battery
  still sleeps the Mac.
- `[sounds] when_focused = true` now works: an agent pane you are looking at sounds when it
  finishes or waits for you, like one in the background. The option was documented but ignored.
- README: a new top section (pitch, recording, menu bar, five-step setup, why flok) ahead
  of the architecture; the old Install section is folded into it. The banner is re-rendered
  from the brand lockup (`assets/brand/render-hero.sh`) with the plain tagline. The GIF comes from
  `assets/demo/record.sh`, a vhs tape played against the e2e fake agent on isolated tmux
  servers, so it can be re-recorded; `assets/demo/menubar.sh` captures the menu bar item and
  its open menu from the same scene (`FLOK_BAR_SHOT` makes the bar open its menu and report the
  frames).
- `SECURITY.md` (private vulnerability reporting), `CONTRIBUTING.md`, a bug report form and a
  Dependabot configuration for Go modules and GitHub Actions.

## 0.4.4 (2026-09-22)

- Menu bar: the version row opens `CHANGELOG.md` on GitHub (all releases newest first, so it
  also serves HEAD builds) instead of the running version's release page, and a new
  "GitHub repository" row below it opens the source. Both rows carry an icon, the flok mark
  and GitHub's, drawn into the row title because macOS 27 does not show menu item images.

## 0.4.3 (2026-09-18)

- A working Claude no longer drops to idle for a moment in the middle of a turn. Claude Code's
  screen spinner also draws `✳`, a frame the bundled rules did not know, so three unlucky
  captures in a row read as a bare prompt box and ended the state until the next hook event.
  The bundled Claude manifest is herdr's 2026.09.11.1, which knows the glyph, and a screen-idle
  override now needs twice the samples while Claude's own registry still reports the session
  busy.

## 0.4.2 (2026-09-17)

- `flok doctor`'s double-configuration warning now checks that `~/.tmux.conf` really sources
  `~/.config/tmux/tmux.conf` unconditionally; a shim guarded by `if-shell` or `%if` (the README
  shows one) no longer trips it. tmux's `config_files` lists both files either way.

## 0.4.1 (2026-09-17)

- `flok up` no longer pre-empts a tmux-continuum restore. It used to start the inner server
  with a session named `main`; when the save file also had a `main` session, tmux-resurrect
  found its first pane already taken and restored neither that pane's directory nor its agent.
  The bootstrap session is now called `~flok` (tmux resolves an unknown session target by
  prefix, so the name must not start like any saved session) and is dropped once the restore
  is over, or renamed to `[inner] session` (default `main`) when nothing was restored.
- `flok resurrect save` takes Claude Code session IDs from `claude agents --json` first and from
  hook records second, so a pane whose hooks never fired (installed after the session started,
  or calling a binary that no longer exists) is still restored exactly.
- `flok doctor` fails when the installed Claude Code or Copilot hooks call a flok binary that
  does not exist; such hooks fail silently on every event. It also warns when tmux loaded both
  `~/.tmux.conf` and `~/.config/tmux/tmux.conf`: plugins initialise twice, and tmux-continuum
  then runs two tmux-resurrect restores that type every restored command twice.
- Menu bar: the working spinner turns at the sidebar's pace (`[sidebar] spinner_ms`, 4 fps)
  unless `[bar] animate_ms` is set; it used to be fixed at 2 fps.

## 0.4.0 (2026-09-17)

- Optional tmux-resurrect integration restores hook-backed Claude Code and Copilot CLI panes to
  their exact conversations (`flok install --tmux-resurrect`); panes without an exact session ID
  restore as shells rather than guessing.
- Copilot CLI sounds now play only when a permission prompt is actually shown, not for
  auto-approved tool calls.
- Stale hook records are removed when an agent pane is reused, preventing duplicate sidebar rows
  and navigation to an unrelated or empty pane.

## 0.3.6 (2026-09-15)

- Light terminals get a light palette (Dracula's Alucard): `flok up` asks the terminal for its
  background and the sidebar, keybinds popup and pane border follow (`[theme] mode = auto | dark
  | light`, colours under `[theme.light]`). `flok theme` shows what was detected;
  `flok theme light|dark` switches a running sidebar at once.
- Sidebar: the `[flok]` wordmark on top of the wide layout, and `⌈⩓⌉` over a separator on the
  rail (`[sidebar] brand`, colour `[theme] brand`); a short pane drops it before losing a row.

## 0.3.5 (2026-09-14)

- Menu bar: a "flok <version>" row at the bottom of the menu opens these release notes on
  GitHub.
- Release notes live in CHANGELOG.md and are published as the GitHub release notes; all earlier
  releases were given theirs.

## 0.3.4 (2026-09-14)

- Menu bar icon is tinted by state: teal while an agent works, orange while one waits on you,
  the plain menu bar colour at rest, with a darker teal on a light menu bar.
- The rotating glyph stays in the menu bar colour; colour is reserved for the icon and the badge.

## 0.3.3 (2026-09-14)

- Waiting icon is a solid inversion of the mark (filled tile, chevron and cursor knocked out)
  and blinks about once a second while something waits and the terminal is unfocused
  (`[bar] blink`).
- Outline icon widened to the tile's footprint; the cursor reads as a bar in both states.

## 0.3.2 (2026-09-14)

- Menu bar: coloured spinner and badge (`[bar] color`); the icon is drawn at 18 pt
  (`[bar] icon_size`).
- Fixed: `flok up` could not restart a menu bar that had died while a session was attached.

## 0.3.1 (2026-09-14)

- New brand: the S3 mark (a terminal bracket holding a chevron and a cursor) as the menu bar
  icon, brand assets under `assets/brand`, README hero.
- `flok doctor` and `flok version` on a terminal print the ASCII lockup.

## 0.3.0 (2026-09-14)

- Linux is a first-class platform for the terminal sidebar: tmux 3.4's escaped list output is
  parsed, sound players are detected (mpv, ffplay, pw-play, paplay, play) or set with
  `[sounds] command`.
- tmux 2.7 (RHEL 8) and 3.2a (RHEL 9) are supported: the outer config is rendered per version,
  the keybinds help falls back to a bare popup or a window, `flok doctor` lists what a version
  lacks. CI runs the end-to-end suites on macOS, Ubuntu, Rocky 8 and Rocky 9.
- Terminal bell: `[sounds] bell = auto | always | never`; with no sound player the bell rings
  the local terminal, also over ssh.
- Bundled sounds are WAV (PulseAudio players cannot decode mp3 on RHEL 9).
- Prebuilt Linux tarballs (amd64, arm64, with checksums) are attached to every release; README
  gained a Linux install recipe and a tmux version table.
- The sidebar re-pins its width itself on tmux versions without the `window-resized` hook.

## 0.2.4 (2026-09-12)

- The spinner keeps running when the terminal window loses focus; idle mode applies only while
  the sidebar is hidden.
- A turn that ends without a Stop hook (Esc, usage limit, error) is cleared by three idle
  screen samples as well as by Claude's registry, so the sidebar catches up in seconds rather
  than tens of seconds.

## 0.2.3 (2026-09-12)

- Sidebar: only the 1 s tick spawns tmux; screen results, registry samples and hook changes
  re-merge cached data. Idle mode (`[sidebar] idle_poll_ms`) slows polling while hidden.

## 0.2.2 (2026-09-12)

- CPU: the menu bar redraws only on change and animates at 2 fps (`[bar] animate_ms`); the
  sidebar renders at 15 fps (`[sidebar] fps`), batches screen captures, takes focus from tmux
  focus events and polls Claude's registry only while it can use the answer.
- A Stop with background subagents still running shows as working ("waiting"), not done.

## 0.2.1 (2026-09-12)

- Menu bar: "Edit config…" and "Reload sidebar" items; `flok edit-config`.

## 0.2.0 (2026-09-12)

- flok-bar, the macOS menu bar companion (`[bar] enabled`): animated title, attention badge,
  agent dropdown, click to return to an agent (AeroSpace or AppleScript focus).
- Sidebar width is pinned across window resizes; a default config is written on install;
  fallback corrections are persisted, so states no longer flap; `claude` is found without PATH.
- CI for flok and the tap; README rewritten for a public audience.

## 0.1.2 (2026-09-12)

- Prefix chords typed while the sidebar has focus are replayed into the work pane; `prefix g`
  toggles focus; the rail shows a focus cue.
- `flok up` exits 0 after a deliberate detach or `flok down`.
- A pane title never clears a hook-reported working state.

## 0.1.1 (2026-09-11)

- The rail shows the keyboard cursor; hotkeys park it.

## 0.1.0 (2026-09-11)

- First release: a herdr-style sidebar for tmux with sessions on top and agents below, driven
  by Claude Code and Copilot CLI hooks with title, registry and screen-rule fallbacks; sounds
  when an agent needs input or finishes unseen; compact rail, hide, `prefix ?` keybinds help;
  Homebrew tap `w4jnl/tap`.
