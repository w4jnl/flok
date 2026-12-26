#!/usr/bin/env bash
# M3: nav commands, toggle/hide, keybinds help.
source "$(dirname "$0")/lib.sh"
# the sidebar binds flok's keys in the inner server at start: the unbound ones, not tmux's own o and ?
keys=$(IN list-keys -T prefix)
expect "flok's b is bound in the inner at start" "prefix +b +run-shell -b \"$BIN toggle\"" "$keys"
expect "... and a with the client argument" "prefix +a +run-shell -b \"$BIN next --client '#\{client_tty\}'\"" "$keys"
expect "tmux's own o stays (mode missing)" 'prefix +o +select-pane -t :.\+' "$keys"
expect "tmux's own ? stays" 'prefix +\? +list-keys' "$keys"
expect "keys.json records what was bound" '"installed"' "$(cat "$T/state/keys.json")"
expect "the server keys are bound too" "prefix +N +run-shell -b \"$BIN host next\"" "$keys"
expect "... and F1 for the first server" "prefix +F1 +run-shell -b \"$BIN host front 1\"" "$keys"
CLIENT=$(IN list-clients -F '#{client_tty}' | head -1)
# the first visit elsewhere, over before the sidebar polls: tmux still knows where back is
IN switch-client -c "$CLIENT" -t Alpha \; switch-client -c "$CLIENT" -t Beta
"$BIN" last session
expect_soon "last session after a visit shorter than a poll" '^Alpha$' IN display -p -t "$CLIENT" '#{client_session}'
IN switch-client -c "$CLIENT" -t Beta

# second agent in Beta so next/prev have somewhere to go
IN new-window -t Beta -n agent2 -c "$T"
AGENT2=$(IN display -p -t Beta:agent2 '#{pane_id}')
PROJ2=$(basename "$T")   # agent2 runs in $T, so that is its project label
IN select-pane -t "$AGENT2" -T "✳ second"
IN send-keys -t "$AGENT2" "exec $FAKE/claude" Enter
IN select-window -t Beta:0
sleep 0.5

# jump: nothing pending -> message only, client stays where it is
before=$(IN list-clients -F '#{client_session}')
"$BIN" jump --client "$CLIENT"
expect "jump with nothing pending keeps the client" "^$before\$" "$(IN list-clients -F '#{client_session}')"

# make agent 2 done (unfocused) via hooks, then jump lands there
printf '{"hook_event_name":"SessionStart","source":"startup","session_id":"z"}' | TMUX="$INNER_SOCK,0,0" TMUX_PANE="$AGENT2" "$BIN" hook claude
printf '{"hook_event_name":"UserPromptSubmit","session_id":"z"}' | TMUX="$INNER_SOCK,0,0" TMUX_PANE="$AGENT2" "$BIN" hook claude
printf '{"hook_event_name":"Stop","session_id":"z"}' | TMUX="$INNER_SOCK,0,0" TMUX_PANE="$AGENT2" "$BIN" hook claude
wait_for 'done · 1' 3 || true
"$BIN" jump --client "$CLIENT"
expect_soon "jump switched to Beta"        '^Beta$'   IN list-clients -F '#{client_session}'
expect_soon "jump selected agent2 window"  '^agent2$' IN display -p -t Beta '#{window_name}'
expect_soon "jump marks the agent seen"    "○ $PROJ2 *$" capture
expect "agent2 second line: kind · title" 'claude · second' "$(capture)"

client_at() { IN display -p -t "$CLIENT" '#{session_name} #{window_name}'; }
"$BIN" next --client "$CLIENT"
expect_soon "next moves to the other agent (Alpha:agent)" '^Alpha agent$' client_at
"$BIN" next --client "$CLIENT"
expect_soon "next wraps around to agent2" '^Beta agent2$' client_at
"$BIN" prev --client "$CLIENT"
expect_soon "prev goes back" '^Alpha agent$' client_at
"$BIN" goto "$(IN display -p -t Beta '#{session_id}')" --no-focus   # what the sessions menu runs
expect_soon "goto a session id switches the client to it" '^Beta$' IN display -p -t "$CLIENT" '#{client_session}'

# last session | window | pane walk the focus history the sidebar keeps; the e2e config maps
# Tab, ; and BTab to them ([keys.map] in lib.sh), which the sidebar bound at start
keys=$(IN list-keys -T prefix)
expect "keys.map binds Tab to flok last session" "prefix +Tab +run-shell -b \"$BIN last session\"" "$keys"
expect "... and ; to flok last pane" "prefix +\\\\; +run-shell -b \"$BIN last pane\"" "$keys"
help=$("$BIN" keys --print)
expect "the keys help lists them in their own flok subsection" '^flok · going back$' "$help"
expect "... with their labels" 'Tab.*back to the previous session' "$help"
wait_json "$T/state/snapshot.json" "s['focus']['session_name'] == 'Beta'" 5 || true   # the sidebar saw the move
"$BIN" last session
expect_soon "last session goes back to Alpha" '^Alpha$' IN display -p -t "$CLIENT" '#{client_session}'
wait_json "$T/state/snapshot.json" "s['focus']['session_name'] == 'Alpha'" 5 || true
"$BIN" last session
expect_soon "... and forth to Beta" '^Beta$' IN display -p -t "$CLIENT" '#{client_session}'
wait_json "$T/state/snapshot.json" "s['focus']['session_name'] == 'Beta'" 5 || true
IN switch-client -c "$CLIENT" -t Alpha
wait_json "$T/state/snapshot.json" "s['focus']['session_name'] == 'Alpha'" 5 || true
IN switch-client -c "$CLIENT" -t Beta; "$BIN" last session   # at once: the sidebar has not seen Beta yet
expect_soon "last session right after a switch goes back too" '^Alpha$' IN display -p -t "$CLIENT" '#{client_session}'
IN switch-client -c "$CLIENT" -t "$AGENT2"
wait_json "$T/state/snapshot.json" "s['focus']['pane_id'] == '$AGENT2'" 5 || true
IN select-window -t Beta:0
wait_json "$T/state/snapshot.json" "s['focus']['pane_id'] != '$AGENT2'" 5 || true
"$BIN" last window
expect_soon "last window returns to agent2" '^agent2$' IN display -p -t "$CLIENT" '#{window_name}'
wait_json "$T/state/snapshot.json" "s['focus']['pane_id'] == '$AGENT2'" 5 || true
NEWP=$(IN split-window -t "$AGENT2" -P -F '#{pane_id}' -c "$T")
wait_json "$T/state/snapshot.json" "s['focus']['pane_id'] == '$NEWP'" 5 || true
"$BIN" last pane
expect_soon "last pane returns to the agent pane" "^$AGENT2\$" IN display -p -t "$CLIENT" '#{pane_id}'
IN kill-pane -t "$NEWP"
wait_json "$T/state/snapshot.json" "s['focus']['pane_id'] == '$AGENT2'" 5 || true
"$BIN" goto "$AGENT" --no-focus   # the Alpha agent
wait_json "$T/state/snapshot.json" "s['focus']['pane_id'] == '$AGENT'" 5 || true
"$BIN" last agent
expect_soon "last agent returns to the previous agent pane, in the other session" "^$AGENT2\$" IN display -p -t "$CLIENT" '#{pane_id}'

# toggle: full -> rail -> full; hide: zoom right pane and back
"$BIN" toggle
expect_soon "toggle shrinks to rail width" '^6$' OUT display -p -t "$SIDEBAR" '#{pane_width}'
expect_soon "rail rendered after toggle" '①' capture
expect_soon "rail agent: index + status glyph" '^ *[0-9]+ [○✓●◐◓◑◒]' capture
"$BIN" toggle
expect_soon "toggle restores full width" '^28$' OUT display -p -t "$SIDEBAR" '#{pane_width}'
"$BIN" hide
expect_soon "hide zooms the work pane" '^1$' OUT display -p -t "$RIGHT" '#{window_zoomed_flag}'
expect_soon "hide writes the hidden marker" '^1$' cat "$T/state/sidebar-hidden"
"$BIN" toggle
expect_soon "toggle while hidden unzooms" '^0$' OUT display -p -t "$RIGHT" '#{window_zoomed_flag}'
expect_soon "un-hide clears the hidden marker" '^0$' cat "$T/state/sidebar-hidden"
"$BIN" hide; "$BIN" hide; sleep 0.3   # dwell: it ends where it began
expect "hide twice shows again" '^0$' "$(OUT display -p -t "$RIGHT" '#{window_zoomed_flag}')"

# focus toggles; prefix chords typed while the sidebar has focus are replayed into the work pane
"$BIN" focus
expect_soon "focus selects the sidebar pane"        "^$SIDEBAR\$" OUT display -p -t flok '#{pane_id}'
"$BIN" focus
expect_soon "focus again returns to the work pane"  "^$RIGHT\$"   OUT display -p -t flok '#{pane_id}'
"$BIN" focus; sleep 0.3
sess=$(IN list-clients -F '#{client_session}' | head -1)
windows() { IN list-windows -t "$sess" | wc -l | tr -d ' '; }
before=$(windows)
OUT send-keys -t "$SIDEBAR" C-b; sleep 0.3; OUT send-keys -t "$SIDEBAR" c   # the isolated inner uses the default prefix C-b
expect_soon "prefix chord from the sidebar reaches the inner (new window)" "^$((before+1))\$" windows
expect_soon "chord hands keyboard focus to the work pane" "^$RIGHT\$" OUT display -p -t flok '#{pane_id}'
IN bind-key b new-window -n viab
"$BIN" focus; sleep 0.3
OUT send-keys -t "$SIDEBAR" C-b; sleep 0.3; OUT send-keys -t "$SIDEBAR" b
expect_soon "prefix b from the sidebar runs the inner binding" 'viab' IN list-windows -t "$sess" -F '#{window_name}'
expect "prefix b keeps the sidebar focused" "^$SIDEBAR\$" "$(OUT display -p -t flok '#{pane_id}')"
"$BIN" focus; sleep 0.3

# keys --print reads the inner server's bindings (stock notes present on the isolated server)
IN bind-key -T root C-Right next-window     # the -f /dev/null server has only mouse keys in root
dump=$("$BIN" keys --print)
expect "keys dump has prefix section"   '^prefix C-b'          "$dump"
expect "keys dump has no-prefix section" '^no prefix'          "$dump"
expect "keys dump has copy-mode-vi"      '^copy-mode-vi'       "$dump"
notepat='Split window'; tmux_at_least 3 1 || notepat='[Ss]plit'   # bind-key notes exist from tmux 3.1; older dumps show flok's own labels
expect "keys dump uses tmux notes"       "$notepat"            "$dump"
expect "keys dump hides mouse rows"      '^0$' "$(printf '%s\n' "$dump" | grep -c Mouse || true)"
dumpf=$("$BIN" keys --print --filter split)
expect "filter narrows to split"         '[Ss]plit'            "$dumpf"
expect "filter drops unrelated rows"     '^0$' "$(printf '%s\n' "$dumpf" | grep -c 'Kill' || true)"

# interactive keys UI rendered inside an inner pane (popups cannot be captured)
IN new-window -d -t Beta -n keysui "FLOK_CONFIG=$FLOK_CONFIG FLOK_STATE=$FLOK_STATE $BIN keys"
KP=$(IN display -p -t Beta:keysui '#{pane_id}')
expect_soon "keys UI title + badge"     'keybinds.*esc close' IN capture-pane -p -t "$KP"
ui=$(IN capture-pane -p -t "$KP")
expect "keys UI hint line"         'press / to filter'   "$ui"
expect "keys UI shows a binding"   'hide/show sidebar'    "$ui"   # flok's own rows come first (b was rebound above); stock notes are checked in the dump
expect "keys UI labels the server keys" 'server 1 to the front' "$ui"
IN send-keys -t "$KP" /kill   # one chunk on purpose: multi-rune input must still work
expect_soon "keys UI filter mode"       'search: kill'        IN capture-pane -p -t "$KP"
ui=$(IN capture-pane -p -t "$KP")
expect "keys UI filtered rows"     '[Kk]ill'             "$ui"   # tmux notes say "Kill", flok's own labels "kill window" (< 3.1)
IN send-keys -t "$KP" Escape; sleep 0.3; IN send-keys -t "$KP" Escape
keys_panes() { IN list-panes -a -F '#{pane_id}' | grep -c "^$KP\$" || true; }
expect_soon "esc closes the keys UI (pane gone)" '^0$' keys_panes

# sidebar '?' opens the same overlay in-pane
OUT send-keys -t "$SIDEBAR" '?'
expect_soon "sidebar ? shows keybinds overlay" 'keybinds' capture
OUT send-keys -t "$SIDEBAR" Escape
expect_soon "esc returns to the sidebar" '^sessions' capture

# an older snippet's A (flok prev) is flok's own binding: a restarted sidebar brings it up to
# date; the user's own @ (join-pane, say) is a conflict and stays
IN bind-key -T prefix A run-shell -b "flok prev --client '#{client_tty}'"
IN bind-key -T prefix @ display-message mine
"$BIN" reload
expect_soon -t 10 "a restarted sidebar updates flok's own older binding (A was prev)" "prefix +A +run-shell -b \"$BIN menu agents\"" IN list-keys -T prefix
expect "... and leaves the user's @ alone" 'prefix +@ +display-message mine' "$(IN list-keys -T prefix)"
expect "... doctor names the key it left" 'tmux.s or yours: .*@ → display-message mine' "$("$BIN" doctor 2>&1 || true)"
expect_soon "... and the footer says the snippet is older" 'older tmux snippet: A' capture
finish
