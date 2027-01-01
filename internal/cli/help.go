package cli

import (
	"fmt"
	"strings"
)

// usages are the commands with a usage text of their own; the others get one from the command
// table (commandHelp).
var usages = map[string]string{"keep-awake": keepAwakeUsage, "link": linkUsage, "phone": phoneUsage, "tenant": tenantUsage,
	"host": hostUsage, "menu": menuUsage, "log": logUsage, "last": lastUsage, "serve": serveUsage}

// helpFor is the help text an argument list asks for: help, or -h / --help anywhere after a
// command, which then does nothing else. The hook, its worker and a relayed key take whatever
// follows as data, so only their first argument counts.
func helpFor(args []string) (string, bool) {
	isHelp := func(a string) bool { return a == "-h" || a == "--help" }
	cmd, rest := args[0], args[1:]
	if cmd == "help" || isHelp(cmd) {
		if len(rest) > 0 && lookupCommand(rest[0]) != nil {
			return commandHelp(rest[0]), true
		}
		return strings.TrimSuffix(usageText, "\n"), true
	}
	if lookupCommand(cmd) == nil {
		return "", false
	}
	if (cmd == "hook" || cmd == "relay") && len(rest) > 1 {
		rest = rest[:1]
	}
	for _, a := range rest {
		if isHelp(a) {
			if cmd == "link" && isLinkOp(rest[0]) {
				return linkOpsUsage, true
			}
			return commandHelp(cmd), true
		}
	}
	return "", false
}

func lookupCommand(name string) *command {
	for _, list := range [][]command{commands, internalCommands} {
		for i := range list {
			if list[i].name == name {
				return &list[i]
			}
		}
	}
	return nil
}

func commandHelp(name string) string {
	if u, ok := usages[name]; ok {
		return u
	}
	c := lookupCommand(name)
	if c == nil {
		return strings.TrimSuffix(usageText, "\n")
	}
	var b strings.Builder
	b.WriteString("usage: flok " + c.name)
	for _, f := range c.flags {
		if valueFlags[f] {
			f += " <" + strings.TrimPrefix(f, "--") + ">"
		}
		b.WriteString(" [" + f + "]")
	}
	if c.args != "" {
		b.WriteString(" " + c.args)
	}
	b.WriteString("\n\n" + c.help)
	if len(c.flags) > 0 {
		b.WriteString("\n")
	}
	for _, f := range c.flags {
		fmt.Fprintf(&b, "\n  %-18s %s", f, flagHelp[f])
	}
	return b.String()
}

// valueFlags take the next argument; flagAlias are the short forms.
var (
	valueFlags = map[string]bool{"--client": true, "--filter": true}
	flagAlias  = map[string]string{"-d": "--detach", "-c": "--client", "-p": "--print", "-f": "--filter"}
)

// checkArgs refuses a flag or an argument the command does not take, before the command does
// anything: `flok install --claud` must not look like a success. Commands with a parser of their
// own (usages) and the internal ones judge their arguments themselves.
func checkArgs(args []string) error {
	name := args[0]
	c := lookupCommand(name)
	if _, own := usages[name]; own || c == nil {
		return nil
	}
	for _, i := range internalCommands {
		if i.name == name {
			return nil
		}
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if c.args == "" && a != "" {
				return fmt.Errorf("unexpected argument %q", a)
			}
			continue
		}
		if long, ok := flagAlias[a]; ok {
			a = long
		}
		if name == "install" && a == "--all" { // the spelled-out form of no flag at all
			continue
		}
		known := false
		for _, f := range c.flags {
			known = known || f == a
		}
		if !known {
			return fmt.Errorf("unknown flag %s", args[i])
		}
		if valueFlags[a] {
			if i++; i >= len(args) {
				return fmt.Errorf("%s needs a value", args[i-1])
			}
		}
	}
	return nil
}
