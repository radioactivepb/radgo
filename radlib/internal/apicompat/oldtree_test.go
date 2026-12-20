package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitDir runs git commands in an empty repository it creates.
type gitDir struct {
	t   *testing.T
	dir string
}

func newGitDir(t *testing.T) *gitDir {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	g := &gitDir{t: t, dir: t.TempDir()}
	g.run("init", "-q")
	return g
}

func (g *gitDir) run(args ...string) string {
	g.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		g.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit replaces the work tree with src and commits it.
func (g *gitDir) commit(src, msg string) {
	g.t.Helper()
	copyTree(g.t, src, g.dir)
	g.run("add", "-A")
	g.run("commit", "-q", "--allow-empty", "-m", msg)
}

// runJSON runs the command with -json and returns its exit code and report.
func runJSON(t *testing.T, args ...string) (int, *Report, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(append(args, "-json"), &out, &errb)
	if code == exitUsage {
		return code, nil, errb.String()
	}
	var r Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out.String())
	}
	return code, &r, errb.String()
}

// TestOldSub checks the radgo case: two old modules (example.com/liba/v2,
// and example.com/uib/v2 requiring it), each tagged with a legacy name,
// against one new module that holds both in folders lib/ and ui/. The
// path change must not show as removals; the type of liba used in uib's
// API keeps its identity; a real removal is still a break.
func TestOldSub(t *testing.T) {
	g := newGitDir(t)
	src := filepath.Join("testdata", "oldsub")
	g.commit(filepath.Join(src, "liba"), "liba")
	g.run("tag", "legacy/liba/v2.0.0")
	g.commit(filepath.Join(src, "uib"), "uib")
	g.run("tag", "legacy/uib/v2.0.0")
	g.commit(filepath.Join(src, "new"), "mono")

	subs := []string{"-dir", g.dir, "-oldsub", "lib=legacy/liba/v2.0.0", "-oldsub", "ui=legacy/uib/v2.0.0"}
	code, r, errs := runJSON(t, subs...)
	if code != exitBreak {
		t.Fatalf("code %d, want %d; stderr %s", code, exitBreak, errs)
	}
	diffLines(t, summarize(r), []string{
		"ui Gone removed break",
		"ui Added added compatible",
	})
	if !strings.Contains(r.Old, "lib=legacy/liba/v2.0.0 (") || !strings.Contains(r.Old, "ui=legacy/uib/v2.0.0 (") {
		t.Errorf("old label %q", r.Old)
	}

	// The default allowlist at the root allows the removal.
	os.WriteFile(filepath.Join(g.dir, allowFile), []byte("ui: Gone: removed — v2.0.1 — test\n"), 0o644)
	if code, r, errs := runJSON(t, subs...); code != exitOK || r.Allowed != 1 {
		t.Errorf("with allowlist: code %d, report %+v, stderr %s", code, r, errs)
	}
	os.Remove(filepath.Join(g.dir, allowFile))

	// An explicit -oldpath wins over the mapping -oldsub implies: lib is
	// now compared under another path, so its packages are removed.
	code, r, _ = runJSON(t, append(subs, "-oldpath", "example.com/liba/v2=example.com/mono/old")...)
	if code != exitBreak {
		t.Fatalf("-oldpath override: code %d", code)
	}
	got := strings.Join(summarize(r), "\n")
	for _, want := range []string{"old - package-removed break", "old/x - package-removed break", "lib - package-added compatible"} {
		if !strings.Contains(got, want) {
			t.Errorf("-oldpath override: no %q in\n%s", want, got)
		}
	}

	// Usage errors.
	for _, args := range [][]string{
		append(subs, "-old", "legacy/liba/v2.0.0"),
		{"-dir", g.dir, "-oldsub", "lib=nosuchref"},
		{"-dir", g.dir, "-oldsub", "../lib=legacy/liba/v2.0.0"},
		{"-dir", g.dir, "-oldsub", ".=legacy/liba/v2.0.0"},
		{"-dir", g.dir, "-oldsub", "lib"},
		{"-dir", g.dir, "-oldsub", "lib=legacy/liba/v2.0.0", "-oldsub", "lib/x=legacy/uib/v2.0.0"},
		{"-dir", g.dir, "-oldsub", "a=legacy/liba/v2.0.0", "-oldsub", "b=legacy/liba/v2.0.0"},
		{"-dir", g.dir, "-oldpath", "example.com/a"},
		{"-dir", g.dir, "-oldpath", "a=b", "-oldpath", "a=c"},
	} {
		if code, _, _ := runJSON(t, args...); code != exitUsage {
			t.Errorf("%v: code %d, want %d", args, code, exitUsage)
		}
	}
}

// TestOldPath checks -oldpath with a plain -old tree: a module that only
// changed its path is compared package for package.
func TestOldPath(t *testing.T) {
	g := newGitDir(t)
	src := filepath.Join("testdata", "oldsub")
	g.commit(filepath.Join(src, "liba"), "liba")
	g.run("tag", "v1.0.0")
	copyTree(t, filepath.Join(src, "new", "lib"), g.dir)
	os.WriteFile(filepath.Join(g.dir, "go.mod"), []byte("module example.com/mono/lib\n\ngo 1.23\n"), 0o644)

	code, r, errs := runJSON(t, "-dir", g.dir, "-oldpath", "example.com/liba/v2=example.com/mono/lib")
	if code != exitOK || len(r.Changes) != 0 {
		t.Errorf("with -oldpath: code %d, stderr %s, changes %v", code, errs, summarize(r))
	}
	// Without it every package moved: removed and added.
	if code, r, _ := runJSON(t, "-dir", g.dir); code != exitBreak || r.Failing != 2 {
		t.Errorf("without -oldpath: code %d, changes %v", code, summarize(r))
	}
}

// TestLatestTag checks the default -old: the highest semantic-version tag
// reachable from HEAD, never a legacy/... tag or a tag of another branch.
func TestLatestTag(t *testing.T) {
	g := newGitDir(t)
	if _, err := latestTag(g.dir); err == nil {
		t.Error("empty repository: no error")
	}
	g.run("commit", "-q", "--allow-empty", "-m", "1")
	for _, tag := range []string{"legacy/radlib-go/v2.0.0", "v0.2.1", "v0.10.0-rc.1", "v2", "vx.y.z", "release-9.9.9"} {
		g.run("tag", tag)
	}
	if _, err := latestTag(g.dir); err != nil {
		t.Fatal(err)
	}
	g.run("commit", "-q", "--allow-empty", "-m", "2")
	g.run("tag", "v0.9.0")
	g.run("tag", "legacy/radui-go/v9.0.0")
	g.run("checkout", "-q", "-b", "other")
	g.run("commit", "-q", "--allow-empty", "-m", "3")
	g.run("tag", "v0.11.0")
	g.run("checkout", "-q", "main")
	got, err := latestTag(g.dir)
	if err != nil || got != "v0.10.0-rc.1" {
		t.Errorf("latestTag = %q, %v; want v0.10.0-rc.1", got, err)
	}
	g.run("tag", "v0.10.0")
	if got, _ := latestTag(g.dir); got != "v0.10.0" {
		t.Errorf("latestTag = %q, want v0.10.0", got)
	}
}

func TestSemverLess(t *testing.T) {
	ordered := []string{
		"v0.1.0", "v0.2.0", "v0.2.1", "v0.10.0-alpha", "v0.10.0-alpha.1", "v0.10.0-alpha.beta",
		"v0.10.0-beta", "v0.10.0-beta.2", "v0.10.0-beta.11", "v0.10.0-rc.1", "v0.10.0", "v1.0.0", "v10.0.0",
	}
	for i, a := range ordered {
		for j, b := range ordered {
			if got := semverLess(a, b); got != (i < j) {
				t.Errorf("semverLess(%s, %s) = %v", a, b, got)
			}
		}
	}
	if semverLess("v1.0.0+a", "v1.0.0+b") || semverLess("v1.0.0+b", "v1.0.0+a") {
		t.Error("build metadata changes the order")
	}
}

func TestGoVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"", "1.22", true}, {"1.22", "1.24", true}, {"1.24", "1.24.1", true},
		{"1.9", "1.10", true}, {"1.24", "1.24", false}, {"1.25", "1.24", false},
	} {
		if got := goVersionLess(c.a, c.b); got != c.want {
			t.Errorf("goVersionLess(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
