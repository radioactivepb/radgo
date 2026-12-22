package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestSecureURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://codeberg.org":          true,
		"https://git.example.com/sub/":  true,
		"http://127.0.0.1:3000":         true,
		"http://localhost:3000/x":       true,
		"http://[::1]:8080":             true,
		"http://git.example.com":        false,
		"http://localhost.example.com":  false,
		"http://127.0.0.1.example.com/": false,
		"ftp://example.com/runtime":     false,
		"codeberg.org":                  false,
		"https://":                      false,
		"":                              false,
	} {
		if err := secureURL(raw); (err == nil) != ok {
			t.Errorf("secureURL(%q) = %v, want ok=%v", raw, err, ok)
		}
	}
	// A password in the URL stays out of the error.
	if err := secureURL("http://user:hunter2@example.com/"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error %v", err)
	}
}

// A token is never sent to a plain http server.
func TestPublishRefusesHTTP(t *testing.T) {
	b, _ := newTest(t, t.TempDir(), "p")
	b.Publish("p", &ForgejoRelease{Server: "http://git.example.com", Repo: "me/app", Tag: "v1", Token: "tok"})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "not an https URL") {
		t.Fatalf("got %v", err)
	}
}

func TestAppImageRuntimePin(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	testutil.NeedSymlinks(t) // the AppDir has some
	dir := module(t)
	rtDir := filepath.Join(dir, "runtimes")
	os.MkdirAll(rtDir, 0o755)
	fakeRuntime(t, rtDir, "runtime-x86_64")
	sum, err := fileHash(filepath.Join(rtDir, "runtime-x86_64"))
	if err != nil {
		t.Fatal(err)
	}
	app := &pack.App{ID: "com.example.Hello", Name: "Hello", Version: "1.0", Summary: "says hello"}
	run := func(pin string) error {
		b, _ := newTest(t, dir, "appimage", "-f")
		exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
		b.AppImage("appimage", exe, app, &AppImageOptions{RuntimeDir: "runtimes", RuntimeSHA256: map[string]string{"x86_64": pin}})
		return b.Run(context.Background())
	}
	if err := run(strings.ToUpper(sum)); err != nil {
		t.Fatalf("matching pin: %v", err)
	}
	if err := run(strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("wrong pin: %v", err)
	}
}

func TestTaggedVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"1.2.0": true, "1.2.0-rc1": true, "1.2.0-beta-2": true, "2.0.0-go": true,
		"1.2.0-3-g1a2b3c4": false, "1.2.0-rc1-12-gdeadbeef": false, "1.2.0-dirty": false,
		"1.2.0-3-g1a2b3c4-dirty": false, "v0.5.0-3-gabc1234": false, "v0.5.0-3-gabc1234-dirty": false, "devel": true, "1.0.0-dev": true, "0.0.0-1a2b3c4": false, "dev": false, "": false,
	} {
		if got := taggedVersion(v); got != want {
			t.Errorf("taggedVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestTagEmbeds(t *testing.T) {
	for _, c := range []struct {
		tag, ver string
		want     bool
	}{
		{"hello-vdev", "dev", true}, {"dev", "dev", true}, {"hello-dev-1", "dev", true},
		{"devel", "dev", false}, {"hello-device", "dev", false}, {"nightly", "dev", false},
		{"v1.0.0-dev", "1.0.0-dev", true}, {"v1.0.0-devel", "1.0.0-dev", false},
		{"v0.5.0-3-gabc1234", "0.5.0-3-gabc1234", true},
		{"v0.5.0-3-gabc1234-dirty", "0.5.0-3-gabc1234-dirty", true},
		{"v0.5.0-3-gabc1234-dirty", "0.5.0-3-gabc1234", true},
		{"v0.5.0", "0.5.0-3-gabc1234", false},
	} {
		if got := tagEmbeds(c.tag, c.ver); got != c.want {
			t.Errorf("tagEmbeds(%q, %q) = %v, want %v", c.tag, c.ver, got, c.want)
		}
	}
}

// The release guard covers a tag that embeds the derived version, and
// leaves a fixed tag alone.
func TestReleaseGuardCustomTag(t *testing.T) {
	spec := func(b *Builder, tag string) *AppSpec {
		return &AppSpec{
			App:     pack.App{ID: "com.example.Hello", Name: "Hello"},
			Main:    "./cmd/hello",
			Release: &ForgejoRelease{Server: "https://git.example", Repo: "me/app", Tag: tag},
		}
	}
	b, _ := newTest(t, "", "release-version") // not a git repository: version "dev"
	b.App(spec(b, "hello-v"+b.Version()))
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "not a tagged") {
		t.Errorf("tag with the derived version: err = %v", err)
	}
	b, _ = newTest(t, "", "release-version")
	b.App(spec(b, "devel")) // contains "dev" but not the version
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "unknown step") {
		t.Errorf("tag devel: err = %v, want no guard step", err)
	}
	b, _ = newTest(t, "", "release-version")
	b.App(spec(b, "nightly"))
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "unknown step") {
		t.Errorf("fixed tag: err = %v, want no guard step", err)
	}
}
