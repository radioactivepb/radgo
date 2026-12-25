//go:build unix && !darwin

package assoc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// handlersSandbox is sandbox with a tiny MIME tree: every text/ type is
// a text/plain, and everything an application/octet-stream.
func handlersSandbox(t *testing.T) string {
	home := sandbox(t)
	isA, typeOf := mimeIsA, mimeTypeOfFile
	t.Cleanup(func() { mimeIsA, mimeTypeOfFile = isA, typeOf })
	mimeIsA = func(m, p string) bool {
		m, p = strings.ToLower(m), strings.ToLower(p)
		return m == p || p == "application/octet-stream" || p == "text/plain" && strings.HasPrefix(m, "text/")
	}
	mimeTypeOfFile = func(path string) (string, error) {
		if _, err := os.Stat(path); err != nil {
			return "", err
		}
		if strings.HasSuffix(path, ".go") {
			return "text/x-go", nil
		}
		return "application/octet-stream", nil
	}
	return home
}

// handlersWrite writes a file, creating its folder.
func handlersWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func handlersDesktop(name, exec, mimes, extra string) string {
	return "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=" + exec + "\nMimeType=" + mimes + "\n" + extra
}

func handlerIDs(hs []Handler) []string {
	var ids []string
	for _, h := range hs {
		ids = append(ids, h.ID)
	}
	return ids
}

func TestHandlers(t *testing.T) {
	home := handlersSandbox(t)
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	user := filepath.Join(home, ".local/share/applications")
	sys := filepath.Join(home, "sys/share/applications")
	handlersWrite(t, filepath.Join(sys, "editor.desktop"), handlersDesktop("Editor", "true %F", "text/plain;", "Name[de]=Bearbeiter\nIcon=accessories-text-editor\n"))
	handlersWrite(t, filepath.Join(sys, "gopher.desktop"), handlersDesktop("Gopher", "true %F", "text/x-go;", ""))
	handlersWrite(t, filepath.Join(sys, "ide.desktop"), handlersDesktop("ide", "true %F", "TEXT/X-GO;", ""))
	handlersWrite(t, filepath.Join(sys, "hex.desktop"), handlersDesktop("Hex", "true %F", "application/octet-stream;", ""))
	handlersWrite(t, filepath.Join(sys, "hidden.desktop"), handlersDesktop("Hidden", "true %F", "text/x-go;", "Hidden=true\n"))
	handlersWrite(t, filepath.Join(sys, "gone.desktop"), handlersDesktop("Gone", "true %F", "text/x-go;", "TryExec=radlib-no-such-program\n"))
	handlersWrite(t, filepath.Join(sys, "link.desktop"), "[Desktop Entry]\nType=Link\nName=Link\nURL=https://example.com\nMimeType=text/x-go;\n")
	handlersWrite(t, filepath.Join(sys, "noexec.desktop"), "[Desktop Entry]\nType=Application\nName=NoExec\nMimeType=text/x-go;\n")
	handlersWrite(t, filepath.Join(sys, "removed.desktop"), handlersDesktop("Removed", "true %F", "text/x-go;", ""))
	handlersWrite(t, filepath.Join(sys, "kde/viewer.desktop"), handlersDesktop("Viewer", "true %F", "image/png;", ""))
	handlersWrite(t, filepath.Join(sys, "added.desktop"), handlersDesktop("Added", "true %F", "", ""))
	handlersWrite(t, filepath.Join(sys, "def.desktop"), handlersDesktop("Def", "true %F", "", ""))
	// The user's copy shadows the system one and hides it.
	handlersWrite(t, filepath.Join(sys, "shadow.desktop"), handlersDesktop("Shadow", "true %F", "text/x-go;", ""))
	handlersWrite(t, filepath.Join(user, "shadow.desktop"), handlersDesktop("Shadow", "true %F", "text/x-go;", "Hidden=true\n"))
	// Named first but stored last: the list is sorted by name, not
	// by file.
	handlersWrite(t, filepath.Join(sys, "zz.desktop"), handlersDesktop("Aardvark", "true %F", "text/x-go;", ""))
	// Added for a parent type, and added and removed in one file.
	handlersWrite(t, filepath.Join(sys, "plainadd.desktop"), handlersDesktop("PlainAdd", "true %F", "", ""))
	handlersWrite(t, filepath.Join(sys, "both.desktop"), handlersDesktop("Both", "true %F", "", ""))
	handlersWrite(t, filepath.Join(sys, "lower.desktop"), handlersDesktop("Lower", "true %F", "", ""))
	handlersWrite(t, filepath.Join(home, ".config/mimeapps.list"),
		"[Default Applications]\ntext/x-go=missing.desktop;def.desktop;\n"+
			"[Added Associations]\ntext/x-go=added.desktop;missing.desktop;both.desktop;\ntext/plain=plainadd.desktop;\n"+
			"[Removed Associations]\ntext/x-go=removed.desktop;both.desktop;lower.desktop;\n")
	// A file of lower precedence cannot add back what the user's removed.
	handlersWrite(t, filepath.Join(sys, "mimeapps.list"),
		"[Added Associations]\ntext/x-go=lower.desktop;\n")

	hs, err := Handlers("text/x-go")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"def.desktop", "added.desktop", "both.desktop", "zz.desktop", "gopher.desktop", "ide.desktop", "plainadd.desktop", "editor.desktop"}
	if got := handlerIDs(hs); !reflect.DeepEqual(got, want) {
		t.Fatalf("Handlers(text/x-go) = %v, want %v", got, want)
	}
	if !hs[0].Default || slices.ContainsFunc(hs[1:], func(h Handler) bool { return h.Default }) {
		t.Errorf("Default flags: %+v", hs)
	}
	if e := hs[7]; e.Name != "Bearbeiter" || e.Icon != "accessories-text-editor" {
		t.Errorf("editor = %+v", e)
	}

	hs, _ = Handlers("application/octet-stream")
	if got := handlerIDs(hs); !reflect.DeepEqual(got, []string{"hex.desktop"}) {
		t.Errorf("octet-stream: %v", got)
	}
	hs, _ = Handlers("image/png")
	if got := handlerIDs(hs); !reflect.DeepEqual(got, []string{"kde-viewer.desktop"}) {
		t.Errorf("image/png: %v", got)
	}
	if hs, err := Handlers("x-scheme-handler/nothing"); err != nil || len(hs) != 0 {
		t.Errorf("unhandled scheme: %v %v", hs, err)
	}
	if _, err := Handlers("not a type"); err == nil {
		t.Error("bad MIME type accepted")
	}

	src := filepath.Join(home, "main.go")
	handlersWrite(t, src, "package main\n")
	hs, err = HandlersForFile(src)
	if err != nil || len(hs) != len(want) {
		t.Errorf("HandlersForFile: %v %v", handlerIDs(hs), err)
	}
	if _, err := HandlersForFile(filepath.Join(home, "missing.go")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("HandlersForFile(missing) = %v", err)
	}
}

// TestHandlersLimits checks that an oversized desktop file is skipped.
func TestHandlersLimits(t *testing.T) {
	home := handlersSandbox(t)
	sys := filepath.Join(home, "sys/share/applications")
	handlersWrite(t, filepath.Join(sys, "big.desktop"), handlersDesktop("Big", "true %F", "text/x-go;", "X-Pad="+strings.Repeat("x", maxDesktopSize)+"\n"))
	handlersWrite(t, filepath.Join(sys, "a/b/c/d/e/deep.desktop"), handlersDesktop("Deep", "true %F", "text/x-go;", ""))
	handlersWrite(t, filepath.Join(sys, "a/b/c/shallow.desktop"), handlersDesktop("Shallow", "true %F", "text/x-go;", ""))
	hs, err := Handlers("text/x-go")
	if got := handlerIDs(hs); err != nil || !reflect.DeepEqual(got, []string{"a-b-c-shallow.desktop"}) {
		t.Errorf("Handlers = %v, %v", got, err)
	}
}

// handlersRecorder writes a program that records each run's arguments in
// a file of its own under dir, and returns its path.
func handlersRecorder(t *testing.T, dir string) string {
	prog := filepath.Join(dir, "bin", "record")
	handlersWrite(t, prog, "#!/bin/sh\nprintf '%s\\n' \"$@\" > \""+dir+"/out/run.$$.tmp\"\nmv \""+dir+"/out/run.$$.tmp\" \""+dir+"/out/run.$$\"\n")
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	return prog
}

// handlersRuns waits for n runs of the recorder and returns their
// arguments, sorted.
func handlersRuns(t *testing.T, dir string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(testutil.ScaleMax(5*time.Second, 30*time.Second))
	for {
		ms, _ := filepath.Glob(filepath.Join(dir, "out", "run.*[0-9]"))
		if len(ms) >= n {
			var runs []string
			for _, m := range ms {
				b, _ := os.ReadFile(m)
				runs = append(runs, strings.TrimSpace(string(b)))
				os.Remove(m)
			}
			slices.Sort(runs)
			return runs
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d runs", len(ms), n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestOpenWith(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	home := handlersSandbox(t)
	work := t.TempDir()
	prog := handlersRecorder(t, work)
	apps := filepath.Join(home, ".local/share/applications")
	handlersWrite(t, filepath.Join(apps, "list.desktop"), handlersDesktop("List", prog+" --list %F", "", ""))
	handlersWrite(t, filepath.Join(apps, "one.desktop"), handlersDesktop("One", prog+" %f", "", ""))
	handlersWrite(t, filepath.Join(apps, "url.desktop"), handlersDesktop("Url", prog+" %u", "", "Icon=x\n"))
	handlersWrite(t, filepath.Join(apps, "term.desktop"), handlersDesktop("Term", prog+" %F", "", "Terminal=true\n"))
	t.Chdir(work)
	ctx := context.Background()

	if err := OpenWith(ctx, Handler{ID: "list.desktop"}, "-a.txt", "/tmp/b c.txt"); err != nil {
		t.Fatal(err)
	}
	if got := handlersRuns(t, work, 1); got[0] != "--list\n"+filepath.Join(work, "-a.txt")+"\n/tmp/b c.txt" {
		t.Errorf("list run: %q", got)
	}

	if err := OpenWith(ctx, Handler{ID: "one.desktop"}, "file:///tmp/x%20y.txt", "/tmp/z.txt"); err != nil {
		t.Fatal(err)
	}
	if got := handlersRuns(t, work, 2); !reflect.DeepEqual(got, []string{"/tmp/x y.txt", "/tmp/z.txt"}) {
		t.Errorf("one runs: %q", got)
	}
	if err := OpenWith(ctx, Handler{ID: "one.desktop"}, "https://example.com/"); err == nil {
		t.Error("URL passed to a program that takes paths")
	}
	if err := OpenWith(ctx, Handler{ID: "one.desktop"}, "file://server/share/a"); err == nil {
		t.Error("remote file URL passed as a path")
	}

	if err := OpenWith(ctx, Handler{ID: "url.desktop"}, "https://example.com/a b"); err != nil {
		t.Fatal(err)
	}
	if got := handlersRuns(t, work, 1); got[0] != "https://example.com/a b" {
		t.Errorf("url run: %q", got)
	}

	// The child gets neither this program's activation token nor one run
	// per target when its Exec line takes no target.
	handlersWrite(t, filepath.Join(apps, "env.desktop"), handlersDesktop("Env", `/bin/sh -c "env > `+work+`/out/env.tmp; mv `+work+`/out/env.tmp `+work+`/out/run.1"`, "", ""))
	t.Setenv("DESKTOP_STARTUP_ID", "radlib-assoc-startup")
	t.Setenv("XDG_ACTIVATION_TOKEN", "radlib-assoc-token")
	if err := OpenWith(ctx, Handler{ID: "env.desktop"}, "/tmp/a", "/tmp/b"); err != nil {
		t.Fatal(err)
	}
	if got := handlersRuns(t, work, 1); len(got) != 1 || strings.Contains(got[0], "radlib-assoc-") || !strings.Contains(got[0], "HOME=") {
		t.Errorf("env run: %d runs, tokens passed: %v", len(got), strings.Contains(got[0], "radlib-assoc-"))
	}
	time.Sleep(100 * time.Millisecond)

	if err := OpenWith(ctx, Handler{ID: "term.desktop"}, "/tmp/a"); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("terminal program: %v", err)
	}
	for _, id := range []string{"missing.desktop", "../list.desktop", "list", ""} {
		if err := OpenWith(ctx, Handler{ID: id}, "/tmp/a"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("OpenWith(%q) = %v", id, err)
		}
	}
	if err := OpenWith(ctx, Handler{ID: "list.desktop"}); err == nil {
		t.Error("no targets accepted")
	}
	if err := OpenWith(ctx, Handler{ID: "list.desktop"}, "a\nb"); err == nil {
		t.Error("control character accepted")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := OpenWith(cctx, Handler{ID: "list.desktop"}, "/tmp/a"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if ms, _ := filepath.Glob(filepath.Join(work, "out", "run.*")); len(ms) != 0 {
		t.Errorf("unexpected runs: %v", ms)
	}
}

// handlersFakeFM owns org.freedesktop.FileManager1 on the test's bus and
// sends what ShowItems receives to the channel.
func handlersFakeFM(t *testing.T) <-chan []any {
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	got := make(chan []any, 4)
	bus.Export(fm1Path, fm1Iface, &dbus.Interface{Methods: map[string]dbus.Method{
		"ShowItems": {In: "ass", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			got <- args
			return nil, nil
		}},
	}})
	if _, err := bus.RequestName(context.Background(), fm1Name, 0); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestReveal(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	got := handlersFakeFM(t)
	dir := t.TempDir()
	handlersWrite(t, filepath.Join(dir, "a b.txt"), "x")
	handlersWrite(t, filepath.Join(dir, "c#.txt"), "x")
	t.Chdir(dir)
	t.Setenv("XDG_ACTIVATION_TOKEN", "token-1")
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 30*time.Second))
	defer cancel()
	if err := Reveal(ctx, "a b.txt", filepath.Join(dir, "c#.txt")); err != nil {
		t.Fatal(err)
	}
	args := <-got
	want := []any{[]string{"file://" + dir + "/a%20b.txt", "file://" + dir + "/c%23.txt"}, "token-1"}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("ShowItems(%v), want %v", args, want)
	}
	if err := Reveal(ctx, "missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if err := Reveal(ctx); err == nil {
		t.Error("no paths accepted")
	}
}

// TestRevealFallback checks that without a file manager service (and no
// portal) Reveal opens the folder with xdg-open.
func TestRevealFallback(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	testutil.StartBus(t, testutil.SessionBusEnv)
	work := t.TempDir()
	prog := handlersRecorder(t, work)
	if err := os.Rename(prog, filepath.Join(work, "bin", "xdg-open")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(work, "bin")+":/bin:/usr/bin")
	dir := t.TempDir()
	handlersWrite(t, filepath.Join(dir, "a.txt"), "x")
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 30*time.Second))
	defer cancel()
	if err := Reveal(ctx, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if got := handlersRuns(t, work, 1); got[0] != dir {
		t.Errorf("xdg-open %q, want %q", got[0], dir)
	}
}

func TestExpandExec(t *testing.T) {
	for _, c := range []struct {
		exec    string
		targets []string
		want    [][]string
	}{
		{"app %U", []string{"/a", "https://x/"}, [][]string{{"app", "/a", "https://x/"}}},
		{"app %u", []string{"/a", "https://x/"}, [][]string{{"app", "/a"}, {"app", "https://x/"}}},
		{"app --name=%c %f", []string{"/a"}, [][]string{{"app", "--name=N", "/a"}}},
		{"app %i %%f %F", []string{"/a", "/b"}, [][]string{{"app", "--icon", "I", "%f", "/a", "/b"}}},
		{"app", []string{"/a", "/b"}, [][]string{{"app"}}},
		{"app %%%%f %f", []string{"/a;b"}, [][]string{{"app", "%%f", "/a;b"}}},
	} {
		got, err := expandExec(c.exec, c.targets, "I", "N", "/k")
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("expandExec(%q, %q) = %q, %v; want %q", c.exec, c.targets, got, err, c.want)
		}
	}
	if _, err := expandExec(`app "unclosed`, []string{"/a"}, "", "", ""); err == nil {
		t.Error("bad Exec accepted")
	}
	// A target field code inside a longer argument would reach a shell
	// (or an option parser) as text, whatever the name holds.
	names := []string{"/tmp/a;touch /tmp/pwn;.png", "/tmp/$(id).png", "/tmp/it's.png", "/tmp/a\nb.png", "/tmp/plain.png"}
	for _, line := range []string{`sh -c "viewer %f"`, `sh -c "viewer %F"`, `sh -c "open %u"`, `sh -c 'viewer %U'`, `app --file=%f`, `app %%%f`, `app x%u`} {
		for _, name := range names {
			if got, err := expandExec(line, []string{name}, "", "", ""); !errors.Is(err, desktopentry.ErrExec) {
				t.Errorf("expandExec(%q, %q) = %q, %v; want ErrExec", line, name, got, err)
			}
		}
	}
	// As a whole argument the name is passed as it is, as one argument.
	if _, err := expandExec("app %f", names[3:4], "", "", ""); err == nil {
		t.Error("name with a line break accepted")
	}
	for _, name := range names[:3] {
		got, err := expandExec(`sh -c "viewer \"\$1\"" sh %f`, []string{name}, "", "", "")
		if err != nil || !reflect.DeepEqual(got, [][]string{{"sh", "-c", `viewer "$1"`, "sh", name}}) {
			t.Errorf("whole-argument %q = %q, %v", name, got, err)
		}
	}
}

// TestDefaultAsGIO records what gio mime (GLib 2.80) and xdg-mime 1.1.3
// answered for this layout.
func TestDefaultAsGIO(t *testing.T) {
	home := handlersSandbox(t)
	isA := mimeIsA
	mimeIsA = func(m, p string) bool {
		// application/x-pdf is an alias of application/pdf.
		canon := func(s string) string { return strings.Replace(strings.ToLower(s), "/x-pdf", "/pdf", 1) }
		return isA(canon(m), canon(p))
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	user := filepath.Join(home, ".local/share/applications")
	sys := filepath.Join(home, "sys/share/applications")
	for path, extra := range map[string]string{
		filepath.Join(sys, "b.desktop"):          "",
		filepath.Join(sys, "c.desktop"):          "",
		filepath.Join(sys, "e.desktop"):          "",
		filepath.Join(sys, "vendor/sub.desktop"): "",
		filepath.Join(sys, "hid.desktop"):        "",
		filepath.Join(sys, "try.desktop"):        "TryExec=radlib-no-such-program\n",
		filepath.Join(user, "mine.desktop"):      "",
	} {
		handlersWrite(t, path, handlersDesktop("App", "true %F", "image/png;", extra))
	}
	handlersWrite(t, filepath.Join(user, "hid.desktop"), handlersDesktop("App", "true", "", "Hidden=true\n"))
	handlersWrite(t, filepath.Join(home, ".config/mimeapps.list"), "[Default Applications]\n"+
		"application/x-pdf=e.desktop\n"+
		"text/x-a=vendor-sub.desktop\n"+
		"text/x-b=hid.desktop;c.desktop\n"+
		"text/x-c=try.desktop;c.desktop\n")
	// Only mimeapps.list adds associations.
	handlersWrite(t, filepath.Join(home, ".config/gnome-mimeapps.list"), "[Added Associations]\nimage/png=c.desktop;\n")
	handlersWrite(t, filepath.Join(sys, "mimeapps.list"), "[Default Applications]\napplication/pdf=b.desktop\n")

	for mime, want := range map[string]string{
		// The user's choice under an alias beats the system's.
		"application/pdf":   "e.desktop",
		"application/x-pdf": "e.desktop",
		"text/x-a":          "vendor-sub.desktop",
		"text/x-b":          "c.desktop", // hidden by the user's file
		"text/x-c":          "c.desktop", // TryExec is missing
	} {
		if got, err := Default(mime); err != nil || got != want {
			t.Errorf("Default(%s) = %q, %v; want %q", mime, got, err, want)
		}
	}
	// The user's programs first, then by name and ID.
	hs, err := Handlers("image/png")
	want := []string{"mine.desktop", "b.desktop", "c.desktop", "e.desktop", "vendor-sub.desktop"}
	if got := handlerIDs(hs); err != nil || !slices.Equal(got, want) {
		t.Errorf("Handlers(image/png) = %v, %v; want %v", got, err, want)
	}
}

// Default takes the first default under any name of the type, so
// registering has to get ahead of a choice listed under an alias, and
// past a removal listed under one.
func TestRegisterOverAlias(t *testing.T) {
	home := handlersSandbox(t)
	isA := mimeIsA
	mimeIsA = func(m, p string) bool {
		pdf := func(s string) bool { return s == "application/pdf" || s == "application/x-pdf" }
		return pdf(m) && pdf(p) || isA(m, p)
	}
	handlersWrite(t, filepath.Join(home, "sys/share/applications/b.desktop"), handlersDesktop("B", "true %F", "application/pdf;", ""))
	list := filepath.Join(home, ".config/mimeapps.list")
	before := "[Default Applications]\napplication/pdf=b.desktop\n" +
		"[Removed Associations]\napplication/pdf=org.example.Pad.desktop;other.desktop;\n"
	handlersWrite(t, list, before)
	types := Types{Files: []FileType{{MIME: "application/x-pdf"}}}
	if err := RegisterContext(context.Background(), mimeappsApp, types); err != nil {
		t.Fatal(err)
	}
	if ok, err := IsDefault(mimeappsApp, types); !ok || err != nil {
		t.Errorf("IsDefault = %v, %v after registering", ok, err)
	}
	hs, err := Handlers("application/pdf")
	if got := handlerIDs(hs); err != nil || !reflect.DeepEqual(got, []string{"org.example.Pad.desktop", "b.desktop"}) {
		t.Errorf("Handlers = %v, %v", got, err)
	}
	b, _ := os.ReadFile(list)
	if !strings.Contains(string(b), "[Removed Associations]\napplication/pdf=other.desktop;\n") {
		t.Errorf("the removal under the alias stays:\n%s", b)
	}
	if err := UnregisterContext(context.Background(), mimeappsApp); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(before, "org.example.Pad.desktop;", "", 1)
	if b, _ := os.ReadFile(list); string(b) != want {
		t.Errorf("after unregistering:\n%q\nwant\n%q", b, want)
	}
}

// A link to nothing has a type of its own, which nothing handles: that is
// still an error, not an empty menu.
func TestHandlersForFileDanglingLink(t *testing.T) {
	sandbox(t)
	link := filepath.Join(t.TempDir(), "gone")
	if err := os.Symlink(link+"-missing", link); err != nil {
		t.Fatal(err)
	}
	if hs, err := HandlersForFile(link); !errors.Is(err, fs.ErrNotExist) || hs != nil {
		t.Errorf("HandlersForFile(dangling link) = %v, %v", hs, err)
	}
}
