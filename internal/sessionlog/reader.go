package sessionlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/w4jnl/flok/internal/agent"
	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/remote"
	"github.com/w4jnl/flok/internal/state"
	"github.com/w4jnl/flok/internal/tmux"
)

// Reader answers queries about one pane, wherever it is.
type Reader func(context.Context, Query) (Answer, error)

// ReaderFor asks this machine's files, or the flok on the pane's host over ssh: the files stay
// where the agent is, and what is drawn is drawn here. A local pane needs no set.
func ReaderFor(cfg config.Hosts, st *state.Store, set hosts.Set, ref agent.PaneRef) (Reader, error) {
	if ref.Host == "" {
		return func(ctx context.Context, q Query) (Answer, error) {
			q.Pane = ref.ID
			return Read(ctx, st, q)
		}, nil
	}
	h, ok := set.Get(ref.Host)
	if !ok {
		return nil, fmt.Errorf("no host %s (flok host list)", ref.Host)
	}
	if h.Mode == hosts.ModePlain {
		return nil, fmt.Errorf("%s is in plain mode: no flok there reads the sessions (flok host set %s --mode full)", h.Name, h.Name)
	}
	return func(ctx context.Context, q Query) (Answer, error) {
		argv := remote.Argv(cfg, st.Dir, h, false, remoteCommand(cfg, h, ref.ID, q))
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		var out, errw bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errw
		err := cmd.Run()
		if ctx.Err() != nil {
			return Answer{}, fmt.Errorf("%s: no answer in time", h.Name)
		}
		return remoteAnswer(h.Name, out.Bytes(), errw.String(), err)
	}, nil
}

// remoteCommand is what is run on the host.
func remoteCommand(cfg config.Hosts, h hosts.Host, pane string, q Query) string {
	bin := "flok"
	if h.Flok != "" {
		bin = tmux.ShellQuote(h.Flok)
	}
	cmd := bin + " log " + tmux.ShellQuote(pane) + " --json"
	for _, f := range [][2]string{{"--before", q.Before}, {"--turn", q.Turn}, {"--tag", q.Tag}, {"--item", q.Item}} {
		if f[1] != "" {
			cmd += " " + f[0] + " " + tmux.ShellQuote(f[1])
		}
	}
	if q.N > 0 {
		cmd += " -n " + strconv.Itoa(q.N)
	}
	if q.Index > 0 {
		cmd += " --index " + strconv.Itoa(q.Index)
	}
	if q.Small {
		cmd += " --small"
	}
	return remote.WithPath(cfg, cmd)
}

func remoteAnswer(host string, out []byte, errText string, err error) (Answer, error) {
	var ans Answer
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
	if strings.Contains(errText, `unexpected argument "--item"`) {
		return ans, fmt.Errorf("the flok on %s is too old for pictures: flok host install %s", host, host)
	}
	lines := strings.Split(strings.TrimSpace(errText), "\n")
	why := strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "flok: ")
	if why == "" {
		why = err.Error()
	}
	return ans, errors.New(host + ": " + why)
}
