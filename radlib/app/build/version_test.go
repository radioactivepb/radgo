package build

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// A malformed SOURCE_DATE_EPOCH fails Run even when only Archive uses
// the date and nothing calls SourceDate before Run.
func TestBadSourceDateEpochArchiveOnly(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "soon")
	b, _ := newTest(t, "", "archive")
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
	b.Archive("archive", exe, &ArchiveOptions{Version: "1.0"})
	if err := b.Run(context.Background()); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "SOURCE_DATE_EPOCH") {
		t.Errorf("bad SOURCE_DATE_EPOCH with Archive only: %v", err)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1600000000")
	b, _ = newTest(t, "")
	if d := b.SourceDate(); d.Unix() != 1600000000 {
		t.Errorf("SOURCE_DATE_EPOCH: %v", d)
	}
}

func TestCheckVersion(t *testing.T) {
	for v, ok := range map[string]bool{
		"1.2.0": true, "1.2.0-rc.1+build.5": true, "0.0.0-1a2b3c4-dirty": true, "dev": true, "V2": true,
		"": false, "release/1.0": false, "1.0_rc1": false, `1.0"`: false, "1.0 beta": false,
		"-1.0": false, ".1": false, "1.0\xff": false, "1.0é": false, `..\x`: false,
	} {
		if err := checkVersion(v); (err == nil) != ok {
			t.Errorf("checkVersion(%q) = %v, want ok=%v", v, err, ok)
		}
	}
}

// An invalid -Dversion is a usage error; a v prefix is stripped.
func TestDefinedVersion(t *testing.T) {
	for _, arg := range []string{"-Dversion=release/1.0", "-Dversion=", "-Dversion=1.0'"} {
		b, _ := newTest(t, "", arg, "s")
		b.Step("s", nil)
		if err := b.Run(context.Background()); !errors.Is(err, ErrUsage) {
			t.Errorf("%s: got %v, want ErrUsage", arg, err)
		}
	}
	b, _ := newTest(t, "", "-Dversion=v1.2.0")
	if v := b.Version(); v != "1.2.0" {
		t.Errorf("-Dversion=v1.2.0: %q", v)
	}
	b = New(&Options{Dir: t.TempDir(), Args: []string{"-Dversion=pad-v1.2.0"}, Stdout: io.Discard, Stderr: io.Discard, TagPrefix: "pad-v"})
	if v := b.Version(); v != "1.2.0" {
		t.Errorf("-Dversion=pad-v1.2.0 with TagPrefix pad-v: %q", v)
	}
	defer func() {
		if recover() == nil {
			t.Error("TagPrefix with a glob character did not panic")
		}
	}()
	New(&Options{Dir: t.TempDir(), Args: []string{}, TagPrefix: "v*"})
}

func TestVersionTags(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
			"GIT_COMMITTER_EMAIL=t@example.com", "GIT_COMMITTER_DATE=1700000000 +0000", "GIT_AUTHOR_DATE=1700000000 +0000")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(content string) {
		t.Helper()
		writeFile(t, filepath.Join(dir, "a"), content)
		git("add", "a")
		git("commit", "-q", "-m", content)
	}
	withPrefix := func(prefix string, args ...string) *Builder {
		return New(&Options{Dir: dir, Args: append([]string{}, args...), Stdout: io.Discard, Stderr: io.Discard, TagPrefix: prefix})
	}
	git("init", "-q")
	commit("one")

	// Tags that are not v + digit are ignored.
	git("tag", "notes-v0.3.0")
	git("tag", "release/1.0")
	if v := withPrefix("").Version(); !regexp.MustCompile(`^0\.0\.0-[0-9a-f]{7,}$`).MatchString(v) {
		t.Errorf("only foreign tags: version %q", v)
	}
	git("tag", "v1.2.0")
	commit("two")
	git("tag", "notes-v0.4.0")
	if v := withPrefix("").Version(); !regexp.MustCompile(`^1\.2\.0-1-g[0-9a-f]{7,}$`).MatchString(v) {
		t.Errorf("v1.2.0 then notes-v0.4.0: version %q", v)
	}
	b := withPrefix("notes-v")
	if v := b.Version(); v != "0.4.0" {
		t.Errorf("TagPrefix notes-v: version %q", v)
	}

	// App names its release TagPrefix + version.
	st := b.App(&AppSpec{
		App:     pack.App{ID: "com.example.Notes", Name: "Notes"},
		Release: &ForgejoRelease{Server: "https://git.example", Repo: "me/notes"},
	})
	if !strings.HasSuffix(st.Release.desc, " notes-v0.4.0") {
		t.Errorf("release: %q", st.Release.desc)
	}

	// A tag that matches but cannot go into a file name fails the
	// archive step before anything runs, and only when it is to run.
	commit("three")
	git("tag", "v1.3.0_rc1")
	b = withPrefix("", "archive")
	if v := b.Version(); v != "1.3.0_rc1" {
		t.Errorf("version %q", v)
	}
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
	b.Archive("archive", exe, nil)
	err := b.Run(context.Background())
	var se *StepError
	if !errors.As(err, &se) || se.Step != "archive" || !strings.Contains(err.Error(), `"1.3.0_rc1"`) {
		t.Errorf("invalid tag: %v", err)
	}
	b = withPrefix("", "s")
	exe = b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
	b.Archive("archive", exe, nil)
	b.Step("s", nil)
	if err := b.Run(context.Background()); err != nil {
		t.Errorf("invalid tag, archive not run: %v", err)
	}
}

// Default replaces earlier defaults, App's included.
func TestDefaultReplaces(t *testing.T) {
	b, _ := newTest(t, "", "-Dversion=1.0")
	st := b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello"}})
	if len(b.defaults) != 2 || b.defaults[0] != st.Check || b.defaults[1] != st.Build {
		t.Fatalf("App defaults: %v", b.defaults)
	}
	b.Default(st.Package)
	if len(b.defaults) != 1 || b.defaults[0] != st.Package {
		t.Errorf("after Default(Package): %v", b.defaults)
	}
	b.Default()
	if len(b.defaults) != 0 {
		t.Errorf("after Default(): %v", b.defaults)
	}
}
