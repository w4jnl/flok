package install

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeSettingsIdempotentAndPreserving(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	os.WriteFile(p, []byte(`{"model":"x","hooks":{"SessionStart":[{"matcher":"*","hooks":[{"type":"command","command":"bash herdr.sh session","timeout":10}]}]}}`), 0o600)
	changed, err := ClaudeSettings(p, "/usr/local/bin/flok")
	if err != nil || !changed {
		t.Fatalf("first install: changed=%v err=%v", changed, err)
	}
	changed, err = ClaudeSettings(p, "/usr/local/bin/flok")
	if err != nil || changed {
		t.Fatalf("second install should be a no-op: changed=%v err=%v", changed, err)
	}
	data, _ := os.ReadFile(p)
	var s map[string]any
	json.Unmarshal(data, &s)
	if s["model"] != "x" {
		t.Fatal("foreign setting lost")
	}
	hooks := s["hooks"].(map[string]any)
	ss := hooks["SessionStart"].([]any)
	if len(ss) != 2 {
		t.Fatalf("herdr hook must be preserved next to ours: %v", ss)
	}
	if len(ClaudeMissing(p)) != 0 {
		t.Fatalf("missing: %v", ClaudeMissing(p))
	}
	if m := ClaudeMissing(filepath.Join(dir, "nope.json")); len(m) != len(ClaudeEvents) {
		t.Fatal("missing file should report all events")
	}
	// binary moved -> repaired
	changed, _ = ClaudeSettings(p, "/opt/flok")
	if !changed {
		t.Fatal("moved binary should update commands")
	}
	cp := filepath.Join(dir, "copilot", "flok.json")
	if ch, err := CopilotHooks(cp, "/opt/flok"); err != nil || !ch {
		t.Fatalf("copilot: %v %v", ch, err)
	}
	legacy := filepath.Join(filepath.Dir(cp), "tmux-herdr.json")
	os.WriteFile(legacy, []byte("{}"), 0o644)
	if ch, _ := CopilotHooks(cp, "/opt/flok"); ch {
		t.Fatal("copilot second write should be a no-op")
	}
	if _, err := os.Stat(legacy); err == nil {
		t.Fatalf("legacy tmux-herdr.json must be removed")
	}
}

// The snippet lives in the user's inner tmux.conf, which must load on every tmux flok supports:
// the help binding goes through `flok keys --open`, which picks a popup or a window itself.
func TestTmuxSnippetIsVersionIndependent(t *testing.T) {
	snip := TmuxSnippet("/usr/local/bin/flok")
	if strings.Contains(snip, "display-popup") || !strings.Contains(snip, `keys --open --client '#{client_tty}'`) {
		t.Fatalf("snippet: %s", snip)
	}
	// keep-awake prints its state; --notify puts it on the status line instead of the view-mode
	// window run-shell would open for any output
	if !strings.Contains(snip, `bind u run-shell -b "/usr/local/bin/flok keep-awake --notify"`) {
		t.Fatalf("keep-awake binding: %s", snip)
	}
}

func TestTmuxResurrectSnippetAppendsProcesses(t *testing.T) {
	snip := TmuxResurrectSnippet("/opt/flok bin/flok")
	for _, process := range []string{"claude", "copilot"} {
		want := fmt.Sprintf(
			`if-shell -F '#{m:*%[1]s*,#{@resurrect-processes}}' '' "set -ag @resurrect-processes ' %[1]s'"`,
			process,
		)
		if !strings.Contains(snip, want) {
			t.Fatalf("%s must be appended conditionally: %s", process, snip)
		}
	}
	if !strings.Contains(snip, `'/opt/flok bin/flok' resurrect save`) {
		t.Fatalf("binary path must be shell quoted: %s", snip)
	}
}

func TestHookBinariesListTheCommandsBinary(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if _, err := ClaudeSettings(settings, "/opt/flok"); err != nil {
		t.Fatal(err)
	}
	if got := ClaudeHookBinaries(settings); len(got) != 1 || got[0] != "/opt/flok" {
		t.Fatalf("claude binaries = %q", got)
	}
	hooks := filepath.Join(dir, "hooks", "flok.json")
	if _, err := CopilotHooks(hooks, "/usr/local/bin/flok"); err != nil {
		t.Fatal(err)
	}
	if got := CopilotHookBinaries(hooks); len(got) != 1 || got[0] != "/usr/local/bin/flok" {
		t.Fatalf("copilot binaries = %q", got)
	}
	if got := ClaudeHookBinaries(filepath.Join(dir, "missing.json")); got != nil {
		t.Fatalf("missing file = %q", got)
	}
}

func TestClaudeSettingsKeepWhatIsNotOurs(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "settings.json")
	src := `{"big":12345678901234567890,"hooks":{"Stop":[{"hooks":[{"type":"command","command":"a && b > c"},{"type":"command","command":"/x/myflok hook claude"}]}]}}`
	if err := os.WriteFile(real, []byte(src), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if ch, err := ClaudeSettings(link, "/opt/my tools/flok"); err != nil || !ch {
		t.Fatal(ch, err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced by a file")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
	data, _ := os.ReadFile(real)
	for _, want := range []string{`"a && b > c"`, `12345678901234567890`, `"/x/myflok hook claude"`, `'/opt/my tools/flok' hook claude`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s is missing from\n%s", want, data)
		}
	}
	if b := ClaudeHookBinaries(link); len(b) != 1 || b[0] != "/opt/my tools/flok" {
		t.Fatalf("binaries %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".dotfiles.json.*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}

	// and out again: the same document
	if ch, err := RemoveClaude(link); err != nil || !ch {
		t.Fatal(ch, err)
	}
	var got, was any
	data, _ = os.ReadFile(real)
	_ = json.Unmarshal(data, &got)
	_ = json.Unmarshal([]byte(src), &was)
	if fmt.Sprint(got) != fmt.Sprint(was) {
		t.Fatalf("after remove:\n%v\nwant\n%v", got, was)
	}
	if ch, err := RemoveClaude(link); err != nil || ch {
		t.Fatal("a second remove changes nothing", ch, err)
	}
	if ch, err := RemoveClaude(filepath.Join(dir, "none.json")); err != nil || ch {
		t.Fatal(ch, err)
	}
}

func TestClaudeSettingsStopWithoutABackup(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	_ = os.WriteFile(p, []byte("{}"), 0o600)
	_ = os.Chmod(dir, 0o500)
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if ch, err := ClaudeSettings(p, "/opt/flok"); err == nil {
		t.Fatalf("changed=%v without a backup", ch)
	}
	if data, _ := os.ReadFile(p); string(data) != "{}" {
		t.Fatalf("settings changed: %s", data)
	}
}

func TestCopilotHooksFailOpen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hooks", "flok.json")
	if _, err := CopilotHooks(p, "/gone/flok"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	var doc struct {
		Hooks map[string][]struct{ Bash string }
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Hooks) != len(CopilotEvents) {
		t.Fatal(err, doc)
	}
	out, err := exec.Command("bash", "-c", doc.Hooks["preToolUse"][0].Bash).CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Fatalf("with flok gone the hook must allow the tool and print nothing: %v %q", err, out)
	}
	if CopilotFailsClosed(p) {
		t.Fatal("the new form is the safe one")
	}
	_ = os.WriteFile(p, []byte(`{"hooks":{"preToolUse":[{"bash":"/x/flok hook copilot --event preToolUse"}]}}`), 0o644)
	if !CopilotFailsClosed(p) {
		t.Fatal("the old form is not recognised")
	}
	if ch, err := RemoveCopilot(p); err != nil || !ch {
		t.Fatal(ch, err)
	}
	if ch, err := RemoveCopilot(p); err != nil || ch {
		t.Fatal(ch, err)
	}
}

func TestTmuxConfLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tmux.conf")
	_ = os.WriteFile(p, []byte("set -g mouse on\n# flok is nice\nset -g @flokker 1\n"+TmuxSnippet("/opt/flok")+"bind x run-shell \"flok next\"\n"), 0o644)
	lines := TmuxConfLines(p)
	if n := strings.Count(TmuxSnippet("/opt/flok"), "\n"); len(lines) != n+1 {
		t.Fatalf("%d lines, want %d: %q", len(lines), n+1, lines)
	}
	if lines[0] != "4: # >>> flok >>>" || !strings.Contains(lines[len(lines)-1], "flok next") {
		t.Fatalf("%q", lines)
	}
}
