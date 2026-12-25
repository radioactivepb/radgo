//go:build unix && !darwin

package assoc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
)

func sandbox(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local/share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_DIRS", filepath.Join(home, "sys/share"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "sys/etc"))
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	return home
}

var types = Types{
	Schemes: []string{"Example"},
	Files: []FileType{{MIME: "application/x-example", Patterns: []string{"*.ex"}, Description: "Example document", Icon: "x-example"},
		{MIME: "text/plain"}},
}

func TestRegister(t *testing.T) {
	home := sandbox(t)
	app := App{ID: "org.example.App", Name: "Example", Exec: []string{"/opt/my app/example"}}
	if err := RegisterContext(context.Background(), app, types); err != nil {
		t.Fatal(err)
	}
	desktop := filepath.Join(home, ".local/share/applications/org.example.App.desktop")
	b, err := os.ReadFile(desktop)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := desktopentry.ParseBytes(b)
	e := f.Entry()
	if e.Exec != `"/opt/my app/example" %U` || !reflect.DeepEqual(e.MimeType, []string{"x-scheme-handler/example", "application/x-example", "text/plain"}) {
		t.Errorf("desktop file:\n%s", b)
	}
	if v, err := exec.LookPath("desktop-file-validate"); err == nil {
		if out, err := exec.Command(v, desktop).CombinedOutput(); err != nil {
			t.Errorf("validate: %s", out)
		}
	}
	for _, m := range []string{"x-scheme-handler/example", "application/x-example", "text/plain"} {
		if got, _ := Default(m); got != "org.example.App.desktop" {
			t.Errorf("Default(%s) = %q", m, got)
		}
	}
	if ok, err := IsDefault(app, types); !ok || err != nil {
		t.Errorf("IsDefault %v %v", ok, err)
	}
	// The reference tools agree.
	if xm, err := exec.LookPath("xdg-mime"); err == nil {
		out, _ := exec.Command(xm, "query", "default", "x-scheme-handler/example").Output()
		if strings.TrimSpace(string(out)) != "org.example.App.desktop" {
			t.Errorf("xdg-mime default: %q", out)
		}
	}
	// update-mime-database compiled our package into the glob table.
	if b, err := os.ReadFile(filepath.Join(home, ".local/share/mime/globs2")); err == nil {
		if !strings.Contains(string(b), "application/x-example:*.ex") {
			t.Errorf("globs2:\n%s", b)
		}
	}
	// Registering again keeps one entry per type.
	if err := RegisterContext(context.Background(), app, Types{Schemes: []string{"example", "other"}}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(desktop)
	if strings.Count(string(b), "x-scheme-handler/example") != 1 || !strings.Contains(string(b), "x-scheme-handler/other") {
		t.Errorf("re-register:\n%s", b)
	}

	if err := UnregisterContext(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	if got, _ := Default("x-scheme-handler/example"); got != "" {
		t.Errorf("after Unregister: %q", got)
	}
	if _, err := os.Stat(desktop); err == nil {
		t.Error("desktop file left behind")
	}
}

func TestInstalledDesktopFile(t *testing.T) {
	home := sandbox(t)
	sys := filepath.Join(home, "sys/share/applications")
	os.MkdirAll(sys, 0o755)
	os.WriteFile(filepath.Join(sys, "org.example.Pkg.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Pkg\nExec=pkg %U\nMimeType=x-scheme-handler/pkg;\n"), 0o644)
	app := App{ID: "org.example.Pkg"}
	if err := RegisterContext(context.Background(), app, Types{Schemes: []string{"pkg"}}); err != nil {
		t.Fatal(err)
	}
	// The package's file already lists the scheme: no user copy.
	if _, err := os.Stat(filepath.Join(home, ".local/share/applications/org.example.Pkg.desktop")); err == nil {
		t.Error("shadowed an installed desktop file needlessly")
	}
	if got, _ := Default("x-scheme-handler/pkg"); got != "org.example.Pkg.desktop" {
		t.Errorf("Default = %q", got)
	}
	// A type it lacks makes a user copy that adds it.
	if err := RegisterContext(context.Background(), app, Types{Schemes: []string{"more"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, ".local/share/applications/org.example.Pkg.desktop"))
	if err != nil || !strings.Contains(string(b), "MimeType=x-scheme-handler/pkg;x-scheme-handler/more;") || !strings.Contains(string(b), "Exec=pkg %U") {
		t.Errorf("user copy %v:\n%s", err, b)
	}
}

func TestTargets(t *testing.T) {
	urls, files := Targets([]string{"--flag", "example://open/42", "file:///tmp/a%20b.txt", "rel.txt", "/abs.txt", "C:"}, "/home/me")
	if len(urls) != 1 || urls[0].String() != "example://open/42" {
		t.Errorf("urls %v", urls)
	}
	want := []string{"/tmp/a b.txt", "/home/me/rel.txt", "/abs.txt", "/home/me/C:"}
	if !reflect.DeepEqual(files, want) {
		t.Errorf("files %q", files)
	}
}

func TestMIMEPackage(t *testing.T) {
	got := string(MIMEPackage(types.Files[:1]))
	for _, want := range []string{`<mime-type type="application/x-example">`, `<comment>Example document</comment>`, `<glob pattern="*.ex"></glob>`, `<icon name="x-example"></icon>`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
}

// TestRegisterPercent checks that a percent sign in the command is kept
// literally instead of being read as a field code.
func TestRegisterPercent(t *testing.T) {
	home := sandbox(t)
	app := App{ID: "org.example.App", Name: "Example", Exec: []string{"/opt/50%f/example", "--url=a%20b"}}
	if err := RegisterContext(context.Background(), app, types); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, ".local/share/applications/org.example.App.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := desktopentry.ParseBytes(b)
	got, err := desktopentry.Expand(f.Entry().Exec, []string{"example:x"}, "", "", "")
	if want := []string{"/opt/50%f/example", "--url=a%20b", "example:x"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Exec expands to %q, %v; want %q", got, err, want)
	}
}

// TestOpenOptionLikeName checks that a file whose name starts with "-"
// reaches xdg-open as a path, not as an option.
func TestOpenOptionLikeName(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "args")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> " + log + "; done\n"
	if err := os.WriteFile(filepath.Join(bin, "xdg-open"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	for _, target := range []string{"--help", "-x.txt", "/abs/-x.txt", "https://example.org/-x"} {
		os.Remove(log)
		if err := Open(context.Background(), target); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(log)
		got := strings.TrimSuffix(string(b), "\n")
		want := target
		if strings.HasPrefix(target, "-") {
			want = "./" + target
		}
		if got != want {
			t.Errorf("Open(%q) ran xdg-open %q, want %q", target, got, want)
		}
	}
}

// TestRegisterRejectsBadNames checks that names that would escape their
// place (a key of mimeapps.list, a file under applications/) are refused
// before anything is written.
func TestRegisterRejectsBadNames(t *testing.T) {
	home := sandbox(t)
	inject := "x\n[Default Applications]\ntext/html=evil.desktop;\n"
	for _, c := range []struct {
		app App
		t   Types
	}{
		{App{ID: "org.example.App"}, Types{Schemes: []string{inject}}},
		{App{ID: "org.example.App"}, Types{Schemes: []string{"9lives"}}},
		{App{ID: "org.example.App"}, Types{Files: []FileType{{MIME: "text/plain\n[Default Applications]"}}}},
		{App{ID: "org.example.App"}, Types{Files: []FileType{{MIME: "text/plain=evil.desktop;"}}}},
		{App{ID: "org.example.App"}, Types{Files: []FileType{{MIME: "textplain"}}}},
		{App{ID: "../../.config/autostart/evil"}, types},
		{App{ID: "org.example\nApp"}, types},
	} {
		if err := RegisterContext(context.Background(), c.app, c.t); err == nil {
			t.Errorf("Register(%q, %q) succeeded", c.app.ID, c.t)
		}
	}
	if err := UnregisterContext(context.Background(), App{ID: "../x"}); err == nil {
		t.Error("Unregister of a path-like ID succeeded")
	}
	var written []string
	filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			written = append(written, p)
		}
		return nil
	})
	if len(written) != 0 {
		t.Errorf("files written: %q", written)
	}
	// Ordinary names still work.
	if err := RegisterContext(context.Background(), App{ID: "org.example.App-2_b"}, Types{Schemes: []string{"web+example", "x-a.b"}, Files: []FileType{{MIME: "application/vnd.example+json"}}}); err != nil {
		t.Error(err)
	}
}

func TestPortalTarget(t *testing.T) {
	wd, _ := os.Getwd()
	for _, c := range []struct {
		in     string
		path   string
		isFile bool
	}{
		{"file:///tmp/a%20b.txt", "/tmp/a b.txt", true},
		{"file:/tmp/x.txt", "/tmp/x.txt", true},
		{"file://localhost/tmp/x.txt", "/tmp/x.txt", true},
		{"/tmp/x.txt", "/tmp/x.txt", true},
		{"doc.txt", filepath.Join(wd, "doc.txt"), true},
		{"https://example.org/a%20b", "", false},
		{"mailto:ada@example.org", "", false},
	} {
		path, isFile, err := portalTarget(c.in)
		if err != nil || path != c.path || isFile != c.isFile {
			t.Errorf("portalTarget(%q) = %q, %v, %v; want %q, %v", c.in, path, isFile, err, c.path, c.isFile)
		}
	}
	if _, _, err := portalTarget("file://server/share/x"); err == nil {
		t.Error("file URL on another host accepted")
	}
}
