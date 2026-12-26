package config

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func loadText(t *testing.T, text string) (Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

func TestLoadNamesWhatItDoesNotKnow(t *testing.T) {
	cfg, err := loadText(t, `typo = 1
[sound]
enabled = false
volume = 0.1
[keys]
bind = "mising"
bnid = "all"
[keys.map]
Tab = "last session"
[sidebar]
agent_order = "priority"
[theme]
mode = "drak"
[theme.light]
brnad = "#000000"
[notify]
events = ["blocked", "finished"]
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"no such key typo", "no such table [sound]", "no such key bnid in [keys]", "no such key brnad in [theme.light]",
		`[keys] bind = "mising"`, `[theme] mode = "drak"`, `[notify] events has "finished"`}
	if len(cfg.Warnings) != len(want) {
		t.Fatalf("%d warnings, want %d: %q", len(cfg.Warnings), len(want), cfg.Warnings)
	}
	for i, w := range want {
		if !strings.Contains(cfg.Warnings[i], w) {
			t.Errorf("warning %d = %q, want %q in it", i, cfg.Warnings[i], w)
		}
	}
	if cfg.Keys.Bind != "missing" || cfg.Theme.Mode != "auto" || cfg.Sidebar.AgentOrder != "priority" {
		t.Fatalf("a bad value falls back to the default, a good one stays: %+v %q", cfg.Keys, cfg.Sidebar.AgentOrder)
	}
}

func TestLoadBrokenFileIsTheDefaults(t *testing.T) {
	cfg, err := loadText(t, "[sidebar]\nwidth = 99\n[inner\n")
	if err == nil {
		t.Fatal("a broken file must be an error")
	}
	if cfg.Sidebar.Width != Default().Sidebar.Width {
		t.Fatalf("half of a broken file was used: width %d", cfg.Sidebar.Width)
	}
}

// Every key the template and the reference show must be one flok knows, with a value it accepts,
// and every key flok knows must be in the reference.
func TestDocumentedKeys(t *testing.T) {
	uncommented := regexp.MustCompile(`(?m)^# (\[|[a-z_]+ = |"?[^ ]+"? = ")`).ReplaceAllString(Template, "$1")
	if !strings.Contains(uncommented, "\npoll_ms = 1000") || !strings.Contains(uncommented, "\n[theme.light]") {
		t.Fatal("the template was not uncommented")
	}
	cfg, err := loadText(t, uncommented)
	if err != nil || len(cfg.Warnings) > 0 {
		t.Fatalf("template: %v %q", err, cfg.Warnings)
	}
	ref, err := os.ReadFile("../../docs/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(string(ref), "```toml\n")
	block, _, _ = strings.Cut(block, "```")
	cfg, err = loadText(t, block)
	if err != nil || len(cfg.Warnings) > 0 {
		t.Fatalf("docs/reference.md: %v %q", err, cfg.Warnings)
	}
	var walk func(v reflect.Type)
	walk = func(v reflect.Type) {
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			key := f.Tag.Get("toml")
			switch {
			case key == "-":
				continue
			case f.Type.Kind() == reflect.Struct:
				walk(f.Type)
				continue
			case f.Type.Kind() == reflect.Map:
				key = "[keys." + key + "]"
			default:
				key += " = "
			}
			if !strings.Contains(block, "\n"+key) {
				t.Errorf("docs/reference.md does not show %q (%s)", key, v.Name())
			}
		}
	}
	walk(reflect.TypeOf(Config{}))
}

func TestStateDirIsPrivate(t *testing.T) {
	root := t.TempDir()
	mode := func(p string) os.FileMode {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}
	t.Setenv("FLOK_STATE", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "xdg", "state"))
	d := StateDir()
	if d != filepath.Join(root, "xdg", "state", "flok") || mode(d) != 0o700 {
		t.Fatalf("new state dir %s has mode %o", d, mode(d))
	}
	_ = os.Chmod(d, 0o755) // an older flok's
	if StateDir(); mode(d) != 0o700 {
		t.Fatalf("flok's own dir was left at %o", mode(d))
	}
	own := filepath.Join(root, "own")
	_ = os.Mkdir(own, 0o755)
	_ = os.Chmod(own, 0o755)
	t.Setenv("FLOK_STATE", own)
	if StateDir(); mode(own) != 0o755 {
		t.Fatalf("a directory named by FLOK_STATE was changed to %o", mode(own))
	}
	conf := filepath.Join(root, "c", "config.toml")
	if _, err := WriteTemplate(conf); err != nil || mode(conf) != 0o600 {
		t.Fatalf("config.toml: %v, mode %o", err, mode(conf))
	}
}
