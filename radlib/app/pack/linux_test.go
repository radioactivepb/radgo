package pack

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

func linuxApp(t *testing.T, dir, exe string) *App {
	var icons []string
	for _, n := range []int{48, 256, 512} {
		p := filepath.Join(dir, "icon"+strconv.Itoa(n)+".png")
		os.WriteFile(p, pngOf(t, n), 0o644)
		icons = append(icons, p)
	}
	return &App{
		ID: "org.example.Notes", Name: "Notes", Version: "1.2.0", Executable: exe,
		Icons:       icons,
		Summary:     "Write and organize Markdown notes",
		Description: "Notes keeps your Markdown notes in plain files.\n\nIt has a live preview & full-text search.",
		Categories:  []string{"Office", "TextEditor"},
		Homepage:    "https://example.org/notes",
		BugTracker:  "https://example.org/notes/issues",
		License:     "MIT",
		Developer:   "Example Org",
		Screenshots: []string{"https://example.org/notes/shot.png"},
		ReleaseDate: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		Types: assoc.Types{
			Schemes: []string{"notes"},
			Files: []assoc.FileType{
				{MIME: "text/markdown", Patterns: []string{"*.md"}},
				{MIME: "application/x-notes-board", Patterns: []string{"*.board"}, Description: "Notes board"},
			},
		},
	}
}

func TestAppDir(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "notes")
	os.WriteFile(exe, []byte("#!/bin/sh\necho hi\n"), 0o755)
	app := linuxApp(t, dir, exe)
	root, err := app.AppDir(dir, "")
	if err != nil {
		testutil.SkipIfSymlinkPrivilege(t, err)
		t.Fatal(err)
	}
	for _, f := range []string{"AppRun", "org.example.Notes.desktop", "org.example.Notes.png", ".DirIcon",
		"usr/bin/notes", "usr/share/metainfo/org.example.Notes.metainfo.xml",
		"usr/share/icons/hicolor/512x512/apps/org.example.Notes.png", "usr/share/mime/packages/org.example.Notes.xml"} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Error(err)
		}
	}
	if l, _ := os.Readlink(filepath.Join(root, "org.example.Notes.png")); !strings.Contains(l, "256x256") {
		t.Errorf("root icon %s", l)
	}
	desk := filepath.Join(root, "usr/share/applications/org.example.Notes.desktop")
	b, _ := os.ReadFile(desk)
	for _, want := range []string{"Exec=notes %U", "x-scheme-handler/notes;", "text/markdown;", "Icon=org.example.Notes", "Categories=Office;TextEditor;"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("desktop entry lacks %q:\n%s", want, b)
		}
	}
	if v, err := exec.LookPath("desktop-file-validate"); err == nil {
		if out, err := exec.Command(v, desk).CombinedOutput(); err != nil || bytes.Contains(out, []byte("error:")) {
			t.Errorf("desktop-file-validate: %v %s", err, out)
		}
	}
	if as, err := exec.LookPath("appstreamcli"); err == nil {
		mi := filepath.Join(root, "usr/share/metainfo/org.example.Notes.metainfo.xml")
		if out, err := exec.Command(as, "validate", "--no-net", "--explain", mi).CombinedOutput(); err != nil {
			t.Errorf("appstreamcli: %v\n%s", err, out)
		}
	}
}

// fakeRuntime writes a minimal ELF64 file shaped like the AppImage
// runtime: the "AI\x02" magic and an .upd_info section, with the section
// header table at the end.
func fakeRuntime(t testing.TB, dir string) string {
	le := binary.LittleEndian
	upd := make([]byte, 512)
	shstr := []byte("\x00.upd_info\x00.shstrtab\x00")
	hdr := make([]byte, 64)
	copy(hdr, "\x7fELF\x02\x01\x01\x00AI\x02")
	le.PutUint16(hdr[16:], 2)    // ET_EXEC
	le.PutUint16(hdr[18:], 0x3e) // x86-64
	le.PutUint32(hdr[20:], 1)
	shoff := 64 + len(upd) + len(shstr)
	le.PutUint64(hdr[0x28:], uint64(shoff))
	le.PutUint16(hdr[0x34:], 64) // ehsize
	le.PutUint16(hdr[0x3a:], 64) // shentsize
	le.PutUint16(hdr[0x3c:], 3)  // shnum
	le.PutUint16(hdr[0x3e:], 2)  // shstrndx
	sh := func(name, typ uint32, off, size int) []byte {
		b := make([]byte, 64)
		le.PutUint32(b[0:], name)
		le.PutUint32(b[4:], typ)
		le.PutUint64(b[24:], uint64(off))
		le.PutUint64(b[32:], uint64(size))
		le.PutUint64(b[48:], 1)
		return b
	}
	var f bytes.Buffer
	f.Write(hdr)
	f.Write(upd)
	f.Write(shstr)
	f.Write(make([]byte, 64))
	f.Write(sh(1, uint32(elf.SHT_PROGBITS), 64, len(upd)))
	f.Write(sh(11, uint32(elf.SHT_STRTAB), 64+len(upd), len(shstr)))
	p := filepath.Join(dir, "runtime")
	os.WriteFile(p, f.Bytes(), 0o644)
	return p
}

func TestAppImageLayout(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "notes")
	os.WriteFile(exe, []byte("binary"), 0o755)
	rt := fakeRuntime(t, dir)
	rtSize, _ := os.Stat(rt)
	app := linuxApp(t, dir, exe)
	out := filepath.Join(dir, "Notes.AppImage")
	upd := "gh-releases-zsync|example|notes|latest|Notes-*x86_64.AppImage.zsync"
	if err := app.AppImage(out, &AppImageOptions{Runtime: rt, UpdateInfo: upd}); err != nil {
		testutil.SkipIfSymlinkPrivilege(t, err)
		t.Fatal(err)
	}
	f, err := elf.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := f.Section(".upd_info").Data()
	f.Close()
	if got := string(bytes.TrimRight(data, "\x00")); got != upd {
		t.Errorf("update info %q", got)
	}
	// Windows files have no executable bit (#185); the modes that matter,
	// those inside the image, are checked by TestAppDirFSModes.
	if st, _ := os.Stat(out); runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
		t.Error("AppImage not executable")
	}
	us, err := exec.LookPath("unsquashfs")
	if err != nil {
		t.Skip("unsquashfs not installed")
	}
	// 4.6 exits with status 1 after printing its version.
	if b, err := exec.Command(us, "-version").CombinedOutput(); err != nil && !bytes.Contains(b, []byte("unsquashfs version")) {
		t.Skipf("unsquashfs does not run: %v", err)
	}
	x := filepath.Join(dir, "x")
	if b, err := exec.Command(us, "-no-progress", "-d", x, "-o", strconv.FormatInt(rtSize.Size(), 10), out).CombinedOutput(); err != nil {
		t.Fatalf("unsquashfs: %v\n%s", err, b)
	}
	st, err := os.Lstat(filepath.Join(x, "AppRun"))
	if err != nil || !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Errorf("AppRun is %v, %v", st, err)
	}
	if b, _ := os.ReadFile(filepath.Join(x, "usr/bin/notes")); string(b) != "binary" {
		t.Error("program missing")
	}
	if err := app.AppImage(out, &AppImageOptions{Runtime: rt, UpdateInfo: strings.Repeat("x", 600)}); err == nil {
		t.Error("oversized update info accepted")
	}
	if err := app.AppImage(out, &AppImageOptions{Runtime: exe}); err == nil {
		t.Error("non-runtime accepted")
	}
}

// TestAppImageRun builds an AppImage with the real runtime and runs it.
// It is skipped unless APPIMAGE_RUNTIME names a runtime file (from
// https://github.com/AppImage/type2-runtime/releases) for this machine.
func TestAppImageRun(t *testing.T) {
	rt := os.Getenv("APPIMAGE_RUNTIME")
	if rt == "" || testing.Short() {
		t.Skip("set APPIMAGE_RUNTIME to the AppImage type 2 runtime")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	os.WriteFile(src, []byte("package main\nimport (\"fmt\"; \"os\")\nfunc main() { c, _ := os.ReadFile(\"/proc/self/comm\"); fmt.Printf(\"hello from %v %s\", os.Getenv(\"APPDIR\") != \"\", c) }\n"), 0o644)
	exe := filepath.Join(dir, "notes")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", exe, src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GO111MODULE=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	out := filepath.Join(dir, "Notes.AppImage")
	if err := linuxApp(t, dir, exe).AppImage(out, &AppImageOptions{Runtime: rt}); err != nil {
		t.Fatal(err)
	}
	run := exec.Command(out)
	run.Env = append(os.Environ(), "APPIMAGE_EXTRACT_AND_RUN=1", "TMPDIR="+dir)
	b, err := run.CombinedOutput()
	if err != nil || !strings.Contains(string(b), "hello from true notes\n") {
		t.Fatalf("run: %v %s", err, b)
	}
}

func TestFlatpak(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "notes")
	os.WriteFile(exe, []byte("bin"), 0o755)
	app := linuxApp(t, dir, exe)
	out := filepath.Join(dir, "flatpak")
	p, err := app.Flatpak(out, &FlatpakOptions{Permissions: append(FlatpakPermissions[:len(FlatpakPermissions):len(FlatpakPermissions)], "--share=network")})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	b, _ := os.ReadFile(p)
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["app-id"] != "org.example.Notes" || m["command"] != "notes" || m["sdk"] != "org.freedesktop.Sdk" {
		t.Errorf("manifest %v", m)
	}
	if fa := m["finish-args"].([]any); fa[len(fa)-1] != "--share=network" {
		t.Errorf("finish-args %v", fa)
	}
	for _, f := range []string{"bin/notes", "share/applications/org.example.Notes.desktop", "share/icons/hicolor/48x48/apps/org.example.Notes.png"} {
		if _, err := os.Stat(filepath.Join(out, "app", f)); err != nil {
			t.Error(err)
		}
	}
}

func TestMetainfoOptional(t *testing.T) {
	a := &App{ID: "org.example.Bare", Name: "Bare", Executable: "bare"}
	m := string(a.Metainfo("bare"))
	for _, tag := range []string{"<screenshots", "<releases", "<url", "<developer", "<project_license"} {
		if strings.Contains(m, tag) {
			t.Errorf("empty %s written:\n%s", tag, m)
		}
	}
	a.Screenshots = []string{"https://example.org/a.png", "https://example.org/b.png"}
	m = string(a.Metainfo("bare"))
	if !strings.Contains(m, `<screenshot type="default">`) || strings.Count(m, "<screenshot") != 3 {
		t.Errorf("screenshots:\n%s", m)
	}
}

// TestDesktopEntryPercent checks that a percent sign in the installed
// path is not read as a field code when the entry is launched.
func TestDesktopEntryPercent(t *testing.T) {
	a := &App{ID: "org.example.Notes", Name: "Notes", Types: assoc.Types{Schemes: []string{"notes"}}}
	e := a.DesktopEntry("/opt/50%f off/notes")
	f, _ := desktopentry.ParseBytes(e.File().Bytes())
	got, err := desktopentry.Expand(f.Entry().Exec, []string{"notes:x"}, "", "", "")
	if want := []string{"/opt/50%f off/notes", "notes:x"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("Exec %q expands to %q, %v; want %q", e.Exec, got, err, want)
	}
}

// TestRuntimeBadSection checks that a runtime whose .upd_info section
// lies outside the file is refused, not a panic.
func TestRuntimeBadSection(t *testing.T) {
	dir := t.TempDir()
	rt := fakeRuntime(t, dir)
	b, _ := os.ReadFile(rt)
	shoff := binary.LittleEndian.Uint64(b[0x28:])
	for _, off := range []uint64{1 << 40, uint64(len(b)) - 8, 1<<64 - 16} {
		binary.LittleEndian.PutUint64(b[shoff+64+24:], off)
		os.WriteFile(rt, b, 0o644)
		if _, err := runtimeBytes(rt, "update"); err == nil {
			t.Errorf(".upd_info at %#x accepted", off)
		}
	}
}

// TestCheckNames checks that IDs and names that would put files outside
// the package (or are not reverse-DNS IDs) are refused.
func TestCheckNames(t *testing.T) {
	for _, id := range []string{"../../evil", "org/example", `org\example`, "org..example", ".org.example", "org.example.", "org.exa mple", "org.ex\x00"} {
		a := &App{ID: id, Name: "Notes", Executable: "notes"}
		if err := a.check(); err == nil {
			t.Errorf("ID %q accepted", id)
		}
	}
	for _, name := range []string{`..\..\evil`, "a/b", "a\x00"} {
		a := &App{ID: "org.example.Notes", Name: name, Executable: "notes"}
		if err := a.check(); err == nil {
			t.Errorf("Name %q accepted", name)
		}
	}
	for _, id := range []string{"org.example.Notes", "org.example.my-app", "org.example.App_2", "com.example"} {
		a := &App{ID: id, Name: "My Notes", Executable: "notes"}
		if err := a.check(); err != nil {
			t.Errorf("ID %q: %v", id, err)
		}
	}
}

func TestActionCheck(t *testing.T) {
	app := func(actions ...DesktopAction) *App {
		return &App{ID: "org.example.Pad", Name: "Pad", Executable: "pad", Actions: actions}
	}
	if err := app(DesktopAction{ID: "new-window", Name: "New Window"}).check(); err != nil {
		t.Error(err)
	}
	for _, a := range [][]DesktopAction{
		{{Name: "x"}}, {{ID: "bad id", Name: "x"}}, {{ID: "x;y", Name: "x"}}, {{ID: "x"}},
		{{ID: "x", Name: "x"}, {ID: "x", Name: "y"}},
	} {
		if app(a...).check() == nil {
			t.Errorf("%+v: no error", a)
		}
	}
}

func TestFlatpakDefaultRuntime(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "pad")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := (&App{ID: "org.example.Pad", Name: "Pad", Executable: exe}).Flatpak(filepath.Join(dir, "out"), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"runtime": "org.freedesktop.Platform"`, `"runtime-version": "26.08"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("no %s in\n%s", want, data)
		}
	}
}

// The program runs under its own name, not as "AppRun" (#535), with its
// arguments, also when AppRun is started through a link.
func TestAppRunName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc and /bin/sh")
	}
	for _, name := range []string{"myapp", "it's $HOME"} {
		dir := t.TempDir()
		exe := filepath.Join(dir, name)
		// A script's process is named after its file, as a program's is.
		script := "#!/bin/sh\ncat /proc/$$/comm\nprintf '%s\\n' \"$@\"\n"
		if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		root, err := (&App{ID: "org.example.Pad", Name: "Pad", Executable: exe}).AppDir(filepath.Join(dir, "out"), "")
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link")
		if err := os.Symlink(filepath.Join(root, "AppRun"), link); err != nil {
			t.Fatal(err)
		}
		for _, run := range []string{filepath.Join(root, "AppRun"), link} {
			out, err := exec.Command(run, "a b", "$x").CombinedOutput()
			if errors.Is(err, fs.ErrPermission) {
				t.Skip("no program can be run from the temporary folder:", err)
			}
			if want := name + "\na b\n$x\n"; err != nil || string(out) != want {
				t.Errorf("%s: %q, %v; want %q", run, out, err, want)
			}
		}
	}
}

// An AppImage's desktop entry names the version, once, and the app's own
// value wins; a Flatpak's has no such key (#672).
func TestAppImageVersionKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an AppDir needs symbolic links")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "pad")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	keys := func(p string) []string {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for line := range strings.Lines(string(data)) {
			if strings.HasPrefix(line, "X-AppImage-Version=") {
				out = append(out, strings.TrimSpace(line))
			}
		}
		return out
	}
	for _, c := range []struct {
		version string
		own     map[string]string
		want    []string
	}{
		{"1.2.0", nil, []string{"X-AppImage-Version=1.2.0"}},
		{"1.2.0", map[string]string{"X-Other": "y"}, []string{"X-AppImage-Version=1.2.0"}},
		{"1.2.0", map[string]string{"X-AppImage-Version": "nightly"}, []string{"X-AppImage-Version=nightly"}},
		{"", nil, nil},
	} {
		a := &App{ID: "org.example.Pad", Name: "Pad", Executable: exe, Version: c.version, DesktopKeys: c.own}
		before := maps.Clone(c.own)
		root, err := a.AppDir(filepath.Join(dir, "appdir"), "")
		if err != nil {
			t.Fatal(err)
		}
		if got := keys(filepath.Join(root, "usr/share/applications/org.example.Pad.desktop")); !slices.Equal(got, c.want) {
			t.Errorf("version %q, keys %v: %q, want %q", c.version, c.own, got, c.want)
		}
		if !maps.Equal(a.DesktopKeys, before) {
			t.Errorf("DesktopKeys changed to %v", a.DesktopKeys)
		}
		if _, err := a.Flatpak(filepath.Join(dir, "flatpak"), nil); err != nil {
			t.Fatal(err)
		}
		// Only what the app set itself.
		got := keys(filepath.Join(dir, "flatpak/app/share/applications/org.example.Pad.desktop"))
		if _, own := c.own["X-AppImage-Version"]; own != (len(got) == 1) {
			t.Errorf("Flatpak, keys %v: %q", c.own, got)
		}
	}
}
