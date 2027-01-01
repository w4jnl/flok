# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What flok is

A herdr-like agent sidebar for tmux, written in Go (single binary, no cgo). It runs a tiny
**outer** tmux server (socket `flok`, prefix None, no status bar) with two panes: the Bubble Tea
sidebar on the left and a plain `tmux attach` to the user's normal **inner** server on the right.
The sidebar drives the inner client with `switch-client`; the user's tmux config is never edited. The README is the front page; `docs/` holds the detail (how it works, remote
hosts, the phone, session reports into nt, the menu bar, keys, `reference.md` with every
command and config key, troubleshooting, development, `architecture.md` for the inside). Both are
accurate; read them for user-facing behaviour, and keep them in step with a change.

## Commands

```sh
make build                 # go build -o bin/flok ./cmd/flok
make install               # build + copy to ~/.local/bin (PREFIX overridable)
make test                  # go test ./...
make vet                   # go vet ./...
go test ./internal/merge -run TestHookAuthorityAndSeen -v   # one test
go test ./internal/rules -run TestClaudeFixtures -v         # screen-rule fixtures
make e2e                   # headless end-to-end suites m1..m12 in order (scripts/e2e/run-all.sh); SUITES="m4 m7" for a subset
make relay                 # go build -o bin/flok-relay ./cmd/flok-relay (the phone relay, cgo-free)
scripts/e2e/m1.sh          # one suite (see below); never run two at once, they share the isolated servers
scripts/spike/m0-outer.sh check   # nested-outer passthrough checks on isolated servers
```

Go 1.27. CI runs gofmt, vet, staticcheck (macOS), the e2e sleep lint, the unit tests, a build and
the e2e suites on macOS and Linux, and the iPhone app's tests when the app or the wire changes.

Releases, only when asked: move the `## Unreleased` items of `CHANGELOG.md` under
`## <version> (YYYY-MM-DD)` (user-facing wording, newest first) and push; then
`scripts/release.sh <version>` bumps the README, waits for a green CI, tags, waits for the release
workflow to publish, and bumps the Homebrew tap (`$FLOK_TAP_DIR`, default `../homebrew-tap`) last.
It stops at the first failure and can be run again.

## Rules

Each one was paid for; the reasons are in [docs/architecture.md](docs/architecture.md).

**The hook**
- `flok hook` always exits 0, prints nothing and stays fast (m2 checks 80 ms): Copilot denies tools
  when a hook fails. A broken config.toml means the defaults, never an error.
- Nothing slow (git, network, nt) runs in the hook or under a lock the hook waits for.

**State**
- `internal/state/machine.go` and `internal/merge` stay pure: no files, no tmux. Change their
  semantics together and cover them in `machine_test.go` / `merge_test.go`.
- `Agent.Form` is set and cleared with `Reason`. `merge.Build` is not idempotent: once per sample.
- Snapshot, wire, proto and record fields are only ever added; a new ability is a feature flag in
  the hello, and an older end gets a message that names the update.

**tmux**
- Exec only, through `internal/tmux`; ids (`$5`, `@12`, `%17`) in targets, commands batched with `;`.
- The user's tmux config files are never edited, and what is changed in a running server (keys, one
  environment variable) is undone at the end.
- No tmux option, flag, hook or format without a gate in `tmux.Features`; never `-e VAR=val`.
- Only the 1 s tick spawns tmux in the sidebar; an unchanged poll skips the merge.
- By hand or in a script: `command tmux -L <own socket>`, never the default server. A shell alias
  (`tm`) once turned a test's kill-server on the user's sessions.

**Answers from the phone**
- Everything typed into a pane goes through `internal/answer` (allowlist, `Normalize`, `Check`): an
  answer never reaches another prompt than the one it was for, and a text never presses Enter on a
  permission prompt unasked. Logs name what was typed, never the text.

**Code**
- `internal/` is cgo-free; only `cmd/flok-bar` uses cgo. No new dependency without a reason.
- ssh argv is exec'd, never a shell; remote strings go through `tmux.ShellQuote`. Files are written
  to a temp file and renamed. No token on argv, in a log or in the docs.
- `internal/rules/manifests/*.toml` are verbatim from herdr (Apache-2.0): only the header is ours.
- Usage errors exit 2, failures 1. gofmt, `go vet` and staticcheck are clean.

**Tests**
- e2e: `expect_soon` for a transition, never `sleep` then `expect` (`scripts/e2e/lint.sh`; a real
  dwell is marked `# dwell`). Never two suites at once, never raw `kill-server` or `pkill -f`.
- `scripts/e2e/run-all.sh m4 m7` runs a subset (`make e2e SUITES="m4 m7"`).

**Docs and releases**
- User-facing behaviour, `docs/`, `app/API.md` and `CHANGELOG.md` (`## Unreleased`) change together.
- The version is never hardcoded in Go; `scripts/release.sh` bumps the README.

## Where things are

| Path | What |
|---|---|
| `cmd/flok`, `internal/cli` | the binary and its subcommands (`root.go`) |
| `internal/launcher` | the outer tmux server, the attach loops, runtime.json |
| `internal/ui` | the sidebar (Bubble Tea) |
| `internal/poller`, `merge`, `state`, `rules`, `claudereg` | the state pipeline |
| `internal/agent` | the shared model and the agent adapters |
| `internal/remote`, `hosts` | ssh hosts, `flok serve`, the keys on both ends |
| `internal/answer`, `link`, `feed`, `push` | the phone's answers, the link to the relay, the feed, ntfy |
| `internal/relay`, `cmd/flok-relay`, `deploy/relay` | the relay |
| `app/ios`, `app/API.md` | the iPhone and iPad app, and the contract it uses |
| `internal/sessionlog` | the turns behind `flok log` (read by `internal/feed`) |
| `internal/notes` | session reports into nt |
| `internal/bar`, `cmd/flok-bar` | the menu bar |
| `internal/install` | hooks and the starter tmux.conf |

Read the section of [docs/architecture.md](docs/architecture.md) for the part you change before
changing it.
