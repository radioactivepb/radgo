package build

import (
	"bytes"
	"context"
	"debug/pe"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/setuppack"
)

// innerZip finds the payload in a setup program for all users: where it
// is in b, and how long.
func innerZip(t *testing.T, b []byte) (start, size int) {
	t.Helper()
	// The first entry's name follows its 30 bytes of header.
	start = bytes.Index(b, []byte("setup.json")) - 30
	for start >= 0 && !bytes.HasPrefix(b[start:], []byte("PK\x03\x04")) {
		next := bytes.Index(b[start+31:], []byte("setup.json"))
		if next < 0 {
			start = -1
			break
		}
		start += 31 + next - 30
	}
	if start < 0 {
		t.Fatal("no payload in the program")
	}
	for end := start; ; end++ {
		n := bytes.Index(b[end:], []byte("PK\x05\x06"))
		if n < 0 || end+n+22 > len(b) {
			t.Fatal("the payload has no end")
		}
		end += n
		if size = end + 22 - start; b[end+20] == 0 && b[end+21] == 0 { // no comment
			if _, err := setuppack.OpenZip(bytes.NewReader(b[start:start+size]), int64(size)); err == nil {
				return start, size
			}
		}
	}
}

func TestWindowsInstallerAllUsers(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := radgoModule(t)
	writeFile(t, filepath.Join(dir, "assets/a.txt"), "a")
	var mu sync.Mutex
	var signed []string
	b, _ := newTest(t, dir, "-Dversion=1.0", "everyone")
	exe := b.Exe("hello", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64", "windows/arm64")})
	app := &pack.App{ID: "com.example.Hello", Name: "Hello World", Developer: "Example"}
	s := b.WindowsInstaller("everyone", exe, app, &WindowsInstallerOptions{AllUsers: true,
		Files: map[string]string{"data": "assets"},
		Sign: func(ctx context.Context, r *Run, file string) error {
			mu.Lock()
			signed = append(signed, filepath.Base(file))
			mu.Unlock()
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			_, err = f.WriteString("SIGNED")
			return errors.Join(err, f.Close())
		}})
	b.WindowsInstaller("mine", exe, app, nil) // the other kind beside it
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := s.OutputPaths()
	names := []string{"Hello-World-1.0-windows-amd64-setup-allusers.exe", "Hello-World-1.0-windows-arm64-setup-allusers.exe"}
	if len(out) != 2 || filepath.Base(out[0]) != names[0] || filepath.Base(out[1]) != names[1] {
		t.Fatalf("outputs %q", out)
	}
	// That each was signed before it was packed shows below.
	slices.Sort(signed)
	if want := []string{"Hello World.exe", "Hello World.exe", names[0], names[1], "uninstall.exe", "uninstall.exe"}; !slices.Equal(signed, want) {
		t.Errorf("signed %q, want %q", signed, want)
	}
	for i, p := range out {
		prog, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		machine := []uint16{pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_MACHINE_ARM64}[i]
		check := func(name string, prog []byte, level string) *pe.File {
			t.Helper()
			f, err := pe.NewFile(bytes.NewReader(prog))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if h, ok := f.OptionalHeader.(*pe.OptionalHeader64); !ok || f.Machine != machine || h.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
				t.Errorf("%s: not a GUI program for %#x", name, machine)
			}
			rsrc, err := f.Section(".rsrc").Data()
			if err != nil || !bytes.Contains(rsrc, []byte(`level="`+level+`"`)) || bytes.Count(rsrc, []byte("requestedExecutionLevel")) != 1 {
				t.Errorf("%s: its manifest does not say %s: %v", name, level, err)
			}
			if !bytes.HasSuffix(prog, []byte("SIGNED")) {
				t.Errorf("%s is not signed", name)
			}
			return f
		}
		f := check(names[i], prog, "requireAdministrator")
		// The payload is in a section: what Windows checks the signature of
		// and keeps mapped. Nothing behind the program is one.
		start, size := innerZip(t, prog)
		if !slices.ContainsFunc(f.Sections, func(s *pe.Section) bool {
			return start >= int(s.Offset) && start+size <= int(s.Offset+s.Size) && s.Name == ".rdata"
		}) {
			t.Error("the payload is not in read-only data of the program")
		}
		if _, err := setuppack.Open(bytes.NewReader(prog), int64(len(prog))); !errors.Is(err, setuppack.ErrNoPayload) {
			t.Errorf("a payload behind the program: %v", err)
		}
		payload, err := setuppack.OpenZip(bytes.NewReader(prog[start:start+size]), int64(size))
		if err != nil {
			t.Fatal(err)
		}
		if m := payload.Manifest; m.ID != app.ID || m.Name != app.Name || m.Version != "1.0" || m.Publisher != "Example" ||
			m.Program != "Hello World.exe" || m.Uninstaller != "uninstall.exe" {
			t.Errorf("manifest %+v", m)
		}
		if a, err := fs.ReadFile(payload.Files, "data/a.txt"); err != nil || string(a) != "a" {
			t.Errorf("data/a.txt: %q, %v", a, err)
		}
		un, err := fs.ReadFile(payload.Files, "uninstall.exe")
		if err != nil {
			t.Fatal(err)
		}
		check("uninstall.exe", un, "requireAdministrator")
		if hello, err := fs.ReadFile(payload.Files, "Hello World.exe"); err != nil || !bytes.HasSuffix(hello, []byte("SIGNED")) {
			t.Errorf("the packed program is not signed: %v", err)
		}
		if !bytes.Contains(un, []byte(app.ID)) || bytes.Contains(un, []byte("setup.json\x00")) {
			t.Error("uninstall.exe does not hold the program's ID")
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".build-cache", "setup*", "*", payloadName)); len(left) != 0 {
		t.Errorf("left: %q", left)
	}

	defer func() {
		if r, _ := recover().(string); !strings.Contains(r, "AppUninstalls") {
			t.Errorf("panic %q", r)
		}
	}()
	b.WindowsInstaller("both", exe, app, &WindowsInstallerOptions{AllUsers: true, AppUninstalls: true})
}
