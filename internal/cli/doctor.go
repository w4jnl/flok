package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/w4jnl/flok/internal/awake"
	"github.com/w4jnl/flok/internal/claudereg"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/install"
	"github.com/w4jnl/flok/internal/launcher"
	"github.com/w4jnl/flok/internal/notes"
	"github.com/w4jnl/flok/internal/notify"
	"github.com/w4jnl/flok/internal/remote"
	"github.com/w4jnl/flok/internal/rules"
	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/tmux"
)

type check struct {
	level string // ok | warn | fail
	text  string
}

// runDoctor prints a health report and exits 1 when something is broken.
func runDoctor(cfg config.Config) int {
	var out []check
	add := func(level, format string, a ...any) { out = append(out, check{level, fmt.Sprintf(format, a...)}) }

	for _, w := range cfg.Warnings { // a file that does not parse, keys flok does not know, values it cannot use
		add("warn", "%s", w)
	}
	if fi, err := os.Stat(config.ConfigFile()); err == nil && fi.Mode().Perm()&0o077 != 0 && (cfg.Link.Token != "" || cfg.Link.Admin != "" || cfg.Notify.Token != "") {
		add("warn", "%s holds a token and others on this machine can read it: chmod 600 it", config.ConfigFile())
	}

	// tmux: flok runs on 2.7 (RHEL 8) and newer; 3.3 has everything, older versions lose the
	// features listed by tmux.Features.Degraded (RHEL 9 ships 3.2a)
	ver := tmux.DetectVersion("")
	feat := tmux.FeaturesFor(ver)
	switch {
	case ver.Raw == "unknown":
		add("fail", "tmux not found in PATH")
	case !ver.Known:
		add("warn", "tmux version %q not recognised; assuming a current tmux", ver.Raw)
	case !ver.AtLeast(tmux.Floor.Major, tmux.Floor.Minor):
		add("fail", "tmux %s is too old: flok needs %s or newer", ver, tmux.Floor)
	default:
		add("ok", "tmux %s", ver)
		for _, d := range feat.Degraded() {
			add("warn", "tmux %s: %s", ver, d)
		}
	}
	inner := tmux.NewLocal(cfg.Inner.Socket).SetVersion(ver)
	if _, err := inner.Run("list-sessions"); err != nil {
		add("warn", "inner tmux server (%s) not running; `up` starts one", inner.Label())
	} else {
		add("ok", "inner tmux server %s reachable", inner.Label())
		if files, err := inner.Run("display-message", "-p", "#{config_files}"); err == nil && doubleTmuxConfig(files, readLegacyTmuxConf(files)) {
			add("warn", "~/.tmux.conf sources ~/.config/tmux/tmux.conf and tmux 3.1+ loads that file itself, so the configuration runs twice: plugins initialise twice, and tmux-continuum then runs two tmux-resurrect restores that type every restored command twice; guard the source-file with a version check (docs/tmux-resurrect.md) or remove the shim")
		}
		if hook, err := inner.Run("show-options", "-gv", "@resurrect-hook-post-save-layout"); err == nil &&
			strings.Contains(hook, "flok") && strings.Contains(hook, "resurrect save") {
			processes, _ := inner.Run("show-options", "-gv", "@resurrect-processes")
			if strings.Contains(processes, ":all:") ||
				strings.Contains(processes, "claude") && strings.Contains(processes, "copilot") {
				add("ok", "tmux-resurrect exact agent restoration enabled")
			} else {
				add("warn", "tmux-resurrect hook is enabled but @resurrect-processes must include claude and copilot")
			}
		}
	}

	// binary + tmux.conf
	bin := binPath()
	add("ok", "binary %s", bin)
	if conf := install.FindTmuxConf(); conf != "" {
		if data, err := os.ReadFile(conf); err == nil && strings.Contains(string(data), "flok") {
			add("ok", "tmux.conf snippet present in %s", conf)
		} else if cfg.Keys.Bind == "off" {
			add("warn", "no flok bindings in %s and [keys] bind = off (run `flok install --tmux` and paste below the tpm line)", conf)
		} else {
			add("ok", "no snippet in %s: the sidebar binds flok's keys at start ([keys] bind = %s; `flok install --tmux` makes them permanent)", conf, cfg.Keys.Bind)
		}
	} else {
		add("warn", "no tmux configuration (~/.config/tmux/tmux.conf or ~/.tmux.conf): `flok install --tmux-conf` writes a starter (prefix C-a, mouse, vi keys, tpm with a few plugins)")
	}
	if _, err := inner.Run("list-sessions"); err == nil {
		var flok, stale, other, unbound []string
		extra, badMap := remote.KeyMap(cfg.Keys.Map)
		status := remote.LocalKeyStatus(inner, extra)
		for _, k := range remote.LocalKeySet(extra) {
			switch s := status[k.Key]; {
			case s == "flok":
				flok = append(flok, k.Key)
			case strings.HasPrefix(s, "flok "):
				stale = append(stale, k.Key+" → "+s)
			case s == "":
				unbound = append(unbound, k.Key)
			default:
				other = append(other, k.Key+" → "+s)
			}
		}
		line := "tmux keys: flok has " + strings.Join(flok, " ")
		if len(flok) == 0 {
			line = "tmux keys: flok has none"
		}
		if len(unbound) > 0 {
			line += "; unbound: " + strings.Join(unbound, " ")
		}
		if len(other) > 0 {
			line += "; tmux's or yours: " + strings.Join(other, ", ") + " (the snippet or [keys] bind = all would take them)"
		}
		if len(stale) > 0 {
			line += "; an older snippet: " + strings.Join(stale, ", ") + " (the sidebar rebinds them while it runs; `flok install --tmux` prints the current snippet)"
		}
		if len(badMap) > 0 {
			line += "; [keys] map names no flok command: " + strings.Join(badMap, ", ")
		}
		level := "ok"
		if len(flok) == 0 && cfg.Keys.Bind != "off" {
			level = "warn"
			line += " (the sidebar binds them when it runs)"
		}
		add(level, "%s", line)
	}

	// hooks
	if missing := install.ClaudeMissing(claudeSettingsPath()); len(missing) == 0 {
		add("ok", "Claude Code hooks installed (%s)", claudeSettingsPath())
	} else {
		add("warn", "Claude Code hooks missing for %s (run `flok install --claude`)", strings.Join(missing, ", "))
	}
	for _, hookBin := range install.ClaudeHookBinaries(claudeSettingsPath()) {
		if !fileExists(hookBin) {
			add("fail", "Claude Code hooks call %s, which does not exist: no hook fires (run `%s install --claude`)", hookBin, bin)
		}
	}
	if data, err := os.ReadFile(claudeSettingsPath()); err == nil && strings.Contains(string(data), `"defaultMode": "auto"`) {
		add("ok", "Claude defaultMode is auto: few permission prompts; blocked comes mostly from questions")
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(copilotHooksPath()))); err == nil {
		if _, err := os.Stat(copilotHooksPath()); err == nil {
			add("ok", "Copilot CLI hooks installed (%s)", copilotHooksPath())
			if install.CopilotFailsClosed(copilotHooksPath()) {
				add("warn", "Copilot CLI hooks would refuse every tool if flok were removed (run `flok install --copilot` for the safe form)")
			}
			for _, hookBin := range install.CopilotHookBinaries(copilotHooksPath()) {
				if !fileExists(hookBin) {
					add("fail", "Copilot CLI hooks call %s, which does not exist: no hook fires (run `%s install --copilot`)", hookBin, bin)
				}
			}
		} else {
			add("warn", "Copilot CLI hooks missing (run `flok install --copilot`)")
		}
	}
	if bin, err := claudereg.Binary(); err != nil {
		add("warn", "%v; registry fallback disabled", err)
	} else if entries, err := claudereg.List(3 * time.Second); err != nil {
		add("warn", "`%s agents --json` failed (%v); registry fallback disabled", bin, err)
	} else {
		add("ok", "`claude agents --json` works via %s (%d sessions)", bin, len(entries))
	}

	// theme
	if rec, bg := state.New(config.StateDir()).TerminalTheme(); cfg.Theme.Mode == "dark" || cfg.Theme.Mode == "light" {
		add("ok", "theme: %s ([theme] mode)", cfg.Theme.Mode)
	} else if rec == "" {
		add("ok", "theme: dark (terminal background not detected; `flok theme` in a plain terminal checks it)")
	} else if bg == "" {
		add("ok", "theme: %s (set with flok theme)", rec)
	} else {
		add("ok", "theme: %s (terminal background %s, detected at flok up)", themeName(cfg.Theme.IsDark(rec)), bg)
	}

	// sounds
	if cfg.Sounds.Enabled {
		player := notify.Player{Command: cfg.Sounds.Command}
		switch found := notify.Detect(nil); {
		case cfg.Sounds.Command != "":
			add("ok", "sound player: [sounds] command = %q", cfg.Sounds.Command)
		case found != "":
			add("ok", "sound player: %s", found)
		case cfg.Sounds.Bell == "never":
			add("warn", "no sound player found (afplay, mpv, ffplay, pw-play, paplay, play) and bell = never: sounds will not play")
		default:
			add("ok", "no sound player found: the terminal bell rings instead (bell = auto)")
		}
		add("ok", "bell: %s", notify.BellMode(player, cfg.Sounds.Bell))
		if cfg.Sounds.Bell != "never" {
			if rt, err := launcher.ReadRuntime(); err == nil && rt.InnerClientTTY == "" {
				add("warn", "bell: runtime.json has no inner client tty yet (the sidebar records it on start)")
			}
		}
		files := notify.Resolve(config.StateDir(), map[string]string{"done": cfg.Sounds.Done, "blocked": cfg.Sounds.Blocked, "error": cfg.Sounds.Error})
		for kind, f := range files {
			if _, err := os.Stat(f); err != nil {
				add("warn", "sound file for %s missing: %s", kind, f)
			}
		}
		src := "bundled herdr sounds"
		if cfg.Sounds.Done != "" || cfg.Sounds.Blocked != "" || cfg.Sounds.Error != "" {
			src = "custom sound files"
		}
		add("ok", "sounds enabled (player=%s, volume %.1f, %s)", cfg.Sounds.Player, cfg.Sounds.Volume, src)
	} else {
		add("ok", "sounds disabled")
	}
	if u := cfg.Notify.URL; u != "" {
		add("ok", "notify: %s posts to %s (%s) as %q", strings.Join(cfg.Notify.Events, "/"), u, cfg.Notify.Format, cfg.InstanceName())
	} else {
		add("ok", "notify: off ([notify] url posts blocked/done/error to your phone, e.g. an ntfy topic)")
	}
	switch nt := notes.Resolve(cfg.Notes.Command); {
	case nt == "" && (cfg.Notes.Command == "" || cfg.Notes.Command == "off"):
		add("ok", "notes: off ([notes] command = auto hands every session's report to nt; docs/notes.md)")
	case nt == "":
		add("warn", "notes: [notes] command = %q, but no such nt: session reports are not written", cfg.Notes.Command)
	default:
		if v, err := notes.Probe(nt); err != nil {
			add("warn", "notes: %v", err)
		} else if v < notes.Version {
			add("warn", "notes: %s takes record version %d, this flok sends %d: upgrade nt", nt, v, notes.Version)
		} else if last := notes.LastImport(config.StateDir()); last.IsZero() {
			add("ok", "notes: %s writes the session reports (none imported yet)", nt)
		} else {
			add("ok", "notes: %s writes the session reports, last import %s ago", nt, time.Since(last).Round(time.Second))
		}
	}
	doctorLink(cfg, add)

	// state dir + manifests
	dir := config.StateDir()
	if f, err := os.CreateTemp(dir, ".doctor-*"); err != nil {
		add("fail", "state dir %s not writable: %v", dir, err)
	} else {
		f.Close()
		os.Remove(f.Name())
		add("ok", "state dir %s", dir)
	}
	set := rules.Load(cfg.Agents.ManifestDir, cfg.Agents.UseHerdrCache)
	add("ok", "detection manifests: %s", strings.Join(set.IDs(), ", "))
	for _, p := range set.Problems {
		add("warn", "manifest: %s", p)
	}

	// outer
	rt, err := launcher.ReadRuntime()
	if err != nil {
		add("ok", "outer session not running (start with `flok up`)")
	} else {
		outer := tmux.NewLocal(rt.OuterSocket).SetVersion(ver)
		if dead, err := tmux.Display(outer, rt.SidebarPane, "#{pane_dead}"); err != nil {
			add("warn", "runtime.json refers to a missing outer pane; run `flok down` then `up`")
		} else if dead == "1" {
			add("fail", "sidebar pane is dead (see its output; `up` respawns it)")
		} else {
			add("ok", "outer %s running, sidebar pane %s", outer.Label(), rt.SidebarPane)
		}
		if tty, err := tmux.Display(outer, rt.RightPane, "#{pane_tty}"); err == nil {
			feats, _ := inner.Run("list-clients", "-F", "#{client_tty}"+tmux.Sep+"#{client_termfeatures}")
			found := false
			for _, line := range strings.Split(tmux.Decode(feats, feat.EscapedOutput), "\n") {
				f := strings.Split(line, tmux.Sep)
				if len(f) == 2 && f[0] == tty {
					found = true
					if strings.Contains(f[1], "RGB") {
						add("ok", "inner client %s advertises RGB (truecolor)", tty)
					} else {
						add("warn", "inner client %s lacks RGB; add `set -as terminal-features ',tmux-256color:RGB'` to the inner tmux.conf", tty)
					}
				}
			}
			if !found {
				add("warn", "no inner client on %s (right pane detached?)", tty)
			}
		}
	}

	// keep-awake (macOS: the sidebar holds the power assertions)
	if awake.Supported() {
		k := readKeepAwake(dir)
		switch {
		case k.on:
			add("ok", "keep-awake: on (the sidebar holds the power assertions; `pmset -g assertions` lists them)")
		case k.running && k.requested:
			add("warn", "keep-awake: requested, but the sidebar does not hold the power assertions (FLOK_DEBUG=1 logs the reason to sidebar.log)")
		default:
			add("ok", "keep-awake: off")
		}
		switch {
		case k.on && k.presence == awake.PresenceActive:
			add("ok", "keep-awake presence: active (an empty modifier-key event after 60 s without input keeps Teams, Slack and other idle watchers from seeing you idle)")
		case k.on && k.presence == awake.PresenceBlocked:
			add("warn", "keep-awake presence: blocked, macOS drops flok's input events; "+accessibilityHint)
		case k.on && cfg.KeepAwake.Presence:
			add("warn", "keep-awake presence: set in config.toml but not running; flok reload applies it")
		case cfg.KeepAwake.Presence && !awake.Trusted():
			add("warn", "keep-awake presence: set, but this terminal has no Accessibility permission, so macOS would drop the events; "+accessibilityHint)
		case cfg.KeepAwake.Presence:
			add("ok", "keep-awake presence: set (applies while keep-awake is on; this terminal has Accessibility)")
		}
	}

	// menu bar companion
	if cfg.Bar.Enabled && runtime.GOOS != "darwin" {
		add("warn", "[bar] enabled is ignored: the menu bar companion is macOS only (flok is the sidebar alone here)")
	} else if cfg.Bar.Enabled {
		if path, err := launcher.BarBinary(bin); err != nil {
			add("warn", "[bar] enabled but flok-bar not found next to %s or on PATH", bin)
		} else if pid, running := launcher.BarRunning(); running && pid == 0 {
			add("warn", "menu bar: flok-bar running, but its pid is not known (`flok down` cannot end it; quit it from its menu)")
		} else if running {
			add("ok", "menu bar: flok-bar running (pid %d, %s)", pid, path)
		} else {
			add("ok", "menu bar: flok-bar at %s (starts with `flok up`)", path)
		}
		if rt, err := launcher.ReadRuntime(); err == nil && rt.TerminalApp != "" {
			add("ok", "menu bar: click-to-return targets %s via %s", rt.TerminalApp, cfg.Bar.Focus)
		}
	} else {
		add("ok", "menu bar disabled ([bar] enabled = false)")
	}

	// remote hosts: one probe per registered host through the same ssh the sidebar uses
	if set, err := hosts.Load(config.StateDir()); err != nil {
		add("warn", "hosts.json: %v", err)
	} else {
		out = append(out, hostChecks(cfg, config.StateDir(), set, remote.Exec, time.Duration(cfg.Hosts.ConnectTimeoutS+10)*time.Second)...)
	}

	rc := 0
	fmt.Println(Lockup(Version))
	for _, c := range out {
		mark := map[string]string{"ok": "ok  ", "warn": "warn", "fail": "FAIL"}[c.level]
		fmt.Printf("%s  %s\n", mark, c.text)
		if c.level == "fail" {
			rc = 1
		}
	}
	return rc
}

// doubleTmuxConfig reports whether the configuration runs twice: tmux 3.1+ loads both the
// legacy ~/.tmux.conf and the XDG ~/.config/tmux/tmux.conf when both exist (the `config_files`
// format, tmux 3.2+, lists what it found; files pulled in by source-file are not listed), and
// a ~/.tmux.conf kept from pre-3.1 days that sources the XDG file unconditionally then loads it
// a second time. A shim guarded by if-shell or %if is fine, so the file's content decides.
func doubleTmuxConfig(configFiles, legacyConf string) bool {
	legacy, xdg := false, false
	for _, f := range strings.Split(configFiles, ",") {
		f = strings.TrimSpace(f)
		switch {
		case strings.HasSuffix(f, "/.tmux.conf"):
			legacy = true
		case strings.HasSuffix(f, "/tmux/tmux.conf"):
			xdg = true
		}
	}
	return legacy && xdg && sourcesXDGUnconditionally(legacyConf)
}

// sourcesXDGUnconditionally finds a top-level `source-file …/tmux/tmux.conf` line: not commented,
// not inside a %if block, not the argument of an if-shell.
func sourcesXDGUnconditionally(conf string) bool {
	depth := 0
	for _, line := range strings.Split(conf, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "%if"):
			depth++
			continue
		case strings.HasPrefix(t, "%endif"):
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Fields(t)
		if len(f) < 2 || (f[0] != "source-file" && f[0] != "source") {
			continue
		}
		if strings.Contains(t, "tmux/tmux.conf") {
			return true
		}
	}
	return false
}

// readLegacyTmuxConf returns the content of the ~/.tmux.conf entry in a config_files list.
func readLegacyTmuxConf(configFiles string) string {
	for _, f := range strings.Split(configFiles, ",") {
		f = strings.TrimSpace(f)
		if strings.HasSuffix(f, "/.tmux.conf") {
			data, _ := os.ReadFile(f)
			return string(data)
		}
	}
	return ""
}
