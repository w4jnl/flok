package cli

import (
	"fmt"
	"strings"
)

// command is the public CLI surface used to generate shell completions.
type command struct {
	name, help string
	flags      []string
	args       string // its positional arguments, for the usage line; "" = takes none
}

var commands = []command{
	{"up", "start or re-attach the sidebar session", []string{"--detach"}, ""},
	{"down", "stop the outer session; your tmux server keeps running", nil, ""},
	{"keep-awake", "keep the Mac awake while flok runs", nil, "[on|off|toggle|status]"},
	{"link", "switch the relay link off and on; join a relay by code, approve, list, forget, leave, admin", nil, "…"},
	{"phone", "pair the phone app by QR, list or forget phones", nil, "…"},
	{"tenant", "the tenants on the relay: list, show, approve, rename, remove (admin token)", nil, "…"},
	{"status", "print sessions and agents once", []string{"--json"}, ""},
	{"jump", "switch to the newest agent needing input", []string{"--client"}, ""},
	{"next", "next agent pane", []string{"--client"}, ""},
	{"prev", "previous agent pane", []string{"--client"}, ""},
	{"goto", "switch to an agent pane and bring the terminal window to the front", []string{"--no-focus"}, "[%12|beta:%12]"},
	{"toggle", "sidebar full width <-> rail", []string{"--client"}, ""},
	{"hide", "hide or show the sidebar", []string{"--client"}, ""},
	{"focus", "put the keyboard in the sidebar, or back in the work pane", []string{"--client"}, ""},
	{"reload", "restart the sidebar pane (re-reads config.toml)", []string{"--client"}, ""},
	{"edit-config", "open config.toml in [bar] editor or the default app", []string{"--no-focus"}, ""},
	{"keys", "keybinds help", []string{"--print", "--filter", "--open", "--client"}, ""},
	{"explain", "show matching screen-detection rules for a pane", nil, "[%12 …]"},
	{"doctor", "check the installation", nil, ""},
	{"theme", "show or switch the light/dark palette", nil, "[auto|dark|light]"},
	{"install", "config, agent hooks, a starter tmux.conf; --remove takes the hooks out again", []string{"--config", "--claude", "--copilot", "--tmux-conf", "--tmux", "--tmux-resurrect", "--remove"}, ""},
	{"host", "manage remote tmux servers (add, set, remove, connect, disconnect, list, status, front)", nil, "…"},
	{"menu", "a tmux menu of the agents, sessions or servers over the work pane (prefix A / S / @)", nil, "agents|sessions|servers"},
	{"log", "the log of an agent session: every prompt with its time and the answer in a line", []string{"--open", "--print"}, "[%12|beta:%12]"},
	{"last", "back to the previous session, window, pane, agent or server", nil, "session|window|pane|agent|server"},
	{"completion", "print a shell completion script", nil, "bash|zsh"},
	{"version", "print the version", nil, ""},
	{"help", "show usage", nil, "[command]"},
}

// internalCommands are run by flok itself, the agents, tmux or tmux-resurrect: --help explains
// them, the completions leave them out.
var internalCommands = []command{
	{"sidebar", "run the sidebar UI in the current pane (used by flok up)", nil, ""},
	{"hook", "hook receiver used by the agents (stdin JSON; never call by hand)", nil, "<agent> [--event <name>]"},
	{"relay", "a flok key pressed inside a served host's tmux (bound there by flok while connected)", nil, "<command>"},
	{"resurrect", "tmux-resurrect integration, called by its save hook", nil, "save <state-file>"},
	{"serve", "run headless on this host for a flok on another machine", nil, "--stdio|--hello"},
}

var flagHelp = map[string]string{
	"--detach": "create the outer session without attaching", "--json": "machine-readable output",
	"--client": "inner client tty to drive", "--open": "in a tmux popup (a window before tmux 3.2)", "--no-focus": "leave the terminal window where it is", "--remove": "take the hooks out again", "--print": "dump the help as text", "--filter": "keep bindings matching a substring",
	"--claude": "Claude Code hooks", "--copilot": "Copilot CLI hooks", "--tmux": "print the tmux.conf snippet", "--tmux-conf": "write a starter tmux.conf when there is none", "--config": "write the default config.toml", "--tmux-resurrect": "print the tmux-resurrect snippet",
}

// runCompletion prints the completion script for bash or zsh.
func runCompletion(args []string) int {
	shell := ""
	if len(args) > 0 {
		shell = args[0]
	}
	switch shell {
	case "bash":
		fmt.Print(bashCompletion())
	case "zsh":
		fmt.Print(zshCompletion())
	default:
		fmt.Println("usage: flok completion <bash|zsh>")
		fmt.Println("  bash: echo 'eval \"$(flok completion bash)\"' >> ~/.bashrc")
		fmt.Println("  zsh:  echo 'eval \"$(flok completion zsh)\"'  >> ~/.zshrc   (after compinit), or")
		fmt.Println("        flok completion zsh > ~/.zfunc/_flok  with ~/.zfunc in $fpath before compinit")
		return 2
	}
	return 0
}

func commandNames() []string {
	names := make([]string, 0, len(commands))
	for _, c := range commands {
		names = append(names, c.name)
	}
	return names
}

func bashCompletion() string {
	var b strings.Builder
	b.WriteString("# bash completion for flok — install with: eval \"$(flok completion bash)\"\n")
	b.WriteString("_flok() {\n")
	b.WriteString("    local cur prev cmd\n    COMPREPLY=()\n")
	b.WriteString("    cur=${COMP_WORDS[COMP_CWORD]}\n    prev=${COMP_WORDS[COMP_CWORD-1]}\n    cmd=${COMP_WORDS[1]}\n")
	b.WriteString("    if [ \"$COMP_CWORD\" -eq 1 ]; then\n")
	fmt.Fprintf(&b, "        COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") )\n        return 0\n    fi\n", strings.Join(commandNames(), " "))
	b.WriteString("    case \"$cmd\" in\n")
	b.WriteString("        completion) COMPREPLY=( $(compgen -W \"bash zsh\" -- \"$cur\") ) ;;\n")
	b.WriteString("        keep-awake) COMPREPLY=( $(compgen -W \"on off toggle status\" -- \"$cur\") ) ;;\n")
	b.WriteString("        link) [ \"$COMP_CWORD\" -eq 2 ] && COMPREPLY=( $(compgen -W \"on off toggle status join approve list forget leave admin\" -- \"$cur\") ) ;;\n")
	b.WriteString("        phone) [ \"$COMP_CWORD\" -eq 2 ] && COMPREPLY=( $(compgen -W \"pair list forget\" -- \"$cur\") ) ;;\n")
	b.WriteString("        tenant) [ \"$COMP_CWORD\" -eq 2 ] && COMPREPLY=( $(compgen -W \"list show approve rename remove\" -- \"$cur\") ) ;;\n")
	b.WriteString("        explain) COMPREPLY=( $(compgen -W \"$(tmux list-panes -a -F '#{pane_id}' 2>/dev/null)\" -- \"$cur\") ) ;;\n")
	b.WriteString("        jump|next|prev)\n            if [ \"$prev\" = --client ]; then\n")
	b.WriteString("                COMPREPLY=( $(compgen -W \"$(tmux list-clients -F '#{client_tty}' 2>/dev/null)\" -- \"$cur\") )\n")
	b.WriteString("            else\n                COMPREPLY=( $(compgen -W \"--client\" -- \"$cur\") )\n            fi ;;\n")
	b.WriteString("        keys)\n            if [ \"$prev\" = --filter ]; then return 0; fi\n")
	b.WriteString("            COMPREPLY=( $(compgen -W \"--print --filter --open --client\" -- \"$cur\") ) ;;\n")
	b.WriteString(`        host)
            if [ "$COMP_CWORD" -eq 2 ]; then
                COMPREPLY=( $(compgen -W "add set remove connect disconnect list status front next prev last menu install reconnect notes" -- "$cur") )
            else
                case "${COMP_WORDS[2]}" in
                    notes) if [ "$COMP_CWORD" -eq 3 ]; then COMPREPLY=( $(compgen -W "$(flok host list --names 2>/dev/null)" -- "$cur") )
                         else COMPREPLY=( $(compgen -W "on off --take" -- "$cur") ); fi ;;
                    remove|connect|disconnect|front|reconnect) COMPREPLY=( $(compgen -W "$(flok host list --names 2>/dev/null) local" -- "$cur") ) ;;
                    install) if [ "$COMP_CWORD" -eq 3 ]; then COMPREPLY=( $(compgen -W "$(flok host list --names 2>/dev/null)" -- "$cur") )
                         else case "$prev" in
                             --from) COMPREPLY=( $(compgen -f -- "$cur") ) ;;
                             --version) ;;
                             *) COMPREPLY=( $(compgen -W "--from --version --hooks --open --wait" -- "$cur") ) ;;
                         esac; fi ;;
                    set) if [ "$COMP_CWORD" -eq 3 ]; then COMPREPLY=( $(compgen -W "$(flok host list --names 2>/dev/null)" -- "$cur") )
                         else case "$prev" in
                             --mode) COMPREPLY=( $(compgen -W "full plain" -- "$cur") ) ;;
                             --target|--socket|--session|--flok|--term) ;;
                             *) COMPREPLY=( $(compgen -W "--mode --target --socket --session --flok --term" -- "$cur") ) ;;
                         esac; fi ;;
                    add) case "$prev" in
                             --mode) COMPREPLY=( $(compgen -W "full plain" -- "$cur") ) ;;
                             --socket|--session|--flok|--term) ;;
                             *) COMPREPLY=( $(compgen -W "--mode --socket --session --flok --term --disabled --install --hooks" -- "$cur") ) ;;
                         esac ;;
                    list) COMPREPLY=( $(compgen -W "--json --names" -- "$cur") ) ;;
                    status) COMPREPLY=( $(compgen -W "--json" -- "$cur") ) ;;
                esac
            fi ;;
        menu)
            [ "$COMP_CWORD" -eq 2 ] && COMPREPLY=( $(compgen -W "agents sessions servers" -- "$cur") ) ;;
        last)
            [ "$COMP_CWORD" -eq 2 ] && COMPREPLY=( $(compgen -W "session window pane agent server" -- "$cur") ) ;;
        theme)
            [ "$COMP_CWORD" -eq 2 ] && COMPREPLY=( $(compgen -W "auto dark light" -- "$cur") ) ;;
        goto)
            COMPREPLY=( $(compgen -W "--no-focus $(tmux list-panes -a -F '#{pane_id}' 2>/dev/null)" -- "$cur") ) ;;
        help)
            [ "$COMP_CWORD" -eq 2 ] && COMPREPLY=( $(compgen -W "` + strings.Join(commandNames(), " ") + `" -- "$cur") ) ;;
`)
	for _, c := range commands {
		switch c.name {
		case "completion", "explain", "jump", "next", "prev", "keys", "goto", "host", "phone", "link", "tenant":
			continue
		}
		if len(c.flags) > 0 {
			fmt.Fprintf(&b, "        %s) COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") ) ;;\n", c.name, strings.Join(c.flags, " "))
		}
	}
	b.WriteString("    esac\n    return 0\n}\ncomplete -F _flok flok\n")
	return b.String()
}

func zshCompletion() string {
	var b strings.Builder
	b.WriteString("#compdef flok\n")
	b.WriteString("# zsh completion for flok — install with: eval \"$(flok completion zsh)\" (after compinit),\n")
	b.WriteString("# or save as _flok in a directory on $fpath before compinit.\n")
	b.WriteString("_flok() {\n    local -a cmds\n    cmds=(\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "        '%s:%s'\n", c.name, strings.ReplaceAll(c.help, ":", " "))
	}
	b.WriteString("    )\n    if (( CURRENT == 2 )); then\n        _describe -t commands 'flok command' cmds\n        return\n    fi\n")
	b.WriteString("    case ${words[2]} in\n")
	b.WriteString("        completion) _values 'shell' bash zsh ;;\n")
	b.WriteString("        keep-awake) _values 'keep-awake' on off toggle status ;;\n")
	b.WriteString("        link) (( CURRENT == 3 )) && _values 'link' on off toggle status 'join[join a relay by a code and its QR]' 'approve[let a flok that shows a code in]' 'list[the floks of this tenant]' 'forget[revoke a flok]' 'leave[forget this flok on the relay]' 'admin[keep an admin token in the state dir]' ;;\n")
	b.WriteString("        phone) (( CURRENT == 3 )) && _values 'phone' 'pair[show a code and its QR for the app]' 'list[the phones paired]' 'forget[revoke a phone]' ;;\n")
	b.WriteString("        tenant) (( CURRENT == 3 )) && _values 'tenant' 'list[the tenants]' 'show[a tenant'\\''s floks and phones]' 'approve[let a flok into a tenant]' 'rename[call a tenant something else]' 'remove[remove a tenant]' ;;\n")
	b.WriteString("        explain)\n            local -a panes\n            panes=(${(f)\"$(tmux list-panes -a -F '#{pane_id}' 2>/dev/null)\"})\n            _describe -t panes 'pane' panes ;;\n")
	b.WriteString("        jump|next|prev)\n            _arguments '--client[inner client tty to drive]:tty:($(tmux list-clients -F \"#{client_tty}\" 2>/dev/null))' ;;\n")
	b.WriteString("        keys)\n            _arguments '--print[dump the help as text]' '--filter[keep bindings matching a substring]:filter' '--open[in a tmux popup (a window before tmux 3.2)]' '--client[inner client tty to drive]:tty' ;;\n")
	b.WriteString(`        host)
            if (( CURRENT == 3 )); then
                _values 'host command' 'add[register a remote tmux server]' 'set[change a host in place]' 'remove[forget a host]'                     'connect[enable a host]' 'disconnect[disable a host]' 'list[show the hosts]' 'status[connect once and report]' 'front[bring its work pane next to the sidebar]' \
                    'next[next server to the front]' 'prev[previous server to the front]' 'last[the previous server again]' 'menu[a tmux menu of the servers]' \
                    'install[put or upgrade flok on the host from here]' 'reconnect[redial the host now]' 'notes[whether its session reports go into nt from here]'
            else
                case ${words[3]} in
                    notes)
                        if (( CURRENT == 4 )); then
                            local -a hosts
                            hosts=(${(f)"$(flok host list --names 2>/dev/null)"})
                            _describe -t hosts 'host' hosts
                        else
                            _values 'notes' on off --take
                        fi ;;
                    remove|connect|disconnect|front|reconnect)
                        local -a hosts
                        hosts=(${(f)"$(flok host list --names 2>/dev/null)"} local)
                        _describe -t hosts 'host' hosts ;;
                    install)
                        if (( CURRENT == 4 )); then
                            local -a hosts
                            hosts=(${(f)"$(flok host list --names 2>/dev/null)"})
                            _describe -t hosts 'host' hosts
                        else
                            _arguments '--from[binary to push]:file:_files' '--version[release to download]:version' '--hooks[wire the agent hooks there too]' \
                                '--open[in a tmux popup over the sidebar]' '--wait[hold the output until Enter]'
                        fi ;;
                    set)
                        if (( CURRENT == 4 )); then
                            local -a hosts
                            hosts=(${(f)"$(flok host list --names 2>/dev/null)"})
                            _describe -t hosts 'host' hosts
                        else
                            _arguments '--mode[full or plain]:mode:(full plain)' '--target[ssh target]:target' '--socket[remote tmux socket]:socket' \
                                '--session[session to attach or create]:session' '--flok[remote flok binary]:path:_files' '--term[TERM for the attach]:term'
                        fi ;;
                    add) _arguments '--mode[full (flok serve on the host) or plain (tmux only)]:mode:(full plain)'                             '--socket[remote tmux socket name]:socket' '--session[session to attach or create]:session'                             '--flok[remote flok binary]:path:_files' '--term[TERM for the attach (screen-256color)]:term' '--disabled[register without connecting]' \
                            '--install[put flok on the host right away]' '--hooks[with --install: wire the agent hooks there]' ;;
                    list) _arguments '--json[machine-readable output]' '--names[one name per line]' ;;
                    status) _arguments '--json[machine-readable output]' ;;
                esac
            fi ;;
        menu)
            (( CURRENT == 3 )) && _values 'menu' 'agents[the agents, 1-9 open one]' 'sessions[the sessions in front]' 'servers[local and the hosts]' ;;
        last) (( CURRENT == 3 )) && _values 'last' session window pane agent server ;;
        theme) (( CURRENT == 3 )) && _values 'theme' auto dark light ;;
        goto)
            local -a panes
            panes=(${(f)"$(tmux list-panes -a -F '#{pane_id}' 2>/dev/null)"})
            _arguments '--no-focus[leave the terminal window where it is]' '1:pane:($panes)' ;;
        help) (( CURRENT == 3 )) && _describe -t commands 'flok command' cmds ;;
`)
	for _, c := range commands {
		switch c.name {
		case "completion", "explain", "jump", "next", "prev", "keys", "goto", "host", "phone", "link", "tenant":
			continue
		}
		if len(c.flags) == 0 {
			continue
		}
		var specs []string
		for _, f := range c.flags {
			specs = append(specs, fmt.Sprintf("'%s[%s]'", f, flagHelp[f]))
		}
		fmt.Fprintf(&b, "        %s) _arguments %s ;;\n", c.name, strings.Join(specs, " "))
	}
	b.WriteString("    esac\n}\n")
	b.WriteString("if [ \"${funcstack[1]}\" = _flok ]; then\n    _flok \"$@\"\nelse\n    compdef _flok flok\nfi\n")
	return b.String()
}
