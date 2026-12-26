#!/usr/bin/env bash
# M1: read-only sidebar driven by pane titles.
source "$(dirname "$0")/lib.sh"

snap=$(capture)
echo "--- sidebar (idle) ---"; printf '%s\n' "$snap" | grep -v '^ *$' | head -8
expect "brand wordmark on top"     '^\[flok\]'             "$snap"
expect "spaces header"            '^sessions'              "$snap"
expect "both sessions listed"     "Alpha.*${REPO_BRANCH:0:6}"  "$snap"   # long branch names are truncated with …
expect "second session listed"    'Beta'                 "$snap"
expect "agents header"            '^agents'              "$snap"
expect "fake claude agent idle (~ = no hooks)" "○ ~$PROJ *$" "$snap"
expect "second line: kind · title"     'claude · fake-agent' "$snap"
expect "no shell pane listed as agent" '^0$' "$(printf '%s\n' "$snap" | grep -c 'zsh\|bash' || true)"

IN select-pane -t "$AGENT" -T "◑ fake-agent"
expect_soon "working spinner + elapsed" "[◐◓◑◒] ~$PROJ +0:0[0-9]" capture
expect_soon "space rollup working"      '[◐◓◑◒] Alpha' capture

IN select-pane -t "$AGENT" -T "✳ fake-agent"
expect_soon "done with unseen count"    "✓ ~$PROJ +done · 1" capture
expect_soon "agents header unseen"      '^agents · 1' capture

OUT send-keys -t "$SIDEBAR" Tab Enter
expect_soon "inner client switched to Alpha" '^Alpha$' IN list-clients -F '#{client_session}'
expect_soon "agent window selected"          '^agent$' IN display -p -t Alpha '#{window_name}'
expect_soon "outer focus back on right pane" "^$RIGHT\$" OUT display -p -t flok '#{pane_id}'
expect_soon "seen -> idle again" "○ ~$PROJ *$" capture

OUT send-keys -t "$SIDEBAR" '@'
expect_soon "space hotkey switched to Beta" '^Beta$' IN list-clients -F '#{client_session}'

# the palette follows the terminal theme recorded by flok up (or set with `flok theme`)
if tmux_at_least 3 3; then   # colour checks through capture -e / show on current tmux only
"$BIN" theme light >/dev/null
expect_soon "light theme repaints the sidebar (brand #12999D)" '18;153;157' OUT capture-pane -e -p -t "$SIDEBAR"
expect_soon "light theme recolours the outer pane border"      'cfcfde'     OUT show -gv pane-border-style
"$BIN" theme dark >/dev/null
expect_soon "dark theme is back (brand #3FD0D4)"               '63;208;21[12]' OUT capture-pane -e -p -t "$SIDEBAR"   # the 8-bit conversion rounds D4 to 211
fi

OUT resize-pane -t "$SIDEBAR" -x 6
expect_soon "rail circled spaces" '①' capture
snap=$(capture); echo "--- rail ---"; printf '%s\n' "$snap" | grep -v '^ *$' | head -5
expect "rail brand mark"     '⌈⩓⌉' "$snap"
expect "rail separator"      '─' "$snap"
OUT send-keys -t "$SIDEBAR" '!'      # a space hotkey parks the cursor in the spaces panel
expect_soon "rail shows the cursor in the spaces panel" '^›\s*[①②]' capture
OUT send-keys -t "$SIDEBAR" G
expect_soon "rail cursor moves to the last space with G" '^›\s*②' capture
OUT send-keys -t "$SIDEBAR" g
expect_soon "rail cursor moves to the first space with g" '^›\s*①' capture
OUT send-keys -t "$SIDEBAR" Tab
expect_soon "rail cursor moves to agents with Tab" '^› *1 ' capture
OUT send-keys -t "$SIDEBAR" Enter; sleep 0.8
expect "rail enter opens the agent pane" '^agent$' "$(IN display -p -t Alpha '#{window_name}')"

"$BIN" down
expect_soon "down killed the outer" '^gone$' server_state e2e-outer
if IN ls >/dev/null 2>&1; then ok "inner survives down"; else bad "inner died"; fi
finish
