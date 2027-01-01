// Package install wires flok into Claude Code (settings.json hooks), Copilot CLI
// (~/.copilot/hooks) and prints the tmux.conf snippet. Every writer is idempotent.
package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/tmux"
)

var ClaudeEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure",
	"PermissionRequest", "Notification", "Stop", "StopFailure", "SessionEnd"}

var CopilotEvents = []string{"sessionStart", "sessionEnd", "userPromptSubmitted", "preToolUse", "postToolUse",
	"postToolUseFailure", "permissionRequest", "notification", "agentStop", "errorOccurred"}

const claudeMarker = " hook claude"

const legacyCopilotFile = "tmux-herdr.json"

func ClaudeCommand(bin string) string { return tmux.ShellQuote(bin) + claudeMarker }

// ours says whether a hook command is flok's: the program in front of marker is called flok (or
// tmux-herdr, its name before the rename), wherever it lives. A wrapper of the user's that happens
// to end in "hook claude" is not.
func ours(command, marker string) bool {
	bin := hookBinary(command, marker)
	return bin != "" && (filepath.Base(bin) == "flok" || filepath.Base(bin) == "tmux-herdr")
}

// hookBinary is the program in front of marker, "" without one.
func hookBinary(command, marker string) string {
	i := strings.Index(command, marker)
	if i <= 0 {
		return ""
	}
	return strings.Trim(command[:i], `'" `)
}

// readSettings parses a settings file; a missing one is empty. Numbers keep their digits.
func readSettings(path string) (settings map[string]any, data []byte, err error) {
	settings = map[string]any{}
	data, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&settings); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, fmt.Errorf("parse %s: text after the closing brace", path)
	}
	return settings, data, nil
}

// writeSettings replaces a settings file whole, or not at all: first a timestamped backup of old
// (nil = there was no file), then a temp file that is renamed over it, so a full disk or a crash
// never leaves the user's settings cut short. A symlink (settings kept in a dotfiles repository)
// stays one, and the file keeps its mode.
func writeSettings(path string, settings any, old []byte) error {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // "a && b" in somebody's hook stays readable
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return err
	}
	if old != nil {
		if err := os.WriteFile(path+".bak-"+time.Now().Format("20060102-150405"), old, 0o600); err != nil {
			return fmt.Errorf("backup, nothing changed: %w", err)
		}
	}
	mode := os.FileMode(0o600)
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		if _, lerr := os.Lstat(path); lerr == nil { // a link to a file that is not there
			return err
		}
		target = path
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	} else if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already when the rename took it
	_, err = tmp.Write(out.Bytes())
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

// ClaudeSettings adds (or repairs) the flok hook entries in a Claude Code settings file.
// Other hooks and settings are preserved; a timestamped backup is written when the file changes.
func ClaudeSettings(path, bin string) (bool, error) {
	settings, data, err := readSettings(path)
	if err != nil {
		return false, err
	}
	hooks, ok := settings["hooks"].(map[string]any)
	if !ok && settings["hooks"] != nil {
		return false, fmt.Errorf("%s: \"hooks\" is not an object, left alone", path)
	}
	if hooks == nil {
		hooks = map[string]any{}
	}
	want := ClaudeCommand(bin)
	changed := false
	for _, event := range ClaudeEvents {
		list, _ := hooks[event].([]any)
		found := false
		for _, item := range list {
			entry, _ := item.(map[string]any)
			inner, _ := entry["hooks"].([]any)
			for _, hi := range inner {
				h, _ := hi.(map[string]any)
				cmd, _ := h["command"].(string)
				if !ours(cmd, claudeMarker) && cmd != want {
					continue
				}
				found = true
				if cmd != want || h["async"] != true {
					h["command"], h["async"], h["timeout"] = want, true, float64(5)
					changed = true
				}
			}
		}
		if !found {
			list = append(list, map[string]any{"hooks": []any{map[string]any{
				"type": "command", "command": want, "timeout": float64(5), "async": true}}})
			hooks[event] = list
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	settings["hooks"] = hooks
	return true, writeSettings(path, settings, data)
}

// RemoveClaude takes flok's hook entries out of a settings file, and what they leave empty;
// everything else stays. False when there was nothing of flok's in it.
func RemoveClaude(path string) (bool, error) {
	settings, data, err := readSettings(path)
	if err != nil {
		return false, err
	}
	hooks, _ := settings["hooks"].(map[string]any)
	changed := false
	for event, v := range hooks { // any event: an older flok may have hooked others
		list, _ := v.([]any)
		var keep []any
		took := false
		for _, item := range list {
			entry, _ := item.(map[string]any)
			inner, _ := entry["hooks"].([]any)
			var rest []any
			for _, hi := range inner {
				h, _ := hi.(map[string]any)
				if cmd, _ := h["command"].(string); !ours(cmd, claudeMarker) {
					rest = append(rest, hi)
				}
			}
			if len(rest) == len(inner) {
				keep = append(keep, item)
				continue
			}
			took = true
			if len(rest) > 0 {
				entry["hooks"] = rest
				keep = append(keep, entry)
			}
		}
		if !took {
			continue
		}
		changed = true
		if len(keep) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = keep
		}
	}
	if !changed {
		return false, nil
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	}
	return true, writeSettings(path, settings, data)
}

// RemoveCopilot deletes flok's own hook file, and the one from before the rename.
func RemoveCopilot(path string) (bool, error) {
	removed := false
	for _, p := range []string{path, filepath.Join(filepath.Dir(path), legacyCopilotFile)} {
		switch err := os.Remove(p); {
		case err == nil:
			removed = true
		case !errors.Is(err, os.ErrNotExist):
			return removed, err
		}
	}
	return removed, nil
}

// TmuxConfLines lists what is flok's in a tmux.conf, as "<line>: <text>": the pasted blocks and
// every other line that runs flok. For the user to delete: flok never edits a tmux.conf.
func TmuxConfLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	block := false
	for i, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "# >>> flok") {
			block = true
		}
		runs := !strings.HasPrefix(strings.TrimSpace(line), "#") && flokWord.MatchString(line)
		if block || runs {
			out = append(out, fmt.Sprintf("%d: %s", i+1, line))
		}
		if strings.HasPrefix(line, "# <<< flok") {
			block = false
		}
	}
	return out
}

var flokWord = regexp.MustCompile(`(^|[\s/'"])flok['"]?\s`)

// ClaudeMissing lists events without a flok hook (for doctor).
func ClaudeMissing(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ClaudeEvents
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return ClaudeEvents
	}
	var missing []string
	for _, event := range ClaudeEvents {
		found := false
		for _, entry := range settings.Hooks[event] {
			for _, h := range entry.Hooks {
				if ours(h.Command, claudeMarker) {
					found = true
				}
			}
		}
		if !found {
			missing = append(missing, event)
		}
	}
	return missing
}

// ClaudeHookBinaries lists the distinct flok binaries the installed Claude Code hooks call.
// A hook whose binary was removed (a dev build replaced by a package, say) fails silently on
// every event: no records, no sounds, no exact tmux-resurrect saves. doctor checks they exist.
func ClaudeHookBinaries(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return nil
	}
	var bins []string
	for _, event := range ClaudeEvents {
		for _, entry := range settings.Hooks[event] {
			for _, h := range entry.Hooks {
				if ours(h.Command, claudeMarker) {
					bins = appendBinary(bins, h.Command, claudeMarker)
				}
			}
		}
	}
	return bins
}

// CopilotHookBinaries lists the distinct flok binaries the installed Copilot hooks call.
func CopilotHookBinaries(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Hooks map[string][]struct {
			Bash string `json:"bash"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	var bins []string
	for _, event := range CopilotEvents {
		for _, h := range doc.Hooks[event] {
			bins = appendBinary(bins, h.Bash, copilotMarker)
		}
	}
	return bins
}

const copilotMarker = " hook copilot"

// appendBinary adds the binary in front of marker to bins once.
func appendBinary(bins []string, command, marker string) []string {
	bin := hookBinary(command, marker)
	if bin == "" {
		return bins
	}
	for _, b := range bins {
		if b == bin {
			return bins
		}
	}
	return append(bins, bin)
}

func copilotCommand(bin, event string) string {
	return tmux.ShellQuote(bin) + copilotMarker + " --event " + event + " 2>/dev/null || true"
}

// CopilotFailsClosed says whether the installed Copilot hooks are from a flok that did not guard
// against its own removal yet.
func CopilotFailsClosed(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), copilotMarker) && !strings.Contains(string(data), "|| true")
}

// CopilotHooks writes ~/.copilot/hooks/flok.json. Copilot payloads carry no event name,
// so each entry passes it explicitly. The hook prints nothing and exits 0, and `|| true` says so for
// a flok that is gone too: preToolUse and permissionRequest are fail-closed, so after an uninstall
// a hook that is not found would refuse every tool.
func CopilotHooks(path, bin string) (bool, error) {
	hooks := map[string]any{}
	for _, event := range CopilotEvents {
		hooks[event] = []any{map[string]any{"type": "command", "bash": copilotCommand(bin, event), "timeoutSec": 5}}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"version": 1, "hooks": hooks}); err != nil {
		return false, err
	}
	out := buf.Bytes()
	// The file was called tmux-herdr.json before the rename; Copilot would run both.
	if filepath.Base(path) != legacyCopilotFile {
		_ = os.Remove(filepath.Join(filepath.Dir(path), legacyCopilotFile))
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == string(out) {
		return false, nil
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	return true, os.WriteFile(path, out, 0o644)
}

// TmuxSnippet is what the user pastes below the tpm line of the inner tmux.conf.
func TmuxSnippet(bin string) string {
	return fmt.Sprintf(`# >>> flok >>>
unbind a                                                 # was send-prefix; C-a C-a still sends the prefix
bind a run-shell -b "%[1]s next --client '#{client_tty}'"
bind o run-shell -b "%[1]s jump --client '#{client_tty}'"   # replaces select-pane -t :.+
bind A run-shell -b "%[1]s menu agents"                   # tmux menus (3.0+) of the agents, the sessions in front,
bind S run-shell -b "%[1]s menu sessions"                 # the servers; older tmux focuses the sidebar instead
bind @ run-shell -b "%[1]s menu servers"
bind b run-shell -b "%[1]s toggle"
bind B run-shell -b "%[1]s hide"
bind g run-shell -b "%[1]s focus"                        # keyboard into the sidebar: j/k, enter, esc back
bind u run-shell -b "%[1]s keep-awake --notify"          # keep the Mac awake, toggles; state on the status line (macOS)
bind U run-shell -b "%[1]s link --notify"                # relay link off / on again ([link] url); state on the status line
bind v run-shell -b "%[1]s log --open"                   # session log of the agent in front: your prompts, the answers in a line
bind ? run-shell -b "%[1]s keys --open --client '#{client_tty}'"   # popup on tmux 3.2+, a window before
bind N run-shell -b "%[1]s host next"                     # servers (remote hosts): next / previous / last
bind P run-shell -b "%[1]s host prev"
bind O run-shell -b "%[1]s host last"
bind F1 run-shell -b "%[1]s host front 1"                 # F1 … F9: local, then the hosts in order
bind F2 run-shell -b "%[1]s host front 2"
bind F3 run-shell -b "%[1]s host front 3"
bind F4 run-shell -b "%[1]s host front 4"
bind F5 run-shell -b "%[1]s host front 5"
bind F6 run-shell -b "%[1]s host front 6"
bind F7 run-shell -b "%[1]s host front 7"
bind F8 run-shell -b "%[1]s host front 8"
bind F9 run-shell -b "%[1]s host front 9"
# <<< flok <<<
`, bin)
}

// TmuxResurrectSnippet opts into exact Claude/Copilot conversation restoration. Each process
// is appended only when absent so reloading tmux.conf does not grow the option indefinitely.
func TmuxResurrectSnippet(bin string) string {
	command := tmux.ShellQuote(bin) + " resurrect save"
	return fmt.Sprintf(`# >>> flok tmux-resurrect >>>
if-shell -F '#{m:*claude*,#{@resurrect-processes}}' '' "set -ag @resurrect-processes ' claude'"
if-shell -F '#{m:*copilot*,#{@resurrect-processes}}' '' "set -ag @resurrect-processes ' copilot'"
set -g @resurrect-hook-post-save-layout %q
# <<< flok tmux-resurrect <<<
`, command)
}
