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

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session and from
// the user's and the system's MIME database: XDG_DATA_HOME and
// XDG_DATA_DIRS name a folder that does not exist, so the examples see
// an empty database. The tests that use the package-level functions
// point them at temporary folders of their own.
func TestMain(m *testing.M) {
	none := filepath.Join(os.TempDir(), "radlib-mimeinfo-test-none")
	os.Setenv("XDG_DATA_HOME", none)
	os.Setenv("XDG_DATA_DIRS", none)
	testutil.IsolatedMain(m)
}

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
			// As update-mime-database writes them: a case-sensitive
			// glob and a copy without the flag for old readers.
			"50:text/x-c++src:*.C:cs\n" +
			"50:text/x-c++src:*.C\n" +
			"50:text/x-csrc:*.c:cs\n" +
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
		// Two globs, no magic: the first that is a kind of the
		// text/binary sniff, as in GIO.
		{"report.doc", []byte("hello"), "text/plain"},
		{"report.doc", []byte{0, 1, 2}, "application/msword"},
		{"report.doc", nil, "application/msword"},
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
	if got := db.TypeOf("", []byte("\x89PNG\r\n\x1a\n")); got != "application/octet-stream" {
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
		"caf\xc3x":     true, // as GIO: bytes >= 0x80 are text,
		"a\x00b":       false,
		"esc\x1b[0m":   false,
		"\xff\xfe":     true,
		"del\x7f":      true,  // #572: as GIO
		"v\vtab":       false, // #572: GLib's g_ascii_isspace has no \v
		"back\bspace":  true,
		"\xe2\x82":     true,
		"x\xe2\x82abc": true,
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

// TestCase checks that types come back as the database spells them and
// are compared without regard to case.
func TestCase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, dir, map[string]string{
		"globs2": "50:application/vnd.ms-excel.sheet.macroEnabled.12:*.xlsm\n50:audio/AMR:*.amr\n",
		"magic": string(mimeinfoMagic(
			mimeinfoSection{50, "audio/AMR", []mimeinfoRule{{value: "#!AMR\n"}}},
		)),
		"aliases":       "audio/x-AMR audio/AMR\n",
		"subclasses":    "application/vnd.ms-excel.sheet.macroEnabled.12 application/vnd.MS-Excel\n",
		"generic-icons": "application/vnd.ms-excel.sheet.macroEnabled.12:x-office-spreadsheet\n",
		"application/vnd.ms-excel.sheet.macroEnabled.12.xml": `<mime-type type="application/vnd.ms-excel.sheet.macroEnabled.12"><comment>Excel macro</comment></mime-type>`,
	})
	db := mimeinfoOpen(t, dir)
	for _, c := range []struct{ name, head, want string }{
		{"book.XLSM", "", "application/vnd.ms-excel.sheet.macroEnabled.12"},
		{"a.amr", "", "audio/AMR"},
		{"", "#!AMR\n", "audio/AMR"},
	} {
		if got := db.TypeOf(c.name, []byte(c.head)); got != c.want {
			t.Errorf("TypeOf(%q, %q) = %q, want %q", c.name, c.head, got, c.want)
		}
	}
	const xlsm = "application/vnd.ms-excel.sheet.macroEnabled.12"
	if !db.IsA("APPLICATION/VND.MS-EXCEL.SHEET.MACROENABLED.12", "application/vnd.ms-excel") {
		t.Error("IsA in other case = false")
	}
	if !db.IsA("audio/x-amr", "audio/amr") {
		t.Error("IsA through alias in other case = false")
	}
	if got := db.Comment("application/vnd.ms-excel.sheet.macroenabled.12", ""); got != "Excel macro" {
		t.Errorf("Comment in lower case = %q", got)
	}
	if got, want := db.IconNames(strings.ToLower(xlsm)), []string{"application-vnd.ms-excel.sheet.macroEnabled.12", "x-office-spreadsheet"}; !slices.Equal(got, want) {
		t.Errorf("IconNames = %q, want %q", got, want)
	}
}

// TestGlobDedupe checks that a repeated (pattern, type) glob keeps its
// first copy, as xdgmime does: a later lower-weight copy does not
// change which types tie.
func TestGlobDedupe(t *testing.T) {
	hi := filepath.Join(t.TempDir(), "mime")
	lo := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, hi, map[string]string{
		"globs2": "50:text/x-a:*.x\n",
	})
	mimeinfoWrite(t, lo, map[string]string{
		// The same glob at weight 80 in a lower folder is a copy, not a
		// stronger match; text/x-b ties with text/x-a at 50.
		"globs2": "80:text/x-a:*.x\n50:text/x-b:*.x\n",
	})
	db := mimeinfoOpen(t, hi, lo)
	if got := db.matchGlobs("f.x"); !slices.Equal(got, []string{"text/x-a", "text/x-b"}) {
		t.Errorf("matchGlobs = %q", got)
	}
}

// TestMagicUnknownLineChildren checks that the rules nested under a
// line the parser does not understand are dropped with it, rather than
// being attached to an earlier rule.
func TestMagicUnknownLineChildren(t *testing.T) {
	b := []byte(magicHeader + "[50:text/x-t]\n>0=\x00\x01A\n")
	b = append(b, ">0=\x00\x01B~3\n"...) // word size 3: not understood
	b = append(b, "1>1=\x00\x01C\n"...)  // child of the B line
	secs, _, _, err := parseMagic(b)
	if err != nil || len(secs) != 1 || len(secs[0].rules) != 1 {
		t.Fatalf("parseMagic = %v, %v", secs, err)
	}
	if n := len(secs[0].rules[0].children); n != 0 {
		t.Errorf("rule A has %d children; want 0", n)
	}
}

// TestTypeOfLegacyText: GIO (GLib 2.80, looks_like_text) calls text in a
// legacy encoding, or UTF-8 with a stray byte, text/plain (#551).
func TestTypeOfLegacyText(t *testing.T) {
	var db DB
	for name, b := range map[string][]byte{
		"latin1":    []byte("caf\xe9 au lait\n"),
		"shift-jis": []byte("\x93\xfa\x96\x7b\x8c\xea\n"),
		"cp1252":    []byte("price: 5\x80 \x96 ok\n"),
		"one stray": []byte("valid utf-8 \xc3\xa9 then a stray \xff byte\n"),
	} {
		if got := db.TypeOf("", b); got != "text/plain" {
			t.Errorf("%s: TypeOf = %q, GIO says text/plain", name, got)
		}
	}
}
