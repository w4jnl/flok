#!/usr/bin/env bash
# M10: remote hosts, part 1 — the host registry, `flok serve --stdio` over a pipe, and `flok host
# status`, through a fake ssh that runs the "remote" command locally against the isolated servers
# e2e-beta (mode full) and e2e-gamma (mode plain). The sidebar's own use of hosts comes with part 2.
NT_DIR=$(mktemp -d); NT_LOG=$NT_DIR/imports.log
printf '#!/bin/sh\n[ "$1" = agent ] && [ "$2" = import ] || exit 3\n[ "$3" = --probe ] && { echo 1; exit 0; }\ncat >> "%s"; echo >> "%s"\n' "$NT_LOG" "$NT_LOG" > "$NT_DIR/nt"
chmod +x "$NT_DIR/nt"
E2E_EXTRA_CONFIG=$(printf '[notes]\ncommand = "%s"\n[link]\nname = "e2e-sidebar"\n' "$NT_DIR/nt"); export E2E_EXTRA_CONFIG
E2E_INNER_PREFIX=C-a   # the local prefix; the fake hosts run stock tmux (C-b) and take it while connected
source "$(dirname "$0")/lib.sh"
fake_ssh_setup
fake_host beta
fake_host gamma
fake_host delta   # its flok predates serve: only `version` works
cat > "$FAKE/hosts/delta/bin/flok" <<'OLD'
#!/usr/bin/env bash
case "${1:-}" in version) echo "flok 0.4.4" ;; *) echo "flok: unknown command \"${1:-}\"" >&2; echo "usage: flok <command>" >&2; exit 2 ;; esac
OLD
chmod +x "$FAKE/hosts/delta/bin/flok"
# Part 1 is the CLI without a sidebar: it uses a state dir of its own (as on a machine that only
# checks hosts), so the running sidebar, which connects to a host the moment it is registered,
# does not compete for the hosts' serve locks. Part 2 registers the hosts for the sidebar.
CLI_STATE=$T/state-cli
cli() { FLOK_STATE=$CLI_STATE "$BIN" "$@"; }

# --- registry ------------------------------------------------------------------------------
expect "host list starts empty" 'no remote hosts' "$(cli host list)"
cli host add beta beta >/dev/null
cli host add gamma gamma --mode plain --socket agents >/dev/null
rc=0; cli host add bad -x >/dev/null 2>&1 || rc=$?
expect "an option-like target is refused" '^2$' "$rc"
rc=0; out=$(cli host add local x 2>&1) || rc=$?
expect "local is reserved" 'names the local server' "$out"
rc=0; cli host add beta other >/dev/null 2>&1 || rc=$?
expect "a duplicate name is refused" '^1$' "$rc"
expect "list --names in registry order" '^beta gamma$' "$(cli host list --names | tr '\n' ' ' | sed 's/ $//')"
json=$(cli host list --json)
expect "list --json carries the version" '"version": 1' "$json"
expect "gamma is plain with its socket" '"socket": "agents"' "$json"
expect "hosts.json lives in the state dir" '"name": "beta"' "$(cat "$CLI_STATE/hosts.json")"
expect "list shows enabled hosts never connected" '^beta +beta +full +yes +on +never' "$(cli host list)"
expect "set changes a host in place" '^gamma: gamma, full$' "$(cli host set gamma --mode full --socket "")"
expect "set validates" 'mode "ssh"' "$(cli host set gamma --mode ssh 2>&1 || true)"
expect "set keeps the registry order" '^beta gamma$' "$(cli host list --names | tr '\n' ' ' | sed 's/ $//')"
cli host set gamma --mode plain --socket agents >/dev/null

# --- flok serve over a pipe, as the local flok runs it on beta -------------------------------
mkfifo "$T/serve-in"
SERVE_OUT=$T/serve-out
( "$FAKE/ssh" -o BatchMode=yes -T -- beta flok serve --stdio < "$T/serve-in" > "$SERVE_OUT" 2> "$T/serve-err" ) &
SERVE_PID=$!
exec 7<> "$T/serve-in"   # read-write: never blocks on the fifo; closing fd 7 is still the reader's EOF
wait_file "$SERVE_OUT" '"type":"hello"' 5 || true
expect "serve greets with protocol 1 and the host's tmux" '"type":"hello","hello":."proto":1,.*"tmux_version":"[0-9]' "$(head -1 "$SERVE_OUT")"
wait_file "$SERVE_OUT" '"type":"snap"' 5 || true
expect "the first snap lists the remote agent" '"type":"snap".*remote-agent' "$(grep -m1 '"type":"snap"' "$SERVE_OUT")"
expect "served record names the ssh client" '"ssh_client": "127.0.0.1' "$(cat "$T/hosts/beta/state/served" 2>/dev/null)"
printf '{"type":"ping"}\n' >&7
wait_file "$SERVE_OUT" '"type":"pong"' 3 || true
expect "ping is answered" '"type":"pong"' "$(cat "$SERVE_OUT")"
expect "serve advertises the notes feature" '"features":\[[^]]*"notes"' "$(head -1 "$SERVE_OUT")"
printf '{"type":"notes","name":"e2e-cli","on":true}\n' >&7   # claim the host's session reports
wait_file "$SERVE_OUT" '"type":"notes"' 3 || true
expect "the claim is granted to the first importer" '"type":"notes","on":true,"name":"e2e-cli"' "$(cat "$SERVE_OUT")"
expect "the host records its importer" '"name":"e2e-cli"' "$(cat "$T/hosts/beta/state/notes-importer.json" 2>/dev/null)"
printf '{"type":"visible","on":false}\n' >&7
expect_soon "visible=false lands in the host's terminal-focus marker" '^0$' cat "$T/hosts/beta/state/terminal-focus"
# a hook on the host while served: the state travels as a snap, the sound as an event, nothing plays there
rhook beta claude '{"hook_event_name":"SessionStart","source":"startup","session_id":"r1","cwd":"'"$R"'"}'
rhook beta claude '{"hook_event_name":"UserPromptSubmit","session_id":"r1"}'
rhook beta claude '{"hook_event_name":"PermissionRequest","session_id":"r1","tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"t1"}'
wait_file "$SERVE_OUT" '"state":"blocked"' 5 || true
expect "the hook state arrives as a snap update" '"type":"snap".*"state":"blocked"' "$(grep '"type":"snap"' "$SERVE_OUT" | tail -1)"
wait_file "$SERVE_OUT" '"type":"event"' 5 || true
expect "the unsounded notification arrives as an event" '"type":"event","event":."pane":"%[0-9]+","kind":"blocked"' "$(cat "$SERVE_OUT")"
expect "the host's hook played nothing while served" '^missing$' "$([ -e "$T/hosts/beta/played" ] && echo played || echo missing)"
wait_file "$SERVE_OUT" '"type":"report".*"session":"r1".*"state":"blocked"' 5 || true   # the first report frames carry the start and the prompt; the block's comes 2 s later
expect "the session's record travels as a report frame (the host journals, never imports)" '"type":"report","report":."version":1,"agent":"claude-code","session":"r1","host":"".*"state":"blocked"' "$(grep '"type":"report"' "$SERVE_OUT" | tail -1)"
expect "nothing was imported on the host" '^missing$' "$([ -e "$T/hosts/beta/state/sessions/r1.json" ] && python3 -c "import json;print('imported' if json.load(open('$T/hosts/beta/state/sessions/r1.json')).get('imported_at') else 'missing')" || echo none)"
printf '{"type":"goto","goto":{"session":"$999"}}\n' >&7   # the sidebar's parked pane is beta's client by now: aim at a session that is not there
wait_file "$SERVE_OUT" '"type":"error"' 3 || true
expect "a goto that fails on the host is an error frame, not a crash" '"error":"goto: ' "$(cat "$SERVE_OUT")"
printf '{"type":"notes","name":"e2e-cli","on":false}\n' >&7   # the importer lets go: the host is free for another machine
for _ in $(seq 1 30); do [ -e "$T/hosts/beta/state/notes-importer.json" ] || break; sleep 0.1; done
expect "letting go drops the host's importer record" '^missing$' "$([ -e "$T/hosts/beta/state/notes-importer.json" ] && echo present || echo missing)"
exec 7>&-   # the local side goes away
for _ in $(seq 1 30); do kill -0 "$SERVE_PID" 2>/dev/null || break; sleep 0.1; done
expect "serve exits on EOF" '^gone$' "$(kill -0 "$SERVE_PID" 2>/dev/null && echo alive || echo gone)"
expect "served record removed" '^missing$' "$([ -e "$T/hosts/beta/state/served" ] && echo present || echo missing)"
expect "serve wrote nothing to stderr" '^$' "$(cat "$T/serve-err")"
sound_guard_passed "$T/hosts/beta/state" || true   # past the per-pane sound rate limit
rhook beta claude '{"hook_event_name":"PostToolUse","session_id":"r1","tool_name":"Bash","tool_use_id":"t1"}'
rhook beta claude '{"hook_event_name":"PermissionRequest","session_id":"r1","tool_name":"Bash","tool_input":{"command":"pwd"},"tool_use_id":"t2"}'
expect_soon "unserved, the host's hook plays again through [sounds] command" 'request\.wav' cat "$T/hosts/beta/played"

# --- flok host status: one-shot connections through the fake ssh -----------------------------
rc=0; out=$(cli host status 2>&1) || rc=$?
echo "--- host status ---"; printf '%s\n' "$out" | sed 's/^/      | /'
expect "beta answers in full mode with flok and its tmux" '^beta +full +connected +flok [^,]+, tmux [0-9][^ ]* +1( |$)' "$out"
expect "gamma answers in plain mode with its tmux and the title agent" '^gamma +plain +connected +tmux [0-9][^ ]* +1( |$)' "$out"
expect "status exits 0 when every host answers" '^0$' "$rc"
expect "last_connected recorded" '"last_connected"' "$(cat "$CLI_STATE/hosts.json")"
expect "gamma has a local store of its own" '^dir$' "$([ -d "$CLI_STATE/hosts/gamma/agents" ] && echo dir || echo none)"
json=$(cli host status --json)
expect "status --json reports the hello" '"tmux_version": "[0-9]' "$json"
doc=$(cli doctor 2>&1 || true)
expect "doctor probes beta: tmux, flok and its protocol" '^ok +host beta \(full\): tmux [0-9][^,]*, flok [^ ]+ \(protocol 1\)' "$doc"
expect "doctor probes gamma" '^ok +host gamma \(plain\): tmux [0-9]' "$doc"
expect "doctor notices the missing hooks on beta" '^warn +host beta \(full\): no ~/.claude/settings.json' "$doc"
# a host whose flok predates serve: named with its version, not mistaken for a missing flok
cli host add delta delta >/dev/null
out=$(cli host status 2>&1 || true)
expect "status names an outdated flok with its version" '^delta +full +old flok +- +- +flok 0.4.4 there is too old \(no serve\); upgrade it from here: .flok host install delta.' "$out"
doc=$(cli doctor 2>&1 || true)
expect "doctor says the same" '^warn +host delta \(full\): tmux [0-9][^,]*, flok 0.4.4 at .*/flok is too old, it has no `serve`' "$doc"
# a host with tmux installed but no server, seen from the CLI alone (no work pane to start one)
cli host set delta --mode plain >/dev/null
kill_server e2e-delta
out=$(cli host status 2>&1 || true)
expect "status tells a stopped tmux from an unreachable host" '^delta +plain +no tmux server +tmux [0-9][^ ]* +- +no server running on .*; the sidebar.s work pane starts one' "$out"
cli host remove delta >/dev/null
# a host whose flok has serve but predates the key relay (its hello lists no features): doctor says so
fake_host epsilon
cat > "$FAKE/hosts/epsilon/bin/flok" <<'OLD'
#!/usr/bin/env bash
case "$*" in "serve --hello") echo '{"type":"hello","hello":{"proto":1,"version":"0.4.6","hostname":"epsilon","pid":1,"tmux_version":"3.4","state_dir":"/tmp"}}' ;; version) echo "flok 0.4.6" ;; *) exit 2 ;; esac
OLD
chmod +x "$FAKE/hosts/epsilon/bin/flok"
cli host add epsilon epsilon >/dev/null
doc=$(cli doctor 2>&1 || true)
expect "doctor warns when the host's flok predates the key relay" '^warn +host epsilon \(full\): tmux [0-9][^,]*, flok 0.4.6 \(protocol 1\) predates the key relay: flok.s keys do nothing inside its sessions \(.flok host install epsilon. upgrades it\)' "$doc"
cli host remove epsilon >/dev/null
# tmux but no flok on a host: `add --install` registers it and puts this flok there in one go (the
# shim answers like a shell that cannot find flok, so a flok on this machine's PATH never leaks in)
fake_host eta
printf '#!/bin/sh\necho "sh: flok: command not found" >&2\nexit 127\n' > "$FAKE/hosts/eta/bin/flok"
rc=0; out=$(cli host add eta eta --install 2>&1) || rc=$?
expect "add --install puts this flok on the host: $out" '^0$' "$rc"
expect "... at ~/.local/bin there" "installed flok .* at $T/hosts/eta/home/.local/bin/flok" "$out"
expect "... and the pushed flok runs there" '^flok ' "$("$T/hosts/eta/home/.local/bin/flok" version)"
expect "... its path recorded" "\"flok\": \"$T/hosts/eta/home/.local/bin/flok\"" "$(cat "$CLI_STATE/hosts.json")"
expect "... no sidebar: it connects at the next flok up" 'eta connects at the next flok up' "$out"
cli host remove eta >/dev/null
touch "$T/down-gamma" "$T/auth-beta"
rc=0; out=$(cli host status 2>&1) || rc=$?
echo "--- host status, both failing ---"; printf '%s\n' "$out" | sed 's/^/      | /'
expect "a refused connection is unreachable with the reason" '^gamma +plain +unreachable +- +- +Connection refused' "$out"
expect "a rejected key needs auth with the hint" '^beta +full +needs auth +- +- +.*Permission denied.*run `ssh beta` once' "$out"
expect "status exits 1 when a host fails" '^1$' "$rc"
doc=$(cli doctor 2>&1 || true)
expect "doctor reports the failing hosts with hints" '^FAIL +host beta \(full\): needs auth \(.*Permission denied.*\); run `ssh beta` once' "$doc"
expect "doctor reports a refused connection" '^FAIL +host gamma \(plain\): unreachable \(Connection refused\)' "$doc"
rm -f "$T/down-gamma" "$T/auth-beta"
cli host disconnect gamma >/dev/null
expect "a disabled host is skipped by status" '^0$' "$(cli host status | grep -c '^gamma' || true)"
expect "list shows it disabled" '^gamma +gamma +plain +no ' "$(cli host list)"
cli host remove gamma >/dev/null
expect "remove drops the host" '^beta$' "$(cli host list --names)"
expect "remove prunes its local store" '^none$' "$([ -d "$CLI_STATE/hosts/gamma" ] && echo dir || echo none)"

# --- part 2: the sidebar goes multi-host -----------------------------------------------------
# The running sidebar watches its hosts.json: registering the hosts connects both through the
# manager and parks a work pane per host in the outer.
"$BIN" host add beta beta >/dev/null
"$BIN" host add gamma gamma --mode plain >/dev/null
wait_for 'servers' 5 || true
snap=$(capture); echo "--- servers panel ---"; printf '%s\n' "$snap" | grep -v '^ *$' | sed -n '1,12p' | sed 's/^/      | /'
expect "the sidebar grows a servers panel" '^servers' "$snap"
expect "local is the first server row" '^[ ▶]. local' "$snap"
expect "the sessions header names the front host" '^sessions · local' "$snap"
wait_hosts "beta=connected gamma=connected" 25 || true   # beta may sit out a busy retry after part 1's serves
expect "snapshot.json reports both hosts connected" '^beta=connected gamma=connected$' "$(snap_hosts)"
wait_for ' beta +full +1' 10 || true
# the sidebar claims beta's session reports: the r1 journal (changed since no cursor) comes as a
# report frame and goes to nt here with the host's alias
expect_soon "beta's session report is written through this machine's nt, host = the alias" '"session":"r1","host":"beta"' cat "$NT_LOG"
expect_soon "the import moves the host's cursor" '^20' cat "$T/state/hosts/beta/notes-cursor"
wait_for ' gamma +plain +1' 15 || true   # plain mode polls over the fake ssh with a 1 s floor: slower on a loaded runner; the count follows the first poll
snap=$(capture)
expect "beta's row names its mode and counts its agent" ' beta +full +1' "$snap"
expect "gamma's row reads plain and counts its title-detected agent" ' gamma +plain +1' "$snap"
expect "remote agents carry their host on the second line" 'beta · claude' "$snap"
expect "the plain host's agent shows too" 'gamma · claude' "$snap"
wins=$(OUT list-windows -t flok -F '#{window_name} #{window_panes}')
expect "a parked window per host, one pane each" '^flok-host-beta 1$' "$wins"
expect "gamma has its parked window too" '^flok-host-gamma 1$' "$wins"
BETA_PANE=$(rt "r['hosts']['beta']['pane']")
BETA_WIN=$(rt "r['hosts']['beta']['window']")
expect "runtime.json records beta's pane and window" '^%[0-9]+ @[0-9]+$' "$BETA_PANE $BETA_WIN"
# the parked pane attached to beta's tmux through the fake ssh
for _ in $(seq 1 50); do OUT capture-pane -p -t "$BETA_PANE" | grep -q 'remote-agent\|Remote' && break; sleep 0.1; done
expect "beta's parked pane shows beta's tmux" 'remote-agent|Remote' "$(OUT capture-pane -p -t "$BETA_PANE")"
expect "beta's tmux has a client (the parked pane)" '^1$' "$(tmux -L e2e-beta list-clients | wc -l | tr -d ' ')"
# a hook on beta changes its row here (beta is not in front: unfocused there, so Stop ends done)
rhook beta claude '{"hook_event_name":"PostToolUse","session_id":"r1","tool_name":"Bash","tool_use_id":"t2"}'
rhook beta claude '{"hook_event_name":"Stop","session_id":"r1"}'
wait_for 'done' 5 || true
snap=$(capture)
expect "a Stop on beta shows done here" '✓ .*done' "$snap"
expect "beta's server row counts the pending agent" ' beta +full +1 · [0-9]' "$snap"

# switch to beta with the keyboard: Tab Tab reaches the servers panel, j selects beta, Enter swaps
"$BIN" focus
OUT send-keys -t "$SIDEBAR" Tab Tab j Enter
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = beta ] && break; sleep 0.1; done
expect "front_host is beta" '^beta$' "$(rt "r.get('front_host','')")"
expect "right_pane is beta's pane" "^$BETA_PANE\$" "$(rt "r['right_pane']")"
expect "local_pane remembers the local loop" "^$RIGHT\$" "$(rt "r.get('local_pane','')")"
expect "beta's pane sits in window 0" "$BETA_PANE" "$(OUT list-panes -t flok:0 -F '#{pane_id}')"
expect "the local pane is parked in beta's window" "$RIGHT" "$(OUT list-panes -t "$BETA_WIN" -F '#{pane_id}')"
sleep 1.5   # dwell: the swap's pane bookkeeping runs after it; it must not adopt the local pane as beta's
expect "beta's pane stays recorded as beta's" "^$BETA_PANE\$" "$(rt "r['hosts']['beta']['pane']")"
expect "local_pane stays the local pane" "^$RIGHT\$" "$(rt "r.get('local_pane','')")"
expect "the sidebar keeps its width" "^$(python3 -c "import json;print(json.load(open('$RT'))['full_width'])")\$" "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')"
wait_for 'sessions · beta' 3 || true
snap=$(capture); echo "--- beta in front ---"; printf '%s\n' "$snap" | grep -v '^ *$' | sed -n '1,12p' | sed 's/^/      | /'
expect "the sessions panel shows beta's sessions" '^sessions · beta' "$snap"
expect "beta's session is listed" ' Remote' "$snap"
expect "snapshot.json marks beta as front" '"front_host": "beta"' "$(cat "$SNAP")"
expect "beta was told it is visible" '^1$' "$(cat "$T/hosts/beta/state/terminal-focus")"

# hide (zoom) with beta in front, switch back to local while hidden, un-hide: the zoom follows
"$BIN" hide
expect "hide zooms the front pane" '^1$' "$(OUT display -p -t "$BETA_PANE" '#{window_zoomed_flag}')"
OUT send-keys -t "$SIDEBAR" k Enter
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = "" ] && [ "$(rt "r['right_pane']")" = "$RIGHT" ] && break; sleep 0.1; done
expect "front_host is local again" '^$' "$(rt "r.get('front_host','')")"
expect "right_pane is the local pane again" "^$RIGHT\$" "$(rt "r['right_pane']")"
expect "the window stays zoomed on the new front pane" '^1$' "$(OUT display -p -t "$RIGHT" '#{window_zoomed_flag}')"
expect "beta's pane is parked again" "$BETA_PANE" "$(OUT list-panes -t "$BETA_WIN" -F '#{pane_id}')"
"$BIN" hide
expect "un-hide restores the layout" '^0$' "$(OUT display -p -t "$RIGHT" '#{window_zoomed_flag}')"
expect "beta was told it is out of sight" '^0$' "$(cat "$T/hosts/beta/state/terminal-focus")"

# something else moves the panes (a stray swap-pane): the sidebar notices and follows within a few polls
OUT swap-pane -d -s "$BETA_PANE" -t "$RIGHT"
wait_for 'sessions · beta' 5 || true
expect "an external swap is noticed: the sessions panel follows the pane in front" '^sessions · beta' "$(capture)"
expect "... and runtime.json is corrected" '^beta$' "$(rt "r.get('front_host','')")"
OUT swap-pane -d -s "$RIGHT" -t "$BETA_PANE"
wait_for 'sessions · local' 5 || true
expect "swapping back is noticed as well" '^sessions · local' "$(capture)"
expect "... with right_pane back on the local pane" "^$RIGHT\$" "$(rt "r['right_pane']")"

# beta goes down: the serve session dies, the attach pane loses its client, both report it
touch "$T/down-beta"
kill_serve beta
tmux -L e2e-beta detach-client 2>/dev/null || true
wait_for '✗ beta' 10 || true
snap=$(capture)
expect "a lost host shows ✗ with the reason or a countdown" '✗ beta +full +(retry in [0-9]+s|unreachable)' "$snap"
expect "its agents stay in the list, marked stale" ' stale *$' "$snap"
expect "... still under its name" 'beta · claude' "$snap"
expect_soon "... and snapshot.json says so" '^True$' json "$SNAP" "all(a.get('stale') for a in s['agents'] if a.get('host') == 'beta')"
for _ in $(seq 1 80); do OUT capture-pane -p -t "$BETA_PANE" | grep -q 'unreachable' && break; sleep 0.1; done
expect "the parked pane says why and when it retries" 'flok: beta unreachable \(Connection refused\), retry in [0-9]+s' "$(OUT capture-pane -p -t "$BETA_PANE")"
rm -f "$T/down-beta"
wait_hosts "beta=connected gamma=connected" 15 || true
expect "beta reconnects once reachable" '^beta=connected gamma=connected$' "$(snap_hosts)"
expect_soon "... and its agents are current again" '^0$' json "$SNAP" "sum(1 for a in s['agents'] if a.get('stale'))"
for _ in $(seq 1 80); do [ "$(tmux -L e2e-beta list-clients | wc -l | tr -d ' ')" = 1 ] && break; sleep 0.1; done
expect "the parked pane re-attaches" '^1$' "$(tmux -L e2e-beta list-clients | wc -l | tr -d ' ')"

# the host's tmux goes away: the parked work pane starts a fresh server with the default session,
# and the row is back with it
kill_server e2e-gamma
wait_gone 'gamma +plain +[0-9]' 5 || true   # the row leaves its connected state before it can come back
for _ in $(seq 1 150); do tmux -L e2e-gamma list-sessions -F '#{session_name}' 2>/dev/null | grep -qx main && break; sleep 0.1; done
expect "the work pane starts tmux again with [hosts] session" '^main$' "$(tmux -L e2e-gamma list-sessions -F '#{session_name}' 2>/dev/null)"
wait_for 'gamma +plain +[0-9]' 15 || true
expect "the row is back once the server is" 'gamma +plain +[0-9]' "$(capture)"
fake_host gamma   # the agent window again, for the rest of the suite
wait_for 'gamma +plain +1' 15 || true

# --- part 3: navigation from the shell (key bindings, the menu bar) crosses hosts --------------
"$BIN" host front local >/dev/null
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = "" ] && break; sleep 0.1; done
expect "host front local brings the local pane back" '^$' "$(rt "r.get('front_host','')")"
BETA_AGENT=$(eval echo "\$HOST_beta_PANE")
"$BIN" goto "beta:$BETA_AGENT" --no-focus
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = beta ] && break; sleep 0.1; done
expect "goto beta:<pane> brings beta to the front" '^beta$' "$(rt "r.get('front_host','')")"
expect "... with beta's pane really in window 0" "$BETA_PANE" "$(OUT list-panes -t flok:0 -F '#{pane_id}')"
for _ in $(seq 1 30); do tmux -L e2e-beta display -p '#{window_name}' | grep -q agent && break; sleep 0.1; done
expect "... and selects the agent window on beta" '^agent$' "$(tmux -L e2e-beta display -p '#{window_name}')"
expect "... and marks the pane seen on beta" 'seen_at' "$(cat "$T"/hosts/beta/state/seen/*.json 2>/dev/null)"
expect "goto rejects a bad host ref" 'unknown flag' "$("$BIN" goto '-x:%1' 2>&1 || true)"
rc=0; out=$("$BIN" goto "BETA:$BETA_AGENT" --no-focus 2>&1) || rc=$?   # names match in any case, the request carries the registered spelling
expect "goto accepts a host ref spelled in another case" '^0 $' "$rc $out"
"$BIN" host front local >/dev/null
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = "" ] && break; sleep 0.1; done
tmux -L e2e-beta select-window -t Remote:0
rhook beta claude '{"hook_event_name":"UserPromptSubmit","session_id":"r1"}'
rhook beta claude '{"hook_event_name":"PermissionRequest","session_id":"r1","tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"t3"}'
wait_for 'perm:Bash' 5 || true
"$BIN" jump
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = beta ] && break; sleep 0.1; done
expect "jump crosses hosts to the blocked agent" '^beta$' "$(rt "r.get('front_host','')")"
expect "... with beta's pane in window 0" "$BETA_PANE" "$(OUT list-panes -t flok:0 -F '#{pane_id}')"
expect "still one parked window per host" '^1 1$' "$(OUT list-windows -t flok -F '#{window_name}' | grep -c flok-host-beta) $(OUT list-windows -t flok -F '#{window_name}' | grep -c flok-host-gamma)"
for _ in $(seq 1 30); do tmux -L e2e-beta display -p '#{window_name}' | grep -q agent && break; sleep 0.1; done
expect "... and lands on its window" '^agent$' "$(tmux -L e2e-beta display -p '#{window_name}')"
"$BIN" next
sleep 0.6   # dwell: the front must not have moved
expect "next walks the front host only" '^beta$' "$(rt "r.get('front_host','')")"
expect "front_host is published for the menu bar" '"front_host": "beta"' "$(cat "$SNAP")"

# --- part 4: keys on the servers panel, and flok's keys inside a host's tmux -------------------
"$BIN" host front local >/dev/null
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = "" ] && break; sleep 0.1; done
OUT select-pane -t "$SIDEBAR"
wait_for '⇥ 1-9|c d r m x i' 8 || true   # the footer shows a key hint once the sidebar knows it has the keyboard: a focus event at once, else the pane_active check every 5th poll
# servers_panel: Tab until the footer shows the servers keys (the panel state is not observable otherwise)
servers_panel() { local i; for i in 1 2 3 4 5 6; do capture | grep -q 'c d r m x i' && return 0; OUT send-keys -t "$SIDEBAR" Tab; sleep 0.4; done; capture | grep -q 'c d r m x i'; }
servers_panel || true
expect "the footer lists the servers keys" '⏎ front · c d r m x i I' "$(capture)"
OUT send-keys -t "$SIDEBAR" g j Space   # first row, beta, peek
for _ in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = beta ] && break; sleep 0.1; done
expect "space brings the host to the front" '^beta$' "$(rt "r.get('front_host','')")"
expect "... and keeps the keyboard in the sidebar" '^1$' "$(OUT display -p -t "$SIDEBAR" '#{pane_active}')"
OUT send-keys -t "$SIDEBAR" i
wait_for 'target' 3 || true
snap=$(capture); echo "--- host info ---"; printf '%s\n' "$snap" | grep -v '^ *$' | sed -n '1,9p' | sed 's/^/      | /'
expect "i shows the host's details" '^host beta' "$snap"
expect "... its target" '^ *beta *$' "$snap"
expect "... its mode" '^ *full *$' "$snap"
expect "... and the flok there" 'dev \(protocol 1\)' "$snap"
OUT send-keys -t "$SIDEBAR" Escape
wait_for '^servers' 3 || true
# flok's keys inside the hosts' tmux: bound at connect; full mode relays, plain mode sets the option
expect "beta's tmux got flok's keys (relay)" 'prefix +b +run-shell -b .*relay toggle' "$(tmux -L e2e-beta list-keys -T prefix)"
expect "gamma's tmux got flok's keys (option)" 'prefix +b +set-option -g @flok-request toggle' "$(tmux -L e2e-gamma list-keys -T prefix)"
# the local prefix (C-a here) follows: the host's tmux takes it, keeps its own C-b as prefix2, both chords send the key
expect "beta's tmux took the local prefix (serve, from the prefix frame)" '^C-a$' "$(tmux -L e2e-beta show-options -gv prefix)"
expect "... and keeps its own as prefix2" '^C-b$' "$(tmux -L e2e-beta show-options -gv prefix2)"
expect "... with the send-prefix chords" 'prefix +C-a +send-prefix' "$(tmux -L e2e-beta list-keys -T prefix)"
expect "gamma's tmux took the local prefix too (plain, over ssh)" '^C-a$' "$(tmux -L e2e-gamma show-options -gv prefix)"
expect "... its own answers send-prefix -2" 'prefix +C-b +send-prefix -2' "$(tmux -L e2e-gamma list-keys -T prefix)"
expect "... and the host's own prefix is recorded in its server" '^prefix C-b$' "$(tmux -L e2e-gamma show-options -gqv @flok-orig-prefix)"
expect "the mapped keys reach beta's tmux (relay)" 'prefix +Tab +run-shell -b .*relay last session' "$(tmux -L e2e-beta list-keys -T prefix)"
expect "... and gamma's (option)" 'prefix +Tab +set-option -g @flok-request "last session"' "$(tmux -L e2e-gamma list-keys -T prefix)"
OUT send-keys -t "$SIDEBAR" i
wait_for 'host beta' 3 || true
OUT send-keys -t "$SIDEBAR" PageDown   # long values wrap: in 24 rows the prefix may be below the fold
expect_soon "the info screen names the mirrored prefix" 'C-a there too' capture
OUT send-keys -t "$SIDEBAR" Escape
FRONT=$(rt "r['right_pane']")
tmux -L e2e-gamma set-option -g @flok-request hide   # what prefix B does inside gamma's session
for _ in $(seq 1 40); do [ "$(OUT display -p -t "$FRONT" '#{window_zoomed_flag}')" = 1 ] && break; sleep 0.1; done
expect "a key in the plain host's tmux reaches the sidebar: hide" '^1$' "$(OUT display -p -t "$FRONT" '#{window_zoomed_flag}')"
tmux -L e2e-gamma set-option -g @flok-request hide
for _ in $(seq 1 40); do [ "$(OUT display -p -t "$FRONT" '#{window_zoomed_flag}')" = 0 ] && break; sleep 0.1; done
expect "... and again to un-hide" '^0$' "$(OUT display -p -t "$FRONT" '#{window_zoomed_flag}')"
expect "the option is cleared after use" '^$' "$(tmux -L e2e-gamma show-options -gqv @flok-request)"
[ "$(OUT display -p -t "$FRONT" '#{window_zoomed_flag}')" = 0 ] || "$BIN" hide   # toggle on a hidden sidebar would un-hide instead
expect "the sidebar is at full width before the toggle test" '^28$' "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')"
FLOK_STATE=$T/hosts/beta/state "$BIN" relay toggle     # what prefix b does inside beta's session
for _ in $(seq 1 40); do [ "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')" = 6 ] && break; sleep 0.1; done
expect "a key in the full host's tmux reaches the sidebar: toggle to the rail" '^6$' "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')"
FLOK_STATE=$T/hosts/beta/state "$BIN" relay toggle
for _ in $(seq 1 40); do [ "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')" = 28 ] && break; sleep 0.1; done
expect "... and back to full width" '^28$' "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')"
[ "$(OUT display -p -t "$SIDEBAR" '#{pane_width}')" = 28 ] || "$BIN" toggle   # the rest reads the wide panel
# d / c on gamma: the row, its window and its bindings follow; a binding of gamma's own survives a visit
servers_panel || true
OUT send-keys -t "$SIDEBAR" g j j d
wait_for 'gamma +plain +off' 5 || true
expect "d disconnects the host" 'gamma +plain +off' "$(capture)"
# the row reads off at once; the connection restores gamma's keys as it tears down, so poll
expect_soon "flok's keys leave gamma's tmux on disconnect" '^0$' sh -c "tmux -L e2e-gamma list-keys -T prefix | grep -c @flok-request || true"
expect_soon "gamma's prefix is its own again" '^C-b$' tmux -L e2e-gamma show-options -gv prefix
expect_soon "... prefix2 unset again" '^None$' tmux -L e2e-gamma show-options -gv prefix2
expect_soon "... the send-prefix chord gone" '^0$' sh -c "tmux -L e2e-gamma list-keys -T prefix | grep -cE 'prefix +C-a ' || true"
expect_soon "... and the records with it" '^0$' sh -c "tmux -L e2e-gamma show-options -gqv @flok-orig-keys | grep -c . || true"
tmux -L e2e-gamma bind-key -T prefix o select-pane -t :.+
OUT send-keys -t "$SIDEBAR" c
wait_for 'gamma +plain +[0-9]' 15 || true
expect "c connects it again" 'gamma +plain +[0-9]' "$(capture)"
expect "flok's o replaces gamma's own while connected" 'prefix +o +set-option -g @flok-request jump' "$(tmux -L e2e-gamma list-keys -T prefix)"
expect "... and gamma's own is recorded in its server" '^o bind-key +-T prefix +o +select-pane -t :.\+$' "$(tmux -L e2e-gamma show-options -gqv @flok-orig-o)"
expect "... a key gamma had unbound is recorded as such" '^N$' "$(tmux -L e2e-gamma show-options -gqv @flok-orig-N)"
# a mode flip rebuilds the connection: wait for the transition (only a new connection writes
# last_connected), not for a row that may still show the old connection
gamma_lc() { json "$T/state/hosts.json" "next(h.get('last_connected','') for h in s['hosts'] if h['name']=='gamma')"; }
lc=$(gamma_lc)
OUT send-keys -t "$SIDEBAR" m
wait_json "$T/state/hosts.json" "next(h.get('last_connected','') for h in s['hosts'] if h['name']=='gamma') != '$lc'" 15 || true
wait_for 'gamma +full +[0-9]' 10 || true
expect "m flips the mode" 'gamma +full +[0-9]' "$(capture)"
expect "... in the registry too" '"mode": "full"' "$(python3 -c "import json;print(json.dumps([h for h in json.load(open('$T/state/hosts.json'))['hosts'] if h['name']=='gamma'][0]))")"
lc=$(gamma_lc)
OUT send-keys -t "$SIDEBAR" m
wait_json "$T/state/hosts.json" "next(h.get('last_connected','') for h in s['hosts'] if h['name']=='gamma') != '$lc'" 15 || true
wait_for 'gamma +plain +[0-9]' 10 || true
expect "... and back" 'gamma +plain +[0-9]' "$(capture)"
# r reconnects beta: a new serve session replaces the old one (its served record names the pid)
before=$(serve_pid beta)
OUT send-keys -t "$SIDEBAR" g j r
wait_json "$T/hosts/beta/state/served" "s['pid'] != ${before:-0}" 15 || true
wait_hosts "beta=connected gamma=connected" 15 || true
after=$(serve_pid beta)
expect "r reconnects the host (a new serve session)" '^changed$' "$([ -n "$after" ] && [ "$before" != "$after" ] && echo changed || echo "same: $before / $after")"
expect "... and it is connected again" '^beta=connected gamma=connected$' "$(snap_hosts)"

# rotate the front from the shell (prefix N / P / O / S and Alt-1..9 run these). front_after runs
# the command and waits for runtime.json to name the front it should bring; a failure quotes what
# the command said (one lost `host next` on CI left the whole chain one step behind, in silence)
front_is() { local i; for i in $(seq 1 50); do [ "$(rt "r.get('front_host','')")" = "$1" ] && return 0; sleep 0.1; done; return 1; }
front_after() { local name=$1 want=$2 said; shift 2
  said=$("$@" 2>&1 | tr '\n' ' ') || said="rc=$? $said"
  expect_soon "$name ($*: ${said:-no output})" "$want" rt "r.get('front_host','')"; }
front_after "host front local brings local back" '^$' "$BIN" host front local
front_after "host next: local -> beta" '^beta$' "$BIN" host next
front_after "host next: beta -> gamma" '^gamma$' "$BIN" host next
front_after "host next wraps to local" '^$' "$BIN" host next
front_after "host prev: local -> gamma" '^gamma$' "$BIN" host prev
front_after "host last goes back" '^$' "$BIN" host last
expect "runtime.json remembers the previous front" '^gamma$' "$(rt "r.get('previous_front','')")"
front_after "host front 2 is the first host" '^beta$' "$BIN" host front 2
# last server / last session walk the focus history across servers: the front follows
front_after "last server goes back to local" '^$' "$BIN" last server
front_after "... and forth to beta" '^beta$' "$BIN" last server
front_after "last session crosses servers: back to the local session" '^$' "$BIN" last session
front_after "prefix Tab inside a remote session relays last session (beta in front again)" '^beta$' env FLOK_STATE="$T/hosts/beta/state" "$BIN" relay last session
# the servers menu needs a client looking at the outer (the terminal, in real life): attach one from a
# throwaway tmux server acting as the terminal, read the menu through it, close it again
TTYS=e2e-tty-m10
tmux -L "$TTYS" -f /dev/null new-session -d -s t -x 160 -y 45 "tmux -L e2e-outer attach-session -t flok"
sleep 1
rc=0; out=$("$BIN" host menu 2>&1) || rc=$?
expect "host menu opens (tmux ${TMUX_VER}): $out" '^0$' "$rc"
if tmux_at_least 3 0; then
  for _ in $(seq 1 50); do tmux -L "$TTYS" capture-pane -p -t t | grep -q 'beta · full · ' && break; sleep 0.1; done   # the menu, not the sidebar's header
  menu=$(tmux -L "$TTYS" capture-pane -p -t t)
  expect "the menu lists local and the hosts with their state" 'local' "$menu"
  expect "... beta with its mode and agents" 'beta · full · [0-9]' "$menu"
  expect "... the front marked" '▸ ' "$menu"
  # tmux ignores a display-menu while one is still on screen: Escape, then wait for it to go
  menu_gone() { local i; for i in $(seq 1 30); do tmux -L "$TTYS" capture-pane -p -t t | grep -qE '\([1-9]\)' || return 0; sleep 0.1; done; return 1; }
  tmux -L "$TTYS" send-keys -t t Escape
  menu_gone || true
  # the agents menu (prefix A): the sidebar's order with hotkeys, remote agents tagged
  rc=0; out=$("$BIN" menu agents 2>&1) || rc=$?
  expect "the agents menu opens: $out" '^0$' "$rc"
  for _ in $(seq 1 50); do tmux -L "$TTYS" capture-pane -p -t t | grep -qE 'claude.*\(1\)' && break; sleep 0.1; done
  menu=$(tmux -L "$TTYS" capture-pane -p -t t)
  expect "the agents menu lists the agents with hotkeys" 'claude.*\(1\)' "$menu"
  expect "... remote agents tagged with their host" '@(beta|gamma)' "$menu"
  tmux -L "$TTYS" send-keys -t t Escape
  menu_gone || true
  # the sessions menu (prefix S): the sessions of the server in front (beta), the current one marked
  rc=0; out=$("$BIN" menu sessions 2>&1) || rc=$?
  expect "the sessions menu opens: $out" '^0$' "$rc"
  for _ in $(seq 1 50); do tmux -L "$TTYS" capture-pane -p -t t | grep -qE 'Remote.*\(1\)' && break; sleep 0.1; done
  menu=$(tmux -L "$TTYS" capture-pane -p -t t)
  expect "the sessions menu is titled after the front server" '─ sessions · beta ─' "$menu"   # the menu's frame, not the sidebar's header
  expect "... lists its sessions with hotkeys" 'Remote · 1 agent +\(1\)' "$menu"
  expect "... the current one marked" '▸ . Remote' "$menu"
  expect "... and links to the other menus" 'agents… +\(A\)' "$menu"
  tmux -L "$TTYS" send-keys -t t Escape
  menu_gone || true
  # a key inside a remote session relays the menu to this machine (prefix A there)
  FLOK_STATE=$T/hosts/beta/state "$BIN" relay menu agents
  for _ in $(seq 1 50); do tmux -L "$TTYS" capture-pane -p -t t | grep -qE 'claude.*\(1\)' && break; sleep 0.1; done
  expect "prefix A inside a remote session opens the agents menu here" 'claude.*\(1\)' "$(tmux -L "$TTYS" capture-pane -p -t t)"
  tmux -L "$TTYS" send-keys -t t Escape
  menu_gone || true
  # with local in front the sessions menu lists the local sessions. `flok menu` reads the front
  # from snapshot.json, which the sidebar publishes only after the swap landed in runtime.json:
  # wait for that one and for the panel, not for runtime.json alone, or the menu is still beta's
  "$BIN" host front local >/dev/null; front_is "" || true
  snap_front() { json "$SNAP" "s.get('front_host','')"; }
  expect_soon -t 10 "host front local: the sidebar publishes local in front" '^$' snap_front
  expect_soon "... and marks it in the servers panel" '^▶. local' capture
  rc=0; out=$("$BIN" menu sessions 2>&1) || rc=$?
  expect "the sessions menu opens for local: $out" '^0$' "$rc"
  menu_screen() { tmux -L "$TTYS" capture-pane -p -t t; }
  expect_soon "with local in front the sessions menu lists the local sessions" '─ sessions · local ─' menu_screen
  menu=$(menu_screen)
  expect "... Alpha first with its hotkey" 'Alpha.*\(1\)' "$menu"
  expect "... the current one marked" '▸ . (Alpha|Beta)' "$menu"
  tmux -L "$TTYS" send-keys -t t Escape
  menu_gone || true
  "$BIN" host front 2 >/dev/null; front_is beta || true
fi
tmux -L "$TTYS" kill-server 2>/dev/null || true
sleep 0.5
FLOK_STATE=$T/hosts/beta/state "$BIN" relay host next   # prefix N inside beta's session
front_is gamma || true; expect "a server key inside a remote session rotates the front" '^gamma$' "$(rt "r.get('front_host','')")"
"$BIN" host front local >/dev/null; front_is "" || true

# disconnect from the CLI, remove with the x key: the sidebar and the registry stay in step
"$BIN" host disconnect gamma >/dev/null
for _ in $(seq 1 50); do OUT list-windows -t flok -F '#{window_name}' | grep -q flok-host-gamma || break; sleep 0.1; done
expect "disconnect kills gamma's parked window" '^0$' "$(OUT list-windows -t flok -F '#{window_name}' | grep -c flok-host-gamma || true)"
wait_for 'gamma +plain +off' 5 || true
expect "gamma's row reads off" 'gamma +plain +off' "$(capture)"
expect_soon "gamma's own binding of o is back after the disconnect" 'prefix +o +select-pane -t :.\+' tmux -L e2e-gamma list-keys -T prefix
servers_panel || true
OUT send-keys -t "$SIDEBAR" g j j x
wait_for 'remove gamma\? y/n' 3 || true
expect "x asks before removing" 'remove gamma\? y/n' "$(capture)"
OUT send-keys -t "$SIDEBAR" n
wait_gone 'remove gamma' 3 || true
expect "n keeps the host" 'gamma +plain +off' "$(capture)"
OUT send-keys -t "$SIDEBAR" x y
for _ in $(seq 1 50); do capture | grep -q 'gamma' || break; sleep 0.1; done
expect "x y removes the host: the row is gone" '^0$' "$(capture | grep -c 'gamma' || true)"
expect "... and so is the registry entry" '^beta$' "$("$BIN" host list --names)"

# --- part 5: install flok on a host from here ----------------------------------------------
fake_host zeta
printf '#!/bin/sh\necho "sh: flok: command not found" >&2\nexit 127\n' > "$FAKE/hosts/zeta/bin/flok"   # tmux there, no flok
# registered with a flok path that is not there (a moved binary): no flok, and the manager does not
# go looking (on a developer's Mac its probe would find the Homebrew flok of this very machine)
"$BIN" host add zeta zeta --flok /nonexistent/flok >/dev/null
wait_for 'zeta +full +no flok' 25 || true
expect "a host with tmux but no flok reads no flok" 'zeta +full +no flok' "$(capture)"
expect "... and the footer says how to fix it (wrapped at 28 columns)" 'zeta: no flok there · I' "$(capture)"
rc=0; out=$("$BIN" host install zeta 2>&1) || rc=$?
expect "host install pushes this binary (same OS and CPU): $out" '^0$' "$rc"
expect "... to ~/.local/bin on the host" "installed flok .* at $T/hosts/zeta/home/.local/bin/flok" "$out"
expect "the pushed flok runs there" '^flok ' "$("$T/hosts/zeta/home/.local/bin/flok" version)"
expect "hosts.json records the path" "\"flok\": \"$T/hosts/zeta/home/.local/bin/flok\"" "$(cat "$T/state/hosts.json")"
expect "the sidebar was told it reconnects by itself" 'the sidebar reconnects zeta now' "$out"
wait_hosts "beta=connected zeta=connected" 25 || true
expect "the sidebar reconnected zeta by itself" '^beta=connected zeta=connected$' "$(snap_hosts)"
# I on the row: an upgrade in place (same path) through a popup (3.2+) or a window, then a reconnect request
before=$(serve_pid zeta)
tmux -L "$TTYS" -f /dev/null new-session -d -s t -x 160 -y 45 "tmux -L e2e-outer attach-session -t flok"
sleep 1
servers_panel || true
OUT send-keys -t "$SIDEBAR" G I
if tmux_at_least 3 2; then
  for _ in $(seq 1 150); do tmux -L "$TTYS" capture-pane -p -t t | grep -q 'press Enter to close' && break; sleep 0.1; done
  shown=$(tmux -L "$TTYS" capture-pane -p -t t)
  expect "I opens the install in a popup" 'installed flok .* at ' "$shown"   # the path wraps inside a narrow popup
  expect "... an upgrade in place asks the sidebar to reconnect" 'zeta reconnects now' "$shown"
  tmux -L "$TTYS" send-keys -t t Enter
else
  for _ in $(seq 1 150); do OUT capture-pane -p -t flok-install-zeta 2>/dev/null | grep -q 'press Enter to close' && break; sleep 0.1; done
  shown=$(OUT capture-pane -p -t flok-install-zeta 2>/dev/null)
  expect "I opens the install in a window on a tmux without popups" 'installed flok .* at ' "$shown"
  OUT send-keys -t flok-install-zeta Enter
fi
kill_server "$TTYS"
wait_json "$T/hosts/zeta/state/served" "s['pid'] != ${before:-0}" 15 || true
wait_hosts "beta=connected zeta=connected" 25 || true
after=$(serve_pid zeta)
expect "the reconnect started a new serve there" '^changed$' "$([ -n "$after" ] && [ "$before" != "$after" ] && echo changed || echo "same: $before / $after")"

# down leaves the remote servers alone
"$BIN" down
expect_soon "the outer is gone" '^gone$' server_state e2e-outer
expect "beta's tmux survives flok down" 'Remote' "$(tmux -L e2e-beta list-sessions -F '#{session_name}')"
expect "gamma's tmux survives flok down" 'Remote' "$(tmux -L e2e-gamma list-sessions -F '#{session_name}')"
finish
