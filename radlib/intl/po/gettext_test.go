package po

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The files of testdata/gettext were made with GNU gettext 0.21
// (testdata/gettext/gen.py).

func gettextFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/gettext/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// What msgcat wrote is read and written again byte for byte.
func TestGettextLayout(t *testing.T) {
	want := gettextFile(t, "wrap.po")
	f := poRead(t, string(want))
	var b bytes.Buffer
	if err := f.WritePO(&b); err != nil {
		t.Fatal(err)
	}
	got, ref := strings.Split(b.String(), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(got), len(ref)) {
		if i >= len(got) || i >= len(ref) || got[i] != ref[i] {
			t.Fatalf("line %d differs from msgcat:\n got %q\nwant %q", i+1, got[min(i, len(got)-1)], ref[min(i, len(ref)-1)])
		}
	}
}

// WriteMO writes the bytes msgfmt --no-hash writes, without the header's
// POT-Creation-Date.
func TestGettextMOBytes(t *testing.T) {
	f := poRead(t, string(gettextFile(t, "catalog.po")))
	var b bytes.Buffer
	if err := f.WriteMO(&b); err != nil {
		t.Fatal(err)
	}
	if want := gettextFile(t, "catalog.mo"); !bytes.Equal(b.Bytes(), want) {
		t.Fatalf("got  %q\nwant %q", b.Bytes(), want)
	}
	if f.HeaderField("POT-Creation-Date") == "" {
		t.Error("WriteMO changed the File's header")
	}
}

// The system-dependent strings msgfmt writes are read as the PO file
// wrote them.
func TestGettextSysdep(t *testing.T) {
	src := poRead(t, string(gettextFile(t, "sysdep.po")))
	mo, err := ReadMO(bytes.NewReader(gettextFile(t, "sysdep.mo")), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*Entry{}
	for _, e := range mo.Entries {
		got[Key(e.Context, e.ID)] = e
	}
	if len(got) != len(src.Entries) {
		t.Fatalf("%d entries, want %d", len(got), len(src.Entries))
	}
	for _, w := range src.Entries {
		e := got[Key(w.Context, w.ID)]
		if e == nil || e.IDPlural != w.IDPlural || !reflect.DeepEqual(e.Str, w.Str) {
			t.Errorf("%q: got %+v, want %+v", w.ID, e, w)
			continue
		}
		if w.ID != "plain" && !slices.Equal(e.Flags, []string{"c-format"}) {
			t.Errorf("%q: flags %q", w.ID, e.Flags)
		}
	}
	// A macro cannot be written back to an MO file; the "I" flag can.
	err = src.WriteMO(&bytes.Buffer{})
	if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("WriteMO with <PRIu64>: %v", err)
	}
	src.Entries = slices.DeleteFunc(src.Entries, func(e *Entry) bool { return strings.Contains(e.ID, "<PRI") })
	var b bytes.Buffer
	if err := src.WriteMO(&b); err != nil {
		t.Fatal(err)
	}
	// Outside a c-format message "<PRI" is only text.
	f := &File{Entries: []*Entry{{ID: "%<PRIu64>", Str: []string{"x"}}}}
	if err := f.WriteMO(&b); err != nil {
		t.Error(err)
	}
}

// Damaged system-dependent tables are errors, and what they may expand to
// is bounded by MaxSize and MaxItems.
func TestGettextSysdepDamaged(t *testing.T) {
	good := gettextFile(t, "sysdep.mo")
	for i := range good {
		for _, v := range []byte{0, 1, 0x7f, 0xff} {
			bad := bytes.Clone(good)
			bad[i] = v
			_, err := ReadMO(bytes.NewReader(bad), nil)
			if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrUnsupported) {
				t.Fatalf("byte %d = %d: %v", i, v, err)
			}
		}
		if _, err := ReadMO(bytes.NewReader(good[:i]), nil); err == nil {
			t.Fatalf("cut to %d bytes: no error", i)
		}
	}
	for _, o := range []*Options{{MaxSize: int64(len(good))}, {MaxItems: 4}} {
		if _, err := ReadMO(bytes.NewReader(good), o); err != nil && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	if _, err := ReadMO(bytes.NewReader(good), &Options{MaxItems: 4}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxItems: %v", err)
	}
}

// Layouts msgfmt accepts: strings in pieces, a string on the line after
// its keyword, space around a plural index, a blank line before msgstr.
func TestGettextSyntax(t *testing.T) {
	for _, in := range []string{
		"msgid \"ab\" \"c\"\nmsgstr \"d\" \"ef\"\n",
		"msgid\n\"abc\"\nmsgstr\n\"def\"\n",
		"msgid\"abc\"\nmsgstr\"def\"\n",
		"msgid \"abc\"\n\nmsgstr \"def\"\n",
		"msgid \"abc\"\nmsgstr \"d\"\n\n\"ef\"\n",
		"#| msgid\n#| \"old\"\nmsgid \"abc\"\nmsgstr \"def\"\n",
	} {
		f, err := ReadPO(strings.NewReader(in), nil)
		if err != nil || len(f.Entries) != 1 || f.Entries[0].ID != "abc" || f.Entries[0].Str[0] != "def" {
			t.Errorf("%q: %v %+v", in, err, f)
		}
	}
	f := poRead(t, "msgid \"a\"\nmsgid_plural \"b\"\nmsgstr [0] \"c\"\nmsgstr[ 1 ] \"d\"\n")
	if !slices.Equal(f.Entries[0].Str, []string{"c", "d"}) {
		t.Errorf("%+v", f.Entries[0])
	}
	for _, in := range []string{
		"msgid\nmsgstr \"a\"\n",
		"msgid \"a\"\nmsgstr\n",
		"msgid \"a\"\nmsgstr\nmsgid \"b\"\nmsgstr \"\"\n",
		"msgid \"a\" msgstr \"b\"\n",
	} {
		var se *SyntaxError
		if _, err := ReadPO(strings.NewReader(in), nil); !errors.As(err, &se) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// msgcat keeps the spaces that end a comment.
func TestGettextCommentSpaces(t *testing.T) {
	const in = "# trailing  \n#.\n#. kept \nmsgid \"a\"\nmsgstr \"b\"\n"
	f := poRead(t, strings.ReplaceAll(in, "\n", "\r\n"))
	var b bytes.Buffer
	f.WritePO(&b)
	if b.String() != in {
		t.Errorf("%q", b.String())
	}
}

// gettext takes what Plural-Forms real files hold: it ignores what
// follows the expression, and a field naming neither part means the
// default rule.
func TestGettextPluralHeader(t *testing.T) {
	for _, tc := range []struct {
		field string
		n     int
	}{
		{`nplurals=2; plural=n != 1;\n`, 2}, // a \n written out
		{`nplurals=3; plural=(n==1 ? 0 : n==2 ? 1 : 2);; X=y`, 3},
		{`2`, 2},
	} {
		f := &File{Header: Entry{Str: []string{"Plural-Forms: " + tc.field + "\n"}}}
		p, err := f.PluralForms()
		if err != nil || p.N != tc.n || p.Index(1) != 0 {
			t.Errorf("%q: %+v %v", tc.field, p, err)
		}
	}
}

// A long string without a place to break is written in one piece, in
// time that grows with its length.
func TestGettextLongUnbreakable(t *testing.T) {
	s := strings.Repeat(`" [`, 100000)
	f := &File{Entries: []*Entry{{ID: s, Str: []string{""}}}}
	var b bytes.Buffer
	if err := f.WritePO(&b); err != nil {
		t.Fatal(err)
	}
	if g := poRead(t, b.String()); g.Entries[0].ID != s {
		t.Error("read back differs")
	}
}
