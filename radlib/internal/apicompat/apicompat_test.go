package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// checkDirs checks the module pair old/new under testdata/name on every
// default platform, with the allowlist at allowPath ("" for none).
func checkDirs(t *testing.T, name, allowPath string) *Report {
	t.Helper()
	return checkDirsAccept(t, name, allowPath, "")
}

// checkDirsAccept is checkDirs with a list of accepted new names.
func checkDirsAccept(t *testing.T, name, allowPath, acceptPath string) *Report {
	t.Helper()
	res := &resolver{noDownload: true, modSrc: map[string]string{}}
	defer res.Close()
	trees := make([]*tree, 2)
	for i, side := range []string{"old", "new"} {
		dir, err := filepath.Abs(filepath.Join("testdata", name, side))
		if err != nil {
			t.Fatal(err)
		}
		if trees[i], err = newTree(side, dir, res); err != nil {
			t.Fatal(err)
		}
	}
	var allow []*allowEntry
	if allowPath != "" {
		var err error
		if allow, err = readAllowlist(allowPath, true); err != nil {
			t.Fatal(err)
		}
	}
	var accept []*newEntry
	if acceptPath != "" {
		var err error
		if accept, err = readNewNames(acceptPath, true); err != nil {
			t.Fatal(err)
		}
	}
	r, err := check(trees[0], trees[1], defaultPlatforms, allow, accept)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// summarize writes each change as "package ident kind status [platforms]",
// the package relative to the module, platforms only when not all.
func summarize(r *Report) []string {
	all := strings.Join(r.Platforms, ",")
	var out []string
	for _, c := range r.Changes {
		s := relPackage(r.Module, c.Package) + " " + c.Ident + " " + c.Kind + " " + c.Status
		if p := strings.Join(c.Platforms, ","); p != all {
			s += " [" + p + "]"
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func diffLines(t *testing.T, got, want []string) {
	t.Helper()
	sort.Strings(want)
	g, w := map[string]bool{}, map[string]bool{}
	for _, s := range got {
		g[s] = true
	}
	for _, s := range want {
		w[s] = true
	}
	for _, s := range want {
		if !g[s] {
			t.Errorf("missing: %s", s)
		}
	}
	for _, s := range got {
		if !w[s] {
			t.Errorf("unexpected: %s", s)
		}
	}
	if len(got) != len(g) {
		t.Errorf("duplicate changes in %q", got)
	}
}

// TestBreaks checks every break kind and compatible addition of the
// testdata/breaks fixture, with its allowlist.
func TestBreaks(t *testing.T) {
	r := checkDirs(t, "breaks", filepath.Join("testdata", "breaks", "api-breaks.txt"))
	want := []string{
		// Removed package, identifier, method, field; field unexported.
		"removedpkg - package-removed break",
		"winonly - package-removed break [linux/amd64,linux/arm64,linux/386,darwin/arm64]",
		"removedident F removed break",
		"removedmethod T.N removed break",
		"removedfield T.B removed break",
		"fieldunexported T.Name removed break",
		"fieldunexported T.Get added compatible",
		// Changed func and method signatures, receiver, var and field types.
		"signature F signature break",
		"signature T.M signature break",
		"signature V signature break",
		// The embedded field changes name even though both aliases
		// denote T. Named retains the explicit field name X.
		"signature Embed signature break",
		"receiver T.M receiver break",
		"vartype V type break",
		"fieldtype T.A field-type break",
		// Kind changes (members of a type whose kind changed are quiet).
		"kindchange T kind break",
		"kindchange F kind break",
		"kindchange D kind break",
		"underlying D underlying break",
		"underlying A alias break",
		// Interfaces: gained (break unless sealed), lost.
		"ifacegained I.N method-added break",
		"ifacegained S.N sealed-method-added compatible",
		"ifacelost I.N removed break",
		// Constants.
		"constchange A const-value break",
		"constchange B const-type break",
		// Type parameters added and removed.
		"typeparams Add type-params break",
		"typeparams Drop type-params break",
		"typeparams Box type-params break",
		// Alias targets alone cannot reveal arity or constraint changes.
		"typeparams AddParam type-params break",
		"typeparams DropParam type-params break",
		"typeparams Tight constraint break",
		"typeparams Loose constraint-loosened compatible",
		// Constraints: tightened is a break, loosened compatible. Named
		// is reported at Num only; Hidden through its unexported num.
		"constraint Num constraint break",
		"constraint Wide constraint-loosened compatible",
		"constraint Tight constraint break",
		"constraint Loose constraint-loosened compatible",
		"constraint Hidden constraint break",
		"constraint Method constraint-loosened compatible",
		// Comparability: Box[T comparable] -> Box[T any] is not a break.
		"comparable Box constraint-loosened compatible",
		"comparable Gen comparable break",
		"comparable Cmp comparable break",
		// Compatible additions.
		"addedpkg - package-added compatible",
		"compatible T.B added compatible",
		"compatible T.N added compatible",
		"compatible S.N sealed-method-added compatible",
		"compatible U added compatible",
		"compatible K added compatible",
		"compatible V added compatible",
		"compatible F added compatible",
		// Platform-specific removal.
		"platform P removed break [windows/amd64]",
		// Experimental in the old tree: reported, not failing. Marked only
		// in the new tree: still a break.
		"experimental F removed experimental",
		"nowexperimental F removed break",
		// Allowlist: API lines allow, a behaviour-only line does not.
		". RootF removed allowed",
		"allowed F removed allowed",
		"allowed G removed allowed",
		"allowed H removed break",
	}
	diffLines(t, summarize(r), want)
	var text bytes.Buffer
	r.writeText(&text)
	t.Log("\n" + text.String())

	if len(r.Unused) != 1 || r.Unused[0].Line != 6 {
		t.Errorf("unused API lines = %+v, want only line 6 (Gone)", r.Unused)
	}
	if r.Behaviour != 3 {
		t.Errorf("behaviour-only lines = %d, want 3", r.Behaviour)
	}
	for _, c := range r.Changes {
		if c.Ident == "H" && c.BehaviourLine != 8 {
			t.Errorf("H: BehaviourLine = %d, want 8", c.BehaviourLine)
		}
	}
	var failing int
	for _, s := range want {
		if strings.Contains(s, " break") {
			failing++
		}
	}
	if r.Failing != failing {
		t.Errorf("Failing = %d, want %d", r.Failing, failing)
	}
}

// TestDependency checks a module whose API uses another module's types
// (radui-go using radlib-go): a constraint defined in the dependency is
// compared by type set, and a struct change inside the dependency is not
// a break of the module being checked.
func TestDependency(t *testing.T) {
	r := checkDirs(t, "dep", "")
	diffLines(t, summarize(r), []string{". Sum constraint break"})
	if !strings.Contains(r.Changes[0].Message, "tightened") {
		t.Errorf("message %q does not say tightened", r.Changes[0].Message)
	}
}

func TestParseAllowLine(t *testing.T) {
	good := []struct {
		line        string
		pkg         string
		idents      []string
		change, ver string
		reason      string
		api         bool
	}{
		{"app/build: Task: interface removed; steps are *Step everywhere — v0.5.0 — one Step type replaces the Task/Step/Exe split",
			"app/build", []string{"Task"}, "interface removed; steps are *Step everywhere", "v0.5.0", "one Step type replaces the Task/Step/Exe split", true},
		{"app/build: Builder.Default: takes ...*Step instead of ...Task — v0.5.0 — Task removed",
			"app/build", []string{"Builder.Default"}, "takes ...*Step instead of ...Task", "v0.5.0", "Task removed", true},
		{"app/build: Builder.AppImage: exe parameter is *Step instead of *Exe — v0.5.0 — one Step type",
			"app/build", []string{"Builder.AppImage"}, "exe parameter is *Step instead of *Exe", "v0.5.0", "one Step type", true},
		{"app/build: Builder.Exe: returns *Step instead of *Exe — v0.5.0 — one Step type",
			"app/build", []string{"Builder.Exe"}, "returns *Step instead of *Exe", "v0.5.0", "one Step type", true},
		{"app/build: ArchiveOptions.Version and pack.App.Version: a version the caller sets makes Run fail — v0.5.0 — versions go into names",
			"app/build", []string{"ArchiveOptions.Version", "pack.App.Version"}, "a version the caller sets makes Run fail", "v0.5.0", "versions go into names", false},
		{"auth/webauthn: Session.Expires: zero means already expired (rejected with ErrSessionExpired) instead of never expiring — v0.5.0 — a stored or hand-made session without an expiry failed open",
			"auth/webauthn", []string{"Session.Expires"}, "zero means already expired (rejected with ErrSessionExpired) instead of never expiring", "v0.5.0", "a stored or hand-made session without an expiry failed open", false},
		{"x: A, B: field type changed — a — v1.2.3-rc.1 — r — s",
			"x", []string{"A", "B"}, "field type changed — a", "v1.2.3-rc.1", "r — s", true},
		{".: F: constraint tightened — v1.0.0 — r", ".", []string{"F"}, "constraint tightened", "v1.0.0", "r", true},
	}
	for _, g := range good {
		e, err := parseAllowLine(g.line)
		if err != nil {
			t.Errorf("%q: %v", g.line, err)
			continue
		}
		if e.Package != g.pkg || strings.Join(e.Idents, "|") != strings.Join(g.idents, "|") ||
			e.Change != g.change || e.Version != g.ver || e.Reason != g.reason || e.API != g.api {
			t.Errorf("%q:\n got %q %q %q %q %q api=%v", g.line, e.Package, e.Idents, e.Change, e.Version, e.Reason, e.API)
		}
	}
	bad := []string{
		"app/build Task interface removed — v0.5.0 — r", // no ": "
		"app/build: Task: removed — r",                  // no version
		"app/build: Task: removed — v0.5.0 — ",          // no reason
		"app/build: Task: — v0.5.0 — r",                 // no change
		"app/build: Task: removed | r | v0.5.0",         // the old draft format
		"/app/build: Task: removed — v0.5.0 — r",        // absolute
	}
	for _, b := range bad {
		if _, err := parseAllowLine(b); err == nil {
			t.Errorf("%q: no error", b)
		}
	}
}

// TestRealAllowlist parses radgo's own api-breaks.txt (at the module root,
// three levels up) and checks the split into API and behaviour-only lines.
func TestRealAllowlist(t *testing.T) {
	path := filepath.Join("..", "..", "..", allowFile)
	es, err := readAllowlist(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if es == nil {
		t.Skip("no api-breaks.txt at the module root")
	}
	for _, e := range es {
		if !versionRE.MatchString(e.Version) || len(e.Idents) == 0 {
			t.Errorf("line %d parsed badly: %+v", e.Line, e)
		}
		// The behaviour lines of the file as of v0.5.0 work: every API line
		// of app/build names one of the 13 identifiers the checker reports.
		if !strings.HasPrefix(e.Package, "radlib/") && !strings.HasPrefix(e.Package, "radui/") && e.Package != "radui" {
			t.Errorf("line %d: package %q is not under radlib/ or radui/", e.Line, e.Package)
		}
		if e.Package == "radlib/app/build" && e.API {
			switch e.Idents[0] {
			case "Task", "Exe", "Builder.Exe", "Builder.AppImage", "Builder.Flatpak", "Builder.MacApp",
				"Builder.Archive", "Builder.Default", "Builder.Group", "Builder.Checksums", "Builder.Sign",
				"Builder.Publish", "Step.DependOn":
			default:
				t.Errorf("line %d classified as an API line: %s", e.Line, e.Text)
			}
		}
	}
}

func TestIsAPIChange(t *testing.T) {
	api := []string{
		"interface removed", "type removed with its methods", "returns *Step instead of *Exe",
		"takes ...*Step instead of ...Task", "exe parameter is *Step", "field type changed",
		"constraint tightened", "type is int64 instead of int", "became a variable", "field unexported",
		"renamed to Close", "value is 3 instead of 2", "results are (int, error)",
	}
	behaviour := []string{
		"zero means already expired", "replaces the defaults of earlier calls instead of appending to them",
		`"version" is a built-in option; declaring it panics`, "step output is hidden unless the step fails",
		"empty values given to AppImage are filled from Builder.Version",
		"a malformed value makes Run fail with ErrUsage", "the searches of one call share one budget",
		"zero (or negative) means DefaultBacktrackLimit, so matching can now return ErrBacktrackLimit",
		"a file with no MAC is rejected with an error wrapping ErrNoMAC",
	}
	for _, s := range api {
		if !isAPIChange(s) {
			t.Errorf("%q: not an API change", s)
		}
	}
	for _, s := range behaviour {
		if isAPIChange(s) {
			t.Errorf("%q: an API change", s)
		}
	}
}

// gitRepo makes a git repository holding testdata/name/old tagged v1.0.0
// and, if withNew, testdata/name/new committed on top of it.
func gitRepo(t *testing.T, name string, withNew bool) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	g := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com",
			"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	g("init", "-q")
	copyTree(t, filepath.Join("testdata", name, "old"), dir)
	g("add", "-A")
	g("commit", "-q", "-m", "old")
	g("tag", "v1.0.0")
	if withNew {
		copyTree(t, filepath.Join("testdata", name, "new"), dir)
		g("add", "-A")
		g("commit", "-q", "-m", "new")
	}
	return dir
}

// copyTree copies src over dst; files of dst missing from src are deleted
// first, except .git.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	ents, _ := os.ReadDir(dst)
	for _, e := range ents {
		if e.Name() != ".git" {
			os.RemoveAll(filepath.Join(dst, e.Name()))
		}
	}
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestRun drives the command end to end: git archive of the latest tag,
// the default allowlist, exit codes and the JSON report.
func TestRun(t *testing.T) {
	dir := gitRepo(t, "breaks", true)
	run1 := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String(), errb.String()
	}

	// No allowlist at the module root: every break fails.
	code, out, _ := run1("-dir", dir)
	if code != exitBreak || !strings.Contains(out, "BREAK") || strings.Contains(out, "allowlist:") {
		t.Errorf("no allowlist: code %d, output:\n%s", code, out)
	}

	// Default allowlist, working tree vs latest tag, and -new HEAD.
	copyFile(t, filepath.Join("testdata", "breaks", "api-breaks.txt"), filepath.Join(dir, allowFile))
	for _, args := range [][]string{{"-dir", dir, "-json"}, {"-dir", dir, "-json", "-old", "v1.0.0", "-new", "HEAD"}} {
		code, out, errs := run1(args...)
		if code != exitBreak {
			t.Fatalf("%v: code %d, stderr %s", args, code, errs)
		}
		var r Report
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		if r.Allowed != 3 || r.Failing == 0 || len(r.Unused) != 1 || r.Experimental != 1 {
			t.Errorf("%v: allowed %d failing %d unused %d experimental %d", args, r.Allowed, r.Failing, len(r.Unused), r.Experimental)
		}
	}

	// No change at all: exit 0.
	code, out, errs := run1("-dir", dir, "-platforms", "linux/amd64", "-only-breaks", "-old", "v1.0.0", "-new", "v1.0.0")
	if code != exitOK || !strings.Contains(out, "summary: 0 failing") {
		t.Errorf("same tree: code %d\n%s%s", code, out, errs)
	}

	// Usage and load errors: exit 2.
	bad := filepath.Join(t.TempDir(), "bad.txt")
	os.WriteFile(bad, []byte("pkg F removed | r | v1\n"), 0o644)
	for _, args := range [][]string{
		{"-nosuchflag"},
		{"-dir", dir, "extra"},
		{"-dir", t.TempDir()},
		{"-dir", dir, "-old", "v9.9.9"},
		{"-dir", dir, "-platforms", "linux/nosuch"},
		{"-dir", dir, "-allow", bad},
		{"-dir", dir, "-allow", filepath.Join(dir, "missing.txt")},
	} {
		if code, _, _ := run1(args...); code != exitUsage {
			t.Errorf("%v: code %d, want %d", args, code, exitUsage)
		}
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestMajorPath checks a module that moved from example.com/mj to
// example.com/mj/v2: packages match across the path change, and a type of a
// sibling package named in a signature is the same type on both sides.
func TestMajorPath(t *testing.T) {
	r := checkDirs(t, "major", "")
	diffLines(t, summarize(r), []string{
		"sub Gone removed break",
		". Change signature break",
	})
	if r.Module != "example.com/mj" {
		t.Errorf("Module = %q, want the path without the major suffix", r.Module)
	}
}

func TestMajorBase(t *testing.T) {
	for in, want := range map[string]string{
		"a.com/m":     "a.com/m",
		"a.com/m/v2":  "a.com/m",
		"a.com/m/v10": "a.com/m",
		"a.com/m/v1":  "a.com/m/v1",
		"a.com/m/v0":  "a.com/m/v0",
		"a.com/m/v02": "a.com/m/v02",
		"a.com/m/v2x": "a.com/m/v2x",
		"a.com/m/vx":  "a.com/m/vx",
		"a.com/v2/m":  "a.com/v2/m",
	} {
		if got := majorBase(in); got != want {
			t.Errorf("majorBase(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDependencyMajorPath checks a module that moves to its dependency's
// next major version (radui-go/v2 requiring radlib-go/v2): the
// dependency's types keep their identity across example.com/lib and
// example.com/lib/v2, and a real change of type is still reported.
func TestDependencyMajorPath(t *testing.T) {
	r := checkDirs(t, "depmajor", "")
	diffLines(t, summarize(r), []string{". Pick signature break"})
}
