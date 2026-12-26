package config

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

// unknownKeys names the tables and keys of the file no field takes, so that a misspelt [sound] or
// bnid is said instead of silently ignored. A table flok does not know is named once, not once per
// key in it.
func unknownKeys(md toml.MetaData) []string {
	var out []string
	var tables []string
next:
	for _, k := range md.Undecoded() {
		name := k.String()
		for _, t := range tables {
			if strings.HasPrefix(name, t+".") {
				continue next
			}
		}
		if t := md.Type(k...); t == "Hash" || t == "ArrayHash" {
			tables = append(tables, name)
			out = append(out, fmt.Sprintf("config.toml: no such table [%s], ignored", name))
			continue
		}
		if len(k) > 1 {
			out = append(out, fmt.Sprintf("config.toml: no such key %s in [%s], ignored", k[len(k)-1], toml.Key(k[:len(k)-1])))
		} else {
			out = append(out, fmt.Sprintf("config.toml: no such key %s, ignored (keys belong under a [table])", name))
		}
	}
	return out
}

// checkValues looks at every key that takes one of a fixed set of values. A value outside it is
// named and replaced by the default, so a typo behaves like a key that was never set. "" counts as
// not set. Keys that also take free text ([bar] focus, [notes] command) are not checked.
func (c *Config) checkValues() []string {
	def := Default()
	var out []string
	one := func(key string, v *string, def string, allowed ...string) {
		if *v == "" {
			*v = def
			return
		}
		for _, a := range allowed {
			if *v == a {
				return
			}
		}
		out = append(out, fmt.Sprintf("config.toml: %s = %q is none of %s; using %q", key, *v, strings.Join(allowed, ", "), def))
		*v = def
	}
	one("[sidebar] session_order", &c.Sidebar.SessionOrder, def.Sidebar.SessionOrder, "index", "name", "activity")
	one("[sidebar] agent_order", &c.Sidebar.AgentOrder, def.Sidebar.AgentOrder, "stable", "priority")
	one("[sidebar] branch_source", &c.Sidebar.BranchSource, def.Sidebar.BranchSource, "active_pane", "session_path")
	one("[agents] screen_rules", &c.Agents.ScreenRules, def.Agents.ScreenRules, "auto", "always", "never")
	one("[keys] bind", &c.Keys.Bind, def.Keys.Bind, "missing", "all", "off")
	one("[sounds] player", &c.Sounds.Player, def.Sounds.Player, "hook", "sidebar", "none")
	one("[sounds] bell", &c.Sounds.Bell, def.Sounds.Bell, "auto", "always", "never")
	one("[notify] format", &c.Notify.Format, def.Notify.Format, "ntfy", "json")
	one("[theme] mode", &c.Theme.Mode, def.Theme.Mode, "auto", "dark", "light")
	// lists: an unknown entry is named and does nothing; the others count
	each := func(key string, list []string, allowed ...string) {
		for _, v := range list {
			if !strings.Contains(" "+strings.Join(allowed, " ")+" ", " "+v+" ") {
				out = append(out, fmt.Sprintf("config.toml: %s has %q, which is none of %s", key, v, strings.Join(allowed, ", ")))
			}
		}
	}
	each("[notify] events", c.Notify.Events, "blocked", "done", "error")
	each("[agents] enabled", c.Agents.Enabled, "claude", "copilot")
	return out
}
