package extract

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fuzzEntries turns a spec into archive entries. Each line is a type
// letter (f file, d directory, s symlink, h hard link) followed by a name
// and, for links, "|" and the target.
func fuzzEntries(spec string) []entry {
	var es []entry
	for _, line := range strings.Split(spec, "\n") {
		if line == "" || len(es) == 32 {
			continue
		}
		name, link, _ := strings.Cut(line[1:], "|")
		e := entry{name: name, link: link, body: "x"}
		switch line[0] {
		case 'd':
			e.typ = tar.TypeDir
		case 's':
			e.typ = tar.TypeSymlink
		case 'h':
			e.typ = tar.TypeLink
		default:
			e.typ, e.body = tar.TypeReg, link
		}
		es = append(es, e)
	}
	return es
}

func fuzzTar(es []entry) ([]byte, bool) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typ, Linkname: e.link, Format: tar.FormatPAX}
		if e.typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if w.WriteHeader(h) != nil {
			return nil, false
		}
		w.Write([]byte(e.body)[:h.Size])
	}
	return buf.Bytes(), w.Close() == nil
}

func fuzzZip(es []entry) ([]byte, bool) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range es {
		h := &zip.FileHeader{Name: e.name, Method: zip.Store}
		body := e.body
		switch e.typ {
		case tar.TypeDir:
			h.SetMode(fs.ModeDir | 0o755)
			body = ""
		case tar.TypeSymlink, tar.TypeLink:
			h.SetMode(fs.ModeSymlink | 0o777)
			body = e.link
		default:
			h.SetMode(0o644)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			return nil, false
		}
		f.Write([]byte(body))
	}
	return buf.Bytes(), w.Close() == nil
}

const (
	fuzzMaxBytes = 1 << 16
	fuzzMaxFiles = 64
)

// fuzzSetup returns a parent directory holding a sentinel file and an
// empty sentinel directory, and the destination path inside it.
func fuzzSetup(t *testing.T) (parent, dst string) {
	parent = t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "sentinel"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(parent, "outside"), 0o755); err != nil {
		t.Fatal(err)
	}
	return parent, filepath.Join(parent, "dst")
}

func within(dst, p string) bool {
	rel, err := filepath.Rel(dst, p)
	return err == nil && filepath.IsLocal(rel) || rel == "."
}

// checkContained fails if anything outside dst changed, if a symlink
// under dst leads outside it, or if the limits were exceeded.
func checkContained(t *testing.T, parent, dst string) {
	t.Helper()
	ents, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if n := e.Name(); n != "sentinel" && n != "outside" && n != "dst" {
			t.Fatalf("wrote %q outside the destination", n)
		}
	}
	if b, err := os.ReadFile(filepath.Join(parent, "sentinel")); err != nil || string(b) != "keep" {
		t.Fatalf("sentinel changed: %q %v", b, err)
	}
	if ents, err := os.ReadDir(filepath.Join(parent, "outside")); err != nil || len(ents) != 0 {
		t.Fatalf("wrote into the sentinel directory: %v %v", ents, err)
	}
	realDst, err := filepath.EvalSymlinks(dst)
	if err != nil {
		return // nothing extracted
	}
	var total int64
	files := 0
	filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dst {
			return nil
		}
		files++
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.IsAbs(target) || !within(dst, filepath.Join(filepath.Dir(p), target)) {
				t.Fatalf("symlink %s -> %s leaves the destination", p, target)
			}
			if r, err := filepath.EvalSymlinks(p); err == nil && !within(realDst, r) {
				t.Fatalf("symlink %s resolves to %s, outside", p, r)
			}
			return nil
		}
		if d.Type().IsRegular() {
			info, _ := d.Info()
			total += info.Size()
		}
		return nil
	})
	if total > fuzzMaxBytes || files > fuzzMaxFiles {
		t.Fatalf("limits exceeded: %d bytes, %d entries", total, files)
	}
}

var fuzzSpecs = []string{
	"ddir/\nfdir/a.txt|alpha\nfb.txt|beta\nhdir/hard|dir/a.txt\nsdir/sym|a.txt",
	"f../evil|x", "f/etc/evil|x", "fa/../../evil|x",
	"slink|../../etc", "slink|/etc", "sd|.\nsd/e|..",
	"sout|../\nfout/evil|x", "hh|../outside",
	"sa/b/s|../..\nse|a/b/s/..",
	"sl|.\nfl/l/l/x|y", "sx|y\nsy|x\nfx/z|1",
	"sup|..\nfup/outside/evil|x", "fa\\..\\..\\evil|x", "sw|..\\outside",
	"dd\nsd/l|..\nfd/l/sentinel|x",
}

// FuzzTar builds tar archives from entry specs (names with "..",
// absolute paths, backslashes, symlink and hard link chains) and
// extracts them with symlinks enabled. Whatever the archive holds,
// nothing outside the destination may change and no symlink inside may
// lead out.
func FuzzTar(f *testing.F) {
	for _, s := range fuzzSpecs {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, spec string, overwrite bool) {
		b, ok := fuzzTar(fuzzEntries(spec))
		if !ok {
			return
		}
		parent, dst := fuzzSetup(t)
		Reader(dst, bytes.NewReader(b), "x.tar", &Options{Symlinks: true, Overwrite: overwrite, MaxBytes: fuzzMaxBytes, MaxFiles: fuzzMaxFiles})
		checkContained(t, parent, dst)
	})
}

// FuzzZip is FuzzTar for ZIP archives, where symlinks are entries whose
// mode has ModeSymlink and whose content is the target.
func FuzzZip(f *testing.F) {
	for _, s := range fuzzSpecs {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, spec string, overwrite bool) {
		b, ok := fuzzZip(fuzzEntries(spec))
		if !ok {
			return
		}
		parent, dst := fuzzSetup(t)
		src := filepath.Join(t.TempDir(), "a.zip")
		if err := os.WriteFile(src, b, 0o644); err != nil {
			t.Fatal(err)
		}
		File(dst, src, &Options{Symlinks: true, Overwrite: overwrite, MaxBytes: fuzzMaxBytes, MaxFiles: fuzzMaxFiles})
		checkContained(t, parent, dst)
	})
}

// FuzzFile extracts arbitrary bytes as a file of each detected format
// (ZIP, 7z, tar and the compressed forms), with limits. Declared sizes
// and decompression bombs must not get past MaxBytes, and nothing may be
// written outside the destination.
func FuzzFile(f *testing.F) {
	for _, s := range fuzzSpecs[:4] {
		if b, ok := fuzzZip(fuzzEntries(s)); ok {
			f.Add(b)
		}
		if b, ok := fuzzTar(fuzzEntries(s)); ok {
			f.Add(b)
		}
	}
	if b, err := os.ReadFile("../sevenzip/testdata/aes-header.7z"); err == nil {
		f.Add(b)
	}
	var bomb bytes.Buffer
	w := zip.NewWriter(&bomb)
	fw, _ := w.Create("bomb")
	fw.Write(make([]byte, 1<<20))
	w.Close()
	f.Add(bomb.Bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		parent, dst := fuzzSetup(t)
		src := filepath.Join(t.TempDir(), "in")
		if err := os.WriteFile(src, b, 0o644); err != nil {
			t.Fatal(err)
		}
		File(dst, src, &Options{Symlinks: true, MaxBytes: fuzzMaxBytes, MaxFiles: fuzzMaxFiles, Password: "Secret1"})
		checkContained(t, parent, dst)
	})
}
