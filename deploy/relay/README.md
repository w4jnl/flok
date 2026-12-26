# flok-relay

The service between your flok instances and the phone. Instances dial out to it (nothing to
open at home or at the office), the app connects to it, pushes go through APNs. One static
binary, no database: the state is four small JSON files in the data volume (the phones
registered for pushes, the phones paired, the floks that joined by code, the tenants), keys
kept as hashes.

## Run it behind Traefik with Portainer

1. DNS: point `flok.example.net` at the host Traefik runs on.
2. Tokens: `flok-relay token` (or `openssl rand -hex 24`) once, as the **admin token** of the
   flok you manage the relay from: it links with it like any flok and lets the others in. Every
   other flok joins by a code (`flok link join` there, approved from the phone, from a linked
   flok or from the admin flok, below), and phones pair (`flok phone pair` on a linked flok
   shows a code and its QR); the relay keeps both in `instances.json` and `phones.json` on the
   data volume (`flok-relay instances | phones | tenants` list them, `flok link list | forget`
   and `flok phone list | forget` on a flok manage them). Static instance and device tokens
   are optional (floks that do not join; curl and scripts). Copy `stack.env.example` to
   `stack.env` and fill it in, with `FLOK_HOST` and the names of your Traefik network, HTTPS
   entrypoint and certificate resolver.
3. APNs (optional until the app exists): in the developer account, Keys → a key with the Apple
   Push Notifications service; download the `.p8`, note its key id and your team id. The key
   travels as one base64 line in `FLOK_RELAY_APNS_KEY_B64` (`base64 -i AuthKey_XXXX.p8 | tr -d
   '\n'`; Linux: `base64 -w0 …`), next to the key id, team id and the app's bundle id. Without
   it the relay runs without pushes (the app still works while open).
4. In Portainer: Stacks → Add stack → upload `compose.yml`, paste the variables from `stack.env`,
   deploy. The image is `ghcr.io/w4jnl/flok-relay:latest` (per release tag too, amd64 and
   arm64); `make relay-image` builds one locally when you would rather not pull.
5. Check: `curl https://flok.example.net/healthz` → `{"ok":true,…}`.

Without Portainer, `docker compose --env-file stack.env up -d` does the same; without Docker,
`flok-relay serve -config relay.toml` behind any reverse proxy that passes WebSockets through
(all of them do by default). Keep the relay on plain HTTP inside; TLS belongs to the proxy.

Wrong codes are slowed per address (an IPv6 address counts as its /64), and behind a proxy the
relay reads that address from `X-Real-IP`, else from the last entry of `X-Forwarded-For`. The proxy
must set `X-Real-IP` itself and overwrite what a client sends, as Traefik does (nginx:
`proxy_set_header X-Real-IP $remote_addr;`); passed through, anyone could pick an address per
guess. For the same reason nothing but the proxy should reach the relay's port.

## Connect an instance

The first flok, with the admin token, in that machine's `~/.config/flok/config.toml`:

```toml
[link]
name = "home"                          # how the phone names this flok (default: the hostname)
url = "https://flok.example.net"       # wss://…/link is implied
token = "<the admin token>"            # or one of the optional instance tokens
admin = "<the admin token>"            # this flok manages the tenants (flok tenant), however it links
```

`flok reload` (or the next `flok up`) connects. `flok doctor` says `link: connected to …`; the
footer says when the relay has been out of reach for half a minute. `HTTPS_PROXY` is honoured
for a machine that must go through a proxy.

Every other flok joins, with nothing in its config:

```sh
flok link join https://flok.example.net     # shows a code and its QR, waits
```

Approve it from the phone app (scan the QR: Settings › *Link a computer*, or the Camera app),
from a flok that is linked (`flok link approve AB7Q-K2MN`) or from the admin flok (`flok
tenant approve AB7Q-K2MN --tenant <name>`, which also makes a new tenant). The joining Mac
shows who approved it and for which tenant; Enter accepts and the relay hands it a key of its
own, kept in `~/.local/state/flok/link.json`, with the relay's pin, so the link is encrypted
from the start. `flok link list` shows the floks of a tenant, `flok link forget <name>` revokes
one, `flok link leave` undoes a join.

### Tenants

A tenant is the set of floks and phones that see each other: one relay can serve several
households or teams, each blind to the others. The tokens in the relay's config belong to its
own tenant, `default`; a relay from before tenants finds everything there after the upgrade.
The flok with an admin token (`flok link admin`, or `[link] admin`) manages them with `flok
tenant list | show | approve | rename | remove`, and sees only names, hostnames and times, never
another tenant's agents.

### Through a proxy that inspects HTTPS

A proxy with its own root certificate (common in offices) reads the plain link, token included.
Pin the relay's key and the link runs TLS inside the WebSocket, to that key only:

```sh
docker logs flok-relay 2>&1 | grep 'link pin'      # logged at every start, or:
docker exec flok-relay /flok-relay pin             # sha256:…
```

```toml
[link]
url = "https://flok.example.net"
token = "<its instance token>"
pin = "sha256:…"                       # the relay's key: the link goes to /link/tls, encrypted
```

The key is created at the first start in the data dir (`link-key.pem`, keep it with the
volume: a new key means a new pin for every instance). `flok doctor` then says `…/link/tls …,
encrypted to the pinned key, compressed`, the relay logs `instance office online (…, encrypted,
compressed)`. A pin
that does not match is refused with the pin that answered: a proxy replacing the key, or a
relay whose key changed. Once every instance has its pin, `tunnel_only = true`
(`FLOK_RELAY_TUNNEL_ONLY=1`) refuses the plain `/link`.

## See what the phone sees

```sh
flok-relay tail -url https://flok.example.net -token <device token>                # the live stream
flok-relay tail -url … -token … -subscribe home:%12                                # plus a pane's screen
flok-relay tail -url … -token … -answer home:%12 -text y -keys Enter               # type an answer, exit
curl -s -H "Authorization: Bearer <device token>" https://flok.example.net/api/instances | jq .
curl -s -H "Authorization: Bearer <device token>" -d '{"instance":"home","pane":"%12","keys":["Escape"]}' https://flok.example.net/api/answer
docker exec flok-relay /flok-relay phones                                          # the phones paired, from phones.json
docker exec flok-relay /flok-relay instances                                       # the floks that joined by code
docker exec flok-relay /flok-relay tenants                                         # the tenants with their counts
```

The device token here is a paired phone's key (the app got it from `POST /api/pair`; nothing
prints it again) or one of the optional static `device_tokens`.

## What it accepts, and what it never does

An answer is a text of at most 8000 printable characters (one line of up to 200 is typed as keys,
anything longer or with newlines is pasted as one bracketed paste), up to 8 named keys from `Enter
Escape Tab BTab Up Down Left Right Space BSpace Home End PageUp PageDown C-c`, and up to 6 images
or PDFs of 4 MB each, which the instance saves and types as their paths; or the choices for the
question form an agent shows. It goes only into a pane that the instance's own view lists as an
agent, and the instance refuses it when the prompt it was meant for is gone, or when a text and
its Enter would land on a permission prompt. The relay never originates a command and never runs
anything: an answer for an instance that is offline is refused, not kept for later. The relay logs
every answer, over HTTP or the app's stream, with its outcome; the instance logs every answer and
seen mark in `~/.local/state/flok/events.log` (what and where, never the text, both).

## Configuration reference

`relay.example.toml` lists the file keys; every one has an environment variable
(`FLOK_RELAY_LISTEN`, `FLOK_RELAY_DATA_DIR`, `FLOK_RELAY_ADMIN_TOKENS`,
`FLOK_RELAY_INSTANCE_TOKENS`, `FLOK_RELAY_DEVICE_TOKENS`, `FLOK_RELAY_APNS_KEY_FILE`, or `FLOK_RELAY_APNS_KEY_B64` with the
`.p8` base64-encoded, or `FLOK_RELAY_APNS_KEY` with the PEM itself, `FLOK_RELAY_APNS_KEY_ID`,
`FLOK_RELAY_APNS_TEAM_ID`, `FLOK_RELAY_APNS_TOPIC`, `FLOK_RELAY_TUNNEL_ONLY`), which wins over
the file. There is no sandbox switch: the app registers its token with `sandbox: true` when it
is a build installed from Xcode, and the relay pushes each phone through the service its token
belongs to, so development and TestFlight builds share one relay (a leftover
`FLOK_RELAY_APNS_SANDBOX` is ignored with a log line). Logs go to stdout: instances coming and
going, every answer, every push.
