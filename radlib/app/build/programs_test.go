package build

import (
	"archive/zip"
	"bytes"
	"context"
	"debug/pe"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// TestAppPrograms runs "package" for an app with a second program and
// looks into every package.
func TestAppPrograms(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if runtime.GOOS == "windows" {
		t.Skip("an AppDir needs symbolic links")
	}
	dir := module(t)
	writeFile(t, filepath.Join(dir, "cmd/tool/main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "cmd/machelper/main_darwin.go"), "package main\n\nfunc main() {}\n") // builds nowhere else
	writeFile(t, filepath.Join(dir, "icon.svg"), "<svg/>")
	writeFile(t, filepath.Join(dir, "other/notes.txt"), "mine")
	fakeRuntime(t, dir, "runtime-x86_64")

	var mu sync.Mutex
	var signed []string
	var st *AppSteps
	b, _ := newTest(t, dir, "-Dversion=1.0", "-Dappimage-runtimes=.", "package")
	own := b.Step("own", func(ctx context.Context, r *Run) error {
		return os.WriteFile(r.Path("own.bin"), []byte("own"), 0o644)
	}).Outputs("own.bin")
	st = b.App(&AppSpec{
		App: pack.App{ID: "com.example.Hello", Name: "Hello",
			SVGIcon: "icon.svg", GenericName: "Greeter",
			DesktopKeys: map[string]string{"TryExec": "hello", "X-ExecArg": "-e"},
			Actions:     []pack.DesktopAction{{ID: "new-window", Name: "New Window", Args: []string{"--new"}}},
		},
		Main:    "./cmd/hello",
		Targets: MustTargets("linux/amd64", "darwin/arm64", "windows/amd64"),
		Build: ExeOptions{SignWindows: func(ctx context.Context, r *Run, file string) error {
			mu.Lock()
			defer mu.Unlock()
			signed = append(signed, filepath.Base(file))
			return nil
		}},
		Files: []string{"README"},
		Programs: []Program{{Name: "tool", Main: "./cmd/tool"}, {Name: "machelper", Main: "./cmd/machelper", OS: "darwin"},
			{Name: "bsdhelper", Main: "./cmd/machelper", OS: "freebsd"}},
		MacApp:    MacAppOptions{Executable: "hi"},
		Artifacts: []*Step{own},
	})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	dist := filepath.Join(dir, "dist")

	// Windows: the app without a console window, the tool with one, both
	// signed once, both in the zip.
	for name, want := range map[string]uint16{"hello.exe": pe.IMAGE_SUBSYSTEM_WINDOWS_GUI, "tool.exe": pe.IMAGE_SUBSYSTEM_WINDOWS_CUI} {
		f, err := pe.Open(filepath.Join(dist, "bin/windows-amd64", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := f.OptionalHeader.(*pe.OptionalHeader64).Subsystem; got != want {
			t.Errorf("%s: subsystem %d, want %d", name, got, want)
		}
		f.Close()
	}
	slices.Sort(signed)
	if !slices.Equal(signed, []string{"hello.exe", "tool.exe"}) {
		t.Errorf("signed %v", signed)
	}
	win := zipModes(t, filepath.Join(dist, "hello-1.0-windows-amd64.zip"))
	for _, n := range []string{"hello.exe", "tool.exe", "README"} {
		if _, ok := win["hello-1.0-windows-amd64/"+n]; !ok {
			t.Errorf("Windows zip lacks %s: %v", n, win)
		}
	}

	mac := zipModes(t, filepath.Join(dist, "Hello-1.0-macos-arm64.zip"))
	for n, mode := range map[string]fs.FileMode{
		"Hello.app/Contents/MacOS/hi": 0o755, "Hello.app/Contents/MacOS/tool": 0o755,
		"Hello.app/Contents/MacOS/machelper":  0o755,
		"Hello.app/Contents/Resources/README": 0o644, "Hello.app/Contents/Info.plist": 0o644,
	} {
		if mac[n].Perm() != mode {
			t.Errorf("mac zip: %s has mode %v, want %v (%v)", n, mac[n], mode, mac)
		}
	}

	// The Mac's helper is in the packages for the Mac only.
	for n := range win {
		if strings.Contains(n, "helper") {
			t.Errorf("the Windows zip has %s", n)
		}
	}
	for name, want := range map[string]bool{"hello-1.0-linux-amd64.tar.gz": false, "hello-1.0-darwin-arm64.tar.gz": true} {
		names := tarNames(t, filepath.Join(dist, name))
		if got := slices.ContainsFunc(names, func(n string) bool { return strings.HasSuffix(n, "/machelper") }); got != want {
			t.Errorf("%s has %v", name, names)
		}
	}
	for _, d := range []string{"linux-amd64", "windows-amd64"} {
		if l, _ := filepath.Glob(filepath.Join(dist, "bin", d, "*helper*")); len(l) > 0 {
			t.Errorf("built %v", l)
		}
	}

	app := filepath.Join(dist, "flatpak/app")
	if l, _ := filepath.Glob(filepath.Join(app, "bin/*helper*")); len(l) > 0 {
		t.Errorf("the Flatpak has %v", l)
	}
	for _, n := range []string{"bin/hello", "bin/tool", "share/doc/com.example.Hello/README",
		"share/icons/hicolor/scalable/apps/com.example.Hello.svg"} {
		if _, err := os.Stat(filepath.Join(app, n)); err != nil {
			t.Error(err)
		}
	}
	entry, _ := os.ReadFile(filepath.Join(app, "share/applications/com.example.Hello.desktop"))
	for _, want := range []string{"GenericName=Greeter\n", "TryExec=hello\n", "X-ExecArg=-e\n",
		"Actions=new-window;\n", "[Desktop Action new-window]\n", "Exec=hello --new\n"} {
		if !strings.Contains(string(entry), want) {
			t.Errorf("desktop entry lacks %q:\n%s", want, entry)
		}
	}
	if st.Flatpak == nil || st.MacZip == nil {
		t.Fatal("missing steps")
	}

	sums, _ := os.ReadFile(filepath.Join(dist, "SHA256SUMS"))
	for _, n := range []string{"Hello-1.0-macos-arm64.zip", "Hello-1.0-x86_64.AppImage", "own.bin"} {
		if !strings.Contains(string(sums), n) {
			t.Errorf("SHA256SUMS lacks %s:\n%s", n, sums)
		}
	}
}

func zipModes(t *testing.T, p string) map[string]fs.FileMode {
	t.Helper()
	z, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	m := map[string]fs.FileMode{}
	for _, f := range z.File {
		m[f.Name] = f.Mode()
	}
	return m
}

// TestZsync compares with the file zsyncmake 0.6.2 writes for the same
// 5000 bytes.
func TestZsync(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, 5000)
	for i := range data {
		data[i] = byte(i*7 + i/251)
	}
	file := filepath.Join(dir, "f.bin")
	writeFile(t, file, string(data))
	if err := writeZsync(file+".zsync", file, time.Time{}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file + ".zsync")
	header := "zsync: 0.6.2\nFilename: f.bin\nBlocksize: 2048\nLength: 5000\n" +
		"Hash-Lengths: 2,2,3\nURL: f.bin\nSHA-1: 4cf21dc253b30f38a811e6886686a7bc8dbc21c7\n\n"
	sums := "\xdb\x50\xb0\xd2\x62\x6a\x10\x0a\xcd\x37\xff\xae\xde\x35\x8d"
	if string(got) != header+sums {
		t.Errorf("zsync file:\n%q\nwant\n%q", got, header+sums)
	}
}

// rewrite sends every request to a test server, keeping the host the
// request was for, as github.com cannot be replaced by its address.
type rewrite struct{ to *url.URL }

func (rw rewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.Host = r.URL.Host
	c.URL.Scheme, c.URL.Host = rw.to.Scheme, rw.to.Host
	return http.DefaultTransport.RoundTrip(c)
}

func TestPublishGitHub(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "My App.txt"), "new")
	writeFile(t, filepath.Join(dir, "kept.txt"), "kept")
	var mu sync.Mutex
	var calls []string
	var uploadURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "token tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.Host+r.URL.RequestURI())
		switch {
		case r.Method == http.MethodGet:
			// A draft is not found by its tag, only in the list.
			if !strings.Contains(r.URL.Path, "/tags/") {
				io.WriteString(w, `[{"id":5,"tag_name":"v1","draft":true,"upload_url":"`+uploadURL+
					`","assets":[{"id":8,"name":"My.App.txt"},{"id":9,"name":"kept.txt"}]}]`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && string(body) == "new" && r.ContentLength == 3:
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	to, _ := url.Parse(srv.URL)
	publish := func(keep bool, file string) error {
		b, _ := newTest(t, dir, "-f", "p")
		files := b.Step("files", nil).Outputs(file)
		b.Publish("p", &Release{Server: "https://github.com", Repo: "me/app", Tag: "v1", Token: "tok",
			Draft: true, KeepExisting: keep, Client: &http.Client{Transport: rewrite{to}}}, files)
		return b.Run(context.Background())
	}

	uploadURL = "https://uploads.github.com/repos/me/app/releases/5/assets{?name,label}"
	if err := publish(false, "My App.txt"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET api.github.com/repos/me/app/releases/tags/v1",
		"GET api.github.com/repos/me/app/releases?per_page=100",
		"DELETE api.github.com/repos/me/app/releases/assets/8",
		"POST uploads.github.com/repos/me/app/releases/5/assets?name=My+App.txt",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("calls:\n%s", strings.Join(calls, "\n"))
	}

	calls = nil
	if err := publish(true, "kept.txt"); err != nil || len(calls) != 2 {
		t.Errorf("KeepExisting: %v, calls %v", err, calls)
	}

	// The token is not sent to an upload address elsewhere.
	calls, uploadURL = nil, "https://evil.example/assets{?name}"
	if err := publish(false, "My App.txt"); err == nil || !strings.Contains(err.Error(), "upload address") {
		t.Errorf("foreign upload address: %v", err)
	}
}

func TestPublishRefusesUntagged(t *testing.T) {
	b, _ := newTest(t, t.TempDir(), "p")
	b.Publish("p", &Release{Server: "http://127.0.0.1:1", Repo: "me/app", Tag: "app-" + b.Version(), Token: "tok"})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "not a tagged") {
		t.Fatalf("err = %v", err)
	}
}

func TestFlatpakBundle(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	dir := module(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	for _, name := range []string{"flatpak", "flatpak-builder", "appstreamcli"} {
		// Each records its arguments; build-bundle writes its file.
		script := "#!/bin/sh\necho \"" + name + " $*\" >>'" + log + "'\n" +
			"case $1 in build-init) mkdir -p \"$3\" ;; build-bundle) : >\"$5\" ;; esac\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, noSandbox := range []bool{false, true} {
		os.Remove(log)
		b, _ := newTest(t, dir, "-f", "-Dversion=1.0", "bundle")
		exe := b.Exe("exe", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
		manifest := b.Flatpak("manifest", exe, &pack.App{ID: "com.example.Hello", Name: "Hello"}, nil)
		b.FlatpakBundle("bundle", manifest, &FlatpakBundleOptions{NoSandbox: noSandbox})
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "dist/Hello-1.0-x86_64.flatpak")); err != nil {
			t.Error(err)
		}
		got, _ := os.ReadFile(log)
		want := []string{"flatpak-builder --force-clean --arch=x86_64 --default-branch=stable",
			"flatpak build-bundle --arch=x86_64 --runtime-repo=" + DefaultFlatpakRuntimeRepo()}
		if noSandbox {
			want = []string{"flatpak build-init --arch=x86_64 ",
				"appstreamcli compose --no-net --prefix=/ --origin=com.example.Hello",
				"com.example.Hello org.freedesktop.Sdk org.freedesktop.Platform " + DefaultFlatpakRuntimeVersion(),
				"flatpak build-finish --command=exe --socket=wayland",
				"flatpak build-export --arch=x86_64 --disable-sandbox",
				"flatpak build-bundle --arch=x86_64"}
		}
		for _, w := range want {
			if !bytes.Contains(got, []byte(w)) {
				t.Errorf("NoSandbox %v: no %q in\n%s", noSandbox, w, got)
			}
		}
		if noSandbox {
			p := filepath.Join(dir, ".build-cache/flatpak/bundle/build/files/bin/exe")
			if fi, err := os.Stat(p); err != nil || fi.Mode()&0o111 == 0 {
				t.Errorf("program in the build folder: %v %v", fi, err)
			}
		}
	}
}

// Without a catalogue tool that works, the bundle is made all the same,
// and nothing half written goes into it (#536).
func TestFlatpakCatalogFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := t.TempDir()
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a; do case $a in --data-dir=*) mkdir -p \"${a#*=}\" ;; esac; done\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "appstreamcli"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	files := filepath.Join(dir, "files")
	writeFile(t, filepath.Join(files, "share/metainfo/com.example.Hello.metainfo.xml"), "<component/>")
	b, _ := newTest(t, dir, "cat")
	b.Step("cat", func(ctx context.Context, r *Run) error {
		return flatpakCatalog(ctx, r, files, "com.example.Hello")
	})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(files, "share/app-info")); !os.IsNotExist(err) {
		t.Errorf("app-info is left: %v", err)
	}
}

func TestOtherPrograms(t *testing.T) {
	// "Hello" sorts before "tool" but is the bundle's program, and "a"
	// sorts before both but is not.
	bundle := filepath.Join(t.TempDir(), "Hello.app")
	for _, n := range []string{"Hello", "a", "tool"} {
		writeFile(t, filepath.Join(bundle, "Contents/MacOS", n), n)
	}
	writeFile(t, filepath.Join(bundle, "Contents/Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleExecutable</key><string>Hello</string><key>CFBundleIdentifier</key><string>com.example.Hello</string></dict></plist>`)
	id, got, err := otherPrograms(bundle)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	if id != "com.example.Hello" || !slices.Equal(got, []string{"a", "tool"}) {
		t.Errorf("otherPrograms = %q, %v", id, got)
	}
}

// A wrong file in the cache of the pinned runtime is refused, also when
// the options name the default URL themselves.
func TestDefaultRuntimePinned(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	for _, opt := range []*AppImageOptions{nil, {RuntimeURL: DefaultAppImageRuntimeURL()}} {
		dir := module(t)
		fakeRuntime(t, dir, "fake")
		data, _ := os.ReadFile(filepath.Join(dir, "fake"))
		writeFile(t, filepath.Join(dir, ".build-cache/appimage", runtimeRelease, "runtime-x86_64"), string(data))
		b, _ := newTest(t, dir, "-Dversion=1.0", "img")
		exe := b.Exe("exe", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
		b.AppImage("img", exe, &pack.App{ID: "com.example.Hello", Name: "Hello"}, opt)
		err := b.Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), runtimeSHA256["x86_64"]) {
			t.Fatalf("options %+v: err = %v", opt, err)
		}
	}
}

// Another runtime than the default one has no default version.
func TestFlatpakRuntimeNeedsVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	b, _ := newTest(t, module(t), "-Dversion=1.0", "manifest")
	exe := b.Exe("exe", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
	app := &pack.App{ID: "com.example.Hello", Name: "Hello"}
	b.Flatpak("same", exe, app, &FlatpakOptions{Runtime: "org.freedesktop.Platform"}) // the default, named
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "needs a RuntimeVersion") {
			t.Errorf("recovered %v", r)
		}
	}()
	b.Flatpak("manifest", exe, app, &FlatpakOptions{Runtime: "org.kde.Platform"})
}

func TestCodeSign(t *testing.T) {
	for _, opt := range []*CodeSignOptions{nil, {}, {Identity: "-", NotaryProfile: "p"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("CodeSign(%+v) did not panic", opt)
				}
			}()
			CodeSign(opt)
		}()
	}
	if testing.Short() {
		t.Skip("runs the go command")
	}
	// An ad-hoc signature needs no certificate, so a Mac can check the
	// order of the signing commands.
	dir := module(t)
	writeFile(t, filepath.Join(dir, "cmd/tool/main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "sandbox.plist"), entitlements(sandboxed, "com.apple.security.network.client"))
	b, _ := newTest(t, dir, "-Dversion=1.0", "app", "boxed")
	targets := &ExeOptions{Targets: MustTargets("darwin/amd64", "darwin/arm64")}
	exe := b.Exe("hello", "./cmd/hello", targets)
	tool := b.Exe("tool", "./cmd/tool", targets)
	other := b.Exe("other/other", "./cmd/tool", targets)
	b.MacApp("app", exe, &pack.App{ID: "com.example.Hello", Name: "Hello"},
		&MacAppOptions{Sign: CodeSign(&CodeSignOptions{Identity: "-"}), Programs: []*Step{tool}})
	b.MacApp("boxed", exe, &pack.App{ID: "com.example.Boxed", Name: "Boxed"}, &MacAppOptions{
		Sign:     CodeSign(&CodeSignOptions{Identity: "-", Entitlements: "sandbox.plist", Inherit: "tool"}),
		Programs: []*Step{tool, other},
	})
	err := b.Run(context.Background())
	if runtime.GOOS != "darwin" {
		if err == nil || !strings.Contains(err.Error(), "needs a Mac") {
			t.Fatalf("err = %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	const inherit, network = "com.apple.security.inherit", "com.apple.security.network.client"
	for name, want := range map[string][]bool{"Boxed": {true, false, true}, "other": {true, false, true}, "tool": {true, true, false}} {
		out, err := exec.Command("codesign", "-d", "-v", "--entitlements", "-", filepath.Join(dir, "dist/Boxed.app/Contents/MacOS", name)).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for i, e := range []string{sandboxed, inherit, network} {
			if strings.Contains(string(out), e) != want[i] {
				t.Errorf("%s: %s is %v:\n%s", name, e, !want[i], out)
			}
		}
		if id := "Identifier=com.example.Boxed.tool\n"; name == "tool" && !strings.Contains(string(out), id) {
			t.Errorf("no %q in\n%s", id, out)
		}
	}
}

func entitlements(names ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>` +
		strings.Join(names, "</key><true/><key>") + "</key><true/></dict></plist>"
}

func TestCheckInherit(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		p := filepath.Join(dir, name)
		writeFile(t, p, text)
		return p
	}
	others := []string{"/x/Contents/MacOS/tool", "/x/Contents/MacOS/gpuhelper"}
	const needs = "for an app whose Entitlements have"
	for _, c := range []struct{ program, file, err string }{
		{"gpuhelper", file("on", entitlements(sandboxed)), ""},
		{"gpuhelper", file("inherit", inheritPlist), ""},
		{"helper", file("on", entitlements(sandboxed)), `no further program "helper"`},
		{"gpuhelper", file("other", entitlements("com.apple.security.cs.allow-jit")), needs},
		{"gpuhelper", file("off", strings.Replace(entitlements(sandboxed), "<true/>", "<false/>", 1)), needs},
		{"gpuhelper", "", needs},
		{"gpuhelper", filepath.Join(dir, "none"), "Entitlements"},
		{"gpuhelper", file("bad", "?"), "codesign"},
	} {
		err := checkInherit([]string{c.program}, others, filepath.Base(c.file)[:min(len(c.file), 1)], c.file)
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s, %s: %v, want %q", c.program, c.file, err, c.err)
		}
	}
}

// A system that no target has leaves the program out, and a name that is no
// system at all is a mistake.
func TestProgramOS(t *testing.T) {
	for os, ok := range map[string]bool{"macOS": false, "macos": false, "windwos": false, "plan9": true, "darwin": true} {
		t.Run(os, func(t *testing.T) {
			defer func() {
				if r := recover(); ok && r != nil || !ok && (r == nil || !strings.Contains(fmt.Sprint(r), "GOOS")) {
					t.Errorf("recovered %v", r)
				}
			}()
			b, _ := newTest(t, t.TempDir())
			b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello"}, Programs: []Program{{Name: "x", Main: "./x", OS: os}}})
		})
	}
}

// A base app is named to flatpak, and its files are replaced by the
// app's where both have one (#733).
func TestFlatpakBase(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	dir := module(t)
	log := flatpakStandIns(t, `build-init) for a; do case $a in --arch=*|--base*|build-init) ;; *) mkdir -p "$a/files/bin" "$a/files/share/app-info"; echo base >"$a/files/bin/exe"; : >"$a/files/share/app-info/old"; : >"$a/files/bin/QtWebEngineProcess"; break ;; esac; done ;;`)
	b, out := newTest(t, dir, "-Dversion=1.0", "bundle")
	exe := b.Exe("exe", "./cmd/hello", &ExeOptions{Targets: MustTargets("linux/amd64")})
	manifest := b.Flatpak("manifest", exe, &pack.App{ID: "com.example.Hello", Name: "Hello"}, &FlatpakOptions{
		Runtime: "org.kde.Platform", RuntimeVersion: "6.9",
		Base: "io.qt.qtwebengine.BaseApp", BaseVersion: "6.9",
	})
	b.FlatpakBundle("bundle", manifest, &FlatpakBundleOptions{NoSandbox: true})
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "dist/flatpak/com.example.Hello.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{`"base": "io.qt.qtwebengine.BaseApp"`, `"base-version": "6.9"`} {
		if !bytes.Contains(data, []byte(w)) {
			t.Errorf("no %s in the manifest:\n%s", w, data)
		}
	}
	got, _ := os.ReadFile(log)
	if w := "flatpak build-init --arch=x86_64 --base=io.qt.qtwebengine.BaseApp --base-version=6.9 "; !bytes.Contains(got, []byte(w)) {
		t.Errorf("no %q in\n%s", w, got)
	}
	files := filepath.Join(dir, ".build-cache/flatpak/bundle/build/files")
	if b, err := os.ReadFile(filepath.Join(files, "bin/exe")); err != nil || string(b) == "base\n" {
		t.Errorf("the program was not copied over the base app's file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(files, "bin/QtWebEngineProcess")); err != nil {
		t.Error("the base app's file is gone:", err)
	}
	if _, err := os.Stat(filepath.Join(files, "share/app-info/old")); err == nil {
		t.Error("the base app's software catalogue stayed")
	}
}

// flatpakStandIns puts shell scripts for flatpak's tools in the PATH,
// which record their arguments in the file it returns. build-bundle
// writes its file; initCase is more of the case statement.
func flatpakStandIns(t *testing.T, initCase string) (log string) {
	t.Helper()
	bin := t.TempDir()
	log = filepath.Join(bin, "log")
	for _, name := range []string{"flatpak", "flatpak-builder", "appstreamcli"} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >>'" + log + "'\n" +
			"case $1 in " + initCase + " build-bundle) : >\"$5\" ;; esac\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// A manifest of the project's own is built by flatpak-builder, every
// time.
func TestFlatpakManifest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "flatpak/org.example.Player.json"), `{"app-id": "org.example.Player"}`)
	writeFile(t, filepath.Join(dir, "flatpak/player.yml"), "app-id: org.example.Player\n")
	log := flatpakStandIns(t, "")
	app := &pack.App{ID: "org.example.Player", Name: "Player"}
	for _, manifest := range []string{"flatpak/org.example.Player.json", "flatpak/player.yml"} {
		for range 2 { // never "up to date"
			os.Remove(log)
			b, out := newTest(t, dir, "-Dversion=1.0", "bundle")
			m := b.FlatpakManifest("manifest", manifest, app, &FlatpakManifestOptions{Arch: "arm64"})
			b.FlatpakBundle("bundle", m, nil)
			if err := b.Run(context.Background()); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			got, _ := os.ReadFile(log)
			for _, w := range []string{
				"flatpak-builder --force-clean --arch=aarch64 --default-branch=stable",
				filepath.Join(dir, manifest) + "\n",
				"dist/Player-1.0-aarch64.flatpak org.example.Player stable",
			} {
				if !bytes.Contains(got, []byte(w)) {
					t.Errorf("no %q in\n%s", w, got)
				}
			}
		}
	}

	for want, c := range map[string]struct {
		manifest, id string
		noSandbox    bool
	}{
		"needs flatpak-builder":       {"flatpak/player.yml", "org.example.Player", true},
		`not of "org.example.Other"`:  {"flatpak/org.example.Player.json", "org.example.Other", false},
		"no such file or directory":   {"flatpak/missing.json", "org.example.Player", false},
		"FlatpakManifest needs App.I": {"flatpak/player.yml", "", false},
	} {
		b, _ := newTest(t, dir, "-Dversion=1.0", "bundle")
		m := b.FlatpakManifest("manifest", c.manifest, &pack.App{ID: c.id, Name: "Player"}, nil)
		b.FlatpakBundle("bundle", m, &FlatpakBundleOptions{NoSandbox: c.noSandbox})
		if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}
