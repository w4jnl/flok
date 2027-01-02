package sessionlog

import (
	"errors"
	"strings"
	"testing"

	"github.com/w4jnl/flok/internal/config"
	"github.com/w4jnl/flok/internal/hosts"
)

func TestRemoteLog(t *testing.T) {
	cmd := remoteCommand(config.Default().Hosts, hosts.Host{Name: "beta", Flok: "/opt/my flok"}, "%3", Query{Turn: "s@1.$(x)'", Tag: "t", N: 4})
	for _, want := range []string{`/opt/my flok`, ` log `, `--json`, ` -n 4`} {
		if !strings.Contains(cmd, want) {
			t.Errorf("no %q in %s", want, cmd)
		}
	}
	cmd = remoteCommand(config.Default().Hosts, hosts.Host{Name: "beta"}, "%3", Query{Item: "u'1", Index: 2, Small: true})
	if !strings.Contains(cmd, " --item ") || !strings.Contains(cmd, " --index 2 --small") {
		t.Errorf("a picture: %s", cmd)
	}
	if _, err := remoteAnswer("beta", nil, "flok log: unexpected argument \"--item\"\n\nusage …", errors.New("exit 2")); err == nil || !strings.Contains(err.Error(), "too old for pictures") {
		t.Errorf("a flok without pictures: %v", err)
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
