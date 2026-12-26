package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/install"
	"github.com/w4jnl/flok/internal/tmux"
)

func claudeSettingsPath() string {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return filepath.Join(v, "settings.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "settings.json")
}

func copilotHooksPath() string {
	base := os.Getenv("COPILOT_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".copilot")
	}
	return filepath.Join(base, "hooks", "flok.json")
}

// runInstall handles `install [--config] [--claude] [--copilot] [--tmux-conf] [--tmux]
// [--tmux-resurrect]` (no flag = config and hooks, plus the offer of a starter tmux.conf when
// there is none; the tmux snippet and the tmux-resurrect integration are opt-in: the sidebar
// binds flok's keys itself).
// `--remove` (with --claude or --copilot, or both without) takes the hooks out again.
func runInstall(cfg config.Config, args []string) int {
	want := map[string]bool{}
	for _, a := range args {
		want[a] = true
	}
	if want["--remove"] {
		for _, a := range args {
			if a != "--remove" && a != "--claude" && a != "--copilot" && a != "--all" {
				fmt.Fprintf(os.Stderr, "flok install: --remove goes with --claude and --copilot, not %s\n", a)
				return 2
			}
		}
		return removeHooks(!want["--copilot"] || want["--claude"], !want["--claude"] || want["--copilot"])
	}
	all := len(args) == 0 || want["--all"]
	bin := binPath()
	rc := 0
	if all || want["--config"] {
		p := config.ConfigFile()
		switch written, err := config.WriteTemplate(p); {
		case err != nil:
			fmt.Fprintln(os.Stderr, "config:", err)
			rc = 1
		case written:
			fmt.Println("config: wrote defaults to", p, "(all keys commented; edit and `flok reload`)")
		default:
			fmt.Println("config: keeping existing", p)
		}
	}
	if all || want["--claude"] {
		p := claudeSettingsPath()
		changed, err := install.ClaudeSettings(p, bin)
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "claude hooks:", err)
			rc = 1
		case changed:
			fmt.Println("claude hooks: installed in", p, "(restart running Claude sessions to activate)")
		default:
			fmt.Println("claude hooks: already installed in", p)
		}
	}
	if all || want["--copilot"] {
		p := copilotHooksPath()
		if _, err := os.Stat(filepath.Dir(filepath.Dir(p))); err != nil && !want["--copilot"] {
			fmt.Println("copilot hooks: skipped (no ~/.copilot; run `install --copilot` to force)")
		} else {
			changed, err := install.CopilotHooks(p, bin)
			switch {
			case err != nil:
				fmt.Fprintln(os.Stderr, "copilot hooks:", err)
				rc = 1
			case changed:
				fmt.Println("copilot hooks: written to", p)
			default:
				fmt.Println("copilot hooks: already installed in", p)
			}
		}
	}
	if all || want["--tmux-conf"] { // a starter tmux.conf for people who have none
		conf, plugins := install.TmuxConfPath(tmux.DetectVersion(""))
		switch have := install.FindTmuxConf(); {
		case want["--tmux-conf"] && have != "":
			fmt.Println("tmux.conf: keeping existing", have)
		case want["--tmux-conf"], have == "" && yesNo("No tmux configuration found. Write flok's starter to "+conf+"?\nIt sets prefix C-a, mouse and vi keys, and installs tpm with a few plugins (sensible, yank,\nresurrect, continuum, the Dracula status line) at the first tmux start. [y/N] "):
			if _, err := install.WriteTmuxConf(conf, plugins, bin); err != nil {
				fmt.Fprintln(os.Stderr, "tmux.conf:", err)
				rc = 1
			} else {
				fmt.Println("tmux.conf: wrote a starter to", conf, "(tpm and the plugins install themselves at the first tmux start; prefix r reloads it; a tmux already running loads it with `tmux source-file "+conf+"`)")
			}
		case have == "":
			fmt.Println("tmux.conf: none found; `flok install --tmux-conf` writes a starter (prefix C-a, mouse, vi keys, tpm with a few plugins) to", conf)
		}
	}
	switch {
	case want["--tmux"]:
		fmt.Println("tmux: paste this BELOW the tpm `run` line of your tmux.conf, then `prefix r`:")
		fmt.Println()
		fmt.Print(install.TmuxSnippet(bin))
	case all:
		fmt.Println("tmux keys: the sidebar binds flok's keys in your tmux when it starts, and leaves the keys tmux or you already use alone: prefix o and prefix ? stay tmux's (flok's jump to the agent that waits, and its key list). `bind = \"all\"` under [keys] in config.toml takes those too; `flok install --tmux` prints a snippet for tmux.conf if you prefer that")
	}
	if want["--tmux-resurrect"] {
		fmt.Println("tmux-resurrect: paste this BELOW the tmux-resurrect/tpm configuration, then reload tmux:")
		fmt.Println()
		fmt.Print(install.TmuxResurrectSnippet(bin))
	}
	return rc
}

// removeHooks undoes what install wrote for the agents and names the rest, which is the user's to
// delete: flok never edits a tmux.conf, and the config and the state may be wanted again.
func removeHooks(claude, copilot bool) int {
	rc := 0
	say := func(what, path string, removed bool, err error) {
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
			rc = 1
		case removed:
			fmt.Printf("%s: removed from %s\n", what, path)
		default:
			fmt.Printf("%s: none of flok's in %s\n", what, path)
		}
	}
	if claude {
		removed, err := install.RemoveClaude(claudeSettingsPath())
		say("claude hooks", claudeSettingsPath(), removed, err)
	}
	if copilot {
		removed, err := install.RemoveCopilot(copilotHooksPath())
		say("copilot hooks", copilotHooksPath(), removed, err)
	}
	if conf := install.FindTmuxConf(); conf != "" {
		if lines := install.TmuxConfLines(conf); len(lines) > 0 {
			fmt.Printf("tmux.conf: delete these lines of %s yourself, then reload it:\n", conf)
			for _, l := range lines {
				fmt.Println("  " + l)
			}
		}
	}
	fmt.Printf("left in place: %s and %s; `flok down` ends a flok that still runs and gives tmux its keys back\n", config.ConfigFile(), config.StateDir())
	return rc
}
