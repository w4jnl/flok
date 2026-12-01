# flok in the browser, served by the relay

> **Status: parked on 2026-12-01.** Nothing is built. This is a proposal kept for a later
> decision. Before picking it up, read it against the relay as it is then: the line references
> below are to the code of 0.14.1.

## Context

The question was what it would take to build a web interface for flok that lives in the relay, whether
it should be the full Mac interface or the phone's, how to use a big screen well, how access is
controlled (tenants), and to say so if it is not worth it.

What exists (research, 2026-12-01):

- The relay already has the whole client API the phone uses (`internal/relay/relay.go:235-260`):
  `/api/ws` live stream (`instances`, `instance`, `event`, `screen`, `feed`, `ack` out;
  `subscribe`, `answer`, `seen` in), `POST /api/answer` (text, keys, files ≤ 6 × 4 MB, forms),
  `/api/seen`, `/api/screen`, `/api/enroll/code` + `approve`. `app/API.md` is the
  platform-neutral contract.
- The snapshot each instance sends already holds hosts, sessions (with rollup), agents (state,
  reason, form, tool, detail, unseen, since) and focus (`internal/snapshot/snapshot.go:24-81`).
  The iOS app decodes sessions and hosts but only groups by instance; a sidebar-shaped tree is
  possible without any wire change.
- Screens are plain text rows from `capture-pane -p` (no colour, no scrollback), once a second
  while someone watches; feeds are the parsed transcript (`internal/feed`).
- Blockers for a browser: the relay reads its token only from the `Authorization` header
  (`bearer`, `relay.go:269`), which a browser WebSocket cannot set; it serves no HTML; all
  `websocket.Accept` calls skip the Origin check (`InsecureSkipVerify`, `relay.go:406,433,1200`),
  which becomes unsafe the moment a cookie can sign in; there is no CSP.
- Multitenancy exists: a tenant is the set of floks and phones that see each other; every
  fan-out, list and subscription is per tenant (`relay/tenants.go`). Phones hold their own key,
  hashed in `phones.json`, with no roles (`relay/phones.go:23`); pairing is an 8-character code,
  5 minutes, once, throttled per IP (`phones.go:259`, `pairlimit.go`).

## Verdict

Worth it at the right scope; not worth it as the full Mac interface.

- **Not the Mac interface.** The sidebar's power is driving tmux: switching panes, launching
  sessions, hosts, keep-awake. None of that crosses the wire, and a browser terminal (xterm.js
  on a live tmux stream) would turn the relay into remote shell access to every Mac in the
  tenant. That is a different security posture and several times the work.
- **The phone's abilities, laid out for a desk.** Watch, read, answer, approve, files, forms:
  everything the API already does. The win from the big screen is seeing many agents at once and
  the feed and screen side by side, which the phone cannot do.
- **Size:** about 2,000–2,500 lines of JavaScript and CSS for the client, 500–700 lines of Go in
  the relay (sign-in, cookie sessions, static files, headers), plus tests and docs. No change to
  the Mac side or the wire for phase 1.
- **When it is not worth it:** if you are nearly always at the Mac that runs flok or carry the
  iPad. Then the cheaper win is an iPad layout for the existing app (split view: tree on the
  left, agent on the right, two agents side by side), roughly a third of the effort. The web
  client pays off for computers that do not run flok (a work laptop, a borrowed machine) and for a
  wall of agents on a large monitor.

## What it looks like

One page, three columns on a wide screen, collapsing to the phone's list → agent on a narrow one.

- **Left, the tree** (like the Mac sidebar): instance → host → session → agents, each with the
  brand state glyph and colour, unseen count and time in state; the session's rollup on its row;
  instances offline or off dimmed with "since …". Filter: All / Needs you / Active. Keys: `j`/`k`
  move, `Enter` opens, `1`–`9` jump.
- **Middle, the agent** (or a grid of 2 or 4 agents, pinned from the tree with a click):
  feed and live screen side by side when there is room, else a switch like the app's
  `AgentPane`. The screen is a monospaced block that follows the bottom; wrap and font size
  controls. A question form renders inline (the app's `FormDraft` logic, ported).
- **Bottom of each agent, the reply bar:** the key bar (`1 2 3 y n ↵ esc ↑ ↓ ⇥ ⌫`, plus
  `Home End PgUp PgDn`, which the allowlist has and the phone does not show), a multi-line
  field (Enter sends, Shift+Enter a new line), files by drag and drop or paste (the browser
  clipboard reads images directly), Approve / Deny / Interrupt (asks first).
- **Attention while the tab is open:** the tab title and favicon carry the count of agents
  waiting; an optional desktop notification and sound through the Notification API while the tab
  is open. No Web Push in phase 1 (that is a second push service on the relay, VAPID keys and
  per-browser prefs).
- **Header:** relay and tenant name, connection state, the signed-in browser's name, Sign out.

## Access control

The browser becomes a client of a tenant exactly like a phone, with tighter defaults.

1. **Signing in, phase 1:** open `https://<relay>/`, type the pairing code from
   `flok phone pair` on any linked Mac (the code screen already shows it under the QR). The page
   calls a new `POST /api/web/login {code, name}`, which redeems the code through the same path
   as `/api/pair` (same throttle, same tenant rules) and records a client of kind `web`.
2. **Signing in, phase 2:** from the phone. The app gets "Sign in a browser": the relay mints a
   code for the phone's tenant (`POST /api/pair/code`, device auth), the phone shows it, the
   browser types it. Or the other way round, the device flow `flok link join` already uses: the
   browser shows a code and the phone approves it in `ApproveView`.
3. **The credential:** never in JavaScript. The relay sets a `__Host-flok` cookie: `Secure`,
   `HttpOnly`, `SameSite=Strict`, `Path=/`. Its value is a random session key; the relay keeps
   its SHA-256 in the record like a phone key. `withDevice` accepts the cookie as well as the
   bearer header.
4. **Cross-site defence:** with a cookie in play, `/api/ws` gets `OriginPatterns` set to the
   relay's own host (no `InsecureSkipVerify` for that route when signed in by cookie), and every
   state-changing request signed in by cookie must carry an `Origin` equal to the relay's own.
   The page is served with a strict CSP (`default-src 'self'; connect-src 'self';
   img-src 'self' blob: data:; frame-ancestors 'none'`), `Referrer-Policy: no-referrer`.
5. **Lifetime:** a web session ends after 30 days unused or 90 days in all (configurable), unlike
   a phone key. "Sign out" deletes it on the relay. `flok phone list` shows it with its kind and
   last use; `flok phone forget <id>` ends it and closes its sockets with the existing
   `CloseForgotten`.
6. **What a browser may do:** read and answer its tenant's agents, mark seen. Not by default:
   approve a new flok into the tenant (`/api/enroll/approve`), the one action that widens who
   sees the tenant; that stays with phones and floks. Devices and push prefs do not apply.
7. **Tenants as users:** someone else gets their own tenant (`flok tenant approve`), and their
   browsers see only it. No accounts or passwords are added; the tenant is the boundary, the
   code proves you can reach one of its floks or phones.
8. **Optional later:** a passkey (WebAuthn) as a second step on a new browser, the web twin of the
   app's Face ID lock. Not in phase 1.

## How it is built

- **No Node toolchain.** The client is plain ES modules with Preact and htm, vendored once into
  the repo (about 15 KB, pinned versions, licence headers kept), no bundler, no CDN at runtime so
  the CSP can stay `'self'`. Markdown for the feed through a port of `FeedMarkdown` (123 lines of
  Swift) rather than a library.
- **Embedded in the relay:** `internal/relay/web/` with `//go:embed`, served at `/` with cache
  headers keyed on a content hash. The scratch Docker image, compose file and Traefik router stay
  as they are (the router already sends every path to the relay).
- **Off by default:** `[web] enabled = true` in the relay config (plus the session lifetimes), so
  an existing relay gains no public page until asked.

### Relay changes (Go)

- `internal/relay/relay.go`: routes `GET /` (static), `POST /api/web/login`, `POST /api/web/logout`,
  `GET /api/web/me`; `withDevice` also reads the cookie (`bearer` stays for the app); Origin check
  for cookie callers; security headers on the page; `apiCaller` gains `kind`; refuse
  `enroll/approve` for `web`. A ping on `/api/ws` every 30 s (the relay never pings today, and
  browser sockets behind proxies idle out).
- `internal/relay/phones.go`: `phone` gains `Kind` (`""` = phone, `web`) and `Expires`; `byToken`
  honours expiry and slides `LastSeen`; `mintToken` reused. `wire.PhoneInfo` gains `Kind` so
  `flok phone list` shows it (`internal/cli/phone.go`).
- `internal/relay/web/*`: `index.html`, `app.js` (state, socket, reconnect with backoff,
  resubscribe, the frame handling the app's `Relay.swift` does), `wire.js` (types from
  `Shared/Wire.swift`, JSDoc), `tree.js`, `agent.js` (feed, screen, reply bar, form), `markdown.js`,
  `style.css` (brand colours from `assets/icons`, light and dark), `vendor/preact`, `vendor/htm`.
- Config: `internal/relay` config struct and `deploy/relay/relay.example.toml` gain `[web]`.

### Phases

1. **Phase 1, usable on its own:** sign in with a pairing code, the tree, one agent at a time with
   feed and screen side by side, reply bar with keys, text, files and forms, tab title and
   favicon, sign out, `flok phone list|forget` for browsers. The first thing to build, and
   usable without the later phases.
2. **Phase 2:** the grid (2 or 4 agents pinned), keyboard navigation, desktop notifications while
   open, sign in from the phone.
3. **Phase 3, only if wanted:** coloured screens (`capture-pane -e` on the Mac behind a new
   feature, ANSI to spans in the client), scrollback on demand, passkeys, Web Push.

## Not doing

A terminal in the browser, tmux control from the web (focus, launching, keep-awake, hosts),
accounts with passwords, or a separate web server: each would widen what a stolen session can do
or add an operational piece the relay does not need.

## Verification

- `go test ./internal/relay/...`: login redeems a code once and sets the cookie with the right
  attributes; a cookie works on `/api/instances` and `/api/ws`; a foreign `Origin` is refused on
  both; expiry and forget end the session and close its socket; a `web` caller cannot
  `enroll/approve`; the bearer path for the app is unchanged; static files and headers served.
- m11 (`scripts/e2e/m11.sh`): `flok phone pair` → `curl` login with the code → cookie → answer a
  local and a beta agent through `/api/answer` with the cookie, then `flok phone forget` and a 401.
- By hand: `make relay`, run it with `[web] enabled`, open it in Safari and Chrome on the Mac,
  sign in with a code, watch an agent, answer, attach a file, sign out; check the CSP in the
  console (no violations) and that the iOS app still works against the same relay.
- Docs: `docs/phone.md` gains a "In a browser" section (or a new `docs/web.md`), `app/API.md` the
  cookie sign-in, `deploy/relay/README.md` the `[web]` switch, CHANGELOG, CLAUDE.md one paragraph.
- Release: the relay image changes, so a release needs a Portainer pull of the new image.
