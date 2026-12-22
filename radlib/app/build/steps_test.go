package build

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"image"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/crypto/minisign"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// module writes a tiny main module into a temporary directory.
func module(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/hello\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "cmd/hello/main.go"), "package main\n\nvar version = \"dev\"\n\nfunc main() { println(\"hello\", version) }\n")
	writeFile(t, filepath.Join(dir, "lib/lib_test.go"), "package lib\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n")
	writeFile(t, filepath.Join(dir, "README"), "read me\n")
	return dir
}

func TestGoSteps(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := module(t)
	writeFile(t, filepath.Join(dir, "bad/bad.go"), "package bad\nvar  x = 1\n")
	b, _ := newTest(t, dir, "-Dversion=1.0", "all")
	version := b.Version()
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{
		Targets: MustTargets("linux/amd64", "windows/amd64", "darwin/arm64"),
		LDFlags: []string{"-X main.version=" + version},
		Strip:   true,
	})
	test := b.Test("test", nil)
	vet := b.Vet("vet", &VetOptions{Targets: MustTargets("linux/386", "darwin/arm64")})
	arch := b.Archive("archive", exe, &ArchiveOptions{Version: version, Files: []string{"README"}})
	sums := b.Checksums("sums", arch)
	b.Group("all", exe, test, vet, sums)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tg := range exe.Targets() {
		bin, err := os.ReadFile(exe.Binary(tg))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(bin), "1.0") {
			t.Errorf("%s: version not stamped", tg)
		}
	}
	if !strings.HasSuffix(exe.Binary(Target{"windows", "amd64"}), filepath.Join("dist", "bin", "windows-amd64", "hello.exe")) {
		t.Errorf("windows path %s", exe.Binary(Target{"windows", "amd64"}))
	}

	// The tar.gz holds the folder with the binary and README.
	f, err := os.Open(filepath.Join(dir, "dist/hello-1.0-linux-amd64.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		if h.Name == "hello-1.0-linux-amd64/hello" && h.Mode&0o111 == 0 {
			t.Error("binary not executable in the archive")
		}
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "hello-1.0-linux-amd64/README,hello-1.0-linux-amd64/hello" {
		t.Errorf("tar entries %v", names)
	}
	zr, err := zip.OpenReader(filepath.Join(dir, "dist/hello-1.0-windows-amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 2 || zr.File[0].Name != "hello-1.0-windows-amd64/hello.exe" {
		t.Errorf("zip entries %v", zr.File)
	}
	zr.Close()

	sumsFile, err := os.ReadFile(filepath.Join(dir, "dist/SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(sumsFile)), "\n")
	if len(lines) != 3 {
		t.Fatalf("SHA256SUMS:\n%s", sumsFile)
	}
	want, _ := fileHash(filepath.Join(dir, "dist/hello-1.0-darwin-arm64.tar.gz"))
	if lines[0] != want+"  hello-1.0-darwin-arm64.tar.gz" {
		t.Errorf("first line %q", lines[0])
	}

	// Fmt finds the badly formatted file, and Write fixes it.
	b, _ = newTest(t, dir, "fmt")
	b.Fmt("fmt", nil)
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), filepath.Join("bad", "bad.go")) {
		t.Fatalf("fmt: %v", err)
	}
	b, _ = newTest(t, dir, "fmt")
	b.Fmt("fmt", &FmtOptions{Write: true})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if src, _ := os.ReadFile(filepath.Join(dir, "bad/bad.go")); string(src) != "package bad\n\nvar x = 1\n" {
		t.Errorf("not reformatted: %q", src)
	}
}

func TestTestStepFails(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := module(t)
	writeFile(t, filepath.Join(dir, "lib/fail_test.go"), "package lib\n\nimport \"testing\"\n\nfunc TestFail(t *testing.T) { t.Fatal(\"no\") }\n")
	b, _ := newTest(t, dir, "test")
	b.Test("test", &TestOptions{Run: "TestFail", Count: 1})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "go test") {
		t.Fatalf("got %v", err)
	}
}

func TestPackaging(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	testutil.NeedSymlinks(t) // the AppDir has some
	dir := module(t)
	rtDir := filepath.Join(dir, "runtimes")
	os.MkdirAll(rtDir, 0o755)
	fakeRuntime(t, rtDir, "runtime-x86_64")
	fakeRuntime(t, rtDir, "runtime-aarch64")
	app := &pack.App{ID: "com.example.Hello", Name: "Hello", Version: "1.0", Summary: "says hello"}
	run := func() *Builder {
		b, _ := newTest(t, dir, "all")
		exe := b.Exe("hello", "./cmd/hello", &ExeOptions{
			Targets: MustTargets("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"),
		})
		ai := b.AppImage("appimage", exe, app, &AppImageOptions{RuntimeDir: "runtimes"})
		fp := b.Flatpak("flatpak", exe, app, nil)
		mac := b.MacApp("macapp", exe, app, nil)
		b.Group("all", ai, fp, mac)
		if err := b.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		return b
	}
	run()
	for _, p := range []string{
		"dist/Hello-1.0-x86_64.AppImage", "dist/Hello-1.0-aarch64.AppImage",
		"dist/flatpak/com.example.Hello.json", "dist/Hello.app/Contents/MacOS/Hello",
		"dist/Hello.app/Contents/Info.plist",
	} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Error(err)
		}
	}
	bin, _ := os.ReadFile(filepath.Join(dir, "dist/Hello.app/Contents/MacOS/Hello"))
	if len(bin) < 4 || string(bin[:4]) != "\xca\xfe\xba\xbe" {
		t.Error("bundle executable is not a universal binary")
	}
	// Unchanged inputs: the packaging steps are cached.
	ai := filepath.Join(dir, "dist/Hello-1.0-x86_64.AppImage")
	before, _ := os.Stat(ai)
	run()
	after, _ := os.Stat(ai)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Error("AppImage rebuilt though nothing changed")
	}
}

func TestSignAndPublish(t *testing.T) {
	dir := t.TempDir()
	priv, err := minisign.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keyText, err := priv.Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "key/secret.key"), string(keyText))
	writeFile(t, filepath.Join(dir, "dist/a.txt"), "aaa")
	writeFile(t, filepath.Join(dir, "dist/b.txt"), "bbb")

	srv := newFakeForgejo(t)
	defer srv.Close()
	srv.assets["a.txt"] = 7 // an older upload to replace

	b, _ := newTest(t, dir, "publish")
	files := b.Step("files", nil).Outputs("dist/a.txt", "dist/b.txt")
	sig := b.Sign("sign", &SignOptions{KeyFile: "key/secret.key"}, files)
	sums := b.Checksums("sums", files, sig)
	b.Publish("publish", &ForgejoRelease{
		Server: srv.URL, Repo: "me/app", Tag: "v1.0", Notes: "first", Token: "tok",
	}, files, sig, sums)
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.txt", "b.txt"} {
		data, _ := os.ReadFile(filepath.Join(dir, "dist", n))
		s, err := os.ReadFile(filepath.Join(dir, "dist", n+".minisig"))
		if err != nil {
			t.Fatal(err)
		}
		comment, err := priv.Public().Verify(data, s)
		if err != nil || comment != "file:"+n {
			t.Errorf("%s: verify %q %v", n, comment, err)
		}
	}
	sumsFile, _ := os.ReadFile(filepath.Join(dir, "dist/SHA256SUMS"))
	if !strings.Contains(string(sumsFile), "  a.txt.minisig\n") {
		t.Errorf("SHA256SUMS lacks the signatures:\n%s", sumsFile)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.created["tag_name"] != "v1.0" || srv.created["body"] != "first" {
		t.Errorf("created %v", srv.created)
	}
	if srv.deleted != 7 {
		t.Errorf("old asset not deleted (%d)", srv.deleted)
	}
	want := []string{"SHA256SUMS", "a.txt", "a.txt.minisig", "b.txt", "b.txt.minisig"}
	sort.Strings(srv.uploaded)
	if strings.Join(srv.uploaded, ",") != strings.Join(want, ",") {
		t.Errorf("uploaded %v", srv.uploaded)
	}
	if srv.contents["a.txt"] != "aaa" {
		t.Errorf("a.txt uploaded as %q", srv.contents["a.txt"])
	}
}

func TestPublishErrors(t *testing.T) {
	dir := t.TempDir()
	srv := newFakeForgejo(t)
	defer srv.Close()
	b, _ := newTest(t, dir, "p")
	b.Publish("p", &ForgejoRelease{Server: srv.URL, Repo: "me/app", Tag: "v1", Token: "wrong"})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("bad token: %v", err)
	}
	b, _ = newTest(t, dir, "p")
	b.Publish("p", &ForgejoRelease{Server: srv.URL, Repo: "me/app", Tag: "v1"})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "no token") {
		t.Fatalf("no token: %v", err)
	}
}

// fakeForgejo implements the release endpoints of the Gitea/Forgejo
// API (/api/v1/repos/{owner}/{repo}/releases...) as documented at
// https://codeberg.org/api/swagger.
type fakeForgejo struct {
	*httptest.Server
	mu       sync.Mutex
	exists   bool
	assets   map[string]int64
	created  map[string]any
	deleted  int64
	uploaded []string
	contents map[string]string
}

func newFakeForgejo(t *testing.T) *fakeForgejo {
	f := &fakeForgejo{assets: map[string]int64{}, contents: map[string]string{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "token tok" {
			http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		const base = "/api/v1/repos/me/app/releases"
		release := func() {
			var as []map[string]any
			for n, id := range f.assets {
				as = append(as, map[string]any{"id": id, "name": n})
			}
			json.NewEncoder(w).Encode(map[string]any{"id": 42, "assets": as})
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == base+"/tags/v1.0":
			if !f.exists {
				http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
				return
			}
			release()
		case r.Method == http.MethodPost && r.URL.Path == base:
			json.NewDecoder(r.Body).Decode(&f.created)
			f.exists = true
			w.WriteHeader(http.StatusCreated)
			release()
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, base+"/42/assets/"):
			f.deleted = 7
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == base+"/42/assets":
			_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mr := multipart.NewReader(r.Body, params["boundary"])
			part, err := mr.NextPart()
			if err != nil || part.FormName() != "attachment" {
				http.Error(w, "no attachment", http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(part)
			name := r.URL.Query().Get("name")
			f.uploaded = append(f.uploaded, name)
			f.contents[name] = string(data)
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":1}`)
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusTeapot)
		}
	}))
	return f
}

func TestAppPreset(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	testutil.NeedSymlinks(t) // the AppDir has some
	dir := module(t)
	os.MkdirAll(filepath.Join(dir, "runtimes"), 0o755)
	fakeRuntime(t, filepath.Join(dir, "runtimes"), "runtime-x86_64")
	fakeRuntime(t, filepath.Join(dir, "runtimes"), "runtime-aarch64")
	priv, _ := minisign.GenerateKey(nil)
	keyText, _ := priv.Marshal(nil)
	writeFile(t, filepath.Join(dir, "secret.key"), string(keyText))
	srv := newFakeForgejo(t)
	defer srv.Close()

	drawn := 0
	var mu sync.Mutex
	b, _ := newTest(t, dir, "-Dversion=1.0", "-Dappimage-runtimes=runtimes", "-Dsign-key=secret.key", "package", "release")
	st := b.App(&AppSpec{
		App:  pack.App{ID: "com.example.Hello", Name: "Hello World", Summary: "says hello"},
		Main: "./cmd/hello",
		Icon: func(size int) image.Image {
			mu.Lock()
			drawn++
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, size, size))
		},
		Files:   []string{"README"},
		Release: &ForgejoRelease{Server: srv.URL, Repo: "me/app", Token: "tok"},
	})
	if st.Sign == nil || st.Release == nil || st.Icons == nil {
		t.Fatal("missing steps")
	}
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if drawn != len(iconSizes) {
		t.Errorf("icon drawn %d times", drawn)
	}
	for _, p := range []string{
		"dist/Hello World.app/Contents/MacOS/Hello World", "dist/Hello World-1.0-x86_64.AppImage",
		"dist/flatpak/com.example.Hello.json", "dist/helloworld-1.0-windows-amd64.zip",
		"dist/bin/linux-arm64/helloworld", "dist/SHA256SUMS",
	} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Error(err)
		}
	}
	// The Windows program carries the drawn icon and App's details.
	winExe, err := os.ReadFile(filepath.Join(dir, "dist/bin/windows-amd64/helloworld.exe"))
	if err != nil {
		t.Fatal(err)
	}
	winresCheck(t, winExe, true, &WinResources{Version: "1.0", ProductName: "Hello World", OriginalFilename: "helloworld.exe"}, winIconSizes)
	srv.mu.Lock()
	sort.Strings(srv.uploaded)
	got := strings.Join(srv.uploaded, " ")
	tag := srv.created["tag_name"]
	srv.mu.Unlock()
	for _, want := range []string{"Hello World-1.0-aarch64.AppImage.minisig", "SHA256SUMS", "SHA256SUMS.minisig", "helloworld-1.0-darwin-arm64.tar.gz"} {
		if !strings.Contains(got, want) {
			t.Errorf("not uploaded: %s (got %s)", want, got)
		}
	}
	if tag != "v1.0" {
		t.Errorf("tag %v", tag)
	}

	// The default steps build for this machine into dist.
	b, _ = newTest(t, dir)
	b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello World"}, Main: "./cmd/hello"})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", Host().ExeName("helloworld"))); err != nil {
		t.Error(err)
	}
}
