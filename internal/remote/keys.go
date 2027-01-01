package remote

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/tmux"
)

// KeyCommand is one flok action bound in a host's prefix table while the host is connected:
// the same keys as the local tmux snippet, `?` excepted (tmux's own list-keys stays there).
type KeyCommand struct{ Key, Cmd string }

// KeyCommands in binding order: the agent keys (u keep-awake, U the relay link, v the session log), the three menus
// (A agents, S sessions, @ servers), then the server keys (N/P next and previous server, O the
// last one, F1…F9 a server by position, local first).
var KeyCommands = append([]KeyCommand{
	{"b", "toggle"}, {"B", "hide"}, {"g", "focus"}, {"o", "jump"}, {"a", "next"}, {"u", "keep-awake"}, {"U", "link"}, {"v", "log"},
	{"A", "menu agents"}, {"S", "menu sessions"}, {"@", "menu servers"},
	{"N", "host next"}, {"P", "host prev"}, {"O", "host last"},
}, serverDigits()...)

// legacyKeyCommands are what bindings from before the menus may still relay, and what an older
// snippet may still have on a key (A was prev, S the servers menu).
var legacyKeyCommands = []string{"prev", "host menu"}

// lastKeyCommands go back to the previously focused session, window, pane or server across
// every server (the sidebar's focus history); they have no default key and are bound through
// [keys] map.
var lastKeyCommands = []string{"last session", "last window", "last pane", "last server", "last agent"}

// KeyMap turns [keys] map (tmux key → flok key command) into bindings, sorted by key; bad
// lists the entries that name no flok key command, as "key → command".
func KeyMap(m map[string]string) (cmds []KeyCommand, bad []string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cmd := strings.Join(strings.Fields(m[k]), " ")
		if strings.TrimSpace(k) == "" || !IsKeyCommand(cmd) || isLegacy(cmd) {
			bad = append(bad, k+" → "+m[k])
			continue
		}
		cmds = append(cmds, KeyCommand{strings.TrimSpace(k), cmd})
	}
	return cmds, bad
}

// withExtra is the key set with the mapped keys: a mapped key replaces flok's default on that
// key, the rest are appended in map order.
func withExtra(base, extra []KeyCommand) []KeyCommand {
	if len(extra) == 0 {
		return base
	}
	mapped := map[string]bool{}
	for _, e := range extra {
		mapped[e.Key] = true
	}
	out := make([]KeyCommand, 0, len(base)+len(extra))
	for _, k := range base {
		if !mapped[k.Key] {
			out = append(out, k)
		}
	}
	return append(out, extra...)
}

// LocalKeySet is what the sidebar binds locally: the snippet's keys with the mapped ones.
func LocalKeySet(extra []KeyCommand) []KeyCommand { return withExtra(LocalKeyCommands, extra) }

func isLegacy(cmd string) bool {
	for _, c := range legacyKeyCommands {
		if c == cmd {
			return true
		}
	}
	return false
}

// LocalKeyCommands are the bindings the tmux snippet (`flok install --tmux`) makes in the local
// inner server, with their arguments; the sidebar binds the missing ones at start.
var LocalKeyCommands = append([]KeyCommand{
	{"a", "next --client '#{client_tty}'"}, {"o", "jump --client '#{client_tty}'"},
	{"b", "toggle"}, {"B", "hide"}, {"g", "focus"}, {"u", "keep-awake --notify"}, {"U", "link --notify"}, {"v", "log --open"},
	{"?", "keys --open --client '#{client_tty}'"},
	{"A", "menu agents"}, {"S", "menu sessions"}, {"@", "menu servers"},
	{"N", "host next"}, {"P", "host prev"}, {"O", "host last"},
}, serverDigits()...)

// serverDigits are F1 … F9: bring server N to the front (1 = local, then the hosts in registry
// order). Function keys are unbound in stock tmux (Alt-1 … Alt-5 select layouts there) and
// reach tmux from every terminal.
func serverDigits() []KeyCommand {
	var out []KeyCommand
	for i := 1; i <= 9; i++ {
		out = append(out, KeyCommand{"F" + string(rune('0'+i)), "host front " + string(rune('0'+i))})
	}
	return out
}

func keyNames(cmds []KeyCommand) []string {
	out := make([]string, 0, len(cmds))
	for _, k := range cmds {
		out = append(out, k.Key)
	}
	return out
}

// IsKeyCommand says whether cmd is one a remote key may ask for.
func IsKeyCommand(cmd string) bool {
	for _, k := range KeyCommands {
		if k.Cmd == cmd {
			return true
		}
	}
	return isLegacy(cmd) || slices.Contains(lastKeyCommands, cmd)
}

// RequestOption is the tmux user option a plain-mode binding sets; the local poller reads it
// with its next snapshot and clears it. Full-mode bindings go through `flok relay` instead.
const RequestOption = tmux.RequestOption

// keyArg is a key name as a tmux argument: a bare ";" would end the command, tmux reads "\;".
func keyArg(key string) string {
	if key == ";" {
		return `\;`
	}
	return key
}

// Binder turns a key set into the one tmux invocation that binds it.
type Binder func(set []KeyCommand) []string

// RelayBinder binds every key to `<flok> relay <cmd>` (full mode: the host's serve forwards
// the request at once).
func RelayBinder(flok string) Binder {
	return func(set []KeyCommand) []string {
		var args []string
		for i, k := range set {
			if i > 0 {
				args = append(args, ";")
			}
			args = append(args, "bind-key", "-T", "prefix", keyArg(k.Key), "run-shell", "-b", tmux.ShellQuote(flok)+" relay "+k.Cmd)
		}
		return args
	}
}

// OptionBinder binds every key to setting RequestOption (plain mode: no flok on the host).
func OptionBinder() Binder {
	return func(set []KeyCommand) []string {
		var args []string
		for i, k := range set {
			if i > 0 {
				args = append(args, ";")
			}
			args = append(args, "bind-key", "-T", "prefix", keyArg(k.Key), "set-option", "-g", RequestOption, k.Cmd)
		}
		return args
	}
}

// BindRelayArgs and BindOptionArgs bind flok's default key set.
func BindRelayArgs(flok string) []string { return RelayBinder(flok)(KeyCommands) }
func BindOptionArgs() []string           { return OptionBinder()(KeyCommands) }

// UnbindArgs removes the given keys from the prefix table, as one tmux invocation.
func UnbindArgs(keys []string) []string {
	var args []string
	for i, k := range keys {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, "unbind-key", "-T", "prefix", keyArg(k))
	}
	return args
}

// recordOption names the tmux user option in which flok notes what a server had before flok
// changed one of its keys or its prefix: "<key>" alone (nothing was bound) or "<key> bind-key …"
// (the line list-keys printed) for a key, "prefix <key>" and "prefix2 <key>" for the prefix
// options, and under "keys" the list of keys a session holds. The notes live in the server
// next to the bindings, so whatever ends a session (a killed serve, a mode flip, a crash
// between unbind and rebind) the next flok on that server still knows what to give back, and
// never mistakes a leftover of its own for the host's binding.
func recordOption(name string) string { return "@flok-orig-" + keyToken(name) }

// keyToken is a key name as it goes into the records: ";" would end a tmux command wherever it
// ends an argument (the option name, the held list), so it travels as "semicolon".
func keyToken(key string) string {
	if key == ";" {
		return "semicolon"
	}
	return key
}

func keyFromToken(tok string) string {
	if tok == "semicolon" {
		return ";"
	}
	return tok
}

const heldRecord = "keys" // recordOption("keys") = "keys b B g … C-a C-b"

// serverKeys is what a round trip tells about flok's keys on a server: its prefix options,
// the current binding of each key and the records an earlier flok session left, if any.
type serverKeys struct {
	prefix, prefix2 string
	current         map[string]prefixBinding
	record          map[string]string // name -> the rest of the note; present = a session holds it
}

// readServerKeys reads the prefix options, the prefix table and the records of the given keys
// in one tmux invocation (a second one fetches the records of keys an earlier session held
// beyond those: its prefix chords).
func readServerKeys(c tmux.Client, keys []string) serverKeys {
	sk := serverKeys{current: map[string]prefixBinding{}, record: map[string]string{}}
	args := []string{"show-options", "-gv", "prefix", ";", "show-options", "-gv", "prefix2", ";", "list-keys", "-T", "prefix"}
	for _, n := range append([]string{heldRecord, "prefix", "prefix2"}, keys...) {
		args = append(args, ";", "show-options", "-gqv", recordOption(n))
	}
	out, err := c.Run(args...)
	if err != nil {
		return sk
	}
	lines := strings.Split(tmux.Decode(out, tmux.Escapes(c)), "\n")
	if len(lines) >= 2 {
		sk.prefix, sk.prefix2 = strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
		lines = lines[2:]
	}
	sk.parse(lines)
	var more [][]string
	for _, tok := range strings.Fields(sk.record[heldRecord]) {
		if k := keyFromToken(tok); !slices.Contains(keys, k) {
			if _, ok := sk.record[k]; ok {
				continue
			}
			more = append(more, []string{"show-options", "-gqv", recordOption(k)})
		}
	}
	if len(more) > 0 {
		if out, err := c.Run(joinCmds(more)...); err == nil {
			sk.parse(strings.Split(tmux.Decode(out, tmux.Escapes(c)), "\n"))
		}
	}
	return sk
}

// parse sorts output lines into bindings (list-keys lines) and records ("<name> <rest>").
func (sk *serverKeys) parse(lines []string) {
	var bindLines []string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
		case strings.HasPrefix(t, "bind-key"):
			bindLines = append(bindLines, line)
		default:
			name, rest, _ := strings.Cut(t, " ")
			sk.record[keyFromToken(name)] = strings.TrimSpace(rest)
		}
	}
	for _, b := range parsePrefixBindings(strings.Join(bindLines, "\n")) {
		sk.current[b.key] = b
	}
}

// original is what the server should get back on key: the record when flok already holds the
// key, else what is bound now, unless that is a binding of flok's own remote kind.
func (sk serverKeys) original(key string) string {
	if rec, held := sk.record[key]; held {
		return rec
	}
	if b, ok := sk.current[key]; ok && !b.ours {
		return b.line
	}
	return ""
}

// joinCmds flattens tmux commands into one invocation's arguments.
func joinCmds(cmds [][]string) []string {
	var args []string
	for i, c := range cmds {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, c...)
	}
	return args
}

// prefixBinding is one line of `list-keys -T prefix`.
type prefixBinding struct {
	key, cmd, line string
	ours           bool   // flok's remote binding (relay or request option), this or an earlier session
	flok           bool   // ours, or any other command running flok (the local snippet)
	sub            string // the flok command a local binding runs ("prev", "menu agents"), "" when not flok's
}

func prefixBindings(c tmux.Client) []prefixBinding {
	out, err := c.Run("list-keys", "-T", "prefix")
	if err != nil {
		return nil
	}
	return parsePrefixBindings(tmux.Decode(out, tmux.Escapes(c)))
}

func parsePrefixBindings(out string) []prefixBinding {
	var list []prefixBinding
	for _, line := range strings.Split(out, "\n") {
		w := SplitTmuxWords(line)
		for i := 0; i+2 < len(w); i++ {
			if w[i] == "-T" && w[i+1] == "prefix" {
				cmd := strings.Join(w[i+3:], " ")
				ours := strings.Contains(line, "set-option -g "+RequestOption) || strings.Contains(cmd, "flok relay ") || strings.Contains(cmd, "flok' relay ")
				sub := flokSub(cmd)
				list = append(list, prefixBinding{key: w[i+2], cmd: cmd, line: strings.TrimSpace(line), ours: ours, flok: ours || sub != "", sub: sub})
				break
			}
		}
	}
	return list
}

// flokSub names the flok key command a binding runs (any path to flok, the snippet's bare
// `flok` included): "next", "menu agents", "host front 1", or one of the commands older
// snippets bound ("prev", "host menu"). "" when the binding is not flok's.
func flokSub(cmd string) string {
	if !strings.Contains(cmd, "flok") {
		return ""
	}
	subs := append(slices.Clone(legacyKeyCommands), lastKeyCommands...)
	for _, k := range LocalKeyCommands {
		subs = append(subs, cmdWords(k.Cmd))
	}
	best := ""
	for _, sub := range subs {
		if len(sub) <= len(best) {
			continue
		}
		for _, lead := range []string{"flok ", "flok' "} {
			if i := strings.Index(cmd, lead+sub); i >= 0 {
				if rest := cmd[i+len(lead)+len(sub):]; rest == "" || rest[0] == ' ' || rest[0] == '"' || rest[0] == ';' {
					best = sub
				}
			}
		}
	}
	return best
}

// flokBin is the binary a flok binding runs: "flok" (the snippet, found on PATH) or a path
// ("/opt/homebrew/bin/flok"); "" when the command is not flok's.
func flokBin(cmd string) string {
	for _, lead := range []string{"flok' ", "flok "} {
		i := strings.Index(cmd, lead)
		if i < 0 {
			continue
		}
		end := i + len("flok")
		start := strings.LastIndexAny(cmd[:end], " '\"(=;|&") + 1 // a wrapper's msg=$(flok … is bare flok
		return cmd[start:end]
	}
	return ""
}

// flokUsable says whether a flok binding still works: it runs this flok, bare `flok` (the
// snippet leaves the lookup to PATH), or another flok that exists (the snippet's path while a
// development build runs the sidebar). A binding whose binary is gone (a symlink removed, a
// build directory moved) is an earlier sidebar's and is rebound, or every key answers
// "returned 127".
func flokUsable(cmd, flok string) bool {
	bin := flokBin(cmd)
	if bin == "" || bin == flok || !filepath.IsAbs(bin) { // bare flok, ~/…: the shell decides
		return true
	}
	_, err := os.Stat(bin)
	return err == nil
}

// cmdWords is a key command without its flags: "next --client '#{client_tty}'" → "next".
func cmdWords(cmd string) string {
	var words []string
	for _, w := range strings.Fields(cmd) {
		if strings.HasPrefix(w, "-") {
			break
		}
		words = append(words, w)
	}
	return strings.Join(words, " ")
}

// bindArgs turns saved bind-key lines back into one batch of commands (a `;` word inside a
// line is escaped so tmux keeps it in that binding).
func bindArgs(lines []string) []string {
	var args []string
	for _, line := range lines {
		w := SplitTmuxWords(line)
		if len(w) < 2 || w[0] != "bind-key" {
			continue
		}
		if len(args) > 0 {
			args = append(args, ";")
		}
		for _, word := range w {
			if strings.HasSuffix(word, ";") {
				word = word[:len(word)-1] + "\\;"
			}
			args = append(args, word)
		}
	}
	return args
}

// LocalKeysFile records what the sidebar bound in the local inner server, so `flok down` (or
// the next sidebar) can undo exactly that.
const LocalKeysFile = "keys.json"

// LocalKeys is the content of LocalKeysFile.
type LocalKeys struct {
	Installed []string `json:"installed"`       // keys flok bound
	Saved     []string `json:"saved,omitempty"` // the server's own bindings flok replaced (mode all)
}

// bindLocalArgs binds keys to `<flok> <cmd>` in the local server.
func bindLocalArgs(flok string, cmds []KeyCommand) []string {
	var args []string
	for i, k := range cmds {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, "bind-key", "-T", "prefix", keyArg(k.Key), "run-shell", "-b", tmux.ShellQuote(flok)+" "+k.Cmd)
	}
	return args
}

// InstallLocalKeys binds flok's keys in the local inner server: mode "missing" binds only keys
// that are not bound at all (tmux's own `o` and `?` stay), "all" binds every key and saves what
// was there, "off" does nothing. Keys already running flok's command for that key (the snippet)
// are left as they are; a key running a flok command flok no longer binds there (an older
// snippet's `A` = prev or `S` = the servers menu, an earlier sidebar), or running flok through
// a binary that no longer exists (an earlier sidebar started from a path that is gone), is
// brought up to date in both modes and only unbound by the restore: putting the
// old line back would make the next start find it again, long after the snippet was fixed
// (the snippet re-creates it on the next reload if it was not). Any other command is the
// user's. What was done is recorded in <dir>/keys.json; conflicts lists the keys left alone in
// mode missing with their current command, stale the keys an older snippet had (key → that
// command).
func InstallLocalKeys(c tmux.Client, dir, flok, mode string, extra []KeyCommand) (installed []string, conflicts, stale map[string]string) {
	conflicts, stale = map[string]string{}, map[string]string{}
	if mode == "off" || flok == "" {
		return nil, conflicts, stale
	}
	forced := map[string]bool{} // [keys] map: bound whatever the key held, the old binding saved
	for _, e := range extra {
		forced[e.Key] = true
	}
	current := map[string]prefixBinding{}
	for _, b := range prefixBindings(c) {
		current[b.key] = b
	}
	st := loadLocalKeys(dir)
	have := map[string]bool{}
	for _, k := range st.Installed {
		have[k] = true
	}
	var todo []KeyCommand
	for _, k := range LocalKeySet(extra) {
		b, bound := current[k.Key]
		switch {
		case bound && (b.ours || b.sub == cmdWords(k.Cmd)) && flokUsable(b.cmd, flok):
			continue // the snippet, or an earlier sidebar
		case bound && isLegacy(b.sub): // flok's own, from before this key changed: update it
			stale[k.Key] = b.sub
		case bound && b.flok && !flokUsable(b.cmd, flok): // flok's own, through a binary that is gone: rebind
		case bound && mode != "all" && !forced[k.Key]:
			conflicts[k.Key] = b.cmd
			continue
		case bound: // mode all, or a mapped key: remember what it was, once
			if !have[k.Key] {
				st.Saved = append(st.Saved, b.line)
			}
		}
		todo = append(todo, k)
		if !have[k.Key] {
			st.Installed = append(st.Installed, k.Key)
			have[k.Key] = true
		}
		installed = append(installed, k.Key)
	}
	if len(todo) > 0 {
		_, _ = c.Run(bindLocalArgs(flok, todo)...)
	}
	if len(st.Installed) > 0 {
		_ = state.WriteJSONAtomic(filepath.Join(dir, LocalKeysFile), st)
	}
	return installed, conflicts, stale
}

func loadLocalKeys(dir string) LocalKeys {
	var st LocalKeys
	if data, err := os.ReadFile(filepath.Join(dir, LocalKeysFile)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

// RestoreLocalKeys undoes InstallLocalKeys: flok's keys go, the server's own come back (a saved
// line that is itself an older snippet's flok binding stays gone, see InstallLocalKeys), the
// record is removed. Safe to call twice.
func RestoreLocalKeys(c tmux.Client, dir string) error {
	st := loadLocalKeys(dir)
	if len(st.Installed) == 0 {
		return nil
	}
	sort.Strings(st.Installed)
	if _, err := c.Run(UnbindArgs(st.Installed)...); err != nil && !errors.Is(err, os.ErrNotExist) {
		if !strings.Contains(err.Error(), "no server running") {
			return err
		}
	}
	var keep []string
	for _, line := range st.Saved {
		if !isLegacy(flokSub(line)) {
			keep = append(keep, line)
		}
	}
	if args := bindArgs(keep); len(args) > 0 {
		_, _ = c.Run(args...)
	}
	return os.Remove(filepath.Join(dir, LocalKeysFile))
}

// LocalKeyStatus reports, for every key of the snippet and the mapped ones, what the local
// server has: "flok", "flok <cmd>" for an older snippet's flok command on that key, ""
// (unbound) or the other command bound there.
func LocalKeyStatus(c tmux.Client, extra []KeyCommand) map[string]string {
	status := map[string]string{}
	current := map[string]prefixBinding{}
	for _, b := range prefixBindings(c) {
		current[b.key] = b
	}
	for _, k := range LocalKeySet(extra) {
		if b, ok := current[k.Key]; ok {
			if b.ours || b.sub == cmdWords(k.Cmd) {
				status[k.Key] = "flok"
			} else if isLegacy(b.sub) {
				status[k.Key] = "flok " + b.sub
			} else {
				status[k.Key] = b.cmd
			}
		} else {
			status[k.Key] = ""
		}
	}
	return status
}

// Keys are flok's bindings installed on one tmux server, with the local prefix mirrored there
// when asked: the host's tmux takes it as `prefix`, keeps its own as `prefix2` (when that was
// None) and gets `<local> send-prefix` and `<own> send-prefix -2` bound, so the chords typed at
// home work inside its sessions and its native ones still do. The host's own bindings and
// prefix options are recorded in the server (recordOption) in the same invocation that changes
// them, and an install reads the records first: a key an earlier session still holds keeps its
// recorded original instead of adopting flok's leftover, so the restore puts the host's
// bindings back whatever happened in between.
type Keys struct {
	mu     sync.Mutex
	c      tmux.Client
	bind   Binder
	extra  []KeyCommand // the mapped keys ([keys] map) on top of flok's default set
	prefix string       // the local prefix to mirror; "" = leave the host's alone
	bound  []string     // every key this session holds: flok's, then the prefix chords
	saved  []string     // the host's own bindings of those, as list-keys printed them
	orig   prefixState
	closed bool
}

// prefixState is what the prefix mirror changed on the server and what it was.
type prefixState struct {
	mirrored   bool   // prefix set to the local one
	prefix     string // the host's own prefix
	setPrefix2 bool   // prefix2 set to the host's own prefix (it was None)
	prefix2    string // what prefix2 was
}

// InstallKeys records the host's bindings of flok's keys and binds flok's (the default set
// with the mapped extra keys, through bind); prefix, when not empty, is the local prefix the
// host's tmux takes while the keys are installed.
func InstallKeys(c tmux.Client, bind Binder, prefix string, extra []KeyCommand) *Keys {
	k := &Keys{c: c, bind: bind, prefix: prefix, extra: extra}
	k.install()
	return k
}

func (k *Keys) install() {
	set := withExtra(KeyCommands, k.extra)
	base := keyNames(set)
	want := base
	if k.prefix != "" {
		want = append(slices.Clone(base), k.prefix)
	}
	sk := readServerKeys(k.c, want)
	own, own2 := sk.prefix, sk.prefix2
	if v, ok := sk.record["prefix"]; ok { // taken by a session that did not give it back
		own = v
	}
	if v, ok := sk.record["prefix2"]; ok {
		own2 = v
	}
	var ps prefixState
	var chords []KeyCommand
	if k.prefix != "" && k.prefix != "None" && own != "" && own != k.prefix {
		ps = prefixState{mirrored: true, prefix: own, prefix2: own2}
		chords = append(chords, KeyCommand{k.prefix, "send-prefix"})
		if own2 == "None" {
			ps.setPrefix2 = true
			chords = append(chords, KeyCommand{own, "send-prefix -2"})
		}
	}
	bound := slices.Clone(base)
	for _, ch := range chords {
		bound = append(bound, ch.Key)
	}
	var saved []string
	var cmds [][]string
	held := make([]string, 0, len(bound))
	for _, key := range bound {
		held = append(held, keyToken(key))
		val := keyToken(key)
		if orig := sk.original(key); orig != "" {
			saved = append(saved, orig)
			val += " " + orig
		}
		cmds = append(cmds, []string{"set-option", "-g", recordOption(key), val})
	}
	if ps.mirrored {
		cmds = append(cmds, []string{"set-option", "-g", recordOption("prefix"), "prefix " + ps.prefix}, []string{"set-option", "-g", "prefix", k.prefix})
		if ps.setPrefix2 {
			cmds = append(cmds, []string{"set-option", "-g", recordOption("prefix2"), "prefix2 " + ps.prefix2}, []string{"set-option", "-g", "prefix2", ps.prefix})
		}
	}
	cmds = append(cmds, []string{"set-option", "-g", recordOption(heldRecord), heldRecord + " " + strings.Join(held, " ")}, k.bind(set))
	for _, ch := range chords {
		cmds = append(cmds, append([]string{"bind-key", "-T", "prefix", ch.Key}, strings.Fields(ch.Cmd)...))
	}
	// what an earlier session held beyond this one's set goes back now: its prefix chords, or
	// a prefix it took when this one does not
	var stale, staleSaved []string
	for _, tok := range strings.Fields(sk.record[heldRecord]) {
		if key := keyFromToken(tok); !slices.Contains(bound, key) {
			stale = append(stale, key)
			if orig := sk.original(key); orig != "" {
				staleSaved = append(staleSaved, orig)
			}
		}
	}
	_, heldPrefix := sk.record["prefix"]
	_, heldPrefix2 := sk.record["prefix2"]
	if left := (prefixState{mirrored: heldPrefix && !ps.mirrored, prefix: own, setPrefix2: heldPrefix2 && !ps.mirrored, prefix2: own2}); len(stale) > 0 || left.mirrored {
		cmds = append(cmds, restoreCmds(stale, staleSaved, left, false)...)
	}
	_, _ = k.c.Run(joinCmds(cmds)...)
	k.bound, k.saved, k.orig = bound, saved, ps
}

// restoreCmds undoes what a session did: its keys go, the host's own come back, the prefix
// options too, and the records are dropped (the held list with them when dropHeld).
func restoreCmds(keys, saved []string, ps prefixState, dropHeld bool) [][]string {
	var cmds [][]string
	for _, key := range keys {
		cmds = append(cmds, []string{"unbind-key", "-T", "prefix", keyArg(key)})
	}
	for _, line := range saved {
		if b := bindArgs([]string{line}); len(b) > 0 {
			cmds = append(cmds, b)
		}
	}
	if ps.mirrored {
		cmds = append(cmds, []string{"set-option", "-g", "prefix", ps.prefix})
	}
	if ps.setPrefix2 {
		cmds = append(cmds, []string{"set-option", "-g", "prefix2", ps.prefix2})
	}
	for _, key := range keys {
		cmds = append(cmds, []string{"set-option", "-gqu", recordOption(key)})
	}
	if ps.mirrored {
		cmds = append(cmds, []string{"set-option", "-gqu", recordOption("prefix")})
	}
	if ps.setPrefix2 {
		cmds = append(cmds, []string{"set-option", "-gqu", recordOption("prefix2")})
	}
	if dropHeld {
		cmds = append(cmds, []string{"set-option", "-gqu", recordOption(heldRecord)})
	}
	return cmds
}

// SetPrefix mirrors another local prefix (full mode learns it after the hello); "" gives the
// host its own back. A no-op when nothing changes or after Restore.
func (k *Keys) SetPrefix(prefix string) { k.SetKeys(prefix, k.extra) }

// SetKeys is SetPrefix with the mapped keys as well (full mode learns both from the prefix
// frame): the set is installed again when either changed.
func (k *Keys) SetKeys(prefix string, extra []KeyCommand) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed || (k.prefix == prefix && slices.Equal(k.extra, extra)) {
		return
	}
	k.prefix, k.extra = prefix, extra
	k.install()
}

// Rebind installs flok's keys again on a restarted server (fresh bindings, fresh records).
func (k *Keys) Rebind() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.closed {
		k.install()
	}
}

// Restore removes flok's keys, puts the host's own bindings and prefix back and drops the
// records, in one tmux invocation; later Rebinds are ignored.
func (k *Keys) Restore() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closed = true
	_, _ = k.c.Run(joinCmds(restoreCmds(k.bound, k.saved, k.orig, true))...)
}

// SplitTmuxWords splits a tmux command line the way tmux's own parser does for the simple
// cases list-keys prints: whitespace separates words, double and single quotes group them, a
// backslash escapes the next character inside double quotes and outside quotes.
func SplitTmuxWords(line string) []string {
	var words []string
	var cur strings.Builder
	in := false
	quote := byte(0)
	flush := func() {
		if in {
			words = append(words, cur.String())
			cur.Reset()
			in = false
		}
	}
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case quote == '\'':
			if ch == '\'' {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
		case quote == '"':
			switch {
			case ch == '"':
				quote = 0
			case ch == '\\' && i+1 < len(line):
				i++
				cur.WriteByte(line[i])
			default:
				cur.WriteByte(ch)
			}
		case ch == '"' || ch == '\'':
			quote, in = ch, true
		case ch == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
			in = true
		case ch == ' ' || ch == '\t':
			flush()
		case ch == '{' && !in:
			// a brace group, as tmux 3.7 prints command arguments ({ join-pane }): one word,
			// braces included, up to the matching close; tmux takes it back only in that form
			if j := braceEnd(line, i); j > i {
				words = append(words, line[i:j+1])
				i = j
				continue
			}
			cur.WriteByte(ch)
			in = true
		default:
			cur.WriteByte(ch)
			in = true
		}
	}
	flush()
	return words
}

// braceEnd returns the index of the } closing the group that opens at line[i], or -1; braces
// inside quotes do not count.
func braceEnd(line string, i int) int {
	depth := 0
	var quote byte
	for j := i; j < len(line); j++ {
		ch := line[j]
		switch {
		case quote != 0:
			if ch == '\\' && quote == '"' && j+1 < len(line) {
				j++
			} else if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'':
			quote = ch
		case ch == '{':
			depth++
		case ch == '}':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}
