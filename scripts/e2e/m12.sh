#!/usr/bin/env bash
# m12: the session log: `flok log` from a transcript, across a /clear, in a popup over the work
# pane (prefix v, v in the sidebar), and for an agent on a remote host.
. "$(dirname "$0")/lib.sh"

say() { # file id origin text
  printf '{"type":"user","uuid":"%s","timestamp":"2027-01-01T09:00:0%s.000Z","origin":{"kind":"%s"},"message":{"role":"user","content":"%s"}}\n' "$2" "${2#?}" "$3" "$4" >> "$1"; }
reply() { # file id text
  printf '{"type":"assistant","uuid":"%s","timestamp":"2027-01-01T09:00:0%s.000Z","message":{"role":"assistant","content":[{"type":"text","text":"%s"}]}}\n' "$2" "${2#?}" "$3" >> "$1"; }
start() { printf '{"hook_event_name":"SessionStart","source":"%s","session_id":"%s","cwd":"%s","transcript_path":"%s/%s.jsonl"}' "$1" "$2" "$R" "$T" "$2"; }

# --- text and JSON ------------------------------------------------------------------------------
expect "a pane the hooks have not seen: a reason" 'hooks have not seen an agent' "$("$BIN" log --print "$AGENT")"
say "$T/lg1.jsonl" p1 human "fix the login"
printf '{"type":"assistant","uuid":"t2","timestamp":"2027-01-01T09:00:02.000Z","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/a/login.go"}}]}}\n' >> "$T/lg1.jsonl"
reply "$T/lg1.jsonl" a3 '**Fixed**: the cookie was dropped.\n\nMore detail here.'
hook claude "$(start startup lg1)"
out=$("$BIN" log --print "$AGENT")
expect "the prompt with its time" '^[0-9]{2}:00  fix the login$' "$out"
expect "the answer in a line" '^ +Fixed: the cookie was dropped\.$' "$out"
hook claude '{"hook_event_name":"SessionEnd","reason":"clear","session_id":"lg1","transcript_path":"'"$T"'/lg1.jsonl"}'
say "$T/lg2.jsonl" p4 human "now the docs"
hook claude "$(start clear lg2)"
hook claude '{"hook_event_name":"UserPromptSubmit","session_id":"lg2"}'
out=$("$BIN" log --print "$AGENT" | tr '\n' ' ')
expect "the log goes on across a /clear, with a word about it" 'fix the login.*-- cleared [0-9:]+ --.*now the docs +\(working\)' "$out"
expect "--json pages" '"more":true' "$("$BIN" log --json -n 1 "$AGENT")"
rc=0; "$BIN" log --what >/dev/null 2>&1 || rc=$?
expect "a usage error exits 2" '^2$' "$rc"

# --- the popup, seen by a terminal of its own ---------------------------------------------------
TTYS=e2e-ttys
seen() { tmux -L "$TTYS" capture-pane -p -t t; }
tmux -L "$TTYS" -f /dev/null new-session -d -s t -x 160 -y 45 "tmux -L e2e-outer attach-session -t flok"
tmux -L "$TTYS" resize-window -t t -x 160 -y 45 2>/dev/null || true   # tmux 3.2a starts it at 80x24 all the same
expect_soon "a terminal shows flok" 'sessions' seen
expect "prefix v is bound" 'prefix +v +run-shell -b "?.*log --open' "$(IN list-keys -T prefix)"
if tmux_at_least 3 2; then shown() { seen; }; else shown() { OUT capture-pane -p -t flok-log 2>/dev/null; }; fi
tmux -L "$TTYS" send-keys -t t C-b v   # Beta is in front, a shell
expect_soon "without an agent in front the key says so" 'flok: no agent in this pane' seen
"$BIN" goto "$AGENT" --no-focus   # no window to raise: a CI machine refuses it
expect_soon "the sidebar sees the agent in front" "^$AGENT\$" json "$SNAP" "s['focus']['pane_id']"
tmux -L "$TTYS" send-keys -t t C-b v
expect_soon "the log opens over the work pane" 'now the docs' shown
expect_soon "… with the divider of the /clear and the work going on" 'working [0-9]+' shown
if tmux_at_least 3 3; then
  expect "… on the terminal's own background, not tmux's popup grey" '^0$' "$(tmux -L "$TTYS" capture-pane -e -p -t t | grep 'all keys' | grep -cE '[[;]48;[25];' || true)"
fi
expect "… and the sidebar still beside it" 'sessions' "$(seen)"
press() { if tmux_at_least 3 2; then tmux -L "$TTYS" send-keys -t t "$@"; else OUT send-keys -t flok-log "$@"; fi; }
press '?'
expect_soon "? explains the keys and signs" 'another agent sent it' shown
press Escape
expect_soon "… and Esc is back at the list" 'enter open' shown
press k Enter
expect_soon "Enter shows the turn in full" 'More detail here' shown
expect "… its tools in one line" '1 tool: 1 Read' "$(shown)"
press Escape
expect_soon "Esc goes back to the list" 'enter open' shown
press Escape
gone() { shown | grep -cE 'enter open|└|╰' || true; }   # its frame too: tmux opens no popup over one that is still closing
expect_soon "Esc closes it" '^0$' gone
OUT send-keys -t "$SIDEBAR" Tab v   # from the sessions to the agents panel
expect_soon "v on the agent row opens the same" 'now the docs' shown
press q
expect_soon "q closes it" '^0$' gone
expect "the agent's pane got none of the keys" '^0$' "$(IN capture-pane -p -t "$AGENT" | grep -c '^k' || true)"

# --- an agent on a host: read there, drawn here -------------------------------------------------
fake_ssh_setup
fake_host beta
"$BIN" host add beta beta >/dev/null
wait_hosts "beta=connected" 25 || true
say "$T/lgb.jsonl" p1 human "hello from beta"
rhook beta claude "$(start startup lgb)"
BPANE=$(eval 'echo $HOST_beta_PANE')
expect "the log of beta's agent" 'hello from beta' "$("$BIN" log --print "beta:$BPANE")"
touch "$T/down-beta"
expect "a host that is away: its reason" 'beta: .*Connection refused' "$("$BIN" log --print "beta:$BPANE" 2>&1 || true)"
rm -f "$T/down-beta"
kill_server "$TTYS"
finish
