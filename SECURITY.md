# Security policy

flok is a terminal program on your own machine. By default it talks to nothing but your tmux
servers and the agents' hooks. Several parts that you switch on yourself do use the network, and one
of them, the relay for the phone, lets a remote device type into your agents. All of what follows is
in scope for a report.

## What is exposed

**On the machine, always.**

- `flok hook` is run by Claude Code and Copilot CLI with their payloads (prompts, tool names, file
  contents) on stdin.
- The sidebar reads the contents and titles of agent panes through tmux and draws them, and reads
  Claude Code's transcript files for the phone's feed.
- The state directory (`~/.local/state/flok`, 0700) holds what the hooks reported, the session
  journals, requests for the running sidebar and, when used, keys to the relay (`link.json`,
  `link-admin`, 0600). Whoever can write there can steer flok.
- `flok resurrect save` rewrites tmux-resurrect's save files; `flok install` edits Claude Code's
  settings and writes Copilot's hook file.

**The relay link** (`[link]`, `flok link join`; off by default). The sidebar opens one outbound
WebSocket to a relay you run. Over it go the names, states and working places of your agents, and,
for a pane somebody watches, its screen and the text of its session. Back come keystrokes, text, form
answers and files (images and PDF, saved in the state directory), which flok types into an agent's
pane. Whoever holds a paired phone, a linked flok's key or the relay itself can therefore read
your agents' screens and answer their permission prompts, which amounts to running commands as you.
`internal/answer` is the allowlist every answer passes. The relay (`internal/relay`, `flok-relay`)
faces the internet: its pairing and joining by code, its keys, the separation of its tenants, its
limits. It reads what it forwards; `[link] pin` keeps a proxy in between from reading it, not the
relay. Pushes, with the agent's name and what it asks, go through Apple's push service.

**Remote hosts** (`flok host …`; none by default). flok runs your `ssh` with your configuration and
keys, starts `flok serve` or tmux on the host and shows what comes back: a hostile host controls
that text. While connected, flok binds its keys in the host's tmux, and a key pressed there makes the
local flok run one of its own commands. `flok host install` copies a flok binary to the host, this
machine's own or one downloaded from GitHub's releases and checked against their `sha256sums.txt`.

**Other traffic**, each off until you set it: `[notify]` posts agent names and states to the URL you
give; `[notes]` hands a session's journal to the local `nt`. The menu bar companion opens two fixed
GitHub pages in the browser.

**The releases.** Tarballs are built by this repository's release workflow and carry a provenance
attestation from the first release after 0.14.3 on: `gh attestation verify <tarball> -R w4jnl/flok`.

## Supported versions

Only the latest release gets fixes. Update with `brew upgrade flok` or from the
[releases page](https://github.com/w4jnl/flok/releases); the relay's image and the floks on your hosts
are updated separately.

## Reporting a vulnerability

Use GitHub's private vulnerability reporting for this repository:
<https://github.com/w4jnl/flok/security/advisories/new>. Describe what an attacker needs to
control (a hook payload, pane text, a remote host, a paired phone, a position between flok and the
relay, a relay account) and what they gain. You will get an answer within a week; fixes ship as a
patch release with a note in `CHANGELOG.md`. Please do not open a public issue for something
exploitable before it is fixed.
