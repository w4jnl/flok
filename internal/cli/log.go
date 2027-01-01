package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/feed"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/keys"
	"github.com/w4jnl/flok/internal/launcher"
	"github.com/w4jnl/flok/internal/remote"
	"github.com/w4jnl/flok/internal/sessionlog"
	"github.com/w4jnl/flok/internal/snapshot"
	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/tmux"
	"github.com/w4jnl/flok/internal/ui"
)

const logUsage = `usage: flok log [%12|beta:%12] [--open] [--print [-n <turns>]]

The log of an agent's session: every prompt with its time, and under it the agent's answer in
a line; Enter shows a turn in full. It goes on across a /clear. Without a pane it is the agent
in front of you. Read-only: the agent's own screen is not touched.

  --open             in a tmux popup over the work pane (a window before tmux 3.2); what
                     prefix v and v on an agent in the sidebar run
  --print            print it as text instead, the last 40 prompts
  -n <turns>         with --print: how many`

type logArgs struct {
	pane              string
	open, print, json bool
	q                 sessionlog.Query
}

func parseLogArgs(args []string) (logArgs, error) {
	var a logArgs
	for i := 0; i < len(args); i++ {
		value := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		switch args[i] {
		case "--open":
			a.open = true
		case "--print", "-p":
			a.print = true
		case "--json": // what a flok on another machine asks over ssh, with the three below
			a.json = true
		case "--before":
			a.q.Before, err = value()
		case "--turn":
			a.q.Turn, err = value()
		case "--tag":
			a.q.Tag, err = value()
		case "-n":
			var v string
			if v, err = value(); err == nil {
				if a.q.N, err = strconv.Atoi(v); err != nil || a.q.N < 1 {
					err = fmt.Errorf("-n needs a number of turns, got %q", v)
				}
			}
		default:
			if strings.HasPrefix(args[i], "-") || a.pane != "" {
				return a, fmt.Errorf("unexpected argument %q", args[i])
			}
			a.pane = args[i]
		}
		if err != nil {
			return a, err
		}
	}
	return a, nil
}

func runLog(cfg config.Config, args []string) int {
	a, err := parseLogArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "flok log: %v\n\n%s\n", err, logUsage)
		return 2
	}
	snap, fresh := snapshot.Load(config.StateDir(), time.Now())
	if a.pane == "" {
		if fresh == snapshot.Fresh && snap.Focus.PaneID != "" {
			a.pane = agent.PaneRef{Host: snap.Focus.Host, ID: snap.Focus.PaneID}.String()
		} else if a.pane = os.Getenv("TMUX_PANE"); a.pane == "" {
			return logFailed(a, errors.New("which agent? flok log %12 (flok status lists the panes)"))
		}
	}
	ref, err := agent.ParsePaneRef(a.pane)
	if err != nil {
		return logFailed(a, err)
	}
	read, err := logReader(cfg, ref)
	if err != nil {
		return logFailed(a, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch {
	case a.open:
		if !isAgentPane(snap, ref) && fresh == snapshot.Fresh {
			return logFailed(a, errors.New("no agent in this pane"))
		}
		return openLog(ref)
	case a.json:
		ans, err := read(ctx, a.q)
		if err != nil {
			return report(err)
		}
		return report(json.NewEncoder(os.Stdout).Encode(ans))
	case a.print:
		ans, err := read(ctx, a.q)
		if err != nil {
			return report(err)
		}
		printLog(os.Stdout, ans, time.Now())
		return 0
	}
	every := time.Second
	if ref.Host != "" {
		every = 3 * time.Second
	}
	m := ui.NewLog(ui.NewTheme(launcher.ActivePalette(cfg)), ui.LogDeps{Name: logName(snap, ref), Every: every, Read: read, Copy: copyText, Now: time.Now})
	_, err = tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return report(err)
}

// logFailed says why there is no log. A key has no terminal to read it in: then it goes on the
// outer's message line, which is in view whichever server is in front.
func logFailed(a logArgs, err error) int {
	if a.open && !stdoutIsTerminal() {
		if outer, _, client, oerr := outerClient(); oerr == nil && message(outer, client, err.Error()) == nil {
			return 0
		}
	}
	return report(err)
}

// outerClient is the sidebar's tmux and the terminal attached to it.
func outerClient() (*tmux.Local, launcher.Runtime, string, error) {
	rt, err := launcher.ReadRuntime()
	if err != nil || rt.OuterSocket == "" || rt.RightPane == "" {
		return nil, rt, "", errors.New("the sidebar is not running (flok up)")
	}
	outer := tmux.NewLocal(rt.OuterSocket).SetVersion(rt.Version())
	clients, err := outer.Run("list-clients", "-F", "#{client_tty}")
	if err != nil || strings.TrimSpace(clients) == "" {
		return nil, rt, "", errors.New("no terminal is attached to flok")
	}
	return outer, rt, strings.SplitN(strings.TrimSpace(clients), "\n", 2)[0], nil
}

func isAgentPane(snap snapshot.Snapshot, ref agent.PaneRef) bool {
	for _, a := range snap.Agents {
		if a.PaneID == ref.ID && a.Host == ref.Host {
			return true
		}
	}
	return false
}

func logName(snap snapshot.Snapshot, ref agent.PaneRef) string {
	name := ref.ID
	for _, a := range snap.Agents {
		if a.PaneID == ref.ID && a.Host == ref.Host {
			name = a.Name
		}
	}
	if ref.Host != "" {
		name += " · " + ref.Host
	}
	return name
}

type logRead = func(context.Context, sessionlog.Query) (sessionlog.Answer, error)

// logReader asks this machine's files, or the flok on the pane's host over ssh: the files stay
// where the agent is, and what is drawn is drawn here.
func logReader(cfg config.Config, ref agent.PaneRef) (logRead, error) {
	if ref.Host == "" {
		st := state.New(config.StateDir())
		return func(ctx context.Context, q sessionlog.Query) (sessionlog.Answer, error) {
			q.Pane = ref.ID
			return sessionlog.Read(ctx, st, q)
		}, nil
	}
	set, err := hosts.Load(config.StateDir())
	if err != nil {
		return nil, err
	}
	h, ok := set.Get(ref.Host)
	if !ok {
		return nil, fmt.Errorf("no host %s (flok host list)", ref.Host)
	}
	if h.Mode == hosts.ModePlain {
		return nil, fmt.Errorf("%s is in plain mode: no flok there reads the sessions (flok host set %s --mode full)", h.Name, h.Name)
	}
	return func(ctx context.Context, q sessionlog.Query) (sessionlog.Answer, error) {
		argv := remote.Argv(cfg.Hosts, config.StateDir(), h, false, remoteLog(cfg.Hosts, h, ref.ID, q))
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		var out, errw bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errw
		err := cmd.Run()
		return remoteAnswer(h.Name, out.Bytes(), errw.String(), err)
	}, nil
}

// remoteLog is the command run on the host.
func remoteLog(cfg config.Hosts, h hosts.Host, pane string, q sessionlog.Query) string {
	bin := "flok"
	if h.Flok != "" {
		bin = tmux.ShellQuote(h.Flok)
	}
	cmd := bin + " log " + tmux.ShellQuote(pane) + " --json"
	for _, f := range [][2]string{{"--before", q.Before}, {"--turn", q.Turn}, {"--tag", q.Tag}} {
		if f[1] != "" {
			cmd += " " + f[0] + " " + tmux.ShellQuote(f[1])
		}
	}
	if q.N > 0 {
		cmd += " -n " + strconv.Itoa(q.N)
	}
	return remote.WithPath(cfg, cmd)
}

func remoteAnswer(host string, out []byte, errText string, err error) (sessionlog.Answer, error) {
	var ans sessionlog.Answer
	if i := bytes.IndexByte(out, '{'); i > 0 { // a login script that talks
		out = out[i:]
	}
	if err == nil {
		if jerr := json.NewDecoder(bytes.NewReader(out)).Decode(&ans); jerr != nil {
			return ans, fmt.Errorf("%s: no answer to read (%v)", host, jerr)
		}
		return ans, nil
	}
	if strings.Contains(errText, `unknown command "log"`) {
		return ans, fmt.Errorf("the flok on %s is too old for the log: flok host install %s", host, host)
	}
	lines := strings.Split(strings.TrimSpace(errText), "\n")
	why := strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "flok: ")
	if why == "" {
		why = err.Error()
	}
	return ans, errors.New(host + ": " + why)
}

// openLog shows the log in a popup exactly over the work pane, whichever server is in front;
// the sidebar stays in view. display-popup holds its caller until it closes, so it is started
// and left alone.
func openLog(ref agent.PaneRef) int {
	outer, rt, client, err := outerClient()
	if err != nil {
		return report(err)
	}
	run := tmux.ShellQuote(binPath()) + " log " + tmux.ShellQuote(ref.String())
	args := logPopup(outer, rt.RightPane, client, run)
	if args == nil {
		_, err = outer.Run("new-window", "-t", rt.OuterSession+":", "-n", "flok-log", run)
		return report(err)
	}
	cmd := exec.Command("tmux", outer.Argv(args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return report(err)
	}
	go func() { _ = cmd.Wait() }()
	return 0
}

// logPopup places the popup over pane; a work pane that leaves too little room for it gives
// the whole terminal. nil without popups.
func logPopup(outer *tmux.Local, pane, client, run string) []string {
	var left, top, w, h int
	if out, err := tmux.Display(outer, pane, "#{pane_left} #{pane_top} #{pane_width} #{pane_height}"); err == nil {
		_, _ = fmt.Sscan(out, &left, &top, &w, &h)
	}
	if w < 60 || h < 15 {
		return keys.PopupArgsSized(outer.Features(), client, run, " flok log ", "100%", "100%")
	}
	args := keys.PopupArgsSized(outer.Features(), client, run, " flok log ", strconv.Itoa(w), strconv.Itoa(h))
	if args == nil {
		return nil
	}
	// -y is the popup's lower edge
	return append([]string{args[0], "-x", strconv.Itoa(left), "-y", strconv.Itoa(top + h)}, args[1:]...)
}

// copyText puts text on the clipboard: through the tmux the popup runs in, which hands it to
// the terminal (also over ssh), else with the system's own tool.
func copyText(text string) error {
	argv := []string{"pbcopy"}
	if os.Getenv("TMUX") != "" {
		if tmux.FeaturesFor(tmux.DetectVersion("tmux")).BufferToClipboard {
			argv = []string{"tmux", "load-buffer", "-w", "-"}
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return fmt.Errorf("copy: %s", s)
		}
		return fmt.Errorf("copy: %w", err)
	}
	return nil
}

// printLog is the log as plain text, for a pager or a grep.
func printLog(w io.Writer, ans sessionlog.Answer, now time.Time) {
	if ans.Note != "" {
		fmt.Fprintln(w, ans.Note)
	}
	if ans.Page == nil {
		return
	}
	last := ""
	for i, t := range ans.Page.Turns {
		at := t.At().Local()
		if !t.Cleared.IsZero() {
			fmt.Fprintf(w, "-- cleared %s --\n\n", t.Cleared.Local().Format("15:04"))
		}
		if d := at.Format("Mon 2 January 2006"); d != last {
			fmt.Fprintf(w, "== %s ==\n\n", d)
			last = d
		}
		for _, p := range t.Prompts {
			from := ""
			if p.From != "" {
				from = "[" + ui.Plain(p.From) + "] "
			}
			fmt.Fprintf(w, "%s  %s%s\n", p.At.Local().Format("15:04"), from, oneLineText(p.Text))
		}
		reply := oneLineText(t.Reply)
		running := i == len(ans.Page.Turns)-1 && t.State == feed.TurnOpen && ans.Running()
		switch {
		case running && reply == "":
			reply = "(working)"
		case t.State == feed.TurnInterrupted:
			reply = strings.TrimSpace("(interrupted) " + reply)
		case reply == "":
			reply = "(no written answer)"
		}
		fmt.Fprintf(w, "       %s\n", reply)
		if t.Later != "" {
			fmt.Fprintf(w, "       %s: %s\n", t.LaterAt.Local().Format("15:04"), oneLineText(t.Later))
		}
		took := sessionlog.Took(t)
		if running {
			took = now.Sub(t.At())
		}
		fmt.Fprintf(w, "       %s, tools: %d\n\n", took.Round(time.Second), t.Tools)
	}
}

func oneLineText(s string) string { return strings.Join(strings.Fields(ui.Plain(s)), " ") }
