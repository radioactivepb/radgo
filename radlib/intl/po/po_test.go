package po

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/intl/message"
)

const poSample = `# Russian translation.
# Copyright (C) 2026
#
#, fuzzy
msgid ""
msgstr ""
"Project-Id-Version: demo 1.0\n"
"Content-Type: text/plain; charset=UTF-8\n"
"Language: ru\n"
"Plural-Forms: nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && "
"n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);\n"

# A translator comment.
#. Shown on the toolbar.
#: main.go:12 ui/menu.go:40
#, c-format
msgid "Open"
msgstr "Открыть"

msgctxt "menu"
msgid "File"
msgstr "Файл"

#: list.go:7
msgid "{count} file"
msgid_plural "{count} files"
msgstr[0] "{count} файл"
msgstr[1] "{count} файла"
msgstr[2] "{count} файлов"

#, fuzzy
#| msgid "Close tab"
msgid "Close"
msgstr "Закрыть вкладку"

msgid "Untranslated"
msgstr ""

msgid "Tab\tand \"quote\" \\ \x41\101"
msgstr "x"

#~ msgid "Old"
#~ msgstr "Старое"
`

func poRead(t *testing.T, s string) *File {
	t.Helper()
	f, err := ReadPO(strings.NewReader(s), nil)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestPOReadSample(t *testing.T) {
	f := poRead(t, poSample)
	if got := f.HeaderField("plural-forms"); !strings.HasPrefix(got, "nplurals=3;") || !strings.HasSuffix(got, ": 2);") {
		t.Errorf("Plural-Forms %q", got)
	}
	if !f.Header.Fuzzy() || len(f.Header.Comments) != 3 || f.Header.Comments[2] != "" {
		t.Errorf("header %+v", f.Header)
	}
	if len(f.Entries) != 7 {
		t.Fatalf("%d entries", len(f.Entries))
	}
	want := &Entry{
		Comments:          []string{"A translator comment."},
		ExtractedComments: []string{"Shown on the toolbar."},
		References:        []string{"main.go:12", "ui/menu.go:40"},
		Flags:             []string{"c-format"},
		ID:                "Open",
		Str:               []string{"Открыть"},
	}
	if !reflect.DeepEqual(f.Entries[0], want) {
		t.Errorf("entry 0\n got %+v\nwant %+v", f.Entries[0], want)
	}
	if e := f.Entries[1]; e.Context != "menu" || e.ID != "File" || Key(e.Context, e.ID) != "menu\x04File" {
		t.Errorf("entry 1 %+v", e)
	}
	if e := f.Entries[2]; e.IDPlural != "{count} files" || len(e.Str) != 3 || e.Str[2] != "{count} файлов" {
		t.Errorf("entry 2 %+v", e)
	}
	if e := f.Entries[3]; !e.Fuzzy() || e.PrevID != "Close tab" {
		t.Errorf("entry 3 %+v", e)
	}
	if e := f.Entries[4]; e.Translated() {
		t.Errorf("entry 4 %+v", e)
	}
	if e := f.Entries[5]; e.ID != "Tab\tand \"quote\" \\ AA" {
		t.Errorf("entry 5 %q", e.ID)
	}
	if e := f.Entries[6]; !e.Obsolete || e.ID != "Old" || e.Str[0] != "Старое" {
		t.Errorf("entry 6 %+v", e)
	}
	pf, err := f.PluralForms()
	if err != nil || pf.N != 3 || pf.Index(21) != 0 || pf.Index(22) != 1 || pf.Index(11) != 2 {
		t.Errorf("plural forms %+v %v", pf, err)
	}
}

func TestPORoundTrip(t *testing.T) {
	f := poRead(t, poSample)
	var b bytes.Buffer
	if err := f.WritePO(&b); err != nil {
		t.Fatal(err)
	}
	g := poRead(t, b.String())
	if !reflect.DeepEqual(f, g) {
		t.Fatalf("round trip differs:\n%s", b.String())
	}
	// The written form is canonical: writing again gives the same bytes.
	var b2 bytes.Buffer
	g.WritePO(&b2)
	if b.String() != b2.String() {
		t.Fatalf("second write differs")
	}
	// The sample is mostly in canonical form already.
	if !strings.Contains(b.String(), "#: main.go:12 ui/menu.go:40\n#, c-format\nmsgid \"Open\"\nmsgstr \"Открыть\"\n") ||
		!strings.Contains(b.String(), "#, fuzzy\n#| msgid \"Close tab\"\nmsgid \"Close\"\n") ||
		!strings.Contains(b.String(), "#~ msgid \"Old\"\n#~ msgstr \"Старое\"\n") ||
		!strings.Contains(b.String(), "msgstr \"\"\n\"Project-Id-Version: demo 1.0\\n\"\n") {
		t.Errorf("unexpected form:\n%s", b.String())
	}
}

func TestPOWriteWrap(t *testing.T) {
	long := strings.Repeat("word ", 40) + "end"
	f := &File{Entries: []*Entry{{ID: long, Str: []string{"a\nb\n"}}, {ID: "x\x01\xff", Str: []string{"y"}}}}
	var b bytes.Buffer
	if err := f.WritePO(&b); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(b.String(), "\n") {
		if len(line) > lineWidth {
			t.Errorf("line of %d bytes: %q", len(line), line)
		}
	}
	if !strings.Contains(b.String(), "msgstr \"\"\n\"a\\n\"\n\"b\\n\"\n") || !strings.Contains(b.String(), `msgid "x\001\377"`) {
		t.Errorf("output:\n%s", b.String())
	}
	g, err := ReadPO(&b, nil)
	if err == nil {
		t.Fatalf("invalid UTF-8 read back: %+v", g)
	}
	f.Entries = f.Entries[:1]
	b.Reset()
	f.WritePO(&b)
	if g := poRead(t, b.String()); g.Entries[0].ID != long || g.Entries[0].Str[0] != "a\nb\n" {
		t.Errorf("read back %+v", g.Entries[0])
	}
}

func TestPOSyntaxErrors(t *testing.T) {
	for _, tc := range []struct {
		in   string
		line int
	}{
		{"msgid \"a\"\n", 1},
		{"msgid \"a\"\nmsgstr \"b\"\nmsgstr \"c\"\n", 3},
		{"msgstr \"b\"\n", 1},
		{"\"b\"\n", 1},
		{"msgid \"a\nmsgstr \"\"\n", 1},
		{"msgid \"a\" x\"\nmsgstr \"\"\n", 1},
		{"msgid \"a\\q\"\nmsgstr \"\"\n", 1},
		{"msgid \"a\"\nmsgstr[0] \"b\"\n", 2},
		{"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr \"c\"\n", 3},
		{"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr[1] \"c\"\n", 3},
		{"msgid \"a\"\nmsgid_plural \"b\"\nmsgstr[x] \"c\"\n", 3},
		{"msgid \"a\"\nmsgstr \"\xff\"\n", 2},
		{"msgid \"a\"\nmsgstr \"\\377\"\n", 2},
		{"msgid \"a\"\nmsgid \"b\"\n", 2},
		{"msgfoo \"a\"\n", 1},
		{"msgid \"a\"\nmsgstr \"b\"\n\nmsgid \"\"\nmsgstr \"h\"\n", 5},
		{"#~ msgid \"a\"\nmsgstr \"b\"\n", 2},
		{"#| \"a\"\n", 1},
		{"msgid \"a\"\n#| msgid \"b\"\n", 2},
	} {
		_, err := ReadPO(strings.NewReader(tc.in), nil)
		var se *SyntaxError
		if !errors.As(err, &se) || se.Line != tc.line {
			t.Errorf("%q: %v, want line %d", tc.in, err, tc.line)
		}
	}
}

func TestPOLenient(t *testing.T) {
	// CRLF, a BOM, indentation, an obsolete entry right after a current
	// one, and comments with no entry.
	in := "\ufeffmsgid \"a\"\r\n  msgstr \"b\"\r\n#~ msgid \"c\"\n#~ msgstr \"d\"\nmsgid \"e\"\nmsgstr \"f\"\n# trailing\n"
	f := poRead(t, in)
	if len(f.Entries) != 3 || f.Entries[0].Str[0] != "b" || !f.Entries[1].Obsolete || f.Entries[2].Obsolete || f.Entries[2].ID != "e" {
		t.Fatalf("%+v", f.Entries)
	}
}

func TestPOLimits(t *testing.T) {
	in := strings.Repeat("msgid \"a\"\nmsgstr \"b\"\n\n", 100)
	if _, err := ReadPO(strings.NewReader(in), &Options{MaxSize: 100}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("size: %v", err)
	}
	if _, err := ReadPO(strings.NewReader(in), &Options{MaxItems: 150}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("items: %v", err)
	}
	if _, err := ReadPO(strings.NewReader(in), &Options{MaxItems: 200}); err != nil {
		t.Errorf("items at the limit: %v", err)
	}
	refs := "#:" + strings.Repeat(" a", 50) + "\nmsgid \"a\"\nmsgstr \"b\"\n"
	if _, err := ReadPO(strings.NewReader(refs), &Options{MaxItems: 40}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("references: %v", err)
	}
	plural := "msgid \"a\"\nmsgid_plural \"b\"\n"
	for i := 0; i <= MaxPlurals; i++ {
		plural += "msgstr[" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "] \"x\"\n"
	}
	var se *SyntaxError
	if _, err := ReadPO(strings.NewReader(plural), nil); !errors.As(err, &se) {
		t.Errorf("plural forms: %v", err)
	}
	// A string over many lines is read in linear time.
	big := "msgid \"a\"\nmsgstr \"\"\n" + strings.Repeat("\"xy\"\n", 200000)
	f := poRead(t, big)
	if len(f.Entries[0].Str[0]) != 400000 {
		t.Errorf("long string %d", len(f.Entries[0].Str[0]))
	}
}

func TestPOCharset(t *testing.T) {
	h := "msgid \"\"\nmsgstr \"Content-Type: text/plain; charset=%s\\n\"\n"
	for cs, ok := range map[string]bool{"UTF-8": true, "utf8": true, "CHARSET": true, "ASCII": true, "ISO-8859-1": false, "KOI8-R": false} {
		_, err := ReadPO(strings.NewReader(strings.Replace(h, "%s", cs, 1)), nil)
		if ok != (err == nil) || !ok && !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: %v", cs, err)
		}
	}
}

func TestMORoundTrip(t *testing.T) {
	f := poRead(t, poSample)
	var b bytes.Buffer
	if err := f.WriteMO(&b); err != nil {
		t.Fatal(err)
	}
	g, err := ReadMO(bytes.NewReader(b.Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Fuzzy, untranslated and obsolete entries are left out; the rest
	// comes back sorted, without comments.
	var ids []string
	for _, e := range g.Entries {
		ids = append(ids, Key(e.Context, e.ID))
	}
	if want := []string{"Open", "Tab\tand \"quote\" \\ AA", "menu\x04File", "{count} file"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids %q, want %q", ids, want)
	}
	if g.HeaderField("Language") != "ru" || g.Entries[3].IDPlural != "{count} files" || len(g.Entries[3].Str) != 3 {
		t.Errorf("%+v", g)
	}
	if err := (&File{Entries: []*Entry{{ID: "a", Str: []string{"x"}}, {ID: "a", Str: []string{"y"}}}}).WriteMO(&b); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate: %v", err)
	}
}

// TestMOPython reads MO files packed by testdata/mkmo.py, independently
// of this package (one little-endian with a hash table, one big-endian).
func TestMOPython(t *testing.T) {
	for _, name := range []string{"ru_le_hash.mo", "ru_be.mo"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := ReadMO(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c, _ := message.NewCatalog("en")
		if err := f.AddTo(c, "ru", nil); err != nil {
			t.Fatal(err)
		}
		p := c.Printer("ru")
		got := []string{p.T("Open", nil), p.T(Key("menu", "File"), nil)}
		for _, n := range []int{1, 2, 5, 21} {
			got = append(got, p.T("{count} file", message.Args{"count": n}))
		}
		want := []string{"Открыть", "Файл", "1 файл", "2 файла", "5 файлов", "21 файл"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestMOErrors(t *testing.T) {
	var b bytes.Buffer
	(&File{Entries: []*Entry{{ID: "a", Str: []string{"x"}}}}).WriteMO(&b)
	good := b.Bytes()
	if _, err := ReadMO(bytes.NewReader(good), nil); err != nil {
		t.Fatal(err)
	}
	mod := func(off int, v uint32) []byte {
		d := append([]byte(nil), good...)
		d[off], d[off+1], d[off+2], d[off+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
		return d
	}
	for name, d := range map[string][]byte{
		"short":       good[:20],
		"magic":       mod(0, 0x12345678),
		"revision":    mod(4, 2<<16),
		"count":       mod(8, 1<<30),
		"table":       mod(12, 0xfffffff0),
		"length":      mod(28, 0xffffffff),
		"offset":      mod(32, uint32(len(good))),
		"unterminate": mod(28, 2),
		"truncated":   good[:len(good)-1],
	} {
		if _, err := ReadMO(bytes.NewReader(d), nil); !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Many entries sharing one long string are refused by the byte budget.
	n := 1000
	long := bytes.Repeat([]byte("x"), 1000)
	d := make([]byte, 28+16*n)
	put := func(off int, v uint32) {
		d[off], d[off+1], d[off+2], d[off+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	put(0, moMagic)
	put(8, uint32(n))
	put(12, 28)
	put(16, uint32(28+8*n))
	for i := 0; i < 2*n; i++ {
		put(28+8*i, uint32(len(long)))
		put(32+8*i, uint32(len(d)))
	}
	d = append(append(d, long...), 0)
	if _, err := ReadMO(bytes.NewReader(d), &Options{MaxSize: 100000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("shared strings: %v", err)
	}
}

func TestPluralFormsReference(t *testing.T) {
	data, err := os.ReadFile("testdata/plural_c2py.json")
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		Ns    []uint64
		Rules []struct {
			Expr   string
			Values []uint64
		}
	}
	if err := json.Unmarshal(data, &ref); err != nil {
		t.Fatal(err)
	}
	for _, r := range ref.Rules {
		pf, err := ParsePluralForms("nplurals=6; plural=" + r.Expr + ";")
		if err != nil {
			t.Errorf("%s: %v", r.Expr, err)
			continue
		}
		for i, n := range ref.Ns {
			if got := pf.root.eval(n); got != r.Values[i] {
				t.Errorf("%s: n=%d: %d, Python %d", r.Expr, n, got, r.Values[i])
				break
			}
		}
	}
}

func TestPluralFormsErrors(t *testing.T) {
	for _, s := range []string{
		"", "nplurals=2", "plural=n", "nplurals=0; plural=0;", "nplurals=33; plural=0;", "nplurals=x; plural=0;",
		"nplurals=2; plural=;", "nplurals=2; plural=n +;", "nplurals=2; plural=(n;", "nplurals=2; plural=n ? 1;",
		"nplurals=2; plural=m;", "nplurals=2; plural=n = 1;", "nplurals=2; plural=99999999999999999999;",
		"nplurals=2; plural=-n;", "nplurals=2; plural=n & 1;",
		"nplurals=2; plural=" + strings.Repeat("(", 100) + "n" + strings.Repeat(")", 100) + ";",
		"nplurals=2; plural=" + strings.Repeat("!", 100) + "n;",
		"nplurals=2; plural=" + strings.Repeat("n?", 100) + "1" + strings.Repeat(":0", 100) + ";",
		"nplurals=2; plural=" + strings.Repeat("n+", 3000) + "n;",
	} {
		if _, err := ParsePluralForms(s); !errors.Is(err, ErrPluralForms) {
			t.Errorf("%q: %v", s, err)
		}
	}
	pf, err := ParsePluralForms("nplurals=2; plural=n/0 + n%0 + 5;")
	if err != nil || pf.Index(3) != 0 {
		t.Errorf("division by zero, out of range: %v %v", pf, err)
	}
	if (&PluralForms{}).Index(5) != 0 {
		t.Error("zero PluralForms")
	}
}

const poRu = `msgid ""
msgstr ""
"Content-Type: text/plain; charset=UTF-8\n"
"Plural-Forms: nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);\n"

msgid "{count} file"
msgid_plural "{count} files"
msgstr[0] "# файл"
msgstr[1] "# файла"
msgstr[2] "# файлов"

msgid "half"
msgid_plural "halves"
msgstr[0] "a"
msgstr[1] ""
msgstr[2] "c"

#, fuzzy
msgid "Save"
msgstr "Сохранить"

msgid "Brace } and {name}"
msgid_plural "x"
msgstr[0] "один } {name}"
msgstr[1] "'{'несколько'}' }"
msgstr[2] "it's много '}"
`

func TestPOMessages(t *testing.T) {
	f := poRead(t, poRu)
	m, err := f.Messages("ru", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{count, plural, one {# файл} few {# файла} many {# файлов} other {# файлов}}"; m["{count} file"] != want {
		t.Errorf("got  %s\nwant %s", m["{count} file"], want)
	}
	if _, ok := m["half"]; ok {
		t.Error("partly translated plural entry loaded")
	}
	if _, ok := m["Save"]; ok {
		t.Error("fuzzy entry loaded")
	}
	if m, _ := f.Messages("ru", &LoadOptions{Fuzzy: true, PluralArg: "n"}); m["Save"] == "" || !strings.HasPrefix(m["{count} file"], "{n, plural,") {
		t.Errorf("options: %q", m)
	}
	c, _ := message.NewCatalog("en")
	if err := f.AddTo(c, "ru", nil); err != nil {
		t.Fatal(err)
	}
	p := c.Printer("ru")
	for n, want := range map[any]string{0: "0 файлов", 1: "1 файл", 3: "3 файла", 11: "11 файлов", 21: "21 файл", 1000: "1\u00a0000 файлов", 1.5: "1,5 файлов"} {
		if got := p.T("{count} file", message.Args{"count": n}); got != want {
			t.Errorf("%v: %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{1: "один } N", 2: "{несколько} }", 5: "it's много }"} {
		if got := p.T("Brace } and {name}", message.Args{"count": n, "name": "N"}); got != want {
			t.Errorf("brace %d: %q, want %q", n, got, want)
		}
	}
}

// TestPOMessagesMapping checks that integer counts pick the form gettext
// would, for rules that differ from CLDR's for the locale.
func TestPOMessagesMapping(t *testing.T) {
	for _, tc := range []struct {
		tag, forms string
		mismatch   bool
	}{
		{"en", "nplurals=2; plural=(n != 1);", false},
		{"fr", "nplurals=2; plural=(n > 1);", false},
		{"fr", "nplurals=2; plural=(n != 1);", false}, // 0 differs: an =0 case
		{"ja", "nplurals=1; plural=0;", false},
		{"pl", "nplurals=3; plural=(n==1 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);", false},
		{"ar", "nplurals=6; plural=(n==0 ? 0 : n==1 ? 1 : n==2 ? 2 : n%100>=3 && n%100<=10 ? 3 : n%100>=11 ? 4 : 5);", false},
		{"ru", "nplurals=2; plural=(n != 1);", false}, // =1 case
		{"en", "nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);", true},
	} {
		pf, err := ParsePluralForms(tc.forms)
		if err != nil {
			t.Fatal(err)
		}
		f := &File{
			Header:  Entry{Str: []string{"Plural-Forms: " + tc.forms + "\n"}},
			Entries: []*Entry{{ID: "x", IDPlural: "xs"}},
		}
		for i := 0; i < pf.N; i++ {
			f.Entries[0].Str = append(f.Entries[0].Str, "form"+string(rune('0'+i)))
		}
		c, _ := message.NewCatalog("en")
		err = f.AddTo(c, tc.tag, nil)
		if tc.mismatch {
			if !errors.Is(err, ErrPluralMismatch) {
				t.Errorf("%s %s: %v", tc.tag, tc.forms, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s %s: %v", tc.tag, tc.forms, err)
		}
		p := c.Printer(tc.tag)
		for n := 0; n < 3000; n++ {
			want := "form" + string(rune('0'+pf.Index(uint64(n))))
			if got := p.T("x", message.Args{"count": n}); got != want {
				t.Errorf("%s %s: n=%d: %q, want %q", tc.tag, tc.forms, n, got, want)
				break
			}
		}
	}
}

func TestPOBranch(t *testing.T) {
	for in, want := range map[string]string{
		"a } b":                        "a '}' b",
		"{x} }":                        "{x} '}'",
		"'{' }":                        "'{' '}'",
		"it's":                         "it's",
		"''}":                          "'''}'",
		"'}":                           "'}'",
		"{n, select, a {x} other {y}}": "{n, select, a {x} other {y}}",
	} {
		if got := branch(in); got != want {
			t.Errorf("branch(%q) = %q, want %q", in, got, want)
		}
	}
}

// The common four-form Hebrew rule picks a form of its own for 20, 30,
// ... that CLDR's he rules (one, two, other) do not have: 108 exact
// cases below 1100, over the limit. ApproximatePlurals loads it anyway.
func TestPOMessagesHebrew(t *testing.T) {
	const forms = "nplurals=4; plural=(n==1 ? 0 : n==2 ? 1 : n>10 && n%10==0 ? 2 : 3);"
	f := &File{
		Header:  Entry{Str: []string{"Plural-Forms: " + forms + "\n"}},
		Entries: []*Entry{{ID: "x", IDPlural: "xs", Str: []string{"form0", "form1", "form2", "form3"}}},
	}
	if _, err := f.Messages("he", nil); !errors.Is(err, ErrPluralMismatch) {
		t.Fatalf("without ApproximatePlurals: %v, want ErrPluralMismatch", err)
	}
	c, _ := message.NewCatalog("en")
	if err := f.AddTo(c, "he", &LoadOptions{ApproximatePlurals: true}); err != nil {
		t.Fatal(err)
	}
	p := c.Printer("he")
	for n, want := range map[int]string{0: "form3", 1: "form0", 2: "form1", 3: "form3", 10: "form3", 20: "form3", 1000: "form3"} {
		if got := p.T("x", message.Args{"count": n}); got != want {
			t.Errorf("n=%d: %q, want %q", n, got, want)
		}
	}
	// Under the limit, ApproximatePlurals changes nothing: the exact
	// cases stay.
	f.Header.Str[0] = "Plural-Forms: nplurals=2; plural=(n != 1);\n"
	f.Entries[0].Str = f.Entries[0].Str[:2]
	m1, _ := f.Messages("fr", nil)
	m2, _ := f.Messages("fr", &LoadOptions{ApproximatePlurals: true})
	if m1["x"] != m2["x"] || !strings.Contains(m1["x"], "=0 {form1}") {
		t.Errorf("fr: %q and %q, want the same with an =0 case", m1["x"], m2["x"])
	}
}

// A category with no integer samples (cs many, used for decimals) takes
// the form of the category CLDR lists before it.
func TestPOMessagesDecimalCategory(t *testing.T) {
	pf, err := ParsePluralForms("nplurals=3; plural=(n==1) ? 0 : (n>=2 && n<=4) ? 1 : 2;")
	if err != nil {
		t.Fatal(err)
	}
	m, err := newPluralMap(pf, "cs", false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for i, c := range m.cats {
		got[c.String()] = m.forms[i]
	}
	if want := map[string]int{"one": 0, "few": 1, "many": 1, "other": 2}; !maps.Equal(got, want) || len(m.exc) != 0 {
		t.Errorf("cs forms %v, exceptions %v; want %v and none", got, m.exc, want)
	}
}

// A result outside 0 to N-1 picks form 0, as gettext does.
func TestPluralFormsOutOfRange(t *testing.T) {
	pf, err := ParsePluralForms("nplurals=2; plural=n;")
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[uint64]int{0: 0, 1: 1, 2: 0, 3: 0} {
		if got := pf.Index(n); got != want {
			t.Errorf("Index(%d) = %d, want %d", n, got, want)
		}
	}
}

// A '}' in a singular entry is quoted as in a plural case, so the entry
// loads.
func TestPOMessagesSingularBrace(t *testing.T) {
	f := &File{Entries: []*Entry{{ID: "a", Str: []string{"a } b {name}"}}}}
	c, _ := message.NewCatalog("en")
	if err := f.AddTo(c, "de", nil); err != nil {
		t.Fatal(err)
	}
	if got := c.Printer("de").T("a", message.Args{"name": "N"}); got != "a } b N" {
		t.Errorf("got %q", got)
	}
}

// In a .mo file a NUL starts another plural form, so a translation with
// one made a file that did not read back (found by FuzzReadPO).
func TestWriteMONUL(t *testing.T) {
	f := &File{Entries: []*Entry{{ID: "a", Str: []string{"b\x00c"}}}}
	if err := f.WriteMO(io.Discard); err == nil {
		t.Fatal("no error")
	}
}
