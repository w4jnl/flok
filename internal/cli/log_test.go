package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
	"github.com/w4jnl/flok/internal/sessionlog"
)

func TestParseLogArgs(t *testing.T) {
	a, err := parseLogArgs([]string{"beta:%3", "--json", "--before", "s@1.x", "-n", "5"})
	if err != nil || a.pane != "beta:%3" || !a.json || a.q.Before != "s@1.x" || a.q.N != 5 {
		t.Fatalf("%+v %v", a, err)
	}
	for _, bad := range []string{"-n", "-n x", "-n 0", "--what", "%1 %2", "--turn"} {
		if _, err := parseLogArgs(strings.Fields(bad)); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
}

func TestRemoteLog(t *testing.T) {
	cmd := remoteLog(config.Default().Hosts, hosts.Host{Name: "beta", Flok: "/opt/my flok"}, "%3", sessionlog.Query{Turn: "s@1.$(x)'", Tag: "t", N: 4})
	for _, want := range []string{`/opt/my flok`, ` log `, `--json`, ` -n 4`} {
		if !strings.Contains(cmd, want) {
			t.Errorf("no %q in %s", want, cmd)
		}
	}
	a, err := remoteAnswer("beta", []byte("welcome\n{\"kind\":\"claude\",\"tag\":\"t\"}\n"), "", nil)
	if err != nil || a.Kind != "claude" {
		t.Errorf("a talking login script: %+v %v", a, err)
	}
	if _, err := remoteAnswer("beta", nil, "flok: unknown command \"log\"\nusage …", errors.New("exit 2")); err == nil || !strings.Contains(err.Error(), "flok host install beta") {
		t.Errorf("an older flok: %v", err)
	}
	if _, err := remoteAnswer("beta", nil, "ssh: connect to host beta: No route\n", errors.New("exit 255")); err == nil || !strings.Contains(err.Error(), "No route") {
		t.Errorf("ssh's own words: %v", err)
	}
}
