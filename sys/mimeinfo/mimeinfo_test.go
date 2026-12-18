package mimeinfo

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session; the
// tests that use the package-level functions point XDG_DATA_HOME and
// XDG_DATA_DIRS at temporary folders.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// mimeinfoRule is one magic rule for mimeinfoMagic.
type mimeinfoRule struct {
	indent, start int
	value, mask   string
	word, rng     int
}

// mimeinfoSection is one magic section for mimeinfoMagic.
type mimeinfoSection struct {
	priority int
	mime     string
	rules    []mimeinfoRule
}

// mimeinfoMagic writes a magic file in the format update-mime-database
// does.
func mimeinfoMagic(secs ...mimeinfoSection) []byte {
	b := []byte(magicHeader)
	for _, s := range secs {
		b = append(b, '[')
		b = append(b, itoa(s.priority)...)
		b = append(b, ':')
		b = append(b, s.mime...)
		b = append(b, "]\n"...)
		for _, r := range s.rules {
			if r.indent > 0 {
				b = append(b, itoa(r.indent)...)
			}
			b = append(b, '>')
			b = append(b, itoa(r.start)...)
			b = append(b, '=')
			b = binary.BigEndian.AppendUint16(b, uint16(len(r.value)))
			b = append(b, r.value...)
			if r.mask != "" {
				b = append(b, '&')
				b = append(b, r.mask...)
			}
			if r.word > 0 {
				b = append(b, '~')
				b = append(b, itoa(r.word)...)
			}
			if r.rng > 0 {
				b = append(b, '+')
				b = append(b, itoa(r.rng)...)
			}
			b = append(b, '\n')
		}
	}
	return b
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}

// mimeinfoWrite writes files (name -> content) under dir.
func mimeinfoWrite(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const mimeinfoGoXML = `<?xml version="1.0" encoding="utf-8"?>
<mime-type xmlns="http://www.freedesktop.org/standards/shared-mime-info" type="text/x-go">
  <comment>Go source code</comment>
  <comment xml:lang="de">Go-Quelltext</comment>
  <comment xml:lang="pt_BR">Código-fonte Go</comment>
  <comment xml:lang="sr@latin">Go izvorni kod</comment>
  <sub-class-of type="text/plain"/>
  <glob pattern="*.go"/>
</mime-type>
`

// mimeinfoSystemDir writes a small database like the system's.
func mimeinfoSystemDir(t *testing.T) string {
	dir := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, dir, map[string]string{
		"globs2": "# comment\n" +
			"50:text/x-go:*.go\n" +
			"50:text/plain:*.txt\n" +
			"50:application/msword:*.doc\n" +
			"50:text/plain:*.doc\n" + // two types for one glob
			"50:application/gzip:*.gz\n" +
			"50:application/x-compressed-tar:*.tar.gz\n" +
			"50:text/x-makefile:makefile\n" +
			"50:text/x-makefile:GNUmakefile:cs\n" +
			"10:text/x-readme:readme*\n" +
			"50:text/x-c++src:*.C:cs\n" +
			"50:text/x-csrc:*.c\n" +
			"60:image/png:*.png\n" +
			"50:text/x-log:*.[!x]og\n" + // fnmatch class
			"garbage line\n" +
			"200:text/x-bad:*.bad\n",
		"magic": string(mimeinfoMagic(
			mimeinfoSection{80, "image/png", []mimeinfoRule{{value: "\x89PNG"}}},
			mimeinfoSection{60, "application/x-ole-storage", []mimeinfoRule{{value: "\xd0\xcf\x11\xe0"}}},
			mimeinfoSection{50, "application/x-shellscript", []mimeinfoRule{
				{value: "#!/bin/sh"},
				{start: 0, value: "#!", rng: 1},
				{indent: 1, start: 2, value: "/bin/bash", rng: 8},
			}},
			mimeinfoSection{50, "application/x-iso9660-image", []mimeinfoRule{{start: 32769, value: "CD001"}}},
			mimeinfoSection{40, "application/x-masked", []mimeinfoRule{{start: 4, value: "AB", mask: "\xff\xdf", rng: 8}}},
			mimeinfoSection{30, "application/x-word16", []mimeinfoRule{{value: "\x12\x34", word: 2}}},
		)),
		"aliases":       "application/x-pdf application/pdf\ntext/x-golang text/x-go\nbad\n",
		"subclasses":    "application/msword application/x-ole-storage\napplication/x-shellscript text/plain\ntext/x-go text/plain\na/loop1 a/loop2\na/loop2 a/loop1\n",
		"icons":         "application/pdf:x-office-pdf\nbad/../icon:../evil\n",
		"generic-icons": "text/x-go:text-x-script\napplication/x-shellscript:text-x-script\n",
		"text/x-go.xml": mimeinfoGoXML,
	})
	return dir
}

func mimeinfoOpen(t *testing.T, dirs ...string) *DB {
	t.Helper()
	db, err := Open(dirs)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db
}

func TestTypeOfGlobs(t *testing.T) {
	db := mimeinfoOpen(t, mimeinfoSystemDir(t))
	for _, c := range []struct{ name, want string }{
		{"main.go", "text/x-go"},
		{"/src/pkg/MAIN.GO", "text/x-go"},
		{"a.tar.gz", "application/x-compressed-tar"}, // longest pattern
		{"a.gz", "application/gzip"},
		{"Makefile", "text/x-makefile"},
		{"GNUmakefile", "text/x-makefile"},
		{"gnumakefile", "application/octet-stream"},
		{"README.md", "text/x-readme"},
		{"x.C", "text/x-c++src"},
		{"x.c", "text/x-csrc"},
		{"x.log", "text/x-log"},
		{"x.oog", "text/x-log"},
		{"x.xog", "application/octet-stream"},
		{"x.bad", "application/octet-stream"}, // weight 200 is ignored
		{"x.png", "image/png"},
		{"", "application/octet-stream"},
		{"dir/", "application/octet-stream"},
	} {
		if got := db.TypeOf(c.name, nil); got != c.want {
			t.Errorf("TypeOf(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTypeOfMagic(t *testing.T) {
	db := mimeinfoOpen(t, mimeinfoSystemDir(t))
	iso := make([]byte, 32769+5)
	copy(iso[32769:], "CD001")
	word := []byte{0x34, 0x12, 0, 0} // 0x1234 in the machine's order
	if !littleEndian {
		word = []byte{0x12, 0x34, 0, 0}
	}
	for _, c := range []struct {
		name string
		head []byte
		want string
	}{
		{"", []byte("\x89PNG\r\n"), "image/png"},
		{"photo.txt", []byte("\x89PNG\r\n"), "text/plain"}, // one glob wins
		{"", []byte("#!/bin/sh\necho"), "application/x-shellscript"},
		{"", []byte("#!/usr/bin/bash\n"), "application/x-shellscript"}, // nested, range
		{"", []byte("#!/usr/bin/env python\n"), "text/plain"},
		{"", iso, "application/x-iso9660-image"},
		{"", []byte("....Ab"), "application/x-masked"},
		{"", []byte("....ab"), "text/plain"},
		{"", []byte("......xxAb"), "application/x-masked"},
		{"", []byte("............AB"), "text/plain"}, // past the range
		{"", word, "application/x-word16"},
		{"", []byte("plain words\n"), "text/plain"},
		{"", []byte{0, 1, 2, 3}, "application/octet-stream"},
		// Two globs: the one that is a kind of the magic type wins.
		{"report.doc", []byte("\xd0\xcf\x11\xe0...."), "application/msword"},
		// Two globs, no magic: the first.
		{"report.doc", []byte("hello"), "application/msword"},
	} {
		if got := db.TypeOf(c.name, c.head); got != c.want {
			t.Errorf("TypeOf(%q, %q) = %q, want %q", c.name, c.head[:min(len(c.head), 16)], got, c.want)
		}
	}
	if n := db.MagicSize(); n != 32769+5 {
		t.Errorf("MagicSize = %d", n)
	}
}

func TestTypeOfFile(t *testing.T) {
	db := mimeinfoOpen(t, mimeinfoSystemDir(t))
	dir := t.TempDir()
	mimeinfoWrite(t, dir, map[string]string{
		"script":  "#!/bin/sh\nexit 0\n",
		"empty":   "",
		"empty.c": "",
		"blob":    "\x00\x01\x02",
		"notes":   "héllo wörld\n",
	})
	for name, want := range map[string]string{
		"script":  "application/x-shellscript",
		"empty":   "application/x-zerosize",
		"empty.c": "application/x-zerosize",
		"blob":    "application/octet-stream",
		"notes":   "text/plain",
		".":       "inode/directory",
	} {
		got, err := db.TypeOfFile(filepath.Join(dir, name))
		if err != nil || got != want {
			t.Errorf("TypeOfFile(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := db.TypeOfFile(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestCommentIconsIsA(t *testing.T) {
	db := mimeinfoOpen(t, mimeinfoSystemDir(t))
	for _, c := range []struct{ mime, lang, want string }{
		{"text/x-go", "", "Go source code"},
		{"TEXT/X-GO; charset=utf-8", "de", "Go-Quelltext"},
		{"text/x-golang", "de-AT", "Go-Quelltext"},
		{"text/x-go", "pt-BR", "Código-fonte Go"},
		{"text/x-go", "pt_BR.UTF-8", "Código-fonte Go"},
		{"text/x-go", "pt", "Go source code"},
		{"text/x-go", "sr_RS@latin", "Go izvorni kod"},
		{"text/x-go", "fr", "Go source code"},
		{"text/plain", "", ""},
		{"../x/y", "", ""},
	} {
		if got := db.Comment(c.mime, c.lang); got != c.want {
			t.Errorf("Comment(%q, %q) = %q, want %q", c.mime, c.lang, got, c.want)
		}
	}
	for mime, want := range map[string][]string{
		"text/x-go":         {"text-x-go", "text-x-script"},
		"application/pdf":   {"x-office-pdf", "application-pdf", "application-x-generic"},
		"application/x-pdf": {"x-office-pdf", "application-pdf", "application-x-generic"},
		"image/png":         {"image-png", "image-x-generic"},
		"nonsense":          nil,
		"image/*":           nil,
	} {
		if got := db.IconNames(mime); !slices.Equal(got, want) {
			t.Errorf("IconNames(%q) = %q, want %q", mime, got, want)
		}
	}
	for _, c := range []struct {
		mime, parent string
		want         bool
	}{
		{"application/msword", "application/x-ole-storage", true},
		{"application/x-shellscript", "text/plain", true},
		{"application/x-shellscript", "application/octet-stream", true},
		{"text/x-golang", "TEXT/PLAIN", true},
		{"text/csv", "text/plain", true},
		{"image/png", "image/*", true},
		{"image/png", "text/plain", false},
		{"inode/directory", "application/octet-stream", false},
		{"a/loop1", "b/none", false},
		{"", "", false},
	} {
		if got := db.IsA(c.mime, c.parent); got != c.want {
			t.Errorf("IsA(%q, %q) = %v", c.mime, c.parent, got)
		}
	}
}

// TestPriority checks that a higher folder's __NOGLOBS__ and
// __NOMAGIC__ hide a lower folder's rules, and that its other entries
// win.
func TestPriority(t *testing.T) {
	sys := mimeinfoSystemDir(t)
	user := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, user, map[string]string{
		"globs2": "50:text/x-go:__NOGLOBS__\n50:text/x-go:*.golang\n",
		"magic": string(mimeinfoMagic(
			mimeinfoSection{50, "image/png", []mimeinfoRule{{value: "__NOMAGIC__"}, {value: "PNGX"}}},
		)),
		"icons":         "application/pdf:my-pdf\n",
		"text/x-go.xml": `<mime-type type="text/x-go"><comment>Mine</comment></mime-type>`,
	})
	db := mimeinfoOpen(t, user, sys)
	if got := db.TypeOf("a.go", nil); got != "application/octet-stream" {
		t.Errorf("NOGLOBS: a.go = %q", got)
	}
	if got := db.TypeOf("a.golang", nil); got != "text/x-go" {
		t.Errorf("a.golang = %q", got)
	}
	if got := db.TypeOf("", []byte("\x89PNG")); got != "application/octet-stream" {
		t.Errorf("NOMAGIC: = %q", got)
	}
	if got := db.TypeOf("", []byte("PNGX")); got != "image/png" {
		t.Errorf("user magic: = %q", got)
	}
	if got := db.IconNames("application/pdf"); got[0] != "my-pdf" {
		t.Errorf("icons = %q", got)
	}
	if got := db.Comment("text/x-go", "de"); got != "Mine" {
		t.Errorf("Comment = %q", got)
	}
}

func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("50:a/b:*.x\n", maxGlobs+1)
	broken := string(mimeinfoMagic(mimeinfoSection{50, "image/png", []mimeinfoRule{{value: "\x89PNG"}}})) +
		"[50:bad/rule]\n>x=\n" +
		string(mimeinfoMagic(mimeinfoSection{40, "image/gif", []mimeinfoRule{{value: "GIF8"}}}))[len(magicHeader):]
	mimeinfoWrite(t, dir, map[string]string{"globs2": big, "magic": broken})
	db, err := Open([]string{dir, filepath.Join(dir, "missing")})
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
		t.Fatalf("err = %v", err)
	}
	if got := db.TypeOf("", []byte("GIF89a")); got != "image/gif" {
		t.Errorf("after damage: %q", got)
	}
	if got := db.TypeOf("", []byte("\x89PNG")); got != "image/png" {
		t.Errorf("before damage: %q", got)
	}
	var zero DB
	if got := zero.TypeOf("a.go", []byte("x")); got != "text/plain" {
		t.Errorf("zero DB: %q", got)
	}
	if zero.Comment("text/plain", "") != "" || zero.IsA("a/b", "c/d") {
		t.Error("zero DB answers")
	}
}

func TestLooksText(t *testing.T) {
	for s, want := range map[string]bool{
		"":             false,
		"hello\n\t":    true,
		"caf\xc3\xa9":  true,
		"caf\xc3":      true, // cut sequence at the end
		"caf\xc3x":     false,
		"a\x00b":       false,
		"esc\x1b[0m":   false,
		"\xff\xfe":     false,
		"del\x7f":      false,
		"back\bspace":  true,
		"\xe2\x82":     true,
		"x\xe2\x82abc": false,
	} {
		if got := looksText([]byte(s)); got != want {
			t.Errorf("looksText(%q) = %v", s, got)
		}
	}
}

func TestLangCandidates(t *testing.T) {
	for in, want := range map[string][]string{
		"":            nil,
		"de":          {"de"},
		"pt-BR":       {"pt_BR", "pt"},
		"sr_RS@latin": {"sr_RS@latin", "sr_RS", "sr@latin", "sr"},
		"zh-Hant-TW":  {"zh_TW", "zh"},
		"en_US.UTF-8": {"en_US", "en"},
	} {
		if got := langCandidates(in); !slices.Equal(got, want) {
			t.Errorf("langCandidates(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPackageLevel runs the package functions against a database on a
// temporary XDG data path.
func TestPackageLevel(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the package functions use the system's own type registry here")
	}
	sys := mimeinfoSystemDir(t)
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "none"))
	t.Setenv("XDG_DATA_DIRS", filepath.Dir(sys))
	if got := TypeOf("x.go", nil); got != "text/x-go" {
		t.Errorf("TypeOf = %q", got)
	}
	if got := Comment("text/x-go", "de"); got != "Go-Quelltext" {
		t.Errorf("Comment = %q", got)
	}
	if got := IconNames("text/x-go"); len(got) != 2 {
		t.Errorf("IconNames = %q", got)
	}
	if !IsA("application/msword", "application/x-ole-storage") {
		t.Error("IsA")
	}
	if MagicSize() != 32769+5 {
		t.Errorf("MagicSize = %d", MagicSize())
	}
	if got, err := TypeOfFile(filepath.Join(sys, "globs2")); err != nil || got != "text/plain" {
		t.Errorf("TypeOfFile = %q, %v", got, err)
	}
}
