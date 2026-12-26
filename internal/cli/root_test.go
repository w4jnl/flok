package cli

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/launcher"
	"github.com/w4jnl/flok/internal/notes"
	"github.com/w4jnl/flok/internal/state"
)

// isolate gives a test its own home, state dir, config and tmux socket dir, and no tmux around it.
func isolate(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "flokcli") // short: a tmux socket path has little room
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for k, v := range map[string]string{"HOME": dir, "XDG_CONFIG_HOME": filepath.Join(dir, ".config"), "FLOK_STATE": filepath.Join(dir, "state"),
		"FLOK_CONFIG": filepath.Join(dir, "config.toml"), "TMUX_TMPDIR": dir, "TMUX": "", "TMUX_PANE": "", "FLOK_OUTER": "",
		"CLAUDE_CONFIG_DIR": "", "COPILOT_HOME": ""} {
		t.Setenv(k, v)
	}
	return dir
}

// run is Main with its output captured.
func run(t *testing.T, stdin string, args ...string) (rc int, stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	open := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	in, out, errw := open("in"), open("out"), open("err")
	_, _ = in.WriteString(stdin)
	_, _ = in.Seek(0, io.SeekStart)
	i, o, e := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = in, out, errw
	defer func() { os.Stdin, os.Stdout, os.Stderr = i, o, e }()
	rc = Main(args)
	read := func(f *os.File) string {
		b, _ := os.ReadFile(f.Name())
		_ = f.Close()
		return string(b)
	}
	return rc, read(out), read(errw)
}

const hookEvent = `{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"Bash","tool_input":{"command":"x"},"tool_use_id":"t1"}`

func TestBrokenConfigNeverFailsTheHook(t *testing.T) {
	dir := isolate(t)
	spawn := notes.Spawn
	notes.Spawn = func(string, string) error { return nil } // the real one would run this test binary
	defer func() { notes.Spawn = spawn }()
	if err := os.WriteFile(os.Getenv("FLOK_CONFIG"), []byte("[sounds]\nenabled = false\n[keys\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir) // no sound player: the defaults have sounds on
	t.Setenv("TMUX_PANE", "%1")
	for range 2 {
		if rc, out, errw := run(t, hookEvent, "hook", "claude"); rc != 0 || out != "" || errw != "" {
			t.Fatalf("hook: rc %d, stdout %q, stderr %q", rc, out, errw)
		}
	}
	if a := state.New(os.Getenv("FLOK_STATE")).LoadAgents()["%1"]; a.State != agent.Blocked {
		t.Fatalf("the event was not recorded: %+v", a)
	}
	log, _ := os.ReadFile(filepath.Join(os.Getenv("FLOK_STATE"), "hook.log"))
	if n := strings.Count(string(log), "config.toml"); n != 1 {
		t.Fatalf("hook.log names the broken file %d times, want once:\n%s", n, log)
	}
}

func TestBrokenConfigLeavesTheRepairCommands(t *testing.T) {
	isolate(t)
	_ = os.WriteFile(os.Getenv("FLOK_CONFIG"), []byte("[keys\n"), 0o600)
	for _, args := range [][]string{{"help"}, {"version"}, {"up", "--help"}} {
		if rc, out, _ := run(t, "", args...); rc != 0 || out == "" {
			t.Errorf("%v: rc %d, %q", args, rc, out)
		}
	}
	if rc, _, errw := run(t, "", "status"); rc != 1 || !strings.Contains(errw, "config") {
		t.Errorf("status still refuses: rc %d, %q", rc, errw)
	}
	_ = launcher.WriteRuntime(launcher.Runtime{OuterSocket: "flok-test-outer", InnerSocket: "flok-test-inner"})
	cfg, ok := withoutConfig("down", io.ErrUnexpectedEOF)
	if !ok || cfg.Outer.Socket != "flok-test-outer" || cfg.Inner.Socket != "flok-test-inner" {
		t.Errorf("down must stop the flok that runs: %v %+v", ok, cfg.Outer)
	}
	if _, ok := withoutConfig("up", io.ErrUnexpectedEOF); ok {
		t.Error("up must refuse a broken file")
	}
}

func TestLargeHookPayload(t *testing.T) {
	isolate(t)
	spawn := notes.Spawn
	notes.Spawn = func(string, string) error { return nil }
	defer func() { notes.Spawn = spawn }()
	_ = os.WriteFile(os.Getenv("FLOK_CONFIG"), []byte("[sounds]\nenabled = false\n"), 0o600)
	t.Setenv("TMUX_PANE", "%2")
	body, _ := json.Marshal(map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s2", "tool_name": "Write", "tool_use_id": "t",
		"tool_input": map[string]any{"file_path": "/x", "content": strings.Repeat("a", 3<<20)}})
	if rc, _, _ := run(t, string(body), "hook", "claude"); rc != 0 {
		t.Fatal(rc)
	}
	if a := state.New(os.Getenv("FLOK_STATE")).LoadAgents()["%2"]; a.State != agent.Blocked {
		t.Fatalf("a 3 MB permission request was dropped: %+v", a)
	}
}

func TestHelpAndUnknownFlagsDoNothing(t *testing.T) {
	isolate(t)
	for _, list := range [][]command{commands, internalCommands} {
		for _, c := range list {
			for _, h := range []string{"--help", "-h"} {
				if rc, out, _ := run(t, "", c.name, h); rc != 0 || !strings.Contains(strings.ToLower(out), "usage: flok") {
					t.Errorf("flok %s %s: rc %d, %q", c.name, h, rc, out)
				}
			}
		}
	}
	if rc, out, _ := run(t, "", "link", "join", "--help"); rc != 0 || !strings.Contains(out, "flok link admin") {
		t.Errorf("link join --help: %d %q", rc, out)
	}
	if rc, out, _ := run(t, "", "host", "add", "x", "--help"); rc != 0 || !strings.Contains(out, "usage: flok host") {
		t.Errorf("host add --help: %d %q", rc, out)
	}
	for _, args := range [][]string{{"down", "--now"}, {"install", "--claud"}, {"up", "--detached"}, {"down", "now"}, {"toggle", "--client"}, {"status", "--jsn"}} {
		if rc, _, errw := run(t, "", args...); rc != 2 || !strings.Contains(errw, "usage: flok "+args[0]) {
			t.Errorf("%v: rc %d, %q", args, rc, errw)
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude", "settings.json")); err == nil {
		t.Error("a refused install wrote something")
	}
	for _, args := range [][]string{{"next", "--client", "/dev/ttys001"}, {"keys", "--open", "--client", ""}, {"up", "-d"}, {"install", "--all"},
		{"explain", "%1"}, {"keys", "-p", "-f", "x"}, {"reload", "--client", "x"}, {"host", "whatever"}} {
		if err := checkArgs(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestLayoutCommandsSayWhenThereIsNoSidebar(t *testing.T) {
	isolate(t)
	for _, c := range []string{"toggle", "reload", "hide", "focus"} {
		if rc, _, errw := run(t, "", c); rc != 1 || !strings.Contains(errw, "not running") {
			t.Errorf("%s: rc %d, %q", c, rc, errw)
		}
	}
	if _, err := exec.LookPath("tmux"); err != nil { // the macOS runner: flok cannot know what runs, and says so
		if rc, _, errw := run(t, "", "down"); rc != 1 || !strings.Contains(errw, "tmux") {
			t.Errorf("down without tmux: rc %d, %q", rc, errw)
		}
		return
	}
	if rc, _, errw := run(t, "", "down"); rc != 0 {
		t.Errorf("down with nothing running: rc %d, %q", rc, errw)
	}
}

func TestInstallRemove(t *testing.T) {
	dir := isolate(t)
	t.Setenv("PATH", dir)
	settings := filepath.Join(dir, ".claude", "settings.json")
	_ = os.MkdirAll(filepath.Dir(settings), 0o755)
	_ = os.WriteFile(settings, []byte(`{"model":"x","hooks":{"Stop":[{"hooks":[{"type":"command","command":"/x/flok hook claude"}]}]}}`), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, ".config", "tmux"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".config", "tmux", "tmux.conf"), []byte("set -g mouse on\nbind o run-shell 'flok jump'\n"), 0o644)
	rc, out, errw := run(t, "", "install", "--remove")
	if rc != 0 || errw != "" || !strings.Contains(out, "claude hooks: removed from") || !strings.Contains(out, "2: bind o run-shell 'flok jump'") {
		t.Fatalf("rc %d\n%s%s", rc, out, errw)
	}
	if data, _ := os.ReadFile(settings); strings.Contains(string(data), "hook") || !strings.Contains(string(data), `"model": "x"`) {
		t.Fatalf("settings: %s", data)
	}
	if rc, _, errw := run(t, "", "install", "--remove", "--config"); rc != 2 || !strings.Contains(errw, "--config") {
		t.Fatalf("--remove --config: %d %q", rc, errw)
	}
}
