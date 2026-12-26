package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNamesRoundTrip(t *testing.T) {
	st := New(t.TempDir())
	if n := st.LoadNames(); len(n) != 0 {
		t.Fatalf("fresh store: %v", n)
	}
	if err := st.SetName("%12", "gex", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetName("beta:%3", "api", ""); err != nil {
		t.Fatal(err)
	}
	if n := st.LoadNames(); n["%12"] != "gex" || n["beta:%3"] != "api" || len(n) != 2 {
		t.Fatalf("names %v", n)
	}
	if err := st.SetName("%12", "", ""); err != nil {
		t.Fatal(err)
	}
	if n := st.LoadNames(); len(n) != 1 || n["beta:%3"] != "api" {
		t.Fatalf("after forgetting one: %v", n)
	}
	if err := st.SetName("beta:%3", "", ""); err != nil {
		t.Fatal(err)
	}
	if n := st.LoadNames(); len(n) != 0 {
		t.Fatalf("after forgetting all: %v", n)
	}
}

// Pane ids start over with the tmux server, so names end with the one they were given on; a
// file from before names knew their server keeps its names on the first one seen.
func TestNamesEndWithTheirServer(t *testing.T) {
	st := New(t.TempDir())
	if err := os.WriteFile(filepath.Join(st.Dir, NamesFile), []byte(`{"%12":"gex","beta:%3":"api"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := st.TieNames("", ""); len(n) != 2 {
		t.Fatalf("a server that does not say who it is changes nothing: %v", n)
	}
	if n := st.TieNames("", "100.5"); n["%12"] != "gex" || len(n) != 2 {
		t.Fatalf("the old file is adopted: %v", n)
	}
	if n := st.TieNames("beta", "7.1"); len(n) != 2 {
		t.Fatalf("beta's too: %v", n)
	}
	if n := New(st.Dir).TieNames("", "200.9"); len(n) != 1 || n["beta:%3"] != "api" {
		t.Fatalf("a new local server drops the local names only: %v", n)
	}
	if err := st.SetName("%1", "web", "200.9"); err != nil {
		t.Fatal(err)
	}
	if n := st.TieNames("", "200.9"); n["%1"] != "web" {
		t.Fatalf("the same server keeps its names: %v", n)
	}
	if n := st.TieNames("beta", "8.1"); len(n) != 1 || n["%1"] != "web" {
		t.Fatalf("a restarted host drops its own: %v", n)
	}
	if n := st.TieNames("", "300.1"); len(n) != 0 {
		t.Fatalf("names %v", n)
	}
	if _, err := os.Stat(filepath.Join(st.Dir, NamesFile)); err == nil {
		t.Fatal("no names left: no file")
	}
}
