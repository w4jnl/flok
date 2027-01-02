# flok on your phone

[‹ README](../README.md)

```
 home  flok ──┐                                   ┌── the app (iOS): every instance, answer, screen
              ├── wss (outbound, via HTTPS_PROXY) ──► flok-relay ◄── HTTPS / wss (device token)
office flok ──┘      [link] url, token            │  behind your reverse proxy
                                                  └── APNs ──► pushes with Approve / Deny
```

`flok-relay` is a small service you run (one static binary, a container behind Traefik, Caddy
or nginx; see [`deploy/relay`](../deploy/relay)). Every flok instance you want on the phone dials
out to it over a WebSocket with `[link] url` and `token`, so a Mac behind the office firewall
or a home NAT needs nothing opened: outbound HTTPS is enough, and `HTTPS_PROXY` is honoured.
The instance streams what the sidebar publishes anyway (the same view the menu bar reads,
remote hosts included), the user-facing transitions, and, while the phone looks at a pane,
its screen and its feed (the session read from the agent's transcript: prompts, answers and
one line per tool, never a tool's input or output but the pictures the agent sent you). Back come four things, nothing else: an **answer** (text, a few named keys and
perhaps some files for an agent pane: a short line is typed with `send-keys`, a long or
multi-line text pasted through a tmux buffer as one bracketed paste, files saved under the
state dir in `attach/` and typed as their paths, which the agent reads; the keys are an
allowlist, text is at most 8000 printable characters, at most six files of 4 MB, images or
PDFs, only agent panes qualify, every command lands in `events.log` by size and file name,
never the text), a **seen** mark, a **subscription** to a pane (its screen and feed), and a question for an
agent's **session log** or a **picture** the agent sent, answered from its transcript. Agents on the
instance's remote hosts are answered the same way, through the main instance (full mode: the
host's `flok serve` types it, with its own check, and keeps the files in its own state dir;
plain mode: `send-keys` over ssh, the files streamed into `~/.local/state/flok/attach` there).

## Setting it up

1. Run the relay: [`deploy/relay`](../deploy/relay) has the image (`ghcr.io/w4jnl/flok-relay`,
   amd64 and arm64), a compose stack for Portainer with Traefik labels and the example configs.
   `flok-relay token` makes one **admin token** for the flok you manage the relay from (that
   flok keeps it with `flok link admin`, or in its `[link] admin`, and it lets it let others
   in, below); every flok joins by a code and every phone pairs (step 4), so neither needs a
   token in the relay's config (`instance_tokens` stay as a static alternative). Pushes need an APNs
   key from your Apple developer account (`FLOK_RELAY_APNS_*`); without one the relay runs and
   the app works, only nothing is pushed.
2. Link your first flok with the admin token (an admin token links like an instance token):
   ```toml
   [link]
   name = "home"                          # how the phone names this flok
   url = "https://flok.example.net"
   token = "…"                            # the admin token, or one of the relay's instance tokens
   admin = "…"                            # the admin token: this flok manages the tenants (flok tenant)
   # pin = "sha256:…"                     # behind a proxy that reads HTTPS: flok-relay pin
   ```
   then `flok reload`; `flok doctor` and `flok link status` say whether it connected. A
   config.toml you keep in git or share between machines need not hold the token: leave
   `token` and `admin` out and hand the admin token to `flok link admin`, which reads it from
   the terminal without echo, or from stdin (`op read op://… | flok link admin`), never from
   the command line, keeps it in the state dir (`link-admin`, mode 0600), where it wins over
   `[link] admin`, and has the running sidebar link again with it; alone it links this flok
   like `[link] admin` alone, besides a join it rides along. `flok link admin --clear` removes
   it, `flok link leave` keeps it. Every further flok **joins** instead: `flok link join
   https://flok.example.net` there shows a code and its QR, you approve it from the phone app
   (scan it: Settings › *Link a computer*), from a linked flok (`flok link approve <code>`) or
   from the admin flok (`flok tenant approve <code> --tenant <name>`), the Mac shows who
   approved it and for which tenant, and Enter accepts: the relay hands it a key of its own,
   kept in the state dir (`link.json`), and no `[link]` section is needed there. `flok link
   list` shows the floks of your tenant, `flok link forget <name>` revokes one, `flok link
   leave` undoes a join.
3. The app: build [`app/ios`](../app/ios) with your Apple team (Xcode, `make ios-project`; the
   simulator needs no signing) and install it from Xcode or TestFlight (`make ios-testflight`).
4. Pair the phone: `flok phone pair` on a Mac that runs flok shows a code and its QR (in a tmux
   popup with `--open`, or `p` in the sidebar's servers panel). Scan it with the Camera app,
   which opens flok, or in the app's Pair sheet, or type the code and the relay's address there;
   then *Enable notifications* in the app's Settings. The code lasts five minutes and pairs one
   phone; the relay keeps the pairing (`phones.json` in its data dir) with a key of that phone's
   own, and the request travels over this flok's relay link, so it works through the encrypted
   tunnel too. `flok phone list` shows the phones, `flok phone forget <name>` revokes one: its
   key stops working, its pushes stop, and its app asks to pair again. The same phone paired
   again replaces its old pairing as soon as its push token registers. A static token from the
   relay's optional `device_tokens` still signs a phone in, under *Enter a device token instead*.

## What the phone shows

- **The list**: every instance with its agents in the sidebar's order, remote ones tagged with
  their host, the ones that need you counted; the filter in the corner narrows the list to
  *Needs you* (waiting or finished unseen), *Active* (working, waiting or paused) or both at
  once, in attention order, and remembers the choice.
- **An agent** opens on its **feed**: what you asked, what it wrote, as it wrote it (lists,
  headings, code and tables rendered), and one quiet line per tool it ran, `Ran Run the
  tests`, `Read notes.go`, `Edited model.go`, with nothing of the tools' input or output (a compaction
  is one line, `Context compacted`; the summary Claude writes itself stays out). It
  is the session as the claude.ai app would show it: readable on a phone, reflowed to its
  width, following the end while you are there. Your prompts carry their time, those another agent
  sent its name. It holds the newest 80 entries; when a long answer fills it, its oldest tool
  lines go before the prompts do. **Pictures the agent sends you** (Claude Code's own way to show a
  file, a screenshot for review) come as previews under their caption; a tap opens one on the full
  screen, to zoom, swipe to the next and share. The picture is read on the agent's machine when you
  look at it, made smaller for the phone, and kept nowhere on the way: the relay passes it on, the
  app holds it in memory. Only files the session says were sent can be asked for, and one that was
  removed or changed since says so. An older flok, on the agent's host too, or an older relay shows none.
  For the whole session there is the log (next).
  flok reads it from Claude Code's own transcript file on the Mac the agent runs on (the hook
  names it), so nothing is guessed from the terminal. The switch at the top shows
  the **log** or the **screen** instead, and the phone remembers the choice for that agent; Settings › Agent
  makes the screen the default for the rest. A Copilot agent, a pane without
  hooks and a plain-mode host have no feed: such an agent opens on its screen, without the switch.
- **The log**: every prompt of the session with its time, the agent's answer in a line or two
  under it, how long it took and how many tools it ran; the newest at the bottom, *Earlier
  prompts* at the top. Prompts from other agents carry their name, a `/clear` is a line and not
  an end. A tap opens the turn in full, the arrows there go to the one before or after. It is the
  [terminal's log](keys.md#the-session-log), read on the agent's machine while you look: the relay
  passes it on and keeps nothing. Needs a flok, a relay and an app that know it; the button is not
  there otherwise.
- **The screen**: its live terminal (the pane's text, refreshed while you look; a pinch zooms it,
  long lines wrap: prose at words, a divider cut to the width rather than folded, a table kept
  whole in a strip that scrolls sideways, the right edge of a box wider than the phone left
  out rather than dropped on a row of its own; the *Aa* menu or Settings switches to scrolling
  sideways instead, and the choice is kept). It follows the bottom while you are there; scroll
  up to read and it holds still as the screen changes under it, until you scroll back down or
  tap the arrow in the corner (iOS 18 and later; before it the screen keeps to the bottom).
  An agent that waits for a permission opens on its screen, with the whole command and its choices, or **Approve**
  and **Deny** above it; what you send answers the prompt you saw, and when that one is gone
  the Mac refuses it. Words sent to such an agent are asked about first, since the Enter after
  them would approve. What could not be sent stays in the field with the reason, one draft per
  agent, and *Not connected · last update 14:02* says when the picture is old.
  Below it a reply field, which grows to ten lines. Return sends; the button in the field's
  corner, there while you write, opens the text on the whole screen, where Return is a new line. While the agent works and
  nothing is written, the send button is a pulsing **Stop** (Esc, asked about first). **Keys** opens a row
  of raw keys (`1 2 3 y n ↵ esc ↑ ↓`; Ctrl-C is in the ⋯ menu); it opens by itself when the agent waits
  on something the app has no buttons for. A list the agent draws to pick from (a
  permission's choices, a plan to approve, `/model`, a folder to trust) comes as buttons with its own
  words; the Mac moves the marker to the one you tap and presses Enter only when the screen still
  shows that list. With an older flok a permission has Approve and Deny. When Claude Code suggests what
  to say next (the dim words in its empty prompt), they stand on a button over the field: a tap
  writes them there, to change or to send. When Claude Code asks with its question form (tabs, numbered
  options, checkboxes), a banner over the screen names the questions and **Answer** opens the
  same form natively: a section per question, rows to tick (several) or pick (one), a field
  for words of your own, Submit. The Mac presses your choices into the agent's own form key by
  key and reads the screen after each, so Claude gets what a keyboard would have typed; if the
  form on the screen does not follow (answered meanwhile, moved), the phone says what did not
  happen and the key row, which under such a screen offers the form's keys (digits, Space, the
  arrows, Enter, Esc), finishes it. A Mac whose flok is older than the form keeps the keys
  only, and the banner says so. Under the field a paperclip attaches photos or screenshots, up to six
  (shrunk on the phone; the agent gets them as files and reads them); while the clipboard
  holds a picture, the system's paste button stands beside it and attaches that one without
  iOS asking whether flok may paste; and a
  microphone (every button in this bar taps back through the phone's haptics, so a press is
  felt where it is hard to see): **tap it and talk**, tap again and the words are in the field (or sent, if you
  say so in Settings). Hold it to pick the language: the ones you ticked in Settings › Voice ›
  Languages, the code of the current one on the button (`NL`). On iOS 26 the recogniser runs on
  the phone (Apple's `SpeechTranscriber`, and for a language it lacks, Dutch or Slovak, the
  keyboard's dictation model; nothing leaves the phone), with your agents' names and the
  identifiers on the agent's screen as context, and Apple Intelligence tidies the text:
  punctuation, filler words out, `relay.go` spelled as code. Ticking a language costs nothing;
  iOS fetches its model once, at your first dictation in it, and keeps it for every app.
  Before iOS 26 it is Apple's speech recognition.
- **The share sheet**: *flok* is among the apps when you share screenshots, photos, a PDF,
  text or a link; pick the agent, add a few words, send.
- **Pushes**, one per agent that needs you, in plain words: the agent as the title,
  `home · api` under it, `● wants to run Bash`, `● wants to use Edit` or, when the tool is not
  known, `● needs a permission` (for a question, the question itself:
  `● needs you: Fruit: Which fruits do you like?`), flok's own sounds and a state tile.
  Permission prompts carry **Approve** (Enter on the highlighted choice) and **Deny** (Escape)
  for the Lock Screen, every other push **Reply…** (the system's text field with the keyboard's
  dictation, an Apple Watch dictates it too; typed into the agent, then Enter) and **Mute
  1 h**. A long press opens a card with the agent's
  screen as it is now, fetched from the relay rather than sent through Apple, and keys to answer
  from there. The badge counts what waits over every instance; an agent you answer or look at,
  on the Mac or on the phone, comes off the Lock Screen by itself.
- **A Live Activity** while agents work: the overview in the Dynamic Island and on the Lock
  Screen (how many work, wait and finished unseen, the most urgent first), ended after a quiet
  spell (the end is sent again until the phone confirms it, and the app ends a quiet overview
  itself when you open it, so a lost push never leaves a stale island); an agent's screen can
  follow that one agent there as well. A finished agent lights up the overview, with its sound,
  rather than adding a notification beside it.
- **Settings → Notifications**: per kind (permission, question, finished, failed) whether it
  pushes, its sound and whether it breaks through Focus, and the muted agents (an hour, until
  tomorrow morning, always). The relay holds these settings per phone and decides before every
  push.

## The relay and its API

The relay keeps the last snapshot of every instance for an instant first paint, tells the app
when an instance goes offline (or is switched off), and sends pushes through APNs with the
provider key of your developer account. It never originates a command. Its API (bearer device
token) is what the app speaks and what you can drive from a shell; [`app/API.md`](../app/API.md)
has all of it:

```
GET  /healthz                                       is it up (no token)
POST /api/pair     {"code","name"}                  a phone redeems the code from flok phone pair for its key (no token; once; 5 min)
POST /api/enroll   {"name","hostname","version"}    a flok asks to join (no key yet): a code to show, a secret to poll with
GET  /api/enroll/<id>, POST …/accept, DELETE …      the joining flok: where it stands (held up to 20 s), takes its key, withdraws
GET  /api/enroll/code/<code>, POST /api/enroll/approve   the phone: what waits with that code; let it into this phone's tenant
GET  /api/instances                                 every instance of this phone's tenant with its last snapshot
POST /api/answer   {"instance","pane","text","keys"}   type into an agent pane; waits for the instance's ack
POST /api/seen     {"instance","pane"}
GET  /api/screen?instance=…&pane=…                  one look at a pane's screen
POST /api/devices  {"token","name","sandbox"}       register a phone for pushes (DELETE /api/devices/<token>)
PUT  /api/devices/<token>/prefs | /activity         its notification settings, its Live Activity tokens
GET  /api/log?instance=…&pane=…                     a page of an agent's session log, or one turn in full
GET  /api/ws                                        the live stream: instances, instance, event, screen; subscribe / answer / seen in
```

`flok-relay tail -url https://flok.example.net -token … [-subscribe home:%12]` prints that
stream as JSON lines, which is the quickest way to see what the phone would. A flok's key comes
from joining (`flok link join`: the relay keeps it hashed in `instances.json`) or is one of the
tokens in the relay's config (`[link] token`); a phone's key comes from pairing (`flok phone
pair`, over the link: the relay mints the code, the phone redeems it at `/api/pair`), the relay
keeps it hashed in `phones.json`, and `flok phone list` / `forget` and `flok-relay phones`
manage the pairings. A static `device_tokens` entry still works for a shell.

### Tenants

A **tenant** is the set of floks and phones that see each other on one relay: a phone sees the
floks of its tenant and nothing else, pushes, the badge and the Dynamic Island count only them.
One relay serves many tenants, so a relay you run can serve a friend's floks and phone too
without either of you seeing the other's agents. Membership is held by the keys the relay
issues: a flok joins a tenant when a member approves its code (a paired phone of that tenant,
a flok linked into it, or the admin naming it), and a phone pairs into the tenant of the flok
that showed it the pairing code. The tokens in the relay's config (`instance_tokens`,
`admin_tokens`, `device_tokens`) link and sign in to the relay's own tenant, **default**, which
is where a relay from before tenants finds all its phones and devices after an upgrade: nothing
changes for them.

A flok that holds one of the relay's `admin_tokens` (kept by `flok link admin`, or in its
`[link] admin`) manages the tenants from
its terminal, whichever tenant it lives in and however it linked (its own key from a join, or a
token; an admin token in `[link] token`, or `[link] admin` alone, links it into the relay's own
tenant with the same powers, which is how the first flok on a fresh relay gets in):

```sh
flok tenant list                          # the tenants with their counts
flok tenant show jaro                     # one tenant's floks and phones
flok tenant approve AB7Q-K2MN --tenant x  # a waiting flok into a tenant, made when the name is new
flok tenant rename default jaro           # call a tenant something else, the relay's own one too
flok tenant remove x                      # everything of it: keys, links, pushes
```

It sees the directory only: tenant, flok and phone names, hostnames, when they were last seen;
never another tenant's agents, screens or events. `flok-relay tenants` and `flok-relay
instances` at the container list the same from the relay's files. The admin token travels
like the instance token: in a header on the plain link, inside the TLS tunnel on the encrypted
one. To move your own floks out of the default tenant, join from each with `flok link join`
and approve into the new tenant with `flok tenant approve`, then pair the phones again there
(a phone belongs to the tenant of the flok that showed its code); or keep them where they are
and rename the default.
`flok doctor` reports the link as the sidebar sees it (or probes the relay's `/healthz` when
the sidebar is not running), the footer says when the relay has been out of reach for half a
minute, and `snapshot.json` carries the link's state.

Both connections are compressed when both ends can: the link offers permessage-deflate and the
relay agrees, one deflate window for the whole connection, so a snapshot that changed by one
agent's tool costs a few dozen bytes instead of a few kilobytes, and a screen you watch on the
phone about a hundred bytes a second instead of ten kilobytes. The encrypted link (below)
compresses inside its TLS, after the token. The app's WebSocket asks for it by itself. An older
flok or relay sends the frames as they are; `flok link status` says `compressed` when it is.

## Switching the link off

`prefix U` (or `flok link`, or the menu bar's "Relay link" row) switches
the link off and on again. Off, nothing leaves the Mac for the relay: the link says goodbye and
closes, the phone shows the instance as *off* (not *offline*, which means out of reach), its
waiting agents leave the badge and the Lock Screen, and an answer from the phone is refused.
What happens meanwhile is not sent later; switched on, the link starts over with the current
view. It stays off across `flok reload` and `flok down`/`up` until you switch it on. The state
is one cell at the right end of the sidebar's `[flok]` line (and of the rail's mark), no word:

```
[flok]                  ⇄      connected (green)
[flok]                  ⇄      connecting (blinks grey and green)
[flok]                  ⇄      out of reach (orange) / refused (red; the footer says why)
[flok]                  –      switched off (grey)
```

`flok link status` says it in words, and `flok status` and `flok doctor` mention a link that is
off.

## Behind a proxy that reads HTTPS

An office proxy that inspects TLS (it signs with the
company's own root certificate) reads the plain link: agent names, screens, your answers and
the instance token. `[link] pin` closes that: the link then runs TLS 1.3 *inside* the
WebSocket, to the relay's own key (`flok-relay pin` prints its pin, `sha256:…`), and flok trusts
that key and nothing else, so a proxy that answers with a key of its own is refused instead of
read. The token travels only inside; the proxy sees an upgrade to `/link/tls` and binary
messages. The relay still reads everything (it is yours), so pushes, the badge and the Live
Activity work as before. `tunnel_only` on the relay refuses links without a pin. The tunnel is
not disguised as anything else: a proxy that blocks or flags data it cannot read will do so,
and asking for the relay's name to be exempt from inspection is then the straight route.

## The app

The app is [`app/ios`](../app/ios): SwiftUI, iOS 17 and later, two notification extensions (the
state tile, the card) and the Live Activity, built from `project.yml` with XcodeGen
(`make ios-project`, `ios-build`, `ios-test`). [`app/API.md`](../app/API.md) is the contract it
speaks, written for an Android app to follow.

### Locking the app

The phone's own lock covers the Lock Screen: Approve, Deny and Reply… on a push need the phone
unlocked, and previews follow the phone's Show Previews setting. What it does not cover is the
unlocked phone in someone else's hand, and the glance at the app switcher: flok shows agents'
screens and types into them. Settings › Privacy has an app lock for that, off by default:

- **Require Face ID** (Touch ID or the passcode, whatever the phone has; the passcode is always
  the fallback, so a missed scan never locks you out). Turning it on and off each ask once.
- **Lock after**: Immediately, 30 seconds, 1 minute (the default), 5, 15 minutes, 1 hour or
  24 hours away from the app, or **Until tomorrow**: once a day, again only when the date has
  changed. Within that time nothing is asked. Unlocking the phone itself with Face ID within
  that time counts too, up to five minutes, so a tap on a push right after unlocking the phone
  opens flok without a second glance.
- **Lock on launch**, on by default: a cold start always asks; off, a cold start measures the
  time from the last moment the app went to the background, so it is a return like any other.
- **Hide details until unlocked**: agent names, places and labels in the Live Activity, and the
  screen lines in the notification card, are redacted while the phone is locked. Independent of
  the lock, and no prompt of its own: the phone's Face ID on the Lock Screen resolves it.

While the lock is on, the app covers itself with the flok mark whenever it leaves the front (the
app switcher, Control Center, a call) and asks when it comes back after the grace; a link that
would act, a pairing QR or a Mac's join code, waits until the app is unlocked, while a tap on a
push navigates underneath. The relay keeps streaming behind the cover, so unlocking shows the
present. Nothing is asked for individual actions: the app is open to its owner or locked. What
it does not do: defend against someone who has the passcode, or change how the phone speaks to
the relay (its key keeps working; `flok phone forget` on a Mac revokes it). The notification
card's keys and the share sheet are governed by the phone's own lock only, as iOS does not let
an extension ask for Face ID.

## Messages without the app

```
sidebar ──federated view, every merge──► blocked / done / error transitions ──► POST [notify] url
                                                                                 (ntfy headers, or JSON)
```

The simplest form: a message, no app and no relay, and no way to answer.

With `[notify] url` set, the sidebar posts a short message whenever an agent turns blocked,
done or fails, on this machine or on any connected host: the title names the instance and the
agent (`home · api`, `home · beta/docs`), the line says what happened (`needs you: perm:Bash`,
`finished`, `failed`). The default format is [ntfy](https://ntfy.sh)'s (`Title`, `Priority`,
`Tags` headers and a text body), so a topic on ntfy.sh or on your own ntfy server, with the
ntfy app on the phone, is all it takes; `format = "json"` posts `{instance, host, agent, pane,
kind, reason, at}` for anything else. A `token` goes out as a bearer token. The same rules as
for sounds apply: nothing for the pane in front of you (a watched turn ends idle, not done), a
start announces nothing, a repeat within two seconds is dropped. The instance name is
`[link] name`, else the machine's short hostname. The post runs on its own goroutine with a
ten-second timeout and a bounded queue, so a dead endpoint costs nothing but a line in
`sidebar.log` (`FLOK_DEBUG=1`). `flok doctor` shows the endpoint.
