package cli

import (
	"strings"
	"testing"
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
