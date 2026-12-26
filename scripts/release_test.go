// Package scripts holds the tests of the shell scripts beside it.
package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type release struct {
	t              *testing.T
	repo, tap, bin string
	env            []string
}

// newRelease is a throwaway flok and tap, each with a bare origin, and stand-ins for go, gh and
// curl: nothing leaves the temp dir.
func newRelease(t *testing.T) *release {
	t.Helper()
	dir := t.TempDir()
	r := &release{t: t, repo: filepath.Join(dir, "flok"), tap: filepath.Join(dir, "tap"), bin: filepath.Join(dir, "bin")}
	script, err := os.ReadFile("release.sh")
	if err != nil {
		t.Fatal(err)
	}
	r.write(filepath.Join(r.repo, "scripts", "release.sh"), string(script), 0o755)
	r.write(filepath.Join(r.repo, "CHANGELOG.md"), "# Changelog\n\n## 1.2.3 (2026-01-02)\n\n- something\n\n## 1.2.2 (2026-01-01)\n", 0o644)
	r.write(filepath.Join(r.repo, "README.md"), "Current version: 1.2.2 · x\n   ver=1.2.2; os=x\nflok is at 1.2.2 (2026-01-01). y\n", 0o644)
	r.write(filepath.Join(r.tap, "Formula", "flok.rb"), "class Flok\n  url \"old\"\n  sha256 \"old\"\nend\n", 0o644)
	r.write(filepath.Join(r.bin, "go"), "#!/bin/sh\necho \"go $1\" >> '"+dir+"/log'\n[ \"$1\" != \"$GO_FAILS\" ]\n", 0o755)
	r.write(filepath.Join(r.bin, "gh"), "#!/bin/sh\necho \"gh $1 $2\" >> '"+dir+"/log'\ncase \"$1\" in run) echo \"$CI\";; release) [ -z \"$ASSETS\" ] || printf '%s\\n' $ASSETS;; esac\n", 0o755)
	r.write(filepath.Join(r.bin, "curl"), "#!/bin/sh\nwhile [ $# -gt 0 ]; do [ \"$1\" = -o ] && echo source > \"$2\"; shift; done\n", 0o755)
	home := filepath.Join(dir, "home")
	r.write(filepath.Join(home, ".gitconfig"), "[user]\n\tname = t\n\temail = t@example.org\n[init]\n\tdefaultBranch = main\n", 0o644)
	r.env = append(os.Environ(), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "XDG_CONFIG_HOME="+home, "PATH="+r.bin+":"+os.Getenv("PATH"), "FLOK_TAP_DIR="+r.tap,
		"FLOK_RELEASE_POLL=0", "FLOK_RELEASE_TRIES=2", "FLOK_RELEASE_SKIP_CI=", "GO_FAILS=none", "CI=green",
		"ASSETS=sha256sums.txt flok_1.2.3_linux_amd64.tar.gz flok_1.2.3_linux_arm64.tar.gz flok_1.2.3_darwin_amd64.tar.gz flok_1.2.3_darwin_arm64.tar.gz")
	for _, d := range []string{r.repo, r.tap} {
		r.git(dir, "init", "-q", "--bare", d+".git")
		r.git(d, "init", "-q")
		r.git(d, "add", ".")
		r.git(d, "commit", "-q", "-m", "start")
		r.git(d, "remote", "add", "origin", d+".git")
		r.git(d, "push", "-q", "-u", "origin", "main")
	}
	return r
}

func (r *release) write(path, content string, mode os.FileMode) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		r.t.Fatal(err)
	}
}

func (r *release) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *release) run(env ...string) (string, error) {
	cmd := exec.Command("bash", filepath.Join(r.repo, "scripts", "release.sh"), "1.2.3")
	cmd.Env = append(append([]string{}, r.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *release) tags() string    { return r.git(r.repo+".git", "tag") }
func (r *release) formula() string { return r.git(r.tap+".git", "show", "main:Formula/flok.rb") }

func TestReleaseStopsBeforeTheTag(t *testing.T) {
	for name, c := range map[string]struct {
		env  string
		want string
	}{
		"vet fails":     {"GO_FAILS=vet", ""},
		"tests fail":    {"GO_FAILS=test", "the tests fail"},
		"CI red":        {"CI=failed", "CI failed on"},
		"CI not there":  {"CI=missing", "no green CI run"},
		"CI still runs": {"CI=running", "no green CI run"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRelease(t)
			out, err := r.run(c.env)
			if err == nil || !strings.Contains(out, c.want) {
				t.Fatalf("err %v\n%s", err, out)
			}
			if r.tags() != "" || !strings.Contains(r.formula(), `"old"`) {
				t.Fatalf("tagged or bumped anyway: %q\n%s", r.tags(), r.formula())
			}
		})
	}
}

func TestReleaseBumpsTheTapLast(t *testing.T) {
	r := newRelease(t)
	out, err := r.run("ASSETS=sha256sums.txt") // the workflow did not finish
	if err == nil || !strings.Contains(out, "missing: flok_1.2.3_linux_amd64.tar.gz") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if r.tags() != "v1.2.3" || !strings.Contains(r.formula(), `"old"`) {
		t.Fatalf("the tap must wait for the release: %q\n%s", r.tags(), r.formula())
	}
	readme := r.git(r.repo+".git", "show", "v1.2.3:README.md")
	if strings.Contains(readme, "1.2.2") || !strings.Contains(readme, "flok is at 1.2.3 (2026-01-02)") {
		t.Fatalf("the tagged README names the old version:\n%s", readme)
	}
	for range 2 { // again finishes it, and once more changes nothing
		if out, err = r.run("CI=failed"); err != nil { // tagged: CI was judged already
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if f := r.formula(); !strings.Contains(f, "/tags/v1.2.3.tar.gz") || strings.Contains(f, "old") {
		t.Fatalf("formula:\n%s", f)
	}
	if n := r.git(r.tap+".git", "rev-list", "--count", "main"); n != "2" {
		t.Fatalf("%s commits in the tap", n)
	}
}

func TestReleaseWithoutCI(t *testing.T) {
	r := newRelease(t)
	if out, err := r.run("CI=failed", "FLOK_RELEASE_SKIP_CI=1"); err != nil || !strings.Contains(out, "CI NOT CHECKED") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestSleepLint(t *testing.T) {
	f := filepath.Join(t.TempDir(), "m.sh")
	for body, bad := range map[string]bool{
		"sleep 1\nexpect \"x\" y z\n":                                true,
		"foo; sleep 0.5   # settle\n\n# why\nexpect a b\n":           true,
		"sleep 1   # dwell\nexpect a b\n":                            false,
		"sleep 1\nexpect_soon a b c\n":                               false,
		"for i in 1 2; do x && break; sleep 0.1; done\nexpect a b\n": false,
	} {
		_ = os.WriteFile(f, []byte(body), 0o644)
		if out, err := exec.Command("bash", "e2e/lint.sh", f).CombinedOutput(); (err != nil) != bad {
			t.Errorf("%q: %v %s", body, err, out)
		}
	}
}
