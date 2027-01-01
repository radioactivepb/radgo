package build

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// fakeRuntime (copied from app/pack/linux_test.go) writes a minimal ELF64 file shaped like the AppImage
// runtime: the "AI\x02" magic and an .upd_info section, with the section
// header table at the end.
func fakeRuntime(t *testing.T, dir, name string) string {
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
	p := filepath.Join(dir, name)
	os.WriteFile(p, f.Bytes(), 0o644)
	return p
}

// AppImageFromDir makes an image of a folder that a step filled, with
// the checksums and .zsync of any other (#730).
func TestAppImageFromDirStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an AppDir from elsewhere cannot be packed on Windows")
	}
	dir := t.TempDir()
	fakeRuntime(t, dir, "runtime-aarch64")
	b, out := newTest(t, dir, "-Dversion=2.0", "sums")
	fill := b.Step("deploy", func(ctx context.Context, r *Run) error {
		root := r.Path("Pad.AppDir")
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}
		for name, data := range map[string]string{
			"AppRun":      "#!/bin/sh\n",
			"pad.desktop": "[Desktop Entry]\nType=Application\nName=Pad\nExec=pad\nIcon=pad\n",
			"pad.svg":     "<svg/>",
		} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o755); err != nil {
				return err
			}
		}
		return nil
	})
	img := b.AppImageFromDir("appimage", "Pad.AppDir", &pack.App{Name: "Pad Web"}, &AppImageFromDirOptions{
		Arch: "arm64", RuntimeDir: ".", UpdateInfo: "zsync|https://example.org/pad.zsync",
	}).DependOn(fill)
	b.Checksums("sums", nil, img)
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, f := range []string{"dist/Pad-Web-2.0-aarch64.AppImage", "dist/Pad-Web-2.0-aarch64.AppImage.zsync"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	sums, err := os.ReadFile(filepath.Join(dir, "dist/SHA256SUMS"))
	if err != nil || !strings.Contains(string(sums), "Pad-Web-2.0-aarch64.AppImage\n") {
		t.Errorf("SHA256SUMS: %s %v", sums, err)
	}
}
