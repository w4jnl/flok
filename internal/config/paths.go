package config

import (
	"os"
	"path/filepath"
	"strings"
)

const appName = "flok"

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

// ExpandHome replaces a leading "~" with the user's home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join(home(), strings.TrimPrefix(p, "~"))
	}
	return p
}

// ConfigDir is $XDG_CONFIG_HOME/flok or ~/.config/flok.
func ConfigDir() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return filepath.Join(v, appName)
	}
	return filepath.Join(home(), ".config", appName)
}

// ConfigFile is the TOML file, overridable with $FLOK_CONFIG.
func ConfigFile() string {
	if v := os.Getenv("FLOK_CONFIG"); v != "" {
		return v
	}
	return filepath.Join(ConfigDir(), "config.toml")
}

// StateDir is $XDG_STATE_HOME/flok or ~/.local/state/flok, or $FLOK_STATE; it is created on demand,
// for this user alone: it holds screens' details, session journals and keys to the relay. A
// directory an older flok made readable for others is closed; one named by $FLOK_STATE is the
// user's own choice and keeps the mode it has.
func StateDir() string {
	if v := os.Getenv("FLOK_STATE"); v != "" {
		makeStateDir(v)
		return v
	}
	d := filepath.Join(home(), ".local", "state", appName)
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		d = filepath.Join(v, appName)
	}
	makeStateDir(d)
	if fi, err := os.Stat(d); err == nil && fi.IsDir() && fi.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(d, fi.Mode().Perm()&0o700)
	}
	return d
}

func makeStateDir(d string) {
	if os.Mkdir(d, 0o700) == nil {
		return
	}
	if _, err := os.Stat(d); err != nil { // the parents are not flok's: they get the usual mode
		_ = os.MkdirAll(filepath.Dir(d), 0o755)
		_ = os.Mkdir(d, 0o700)
	}
}
