package pack

import (
	"bytes"
	"debug/macho"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"git.radon.win/radon/radlib-go/v2/encoding/plist"
	"git.radon.win/radon/radlib-go/v2/sys/assoc"
)

func pngOf(t *testing.T, size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	img.Set(0, 0, color.White)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// buildDarwin cross-compiles a tiny program for darwin/arch.
func buildDarwin(t *testing.T, dir, arch string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds Go programs")
	}
	src := filepath.Join(dir, "main.go")
	os.WriteFile(src, []byte("package main\nfunc main() { println(\"hi\") }\n"), 0o644)
	out := filepath.Join(dir, "hello-"+arch)
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", out, src)
	cmd.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+arch, "CGO_ENABLED=0", "GO111MODULE=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}
	return out
}

func TestUniversal(t *testing.T) {
	dir := t.TempDir()
	a, b := buildDarwin(t, dir, "amd64"), buildDarwin(t, dir, "arm64")
	out := filepath.Join(dir, "hello")
	if err := Universal(out, a, b); err != nil {
		t.Fatal(err)
	}
	f, err := macho.OpenFat(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if len(f.Arches) != 2 || f.Arches[0].Cpu != macho.CpuAmd64 || f.Arches[1].Cpu != macho.CpuArm64 {
		t.Fatalf("arches %+v", f.Arches)
	}
	for _, ar := range f.Arches {
		if ar.Offset%(1<<ar.Align) != 0 {
			t.Errorf("%v slice misaligned", ar.Cpu)
		}
		if ar.Symtab == nil {
			t.Errorf("%v slice has no symbols", ar.Cpu)
		}
	}
	if err := Universal(out, a, a); err == nil {
		t.Error("duplicate architecture accepted")
	}
}

func TestICNS(t *testing.T) {
	b, err := ICNS(pngOf(t, 16), pngOf(t, 32), pngOf(t, 512))
	if err != nil {
		t.Fatal(err)
	}
	if string(b[:4]) != "icns" || int(be32(b[4:])) != len(b) {
		t.Fatal("bad header")
	}
	var types []string
	for off := 8; off < len(b); {
		n := int(be32(b[off+4:]))
		types = append(types, string(b[off:off+4]))
		if _, err := png.DecodeConfig(bytes.NewReader(b[off+8 : off+n])); err != nil {
			t.Fatal(err)
		}
		off += n
	}
	want := []string{"icp4", "icp5", "ic11", "ic09", "ic14"}
	if len(types) != len(want) {
		t.Fatalf("types %v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("types %v", types)
		}
	}
	if _, err := ICNS(pngOf(t, 100)); err == nil {
		t.Error("odd size accepted")
	}
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func TestBundle(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "notes")
	os.WriteFile(exe, []byte("binary"), 0o755)
	icon := filepath.Join(dir, "icon.png")
	os.WriteFile(icon, pngOf(t, 256), 0o644)
	readme := filepath.Join(dir, "README")
	os.WriteFile(readme, []byte("hi"), 0o644)
	app := &App{
		ID: "org.example.Notes", Name: "Notes", Version: "1.2.0", Executable: exe,
		Icons: []string{icon}, Agent: true, Copyright: "© 2026",
		Types: assoc.Types{
			Schemes: []string{"notes"},
			Files: []assoc.FileType{
				{MIME: "text/markdown", Patterns: []string{"*.md"}, UTI: "net.daringfireball.markdown", Description: "Markdown"},
				{MIME: "application/x-notes", Patterns: []string{"*.note"}, UTI: "org.example.note", Description: "Note"},
				{MIME: "image/png", UTI: "public.png"},
			},
		},
		Resources: map[string]string{"docs/README": readme},
		Plist:     map[string]any{"NSMicrophoneUsageDescription": "Voice notes"},
	}
	out := filepath.Join(dir, "dist")
	os.Mkdir(out, 0o755)
	for range 2 { // a second run replaces the first
		p, err := app.Bundle(out)
		if err != nil {
			t.Fatal(err)
		}
		if p != filepath.Join(out, "Notes.app") {
			t.Fatal(p)
		}
	}
	c := filepath.Join(out, "Notes.app", "Contents")
	for _, f := range []string{"MacOS/notes", "Resources/AppIcon.icns", "Resources/docs/README", "PkgInfo"} {
		if _, err := os.Stat(filepath.Join(c, f)); err != nil {
			t.Error(err)
		}
	}
	// Windows files have no executable bit (#185): Bundle documents that.
	if st, _ := os.Stat(filepath.Join(c, "MacOS/notes")); runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Error("executable not executable")
	}
	raw, _ := os.ReadFile(filepath.Join(c, "Info.plist"))
	var info map[string]any
	if _, err := plist.Unmarshal(raw, &info); err != nil {
		t.Fatal(err)
	}
	if info["CFBundleIdentifier"] != "org.example.Notes" || info["CFBundleExecutable"] != "notes" ||
		info["CFBundleVersion"] != "1.2.0" || info["LSUIElement"] != true || info["CFBundleIconFile"] != "AppIcon" ||
		info["NSMicrophoneUsageDescription"] != "Voice notes" {
		t.Errorf("info %v", info)
	}
	if ex, _ := info["UTExportedTypeDeclarations"].([]any); len(ex) != 1 {
		t.Errorf("exported types %v", info["UTExportedTypeDeclarations"])
	}
	if im, _ := info["UTImportedTypeDeclarations"].([]any); len(im) != 1 {
		t.Errorf("imported types %v", info["UTImportedTypeDeclarations"])
	}
	if docs, _ := info["CFBundleDocumentTypes"].([]any); len(docs) != 3 {
		t.Errorf("document types %v", docs)
	}
	if ents, _ := os.ReadDir(out); len(ents) != 1 {
		t.Errorf("leftovers %v", ents)
	}
	// Python's plistlib reads it too.
	// (Skipped when Python is missing or is the Windows Store alias that
	// exists but does not run.)
	if py, err := exec.LookPath("python3"); err == nil && exec.Command(py, "-I", "-c", "import plistlib").Run() == nil {
		cmd := exec.Command(py, "-c", "import plistlib,sys; d=plistlib.load(open(sys.argv[1],'rb')); assert d['CFBundleURLTypes'][0]['CFBundleURLSchemes']==['notes']", filepath.Join(c, "Info.plist"))
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("plistlib: %v %s", err, b)
		}
	}
	if _, err := (&App{ID: "x", Name: "a/b", Executable: exe}).Bundle(out); err == nil {
		t.Error("slash in name accepted")
	}
}
